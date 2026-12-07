package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSessionStoreMultiSessionLifecycle(t *testing.T) {
	dir := t.TempDir()
	store := SessionStore{Dir: dir}
	sp := "sp_work"

	t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Minute)
	t3 := t1.Add(20 * time.Minute)

	s1 := &StoredSession{
		SessionID: "ses_one",
		SpaceID:   sp,
		Mode:      ModeAssistant,
		CreatedAt: t1,
		UpdatedAt: t1,
		History: []Message{
			{Role: User, Text: "# **整理** [周报](weekly.md) 与 `TODO` 清单"},
			{Role: Assistant, Text: "已完成整理。"},
		},
		Turns: []StoredTurn{
			{
				Question: "# **整理** [周报](weekly.md) 与 `TODO` 清单",
				Start:    0,
				Narratives: []StoredNarrative{
					{Text: "先搜索本周更新的笔记。", StepIndex: 0},
					{Text: "已找到 2 篇相关文档，继续整理。", StepIndex: 1},
				},
				Steps: []StoredStep{
					{Call: ToolCall{ID: "c1", Name: ToolSearch, Args: `{"query":"周报"}`}, Done: true, Result: "1 relevant passages"},
				},
				Answer: "```mermaid\ngraph TD\nA-->B\n```\n这是最终回答正文。",
			},
		},
	}
	if err := store.SaveSession(s1, true); err != nil {
		t.Fatalf("SaveSession s1: %v", err)
	}

	s2 := &StoredSession{
		SessionID: "ses_two",
		SpaceID:   sp,
		Mode:      ModeAsk,
		CreatedAt: t2,
		UpdatedAt: t2,
		History: []Message{
			{Role: User, Text: "为什么项目延期了？"},
			{Role: Assistant, Text: "主要原因是上游接口变更。"},
		},
		Turns: []StoredTurn{
			{Question: "为什么项目延期了？", Start: 0, Answer: "主要原因是上游接口变更。"},
		},
	}
	// Save s2 without making it active: active should stay ses_one.
	if err := store.SaveSession(s2, false); err != nil {
		t.Fatalf("SaveSession s2: %v", err)
	}
	activeID, err := store.ActiveSessionID(sp)
	if err != nil || activeID != "ses_one" {
		t.Fatalf("ActiveSessionID = %q, err=%v; want ses_one", activeID, err)
	}

	// Save s3 with a >40 rune question and set it active.
	longQ := strings.Repeat("长问题测试", 12) // 60 runes
	s3 := &StoredSession{
		SessionID: "ses_three",
		SpaceID:   sp,
		Mode:      ModeAssistant,
		CreatedAt: t3,
		UpdatedAt: t3,
		History:   []Message{{Role: User, Text: longQ}, {Role: Assistant, Text: "好的"}},
		Turns:     []StoredTurn{{Question: longQ, Start: 0, Answer: "好的"}},
	}
	if err := store.SaveSession(s3, true); err != nil {
		t.Fatalf("SaveSession s3: %v", err)
	}

	// List should return 3 sessions ordered by UpdatedAt desc.
	list, err := store.List(sp)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("List len = %d, want 3", len(list))
	}
	if list[0].SessionID != "ses_three" || list[1].SessionID != "ses_two" || list[2].SessionID != "ses_one" {
		t.Fatalf("unexpected List order: %+v", list)
	}
	// Verify auto title derivation and markdown stripping.
	if list[2].Title != "整理 周报 与 TODO 清单" {
		t.Fatalf("s1 derived title = %q, want cleaned markdown", list[2].Title)
	}
	if list[2].Preview != "这是最终回答正文。" {
		t.Fatalf("s1 preview = %q, want code-fence skipped answer", list[2].Preview)
	}
	if !strings.HasSuffix(list[0].Title, "…") || utf8.RuneCountInString(list[0].Title) != maxSessionTitleRunes+1 {
		t.Fatalf("s3 truncated title = %q (runes=%d)", list[0].Title, utf8.RuneCountInString(list[0].Title))
	}

	// Verify Narratives round-trip on LoadSession.
	loaded1, err := store.LoadSession(sp, "ses_one")
	if err != nil || loaded1 == nil {
		t.Fatalf("LoadSession s1: loaded=%v err=%v", loaded1, err)
	}
	if len(loaded1.Turns) != 1 || len(loaded1.Turns[0].Narratives) != 2 {
		t.Fatalf("narratives not persisted: %+v", loaded1.Turns)
	}
	if loaded1.Turns[0].Narratives[0].Text != "先搜索本周更新的笔记。" || loaded1.Turns[0].Narratives[1].StepIndex != 1 {
		t.Fatalf("unexpected narratives: %+v", loaded1.Turns[0].Narratives)
	}

	// TogglePin on ses_one must not change ActiveSessionID (ses_three).
	pinned, err := store.TogglePin(sp, "ses_one")
	if err != nil || !pinned {
		t.Fatalf("TogglePin(ses_one) = (%v, %v), want (true, nil)", pinned, err)
	}
	if got, _ := store.ActiveSessionID(sp); got != "ses_three" {
		t.Fatalf("TogglePin changed ActiveSessionID to %q", got)
	}
	// Re-saving ses_one must preserve Pinned=true and original CreatedAt.
	s1Updated := *s1
	s1Updated.UpdatedAt = t3.Add(5 * time.Minute)
	s1Updated.CreatedAt = time.Time{}
	if err := store.SaveSession(&s1Updated, false); err != nil {
		t.Fatalf("re-save s1: %v", err)
	}
	list, _ = store.List(sp)
	if list[0].SessionID != "ses_one" || !list[0].Pinned || !list[0].CreatedAt.Equal(t1) {
		t.Fatalf("pinned or createdAt lost on re-save: %+v", list[0])
	}

	// SetActive("") clears active without deleting sessions.
	if err := store.SetActive(sp, ""); err != nil {
		t.Fatalf("SetActive empty: %v", err)
	}
	if got, err := store.LoadActive(sp); err != nil || got != nil {
		t.Fatalf("LoadActive after SetActive(\"\") = (%v, %v), want (nil, nil)", got, err)
	}
	if list, _ := store.List(sp); len(list) != 3 {
		t.Fatalf("SetActive(\"\") should keep sessions, got %d", len(list))
	}

	// SetActive back to ses_two.
	if err := store.SetActive(sp, "ses_two"); err != nil {
		t.Fatalf("SetActive ses_two: %v", err)
	}
	active, err := store.LoadActive(sp)
	if err != nil || active == nil || active.SessionID != "ses_two" {
		t.Fatalf("LoadActive = %+v, err=%v; want ses_two", active, err)
	}

	// Delete inactive session ses_three leaves active ses_two intact.
	if err := store.DeleteSession(sp, "ses_three"); err != nil {
		t.Fatalf("DeleteSession ses_three: %v", err)
	}
	if got, _ := store.ActiveSessionID(sp); got != "ses_two" {
		t.Fatalf("deleting inactive session altered active: %q", got)
	}
	if _, err := os.Stat(store.sessionFilePath(sp, "ses_three")); !os.IsNotExist(err) {
		t.Fatalf("deleted session file still exists: err=%v", err)
	}

	// Delete active session ses_two clears ActiveSessionID.
	if err := store.DeleteSession(sp, "ses_two"); err != nil {
		t.Fatalf("DeleteSession ses_two: %v", err)
	}
	if got, _ := store.ActiveSessionID(sp); got != "" {
		t.Fatalf("deleting active session should clear ActiveSessionID, got %q", got)
	}
	if list, _ := store.List(sp); len(list) != 1 || list[0].SessionID != "ses_one" {
		t.Fatalf("remaining sessions = %+v, want [ses_one]", list)
	}
}

