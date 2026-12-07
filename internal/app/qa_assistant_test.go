package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func assistantTestApp(t *testing.T, model *scripted) (*App, *ui.Tester) {
	t.Helper()
	a, tt := qaApp(t, model)
	a.trashFile = os.RemoveAll
	return a, tt
}

func TestAssistantCreateEditLiveSyncAndUndo(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		// 1. Create a brand new note.
		call(agent.ToolCreateDoc, `{"path":"周报.md","content":"# 本周周报\n\n- 完成助手引擎\n"}`),
		// 2. Same-turn read of the newly created note must see it immediately via refreshed spacefs.
		func(req agent.Request) agent.Message {
			last := req.Messages[len(req.Messages)-1]
			if last.IsError || !strings.Contains(last.Text, "周报.md") {
				t.Errorf("create_doc result: %+v", last)
			}
			return agent.Message{Role: agent.Assistant, Calls: []agent.ToolCall{{
				ID:   "read-new",
				Name: agent.ToolRead,
				Args: `{"path":"周报.md","start_line":1,"end_line":10}`,
			}}}
		},
		// 3. Edit the currently open document (Welcome.md) using append.
		func(req agent.Request) agent.Message {
			last := req.Messages[len(req.Messages)-1]
			if last.IsError || !strings.Contains(last.Text, "完成助手引擎") {
				t.Errorf("same-turn read of newly created note failed: %+v", last)
			}
			return agent.Message{Role: agent.Assistant, Calls: []agent.ToolCall{{
				ID:   "edit-open",
				Name: agent.ToolEditDoc,
				Args: `{"path":"Welcome.md","mode":"append","content":"## 助手更新\n\n已同步实时编辑。"}`,
			}}}
		},
		reply("已创建 `周报.md` 并更新了 `Welcome.md`。"),
	}}

	a, _ := assistantTestApp(t, model)
	a.prefs.AI.WritePolicy = prefs.AIWriteAuto
	sp := a.state.ActiveSpace()
	if a.doc == nil || a.doc.rel != "Welcome.md" {
		t.Fatalf("expected Welcome.md open, got %+v", a.doc)
	}
	origWelcome, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}

	a.qa.input = "帮我写一份周报，并在 Welcome 里追加一行更新说明"
	a.askQA()

	s := a.qaSession(sp.ID)
	if len(s.turns) != 1 {
		t.Fatalf("turns = %d, want 1", len(s.turns))
	}
	turn := s.turns[0]
	if turn.err != nil {
		t.Fatalf("turn error: %v", turn.err)
	}
	if len(turn.actions) != 2 {
		t.Fatalf("expected 2 action cards, got %d: %+v", len(turn.actions), turn.actions)
	}

	// Verify created doc on disk and its action card.
	createCard := turn.actions[0]
	if createCard.Path != "周报.md" || !createCard.CreatedNew || !createCard.Undoable || createCard.Undone {
		t.Fatalf("unexpected create card: %+v", createCard)
	}
	if got, err := vault.Read(sp.Root, "周报.md"); err != nil || !strings.Contains(got, "完成助手引擎") {
		t.Fatalf("created file missing or wrong: %q err=%v", got, err)
	}

	// Verify live editor + disk update on Welcome.md and its action card.
	editCard := turn.actions[1]
	if editCard.Path != "Welcome.md" || !editCard.HasBefore || !editCard.Undoable || editCard.Undone || editCard.CreatedNew {
		t.Fatalf("unexpected edit card: %+v", editCard)
	}
	liveMD := editor.ExportMarkdown(a.doc.ed.Committed())
	if !strings.Contains(liveMD, "已同步实时编辑。") {
		t.Fatalf("open editor was not live-synced:\n%s", liveMD)
	}
	diskMD, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil || !strings.Contains(diskMD, "已同步实时编辑。") {
		t.Fatalf("Welcome.md on disk not updated: %q err=%v", diskMD, err)
	}
	// Verify automatic history safety snapshot was recorded before editing.
	if versions, err := history.List(a.historyRoot(sp), "Welcome.md"); err != nil || len(versions) == 0 {
		t.Fatalf("expected history snapshot for Welcome.md, got %v err=%v", versions, err)
	}

	// Verify one-click Undo on the edited open document reverts both live editor and disk!
	verBefore := turn.actionVer
	a.undoQAActionCard(editCard)
	if !editCard.Undone || turn.actionVer <= verBefore {
		t.Fatalf("editCard not marked undone: %+v ver=%d->%d", editCard, verBefore, turn.actionVer)
	}
	revertedLive := editor.ExportMarkdown(a.doc.ed.Committed())
	if strings.Contains(revertedLive, "已同步实时编辑。") {
		t.Fatalf("live editor still has undone text:\n%s", revertedLive)
	}
	revertedDisk, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil || strings.TrimSpace(revertedDisk) != strings.TrimSpace(origWelcome) {
		t.Fatalf("Welcome.md on disk did not revert:\ngot:\n%s\nwant:\n%s", revertedDisk, origWelcome)
	}

	// Verify openQAActionCard opens the created doc inside ArcMD.
	a.openQAActionCard(createCard)
	if a.doc == nil || a.doc.rel != "周报.md" {
		t.Fatalf("openQAActionCard did not open 周报.md: %+v", a.doc)
	}

	// Verify one-click Undo on the created doc safely trashes it.
	a.undoQAActionCard(createCard)
	if !createCard.Undone {
		t.Fatalf("createCard not marked undone: %+v", createCard)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "周报.md")); !os.IsNotExist(err) {
		t.Fatalf("created doc still exists after undo: err=%v", err)
	}
}

