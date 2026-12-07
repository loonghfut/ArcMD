package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/spacefs"
)

func TestReadChatStreamReasoningFieldFallback(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"choices":[{"delta":{"reasoning":"先分析"}}]}`,
		`data: {"choices":[{"delta":{"reasoning_content":"再核对","reasoning":"不应重复"}}]}`,
		`data: {"choices":[{"delta":{"content":"结论"}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
		``,
	}, "\n")

	var deltas []Delta
	resp, err := readChatStream(context.Background(), strings.NewReader(stream), func(d Delta) {
		deltas = append(deltas, d)
	})
	if err != nil {
		t.Fatalf("readChatStream error: %v", err)
	}
	if resp.Message.Reasoning != "先分析再核对" {
		t.Fatalf("reasoning = %q, want %q", resp.Message.Reasoning, "先分析再核对")
	}
	if resp.Message.Text != "结论" {
		t.Fatalf("text = %q, want %q", resp.Message.Text, "结论")
	}
	if len(deltas) != 3 || deltas[0].Reasoning != "先分析" || deltas[1].Reasoning != "再核对" || deltas[2].Text != "结论" {
		t.Fatalf("deltas = %+v", deltas)
	}
}

func TestChatCompletionsGeminiThoughtSignatureRoundTrip(t *testing.T) {
	var step int
	var req2, req3 map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step++
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rawBody, &body); err != nil {
			t.Fatal(err)
		}
		switch step {
		case 1:
			sse(w,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","extra_content":{"google":{"thought_signature":"sig_call_1"}},"function":{"name":"read","arguments":"{\"path\":"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"c2","type":"function","function":{"name":"grep","arguments":"{\"pattern\":\"x\"}"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.md\"}"}}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			)
		case 2:
			req2 = body
			sse(w,
				`{"choices":[{"delta":{"content":"内容摘要","extra_content":{"google":{"thought_signature":"sig_msg_final"}}}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			)
		case 3:
			req3 = body
			sse(w,
				`{"choices":[{"delta":{"content":"继续回答"}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			)
		default:
			t.Fatalf("unexpected request step %d", step)
		}
	}))
	defer srv.Close()

	provider := &ChatCompletions{BaseURL: srv.URL + "/v1", Model: "gemini-3-pro", APIKey: "k"}
	ag := &Agent{
		Provider: provider,
		Tools: []Tool{
			{
				Spec: ToolSpec{Name: "read", Parameters: json.RawMessage(`{"type":"object"}`)},
				Run:  func(context.Context, json.RawMessage) (string, error) { return "doc content", nil },
			},
			{
				Spec: ToolSpec{Name: "grep", Parameters: json.RawMessage(`{"type":"object"}`)},
				Run:  func(context.Context, json.RawMessage) (string, error) { return "grep match", nil },
			},
		},
	}

	turn1History := []Message{{Role: User, Text: "读一下"}}
	added1, err := ag.Run(context.Background(), turn1History, nil)
	if err != nil {
		t.Fatalf("turn 1 Run error: %v", err)
	}
	if len(added1) != 4 {
		t.Fatalf("added1 len = %d, want 4", len(added1))
	}

	var msgs2 []json.RawMessage
	if err := json.Unmarshal(req2["messages"], &msgs2); err != nil {
		t.Fatal(err)
	}
	var assistantMsg2 struct {
		Role      string            `json:"role"`
		ToolCalls []json.RawMessage `json:"tool_calls"`
	}
	if err := json.Unmarshal(msgs2[1], &assistantMsg2); err != nil {
		t.Fatal(err)
	}
	if assistantMsg2.Role != "assistant" || len(assistantMsg2.ToolCalls) != 2 {
		t.Fatalf("unexpected assistantMsg2: %s", msgs2[1])
	}
	var tc0 struct {
		ExtraContent struct {
			Google struct {
				ThoughtSignature string `json:"thought_signature"`
			} `json:"google"`
		} `json:"extra_content"`
	}
	if err := json.Unmarshal(assistantMsg2.ToolCalls[0], &tc0); err != nil {
		t.Fatal(err)
	}
	if tc0.ExtraContent.Google.ThoughtSignature != "sig_call_1" {
		t.Fatalf("tool_calls[0] thought_signature = %q, want sig_call_1 (raw: %s)", tc0.ExtraContent.Google.ThoughtSignature, assistantMsg2.ToolCalls[0])
	}
	var tc1 map[string]json.RawMessage
	if err := json.Unmarshal(assistantMsg2.ToolCalls[1], &tc1); err != nil {
		t.Fatal(err)
	}
	if _, hasExtra := tc1["extra_content"]; hasExtra {
		t.Fatalf("tool_calls[1] unexpectedly has extra_content: %s", assistantMsg2.ToolCalls[1])
	}

	turn2History := append(append([]Message{}, turn1History...), added1...)
	turn2History = append(turn2History, Message{Role: User, Text: "继续"})
	if _, err := ag.Run(context.Background(), turn2History, nil); err != nil {
		t.Fatalf("turn 2 Run error: %v", err)
	}

	var msgs3 []json.RawMessage
	if err := json.Unmarshal(req3["messages"], &msgs3); err != nil {
		t.Fatal(err)
	}
	var prevFinal struct {
		Role         string `json:"role"`
		Content      string `json:"content"`
		ExtraContent struct {
			Google struct {
				ThoughtSignature string `json:"thought_signature"`
			} `json:"google"`
		} `json:"extra_content"`
	}
	if err := json.Unmarshal(msgs3[4], &prevFinal); err != nil {
		t.Fatal(err)
	}
	if prevFinal.Role != "assistant" || prevFinal.ExtraContent.Google.ThoughtSignature != "sig_msg_final" {
		t.Fatalf("prevFinal missing message-level extra_content: %s", msgs3[4])
	}
}