func TestSessionStoreLegacyV1Migration(t *testing.T) {
	t.Run("SetActiveEmptyMigratesAndRetainsLegacySession", func(t *testing.T) {
		dir := t.TempDir()
		store := SessionStore{Dir: dir}
		sp := "sp_legacy"
		legacyTime := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)

		// Write raw v1 single-session JSON directly (no SessionID, no Title, no CreatedAt, no Narratives).
		rawV1 := map[string]any{
			"version":   1,
			"spaceID":   sp,
			"mode":      "assistant",
			"updatedAt": legacyTime.Format(time.RFC3339),
			"history": []map[string]any{
				{"Role": "user", "Text": "旧版单会话问题"},
				{"Role": "assistant", "Text": "旧版回答内容"},
			},
			"turns": []map[string]any{
				{"question": "旧版单会话问题", "start": 0, "answer": "旧版回答内容"},
			},
		}
		data, err := json.MarshalIndent(rawV1, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		legacyPath := store.filePath(sp)
		if err := os.WriteFile(legacyPath, data, 0o600); err != nil {
			t.Fatal(err)
		}

		// Read-only List & LoadActive work transparently before migration.
		list, err := store.List(sp)
		if err != nil || len(list) != 1 {
			t.Fatalf("List legacy = (%+v, %v), want 1 item", list, err)
		}
		legacyID := list[0].SessionID
		if !strings.HasPrefix(legacyID, "ses_legacy_") || list[0].Title != "旧版单会话问题" {
			t.Fatalf("unexpected legacy summary: %+v", list[0])
		}
		loaded, err := store.LoadActive(sp)
		if err != nil || loaded == nil || loaded.SessionID != legacyID || len(loaded.Turns) != 1 {
			t.Fatalf("LoadActive legacy = (%+v, %v)", loaded, err)
		}
		// Legacy file should still be untouched on read-only ops.
		if _, err := os.Stat(legacyPath); err != nil {
			t.Fatalf("read-only ops should not delete legacy file: %v", err)
		}

		// SetActive("") migrates legacy file to v2 dir and removes old <space>.json.
		if err := store.SetActive(sp, ""); err != nil {
			t.Fatalf("SetActive empty: %v", err)
		}
		if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
			t.Fatalf("legacy file should be removed after migration: err=%v", err)
		}
		if got, err := store.LoadActive(sp); err != nil || got != nil {
			t.Fatalf("LoadActive after SetActive(\"\") = (%+v, %v), want (nil, nil)", got, err)
		}
		// Legacy conversation is still intact in v2 history!
		listAfter, err := store.List(sp)
		if err != nil || len(listAfter) != 1 || listAfter[0].SessionID != legacyID {
			t.Fatalf("List after migration = (%+v, %v)", listAfter, err)
		}
		reloaded, err := store.LoadSession(sp, legacyID)
		if err != nil || reloaded == nil || reloaded.Turns[0].Answer != "旧版回答内容" {
			t.Fatalf("LoadSession migrated legacy = (%+v, %v)", reloaded, err)
		}
	})

	t.Run("SaveNewSessionPreservesLegacySession", func(t *testing.T) {
		dir := t.TempDir()
		store := SessionStore{Dir: dir}
		sp := "sp_legacy2"
		legacy := StoredSession{
			Version:   1,
			SessionID: "ses_old_v1",
			SpaceID:   sp,
			Mode:      ModeAsk,
			UpdatedAt: time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC),
			History:   []Message{{Role: User, Text: "旧对话"}, {Role: Assistant, Text: "旧回复"}},
			Turns:     []StoredTurn{{Question: "旧对话", Start: 0, Answer: "旧回复"}},
		}
		data, _ := json.Marshal(legacy)
		if err := os.WriteFile(store.filePath(sp), data, 0o600); err != nil {
			t.Fatal(err)
		}

		newer := &StoredSession{
			SessionID: "ses_new_v2",
			SpaceID:   sp,
			Mode:      ModeAssistant,
			UpdatedAt: time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC),
			History:   []Message{{Role: User, Text: "新对话"}, {Role: Assistant, Text: "新回复"}},
			Turns:     []StoredTurn{{Question: "新对话", Start: 0, Answer: "新回复"}},
		}
		if err := store.SaveSession(newer, true); err != nil {
			t.Fatalf("SaveSession newer: %v", err)
		}
		if _, err := os.Stat(store.filePath(sp)); !os.IsNotExist(err) {
			t.Fatalf("old v1 file should be cleaned up after migration")
		}
		list, err := store.List(sp)
		if err != nil || len(list) != 2 {
			t.Fatalf("List after saving new = (%+v, %v), want 2", list, err)
		}
		if list[0].SessionID != "ses_new_v2" || list[1].SessionID != "ses_old_v1" {
			t.Fatalf("unexpected sessions: %+v", list)
		}
		oldLoaded, err := store.LoadSession(sp, "ses_old_v1")
		if err != nil || oldLoaded == nil || oldLoaded.Turns[0].Question != "旧对话" {
			t.Fatalf("migrated old session mismatch: %+v, err=%v", oldLoaded, err)
		}
	})
}