func TestAssistantApprovalFlowAllowDenyAndStop(t *testing.T) {
	// Drive async worker goroutine with a deterministic serialized main-thread queue
	// (no time.Sleep anywhere).
	runAsync := func(t *testing.T, a *App, prompt string, onPending func(turn *qaTurn)) *qaTurn {
		t.Helper()
		a.qa.sync = false
		var mu sync.Mutex
		doneCh := make(chan struct{}, 1)
		pendingCh := make(chan *qaTurn, 1)
		spID := a.state.ActiveSpace().ID

		a.qa.deliver = func(fn func()) {
			mu.Lock()
			fn()
			s := a.qa.sessions[spID]
			if s != nil && len(s.turns) > 0 {
				turn := s.turns[len(s.turns)-1]
				if turn.pendingApproval != nil && !turn.pendingApproval.resolved {
					select {
					case pendingCh <- turn:
					default:
					}
				}
				if !turn.running && s.cancel == nil {
					select {
					case doneCh <- struct{}{}:
					default:
					}
				}
			}
			mu.Unlock()
		}

		mu.Lock()
		a.qa.input = prompt
		a.askQA()
		mu.Unlock()

		turn := <-pendingCh
		mu.Lock()
		onPending(turn)
		mu.Unlock()

		<-doneCh
		mu.Lock()
		defer mu.Unlock()
		return turn
	}

	t.Run("allow", func(t *testing.T) {
		model := &scripted{steps: []func(agent.Request) agent.Message{
			call(agent.ToolOrganizeDoc, `{"op":"delete","path":"草稿.md"}`),
			reply("已将草稿移入最近删除。"),
		}}
		a, _ := assistantTestApp(t, model)
		sp := a.state.ActiveSpace()
		if err := os.WriteFile(filepath.Join(sp.Root, "草稿.md"), []byte("# 草稿\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		turn := runAsync(t, a, "删除草稿.md", func(turn *qaTurn) {
			pa := turn.pendingApproval
			if pa == nil || !pa.Destructive || pa.Action != "doc.delete" || pa.Path != "草稿.md" {
				t.Fatalf("unexpected pending approval: %+v", pa)
			}
			a.resolveQAApproval(turn, true)
		})

		if turn.err != nil || !turn.pendingApproval.resolved || !turn.pendingApproval.allowed {
			t.Fatalf("expected allowed approval & clean finish: err=%v pa=%+v", turn.err, turn.pendingApproval)
		}
		if _, err := os.Stat(filepath.Join(sp.Root, "草稿.md")); !os.IsNotExist(err) {
			t.Fatalf("expected 草稿.md to be deleted after approval, stat err=%v", err)
		}
	})

	t.Run("deny", func(t *testing.T) {
		var toolRes string
		model := &scripted{steps: []func(agent.Request) agent.Message{
			call(agent.ToolOrganizeDoc, `{"op":"delete","path":"重要.md"}`),
			func(req agent.Request) agent.Message {
				toolRes = req.Messages[len(req.Messages)-1].Text
				return agent.Message{Role: agent.Assistant, Text: "好的，已保留重要.md。"}
			},
		}}
		a, _ := assistantTestApp(t, model)
		sp := a.state.ActiveSpace()
		if err := os.WriteFile(filepath.Join(sp.Root, "重要.md"), []byte("# 重要\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		turn := runAsync(t, a, "删除重要.md", func(turn *qaTurn) {
			a.resolveQAApproval(turn, false)
		})

		if turn.err != nil || !turn.pendingApproval.resolved || turn.pendingApproval.allowed {
			t.Fatalf("expected denied approval & clean finish: err=%v pa=%+v", turn.err, turn.pendingApproval)
		}
		if !strings.Contains(strings.ToLower(toolRes), "declined") {
			t.Fatalf("expected graceful refusal tool result, got %q", toolRes)
		}
		if _, err := os.Stat(filepath.Join(sp.Root, "重要.md")); err != nil {
			t.Fatalf("重要.md should NOT be deleted when denied: %v", err)
		}
	})

	t.Run("stopQA_cancels_cleanly", func(t *testing.T) {
		model := &scripted{steps: []func(agent.Request) agent.Message{
			call(agent.ToolOrganizeDoc, `{"op":"delete","path":"保留.md"}`),
			reply("不应到达这里"),
		}}
		a, _ := assistantTestApp(t, model)
		sp := a.state.ActiveSpace()
		if err := os.WriteFile(filepath.Join(sp.Root, "保留.md"), []byte("# 保留\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		turn := runAsync(t, a, "删除保留.md", func(turn *qaTurn) {
			a.stopQA()
		})

		if !turn.stopped || !turn.pendingApproval.resolved || turn.pendingApproval.allowed {
			t.Fatalf("expected stopped turn & resolved approval: stopped=%v pa=%+v", turn.stopped, turn.pendingApproval)
		}
		if _, err := os.Stat(filepath.Join(sp.Root, "保留.md")); err != nil {
			t.Fatalf("保留.md should NOT be deleted after stopQA: %v", err)
		}
	})
}