func TestChatCompletionsReplayScopedToProviderAndModel(t *testing.T) {
	msg := Message{
		Role: Assistant,
		Calls: []ToolCall{
			{ID: "c1", Name: "read", Args: `{}`},
		},
		ChatReplay: &ChatReplay{
			Base:             "https://api.example.com/v1",
			Model:            "gemini-3-pro",
			ExtraContent:     json.RawMessage(`{"google":{"thought_signature":"sig_msg"}}`),
			CallExtras:       []json.RawMessage{json.RawMessage(`{"google":{"thought_signature":"sig_call"}}`)},
			ReasoningDetails: []json.RawMessage{json.RawMessage(`{"type":"reasoning.encrypted","data":"enc"}`)},
		},
	}

	same := (&ChatCompletions{BaseURL: "https://api.example.com/v1/", Model: "gemini-3-pro"}).body(Request{Messages: []Message{msg}})
	if len(same.Messages[0].ExtraContent) == 0 || len(same.Messages[0].ReasoningDetails) != 1 || len(same.Messages[0].ToolCalls[0].ExtraContent) == 0 {
		t.Fatalf("same provider/model should replay ChatReplay: %+v", same.Messages[0])
	}

	diffModel := (&ChatCompletions{BaseURL: "https://api.example.com/v1", Model: "gpt-5"}).body(Request{Messages: []Message{msg}})
	if diffModel.Messages[0].ExtraContent != nil || len(diffModel.Messages[0].ReasoningDetails) != 0 || diffModel.Messages[0].ToolCalls[0].ExtraContent != nil {
		t.Fatalf("different model should not replay ChatReplay: %+v", diffModel.Messages[0])
	}

	diffBase := (&ChatCompletions{BaseURL: "https://other.example.com/v1", Model: "gemini-3-pro"}).body(Request{Messages: []Message{msg}})
	if diffBase.Messages[0].ExtraContent != nil || len(diffBase.Messages[0].ReasoningDetails) != 0 || diffBase.Messages[0].ToolCalls[0].ExtraContent != nil {
		t.Fatalf("different base URL should not replay ChatReplay: %+v", diffBase.Messages[0])
	}
}

