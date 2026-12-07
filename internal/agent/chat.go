package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// ChatCompletions is a service speaking OpenAI's Chat Completions format,
// which most model services offer (DeepSeek, Qwen, Kimi, GLM, OpenRouter,
// Ollama…): POST {BaseURL}/chat/completions, the reply streamed as
// server-sent events.
type ChatCompletions struct {
	// BaseURL is the service's API root, as "https://api.openai.com/v1".
	BaseURL string
	Model   string
	APIKey  string
	Client  *http.Client
	// ReplayReasoning sends every assistant message's reasoning back as
	// reasoning_content, which DeepSeek's thinking models require when
	// tools are offered (a 400 otherwise). Other services may refuse the
	// field, so it is off by default.
	ReplayReasoning bool
	// Session is the conversation's ID, sent as x-opencode-session, which
	// OpenCode requires to route a conversation and reuse its prompt
	// cache. Empty sends no header.
	Session string
}

// UserAgent identifies ArcMD to model services; the program sets its
// version. Some services refuse generic HTTP-library names.
var UserAgent = "ArcMD"

type chatContentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *chatImageURL `json:"image_url,omitempty"`
}

type chatImageURL struct {
	URL string `json:"url"`
}

type chatMessage struct {
	Role             string            `json:"role"`
	Content          *string           `json:"content"`
	parts            []chatContentPart `json:"-"`
	ReasoningContent string            `json:"reasoning_content,omitempty"`
	ReasoningDetails []json.RawMessage `json:"reasoning_details,omitempty"`
	ExtraContent     json.RawMessage   `json:"extra_content,omitempty"`
	ToolCalls        []chatToolCall    `json:"tool_calls,omitempty"`
	ToolCallID       string            `json:"tool_call_id,omitempty"`
}

func (m chatMessage) MarshalJSON() ([]byte, error) {
	type plain chatMessage
	if len(m.parts) == 0 {
		return json.Marshal(plain(m))
	}
	return json.Marshal(struct {
		plain
		Content []chatContentPart `json:"content"`
	}{
		plain:   plain(m),
		Content: m.parts,
	})
}

type chatToolCall struct {
	Index        *int            `json:"index,omitempty"`
	ID           string          `json:"id,omitempty"`
	Type         string          `json:"type,omitempty"`
	ExtraContent json.RawMessage `json:"extra_content,omitempty"`
	Function     struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Tools    []chatTool    `json:"tools,omitempty"`
	Stream   bool          `json:"stream"`
}