func TestAssistantModeToolSets(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		reply("助手模式回复"),
		reply("问答模式回复"),
	}}
	a, tt := assistantTestApp(t, model)
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)

	// Default mode is ModeAssistant with write tools enabled.
	if got := a.qaMode(); got != agent.ModeAssistant {
		t.Fatalf("default qaMode = %q, want %q", got, agent.ModeAssistant)
	}
	a.qa.input = "你好"
	a.askQA()
	qaSettle(t, tt, a.qaSession(a.state.ActiveSpace().ID).turns[0])

	if len(model.reqs) != 1 {
		t.Fatalf("reqs = %d", len(model.reqs))
	}
	hasCreate, hasEdit := false, false
	for _, spec := range model.reqs[0].Tools {
		if spec.Name == agent.ToolCreateDoc {
			hasCreate = true
		}
		if spec.Name == agent.ToolEditDoc {
			hasEdit = true
		}
	}
	if !hasCreate || !hasEdit || len(model.reqs[0].Tools) <= 7 {
		t.Fatalf("ModeAssistant should expose write tools, got %d tools", len(model.reqs[0].Tools))
	}

	// Switch to ModeAsk: strictly read-only 7 SpaceTools.
	a.setQAMode(agent.ModeAsk)
	if got := a.qaMode(); got != agent.ModeAsk {
		t.Fatalf("qaMode = %q, want %q", got, agent.ModeAsk)
	}
	a.qa.input = "只读提问"
	a.askQA()

	if len(model.reqs) != 2 {
		t.Fatalf("reqs = %d", len(model.reqs))
	}
	if len(model.reqs[1].Tools) != 7 {
		t.Fatalf("ModeAsk should expose exactly 7 read-only tools, got %d", len(model.reqs[1].Tools))
	}
	for _, spec := range model.reqs[1].Tools {
		switch spec.Name {
		case agent.ToolSearch, agent.ToolGlob, agent.ToolGrep, agent.ToolRead, agent.ToolReadImage, agent.ToolOutline, agent.ToolLinks:
		default:
			t.Fatalf("unexpected non-read-only tool in ModeAsk: %q", spec.Name)
		}
	}
}