func TestReadChatStreamReasoningDetailsMergeAndReplay(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.text","index":0,"format":"anthropic","text":"part1 "}]}}]}`,
		`data: {"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.text","index":0,"text":"part2","signature":"sig_text"}]}}]}`,
		`data: {"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.summary","index":1,"summary":"sum1 "}]}}]}`,
		`data: {"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.summary","index":1,"summary":"sum2"}]}}]}`,
		`data: {"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.encrypted","index":2,"data":"opaque_blob"}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		``,
	}, "\n")

	resp, err := readChatStream(context.Background(), strings.NewReader(stream), func(Delta) {})
	if err != nil {
		t.Fatalf("readChatStream error: %v", err)
	}
	if resp.Message.ChatReplay == nil || len(resp.Message.ChatReplay.ReasoningDetails) != 3 {
		t.Fatalf("unexpected ChatReplay: %+v", resp.Message.ChatReplay)
	}
	resp.Message.ChatReplay.Base = "https://openrouter.ai/api/v1"
	resp.Message.ChatReplay.Model = "google/gemini-3-pro"

	var textBlock struct {
		Type      string `json:"type"`
		Format    string `json:"format"`
		Text      string `json:"text"`
		Signature string `json:"signature"`
	}
	if err := json.Unmarshal(resp.Message.ChatReplay.ReasoningDetails[0], &textBlock); err != nil {
		t.Fatal(err)
	}
	if textBlock.Type != "reasoning.text" || textBlock.Format != "anthropic" || textBlock.Text != "part1 part2" || textBlock.Signature != "sig_text" {
		t.Fatalf("merged textBlock = %+v", textBlock)
	}

	var sumBlock struct {
		Type    string `json:"type"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(resp.Message.ChatReplay.ReasoningDetails[1], &sumBlock); err != nil {
		t.Fatal(err)
	}
	if sumBlock.Type != "reasoning.summary" || sumBlock.Summary != "sum1 sum2" {
		t.Fatalf("merged sumBlock = %+v", sumBlock)
	}

	var encBlock struct {
		Type string `json:"type"`
		Data string `json:"data"`
	}
	if err := json.Unmarshal(resp.Message.ChatReplay.ReasoningDetails[2], &encBlock); err != nil {
		t.Fatal(err)
	}
	if encBlock.Type != "reasoning.encrypted" || encBlock.Data != "opaque_blob" {
		t.Fatalf("encBlock = %+v", encBlock)
	}

	reqBody := (&ChatCompletions{BaseURL: "https://openrouter.ai/api/v1", Model: "google/gemini-3-pro"}).body(Request{
		Messages: []Message{resp.Message},
	})
	if len(reqBody.Messages[0].ReasoningDetails) != 3 {
		t.Fatalf("replayed reasoning_details len = %d, want 3", len(reqBody.Messages[0].ReasoningDetails))
	}
}

func TestChatCompletionsArrayAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `[{"error":{"code":400,"message":"Function call is missing a thought_signature in functionCall parts.","status":"INVALID_ARGUMENT"}}]`)
	}))
	defer srv.Close()

	p := &ChatCompletions{BaseURL: srv.URL, Model: "gemini-3-pro"}
	_, err := p.Complete(context.Background(), Request{}, func(Delta) {})
	var api *APIError
	if !errors.As(err, &api) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if api.Status != 400 || api.Message != "Function call is missing a thought_signature in functionCall parts." {
		t.Fatalf("api error = %+v", api)
	}
	if bytes.Contains([]byte(api.Message), []byte(`"status"`)) {
		t.Fatalf("unexpected raw JSON wrapper in api.Message: %q", api.Message)
	}
}