type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content          string            `json:"content"`
			ReasoningContent string            `json:"reasoning_content"`
			Reasoning        string            `json:"reasoning"`
			ReasoningDetails []json.RawMessage `json:"reasoning_details"`
			ExtraContent     json.RawMessage   `json:"extra_content"`
			ToolCalls        []chatToolCall    `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func text(s string) *string { return &s }

func nonNullJSON(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	return append(json.RawMessage(nil), trimmed...)
}

func (r *ChatReplay) matches(c *ChatCompletions) bool {
	return c != nil && r != nil && r.Model == c.Model &&
		strings.TrimRight(strings.TrimSpace(r.Base), "/") == strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
}

func (r *ChatReplay) byteSize() int {
	if r == nil {
		return 0
	}
	size := len(r.ExtraContent)
	for _, ec := range r.CallExtras {
		size += len(ec)
	}
	for _, rd := range r.ReasoningDetails {
		size += len(rd)
	}
	return size
}

func (r *ChatReplay) clone() *ChatReplay {
	if r == nil {
		return nil
	}
	out := &ChatReplay{
		Base:         r.Base,
		Model:        r.Model,
		ExtraContent: nonNullJSON(r.ExtraContent),
	}
	if len(r.CallExtras) > 0 {
		out.CallExtras = make([]json.RawMessage, len(r.CallExtras))
		for i, ec := range r.CallExtras {
			out.CallExtras[i] = nonNullJSON(ec)
		}
	}
	if len(r.ReasoningDetails) > 0 {
		out.ReasoningDetails = make([]json.RawMessage, 0, len(r.ReasoningDetails))
		for _, rd := range r.ReasoningDetails {
			if cp := nonNullJSON(rd); cp != nil {
				out.ReasoningDetails = append(out.ReasoningDetails, cp)
			}
		}
	}
	return out
}

func chatImageParts(msgText string, images []Image) []chatContentPart {
	parts := make([]chatContentPart, 0, 1+len(images))
	if msgText != "" {
		parts = append(parts, chatContentPart{Type: "text", Text: msgText})
	}
	for _, img := range images {
		if len(img.Data) == 0 {
			continue
		}
		parts = append(parts, chatContentPart{
			Type:     "image_url",
			ImageURL: &chatImageURL{URL: img.DataURL()},
		})
	}
	return parts
}

func toolImagesCaption(images []Image) string {
	var labels []string
	for _, img := range images {
		if l := strings.TrimSpace(img.Label); l != "" {
			labels = append(labels, l)
		}
	}
	if len(labels) == 0 {
		return "Attached image(s) from the tool result(s) above."
	}
	return "Attached image(s) from the tool result(s) above: " + strings.Join(labels, ", ") + "."
}

// body is the request in the service's format.
func (c *ChatCompletions) body(req Request) chatRequest {
	out := chatRequest{Model: c.Model, Stream: true}
	if req.System != "" {
		out.Messages = append(out.Messages, chatMessage{Role: "system", Content: text(req.System)})
	}
	var pendingImages []Image
	flushPending := func() {
		if len(pendingImages) == 0 {
			return
		}
		parts := chatImageParts(toolImagesCaption(pendingImages), pendingImages)
		out.Messages = append(out.Messages, chatMessage{Role: "user", parts: parts})
		pendingImages = nil
	}
	for _, m := range req.Messages {
		switch m.Role {
		case User:
			if len(pendingImages) > 0 || len(m.Images) > 0 {
				combined := make([]Image, 0, len(pendingImages)+len(m.Images))
				combined = append(combined, pendingImages...)
				combined = append(combined, m.Images...)
				msgText := m.Text
				if len(pendingImages) > 0 {
					caption := toolImagesCaption(pendingImages)
					if msgText != "" {
						msgText = caption + "\n\n" + msgText
					} else {
						msgText = caption
					}
				}
				pendingImages = nil
				out.Messages = append(out.Messages, chatMessage{Role: "user", parts: chatImageParts(msgText, combined)})
			} else {
				out.Messages = append(out.Messages, chatMessage{Role: "user", Content: text(m.Text)})
			}
		case ToolRole:
			out.Messages = append(out.Messages, chatMessage{Role: "tool", Content: text(m.Text), ToolCallID: m.CallID})
			for _, img := range m.Images {
				if len(img.Data) > 0 {
					pendingImages = append(pendingImages, img)
				}
			}
		case Assistant:
			flushPending()
			cm := chatMessage{Role: "assistant"}
			if m.Text != "" || len(m.Calls) == 0 {
				cm.Content = text(m.Text)
			}
			if c.ReplayReasoning {
				cm.ReasoningContent = m.Reasoning
			}
			replay := m.ChatReplay
			matched := replay.matches(c)
			if matched {
				cm.ExtraContent = nonNullJSON(replay.ExtraContent)
				for _, rd := range replay.ReasoningDetails {
					if cp := nonNullJSON(rd); cp != nil {
						cm.ReasoningDetails = append(cm.ReasoningDetails, cp)
					}
				}
			}
			for i, call := range m.Calls {
				tc := chatToolCall{ID: call.ID, Type: "function"}
				tc.Function.Name, tc.Function.Arguments = call.Name, call.Args
				if matched && i < len(replay.CallExtras) {
					tc.ExtraContent = nonNullJSON(replay.CallExtras[i])
				}
				cm.ToolCalls = append(cm.ToolCalls, tc)
			}
			out.Messages = append(out.Messages, cm)
		}
	}
	flushPending()
	for _, t := range req.Tools {
		ct := chatTool{Type: "function"}
		ct.Function.Name, ct.Function.Description, ct.Function.Parameters = t.Name, t.Description, t.Parameters
		out.Tools = append(out.Tools, ct)
	}
	return out
}

// Complete sends the request and reads the streamed reply.
func (c *ChatCompletions) Complete(ctx context.Context, req Request, onDelta func(Delta)) (Response, error) {
	resp, err := c.postStream(ctx, "/chat/completions", c.body(req), onDelta, readChatStream)
	if err == nil && resp.Message.ChatReplay != nil {
		resp.Message.ChatReplay.Base = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
		resp.Message.ChatReplay.Model = c.Model
	}
	return resp, err
}

func (c *ChatCompletions) postStream(ctx context.Context, endpoint string, body any, onDelta func(Delta), read func(context.Context, io.Reader, func(Delta)) (Response, error)) (Response, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return Response{}, err
	}
	url := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/") + endpoint
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return Response{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "text/event-stream")
	hr.Header.Set("User-Agent", UserAgent)
	if c.APIKey != "" {
		hr.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	if c.Session != "" {
		hr.Header.Set("x-opencode-session", c.Session)
	}
	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(hr)
	if err != nil {
		if ctx.Err() != nil {
			return Response{}, ctx.Err()
		}
		return Response{}, fmt.Errorf("cannot reach the model service: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Response{}, apiError(res)
	}
	return read(ctx, res.Body, onDelta)
}

// apiError reads a refusal's message from its body, in OpenAI's
// {"error": {"message": …}} or as plain text.
func apiError(res *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var body struct {
		Error json.RawMessage `json:"error"`
	}
	msg := strings.TrimSpace(string(data))
	_ = json.Unmarshal(data, &body)
	if len(body.Error) == 0 {
		var list []struct {
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal(data, &list) == nil && len(list) > 0 {
			body.Error = list[0].Error
		}
	}
	if len(body.Error) > 0 {
		var e struct {
			Message string `json:"message"`
		}
		var s string
		if json.Unmarshal(body.Error, &e) == nil && e.Message != "" {
			msg = e.Message
		} else if json.Unmarshal(body.Error, &s) == nil {
			msg = s
		}
	}
	if len(msg) > 500 {
		msg = truncateUTF8(msg, 500) + "…"
	}
	return &APIError{Status: res.StatusCode, Message: msg}
}

func readJSONString(raw json.RawMessage) (string, bool) {
	nv := nonNullJSON(raw)
	if nv == nil {
		return "", false
	}
	var s string
	if err := json.Unmarshal(nv, &s); err != nil {
		return "", false
	}
	return s, true
}

func readJSONInt(raw json.RawMessage) (int, bool) {
	nv := nonNullJSON(raw)
	if nv == nil {
		return 0, false
	}
	var n int
	if err := json.Unmarshal(nv, &n); err != nil {
		return 0, false
	}
	return n, true
}

func mergeReasoningDetails(details *[]map[string]json.RawMessage, raw json.RawMessage) {
	nv := nonNullJSON(raw)
	if nv == nil {
		return
	}
	var item map[string]json.RawMessage
	if err := json.Unmarshal(nv, &item); err != nil || len(item) == 0 {
		return
	}
	inType, _ := readJSONString(item["type"])
	inID, _ := readJSONString(item["id"])
	inIdx, hasInIdx := readJSONInt(item["index"])

	var target map[string]json.RawMessage
	if inType != "" {
		for _, ex := range *details {
			exType, _ := readJSONString(ex["type"])
			if exType != inType {
				continue
			}
			exID, _ := readJSONString(ex["id"])
			if inID != "" && exID != "" && inID != exID {
				continue
			}
			exIdx, hasExIdx := readJSONInt(ex["index"])
			if hasInIdx && hasExIdx {
				if inIdx == exIdx {
					target = ex
					break
				}
				continue
			}
			if !hasInIdx && !hasExIdx && (inType == "reasoning.text" || inType == "reasoning.summary") && inID == exID {
				target = ex
				break
			}
		}
	}
	if target == nil {
		cleaned := make(map[string]json.RawMessage, len(item))
		for k, v := range item {
			if cv := nonNullJSON(v); cv != nil {
				cleaned[k] = cv
			}
		}
		if len(cleaned) > 0 {
			*details = append(*details, cleaned)
		}
		return
	}
	for k, v := range item {
		cv := nonNullJSON(v)
		if cv == nil {
			continue
		}
		if k == "text" || k == "summary" {
			if prev, ok := readJSONString(target[k]); ok {
				if next, ok := readJSONString(cv); ok {
					if merged, err := json.Marshal(prev + next); err == nil {
						target[k] = merged
						continue
					}
				}
			}
		}
		target[k] = cv
	}
}

// readChatStream assembles the reply from its events: text and reasoning
// as they come, tool calls from the pieces of their arguments, by index.
func readChatStream(ctx context.Context, r io.Reader, onDelta func(Delta)) (Response, error) {
	var resp Response
	var content, reasoning strings.Builder
	var msgExtra json.RawMessage
	var reasoningDetails []map[string]json.RawMessage
	calls := map[int]*ToolCall{}
	callExtras := map[int]json.RawMessage{}
	finished := false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return Response{}, err
		}
		line := sc.Text()
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			finished = true
			break
		}
		var chunk chatChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue // a keep-alive or a field this reader does not know
		}
		if chunk.Error != nil {
			return Response{}, &APIError{Status: 500, Message: chunk.Error.Message}
		}
		if chunk.Usage != nil {
			resp.Usage = Usage{Input: chunk.Usage.PromptTokens, Output: chunk.Usage.CompletionTokens}
		}
		for _, ch := range chunk.Choices {
			d := ch.Delta
			if ec := nonNullJSON(d.ExtraContent); ec != nil {
				msgExtra = ec
			}
			for _, rd := range d.ReasoningDetails {
				mergeReasoningDetails(&reasoningDetails, rd)
			}
			reason := d.ReasoningContent
			if reason == "" {
				reason = d.Reasoning
			}
			if reason != "" {
				reasoning.WriteString(reason)
			}
			if d.Content != "" {
				content.WriteString(d.Content)
			}
			if d.Content != "" || reason != "" {
				onDelta(Delta{Text: d.Content, Reasoning: reason})
			}
			for _, tc := range d.ToolCalls {
				i := len(calls)
				if tc.Index != nil {
					i = *tc.Index
				} else if tc.ID == "" && tc.Function.Name == "" && len(calls) > 0 {
					i = len(calls) - 1
				}
				call := calls[i]
				if call == nil {
					call = &ToolCall{}
					calls[i] = call
				}
				if tc.ID != "" {
					call.ID = tc.ID
				}
				if tc.Function.Name != "" {
					call.Name = tc.Function.Name
				}
				if ec := nonNullJSON(tc.ExtraContent); ec != nil {
					callExtras[i] = ec
				}
				call.Args += tc.Function.Arguments
			}
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				finished = true
			}
		}
	}
	if err := sc.Err(); err != nil {
		if ctx.Err() != nil {
			return Response{}, ctx.Err()
		}
		return Response{}, fmt.Errorf("%w: %v", ErrStreamCut, err)
	}
	if !finished {
		if ctx.Err() != nil {
			return Response{}, ctx.Err()
		}
		return Response{}, ErrStreamCut
	}
	resp.Message = Message{Role: Assistant, Text: content.String(), Reasoning: reasoning.String()}
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	var extras []json.RawMessage
	if len(callExtras) > 0 {
		extras = make([]json.RawMessage, len(idx))
	}
	for n, i := range idx {
		c := *calls[i]
		if c.ID == "" {
			c.ID = fmt.Sprintf("call_%d", n)
		}
		resp.Message.Calls = append(resp.Message.Calls, c)
		if extras != nil {
			extras[n] = callExtras[i]
		}
	}
	var details []json.RawMessage
	for _, item := range reasoningDetails {
		if b, err := json.Marshal(item); err == nil {
			details = append(details, b)
		}
	}
	if msgExtra != nil || len(extras) > 0 || len(details) > 0 {
		resp.Message.ChatReplay = &ChatReplay{
			ExtraContent:     msgExtra,
			CallExtras:       extras,
			ReasoningDetails: details,
		}
	}
	return resp, nil
}

// Models lists the service's models, GET {BaseURL}/models in OpenAI's
// format ({"data": [{"id": …}]}), which the services speaking Chat
// Completions offer too; sorted by name, without repeats.
func (c *ChatCompletions) Models(ctx context.Context) ([]string, error) {
	url := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/") + "/models"
	hr, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Accept", "application/json")
	hr.Header.Set("User-Agent", UserAgent)
	if c.APIKey != "" {
		hr.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(hr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("cannot reach the model service: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, apiError(res)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("the model list is not in the expected format: %w", err)
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range body.Data {
		id := strings.TrimSpace(m.ID)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out, nil
}