func TestAssistantSelectionContextDismissAndQuickActions(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		reply("已润色选中段落。"),
		reply("已不带选区回复。"),
	}}
	a, tt := assistantTestApp(t, model)
	if a.doc == nil || a.doc.ed == nil {
		t.Fatal("expected open rich editor")
	}

	// Select the first heading text in Welcome.md.
	a.doc.ed.SetSelection(0, 16)
	sel := a.qaSelection()
	if sel == "" {
		t.Fatal("expected non-empty qaSelection from editor")
	}

	// Quick action opens panel, switches to Assistant mode, and passes selection in prompt.
	a.setQAMode(agent.ModeAsk)
	a.qaApplySelectionQuickAction("polish")
	tt.Frame()
	tt.Advance(slide)
	qaSettle(t, tt, a.qaSession(a.state.ActiveSpace().ID).turns[0])
	if !a.qa.open || a.qaMode() != agent.ModeAssistant {
		t.Fatalf("expected panel open in ModeAssistant, open=%v mode=%q", a.qa.open, a.qaMode())
	}
	if len(model.reqs) != 1 {
		t.Fatalf("reqs = %d, want 1", len(model.reqs))
	}
	if !strings.Contains(model.reqs[0].System, "<selection>") || !strings.Contains(model.reqs[0].System, sel) {
		t.Fatalf("selection missing from AssistantPrompt:\n%s", model.reqs[0].System)
	}

	// Dismiss hides this exact selection until selection changes.
	a.dismissQASelection()
	if got := a.qaSelection(); got != "" {
		t.Fatalf("expected dismissed selection to return empty, got %q", got)
	}
	a.qa.input = "不用选区直接回答"
	a.askQA()
	if len(model.reqs) != 2 {
		t.Fatalf("reqs = %d, want 2", len(model.reqs))
	}
	if strings.Contains(model.reqs[1].System, "<selection>") {
		t.Fatalf("dismissed selection should not be included in prompt:\n%s", model.reqs[1].System)
	}

	// Changing selection automatically re-enables qaSelection.
	a.doc.ed.SetSelection(0, 7)
	if got := a.qaSelection(); got == "" || got == sel {
		t.Fatalf("expected changed selection to reappear, got %q (old %q)", got, sel)
	}

	// openAssistantWithPrompt(prompt, false) opens and prefills without auto-sending.
	a.qa.open = false
	a.openAssistantWithPrompt("草稿问题", false)
	if !a.qa.open || a.qa.input != "草稿问题" || !a.qa.focusInput || len(model.reqs) != 2 {
		t.Fatalf("openAssistantWithPrompt(false) mismatch: open=%v input=%q focus=%v reqs=%d", a.qa.open, a.qa.input, a.qa.focusInput, len(model.reqs))
	}
}