func TestSessionStoreCapProtectsPinnedSessions(t *testing.T) {
	dir := t.TempDir()
	store := SessionStore{Dir: dir}
	sp := "sp_cap"
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// Save 5 oldest sessions and pin them.
	for i := range 5 {
		id := fmt.Sprintf("ses_pin_%02d", i)
		if err := store.SaveSession(&StoredSession{
			SessionID: id,
			SpaceID:   sp,
			UpdatedAt: base.Add(time.Duration(i) * time.Minute),
			Turns:     []StoredTurn{{Question: id}},
		}, true); err != nil {
			t.Fatalf("save pinned %s: %v", id, err)
		}
		if _, err := store.TogglePin(sp, id); err != nil {
			t.Fatalf("pin %s: %v", id, err)
		}
	}

	// Save MaxStoredSessions + 5 newer unpinned sessions.
	totalUnpinned := MaxStoredSessions + 5
	for i := range totalUnpinned {
		id := fmt.Sprintf("ses_norm_%03d", i)
		if err := store.SaveSession(&StoredSession{
			SessionID: id,
			SpaceID:   sp,
			UpdatedAt: base.Add(time.Duration(100+i) * time.Minute),
			Turns:     []StoredTurn{{Question: id}},
		}, true); err != nil {
			t.Fatalf("save normal %s: %v", id, err)
		}
	}

	list, err := store.List(sp)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != MaxStoredSessions {
		t.Fatalf("capped len = %d, want %d", len(list), MaxStoredSessions)
	}

	present := map[string]bool{}
	for _, s := range list {
		present[s.SessionID] = true
	}
	// All 5 pinned sessions must survive eviction.
	for i := range 5 {
		id := fmt.Sprintf("ses_pin_%02d", i)
		if !present[id] {
			t.Fatalf("pinned session %s was evicted", id)
		}
	}
	// Oldest unpinned session must be evicted both from index and disk.
	if present["ses_norm_000"] {
		t.Fatalf("oldest unpinned ses_norm_000 should have been evicted")
	}
	if _, err := os.Stat(store.sessionFilePath(sp, "ses_norm_000")); !os.IsNotExist(err) {
		t.Fatalf("evicted session file still on disk: err=%v", err)
	}
}