func TestChatCompletionsReadImageToolLoop(t *testing.T) {
	root := t.TempDir()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetNRGBA(x, y, color.NRGBA{R: 12, G: 130, B: 240, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "arch.png"), pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.md"), []byte("# 架构\n![arch](assets/arch.png)"), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := spacefs.New(root, func(name, content string) (*spacefs.Page, error) {
		return spacefs.PageOf(name, []spacefs.Part{{Block: "b0", Text: content}}), nil
	})

	var step int
	var req3Messages []json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step++
		var body struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		switch step {
		case 1:
			sse(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","extra_content":{"google":{"thought_signature":"sig_1"}},"function":{"name":"read","arguments":"{\"path\":\"note.md\"}"}}]},"finish_reason":"tool_calls"}]}`)
		case 2:
			sse(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c2","type":"function","extra_content":{"google":{"thought_signature":"sig_2"}},"function":{"name":"read_image","arguments":"{\"path\":\"assets/arch.png\",\"document\":\"note.md\"}"}}]},"finish_reason":"tool_calls"}]}`)
		case 3:
			req3Messages = body.Messages
			sse(w, `{"choices":[{"delta":{"content":"图里是一个蓝色架构图。"},"finish_reason":"stop"}]}`)
		default:
			t.Fatalf("unexpected step %d", step)
		}
	}))
	defer srv.Close()

	ag := &Agent{
		Provider: &ChatCompletions{BaseURL: srv.URL + "/v1", Model: "gemini-3-pro", APIKey: "k"},
		Tools:    SpaceTools(fs),
	}
	added, err := ag.Run(context.Background(), []Message{{Role: User, Text: "看看文章里的图片"}}, nil)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(added) != 5 || added[4].Text != "图里是一个蓝色架构图。" {
		t.Fatalf("unexpected added messages: %+v", added)
	}

	// req3Messages: user, assistant(c1), tool(c1), assistant(c2), tool(c2), synthetic user(image)
	if len(req3Messages) != 6 {
		t.Fatalf("req3Messages len = %d, want 6", len(req3Messages))
	}

	var assistant2 struct {
		ToolCalls []struct {
			ExtraContent struct {
				Google struct {
					ThoughtSignature string `json:"thought_signature"`
				} `json:"google"`
			} `json:"extra_content"`
		} `json:"tool_calls"`
	}
	if err := json.Unmarshal(req3Messages[3], &assistant2); err != nil {
		t.Fatal(err)
	}
	if len(assistant2.ToolCalls) != 1 || assistant2.ToolCalls[0].ExtraContent.Google.ThoughtSignature != "sig_2" {
		t.Fatalf("read_image thought_signature lost: %s", req3Messages[3])
	}

	var tool2 struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(req3Messages[4], &tool2); err != nil {
		t.Fatalf("tool message content must be plain string: %v (%s)", err, req3Messages[4])
	}
	if tool2.Role != "tool" || !strings.Contains(tool2.Content, "assets/arch.png") {
		t.Fatalf("unexpected tool2: %+v", tool2)
	}

	var imgUser struct {
		Role    string            `json:"role"`
		Content []chatContentPart `json:"content"`
	}
	if err := json.Unmarshal(req3Messages[5], &imgUser); err != nil {
		t.Fatalf("synthetic image user message decode: %v (%s)", err, req3Messages[5])
	}
	if imgUser.Role != "user" || len(imgUser.Content) != 2 || imgUser.Content[0].Type != "text" || imgUser.Content[1].Type != "image_url" || imgUser.Content[1].ImageURL == nil || !strings.HasPrefix(imgUser.Content[1].ImageURL.URL, "data:image/png;base64,") {
		t.Fatalf("unexpected synthetic image message: %+v", imgUser)
	}
}

func TestChatCompletionsMergesPendingImagesIntoFollowingUserMessage(t *testing.T) {
	body := (&ChatCompletions{Model: "gpt-4o"}).body(Request{
		Messages: []Message{
			{Role: Assistant, Calls: []ToolCall{{ID: "c1", Name: ToolReadImage, Args: `{}`}}},
			{Role: ToolRole, CallID: "c1", Text: "Image a.png", Images: []Image{{MIMEType: "image/png", Data: []byte("abc"), Label: "a.png"}}},
			{Role: User, Text: "[You have used all your tool calls]"},
		},
	})
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Messages) != 3 {
		t.Fatalf("expected merged user message (len=3), got %d: %s", len(decoded.Messages), raw)
	}
	var userMsg struct {
		Role    string            `json:"role"`
		Content []chatContentPart `json:"content"`
	}
	if err := json.Unmarshal(decoded.Messages[2], &userMsg); err != nil {
		t.Fatal(err)
	}
	if userMsg.Role != "user" || len(userMsg.Content) != 2 || !strings.Contains(userMsg.Content[0].Text, "[You have used all your tool calls]") || userMsg.Content[1].ImageURL == nil {
		t.Fatalf("unexpected merged user message: %+v", userMsg)
	}
}