func TestAssistantConversationPersistenceAcrossReload(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		call(agent.ToolCreateDoc, `{"path":"持久笔记.md","content":"# 持久笔记\n\n内容\n"}`),
		reply("已为你创建《持久笔记》。"),
	}}
	a, _ := assistantTestApp(t, model)
	a.prefs.AI.WritePolicy = prefs.AIWriteAuto
	spID := a.state.ActiveSpace().ID

	a.qa.input = "新建一篇持久笔记"
	a.askQA()

	orig := a.qaSession(spID)
	if len(orig.turns) != 1 || len(orig.turns[0].actions) != 1 {
		t.Fatalf("unexpected initial session: turns=%d", len(orig.turns))
	}

	// Verify persisted file exists in ConfigDir/qa-history.
	histDir := filepath.Join(a.cfg.ConfigDir, "qa-history")
	entries, err := os.ReadDir(histDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected persisted qa-history file in %s, entries=%v err=%v", histDir, entries, err)
	}

	// Reload a fresh App backed by the same ConfigDir.
	reloaded, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reloaded.closePlugins)
	reloaded.prefs.AI = prefs.AI{Provider: "openai", Model: "test-model"}
	reloaded.qa.secrets = memSecrets{apiKeySecret: []byte("sk-test")}
	reloaded.qa.sync = true
	reloaded.trashFile = os.RemoveAll

	rs := reloaded.qaSession(spID)
	if rs.id != orig.id || len(rs.turns) != 1 || len(rs.history) != len(orig.history) {
		t.Fatalf("reloaded session mismatch: id=%q/%q turns=%d history=%d/%d", rs.id, orig.id, len(rs.turns), len(rs.history), len(orig.history))
	}
	rt := rs.turns[0]
	if rt.question != "新建一篇持久笔记" || rt.answer != "已为你创建《持久笔记》。" || len(rt.steps) != 1 || len(rt.actions) != 1 {
		t.Fatalf("reloaded turn mismatch: %+v", rt)
	}
	if rt.actions[0].Path != "持久笔记.md" || !rt.actions[0].CreatedNew || !rt.actions[0].Undoable {
		t.Fatalf("reloaded action card mismatch: %+v", rt.actions[0])
	}

	// Undo on reloaded session persists Undone=true.
	reloaded.undoQAActionCard(rt.actions[0])
	reloaded2, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reloaded2.closePlugins)
	rs2 := reloaded2.qaSession(spID)
	if len(rs2.turns) != 1 || len(rs2.turns[0].actions) != 1 || !rs2.turns[0].actions[0].Undone {
		t.Fatalf("expected Undone=true persisted across reload: %+v", rs2.turns)
	}

	// clearQA clears persisted history so next reload starts empty.
	reloaded2.qa.sync = true
	reloaded2.clearQA()
	reloaded3, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reloaded3.closePlugins)
	if got := reloaded3.qaSession(spID); len(got.turns) != 0 || len(got.history) != 0 {
		t.Fatalf("expected cleared session after reload, got turns=%d history=%d", len(got.turns), len(got.history))
	}
}

func TestAssistantControlParamsScopedToSessionSpace(t *testing.T) {
	raw := json.RawMessage(`{"path":"note.md"}`)
	scoped := scopeControlParams(raw, "sp-123")
	var m map[string]any
	if err := json.Unmarshal(scoped, &m); err != nil {
		t.Fatal(err)
	}
	if m["space"] != "sp-123" || m["path"] != "note.md" {
		t.Fatalf("scoped = %s", string(scoped))
	}

	// Explicit space is preserved.
	explicit := json.RawMessage(`{"space":"Work","path":"note.md"}`)
	scopedExplicit := scopeControlParams(explicit, "sp-123")
	m = nil
	if err := json.Unmarshal(scopedExplicit, &m); err != nil {
		t.Fatal(err)
	}
	if m["space"] != "Work" {
		t.Fatalf("explicit space overwritten: %s", string(scopedExplicit))
	}
}