func TestSessionStoreIndexFilenameCollisionGuard(t *testing.T) {
	dir := t.TempDir()
	store := SessionStore{Dir: dir}
	sp := "sp_safe"

	for _, id := range []string{"index", "INDEX", "../escape", "CON", "a/b"} {
		if err := store.SaveSession(&StoredSession{
			SessionID: id,
			SpaceID:   sp,
			Turns:     []StoredTurn{{Question: "q-" + id}},
		}, true); err != nil {
			t.Fatalf("SaveSession(%q): %v", id, err)
		}
		p := store.sessionFilePath(sp, id)
		if p == store.indexPath(sp) {
			t.Fatalf("session %q collided with index.json", id)
		}
		rel, err := filepath.Rel(store.spaceDir(sp), p)
		if err != nil || strings.HasPrefix(rel, "..") || strings.ContainsAny(rel, `/\`) {
			t.Fatalf("unsafe session path for %q: %q", id, p)
		}
	}
	list, err := store.List(sp)
	if err != nil || len(list) != 5 {
		t.Fatalf("List after special IDs = (%d, %v), want 5", len(list), err)
	}
}

func TestSessionStoreChatReplayRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := SessionStore{Dir: dir}
	sp := "sp_replay"

	ses := &StoredSession{
		SessionID: "ses_replay",
		SpaceID:   sp,
		Mode:      ModeAsk,
		History: []Message{
			{Role: User, Text: "读一下"},
			{
				Role: Assistant,
				Calls: []ToolCall{
					{ID: "c1", Name: ToolRead, Args: `{"path":"a.md"}`},
					{ID: "c2", Name: ToolGrep, Args: `{"pattern":"x"}`},
				},
				ChatReplay: &ChatReplay{
					Base:             "https://generativelanguage.googleapis.com/v1beta/openai",
					Model:            "gemini-3-pro",
					ExtraContent:     json.RawMessage(`{"google":{"thought_signature":"sig_msg"}}`),
					CallExtras:       []json.RawMessage{json.RawMessage(`{"google":{"thought_signature":"sig_c1"}}`), nil},
					ReasoningDetails: []json.RawMessage{json.RawMessage(`{"type":"reasoning.encrypted","data":"enc"}`)},
				},
			},
			{Role: ToolRole, CallID: "c1", Text: "doc"},
			{Role: ToolRole, CallID: "c2", Text: "match"},
		},
		Turns: []StoredTurn{
			{Question: "读一下", Start: 0},
		},
	}
	if err := store.SaveSession(ses, true); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	loaded, err := store.LoadSession(sp, "ses_replay")
	if err != nil || loaded == nil {
		t.Fatalf("LoadSession: loaded=%v err=%v", loaded, err)
	}
	if len(loaded.History) != 4 || loaded.History[1].ChatReplay == nil {
		t.Fatalf("ChatReplay missing after LoadSession: %+v", loaded.History)
	}
	body := (&ChatCompletions{
		BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
		Model:   "gemini-3-pro",
	}).body(Request{Messages: loaded.History})

	raw, err := json.Marshal(body.Messages[1])
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		ExtraContent     json.RawMessage              `json:"extra_content"`
		ReasoningDetails []json.RawMessage            `json:"reasoning_details"`
		ToolCalls        []map[string]json.RawMessage `json:"tool_calls"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if string(decoded.ExtraContent) != `{"google":{"thought_signature":"sig_msg"}}` {
		t.Fatalf("extra_content = %s", decoded.ExtraContent)
	}
	if len(decoded.ReasoningDetails) != 1 || string(decoded.ReasoningDetails[0]) != `{"type":"reasoning.encrypted","data":"enc"}` {
		t.Fatalf("reasoning_details = %s", decoded.ReasoningDetails)
	}
	if string(decoded.ToolCalls[0]["extra_content"]) != `{"google":{"thought_signature":"sig_c1"}}` {
		t.Fatalf("tool_calls[0] extra_content = %s", decoded.ToolCalls[0]["extra_content"])
	}
	if _, hasNullExtra := decoded.ToolCalls[1]["extra_content"]; hasNullExtra {
		t.Fatalf("tool_calls[1] should not serialize null extra_content: %s", raw)
	}
}

func TestSessionStoreOmitsMessageImagesFromDisk(t *testing.T) {
	dir := t.TempDir()
	store := SessionStore{Dir: dir}
	sp := "sp_img"

	ses := &StoredSession{
		SessionID: "ses_img",
		SpaceID:   sp,
		Mode:      ModeAsk,
		History: []Message{
			{Role: User, Text: "看看图片"},
			{Role: Assistant, Calls: []ToolCall{{ID: "c1", Name: ToolReadImage, Args: `{"path":"a.png"}`}}},
			{Role: ToolRole, CallID: "c1", Text: "Image a.png", Images: []Image{{MIMEType: "image/png", Data: []byte("SECRET_IMAGE_BYTES"), Label: "a.png"}}},
		},
		Turns: []StoredTurn{{Question: "看看图片", Start: 0}},
	}
	if err := store.SaveSession(ses, true); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	raw, err := os.ReadFile(store.sessionFilePath(sp, "ses_img"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), "SECRET_IMAGE_BYTES") || strings.Contains(string(raw), `"Images"`) || strings.Contains(string(raw), `"images"`) {
		t.Fatalf("stored session should omit binary Images: %s", raw)
	}
	loaded, err := store.LoadSession(sp, "ses_img")
	if err != nil || loaded == nil || len(loaded.History) != 3 {
		t.Fatalf("LoadSession: loaded=%v err=%v", loaded, err)
	}
	if len(loaded.History[2].Images) != 0 {
		t.Fatalf("expected loaded message Images to be empty, got %d", len(loaded.History[2].Images))
	}
}
