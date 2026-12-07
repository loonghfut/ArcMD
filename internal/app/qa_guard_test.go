package app

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// runAsyncGuardTurn drives an async assistant turn deterministically without
// sleeping, invoking onApproval each time a new unresolved approval card appears.
func runAsyncGuardTurn(t *testing.T, a *App, tt *ui.Tester, prompt string, onApproval func(turn *qaTurn, pa *qaPendingApproval)) *qaTurn {
	t.Helper()
	a.qa.sync = false
	var mu sync.Mutex
	doneCh := make(chan struct{}, 1)
	pendingCh := make(chan *qaPendingApproval, 8)
	spID := a.state.ActiveSpace().ID
	var lastPendingID string

	a.qa.deliver = func(fn func()) {
		mu.Lock()
		fn()
		s := a.qa.sessions[spID]
		if s != nil && len(s.turns) > 0 {
			turn := s.turns[len(s.turns)-1]
			if pa := turn.pendingApproval; pa != nil && !pa.resolved && pa.ID != lastPendingID {
				lastPendingID = pa.ID
				pendingCh <- pa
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

	for {
		select {
		case pa := <-pendingCh:
			mu.Lock()
			s := a.qa.sessions[spID]
			turn := s.turns[len(s.turns)-1]
			if tt != nil {
				tt.Frame()
			}
			if onApproval != nil {
				onApproval(turn, pa)
			} else {
				a.resolveQAApproval(turn, false)
			}
			if tt != nil {
				tt.Frame()
			}
			mu.Unlock()
		case <-doneCh:
			mu.Lock()
			defer mu.Unlock()
			s := a.qa.sessions[spID]
			return s.turns[len(s.turns)-1]
		}
	}
}

func TestAssistantDefaultAskBlocksWhiteboardEmbedAndEditDoc(t *testing.T) {
	t.Run("whiteboard_embed_declined_leaves_doc_and_space_untouched", func(t *testing.T) {
		var toolRes string
		model := &scripted{steps: []func(agent.Request) agent.Message{
			call(agent.ToolWriteWhiteboard, `{"path":"Diagrams/Arch.excalidraw.svg","mermaid":"flowchart LR\nA[入口] --> B[处理]","embedInDoc":"Welcome.md"}`),
			func(req agent.Request) agent.Message {
				toolRes = req.Messages[len(req.Messages)-1].Text
				return agent.Message{Role: agent.Assistant, Text: "好的，未改动任何文件。"}
			},
		}}
		a, tt := assistantTestApp(t, model)
		a.toggleQA()
		tt.Frame()
		tt.Advance(slide)
		tt.Frame()

		sp := a.state.ActiveSpace()
		origWelcome, err := vault.Read(sp.Root, "Welcome.md")
		if err != nil {
			t.Fatal(err)
		}

		prompts := 0
		turn := runAsyncGuardTurn(t, a, tt, "帮我画一张流程图", func(turn *qaTurn, pa *qaPendingApproval) {
			prompts++
			if pa.Destructive {
				t.Errorf("expected non-destructive approval for whiteboard embed, got Destructive=true")
			}
			if !strings.Contains(pa.Detail, "Welcome.md") {
				t.Errorf("approval detail should call out embedInDoc Welcome.md, got %q", pa.Detail)
			}
			for _, want := range []string{"确认绘制白板并插入文档", "Welcome.md", "允许", "本次会话允许", "拒绝"} {
				if !tt.HasText(want) {
					t.Errorf("approval card missing %q: %q", want, tt.Texts())
				}
			}
			if err := tt.Click("拒绝"); err != nil {
				t.Fatalf("click 拒绝: %v", err)
			}
		})

		if prompts != 1 || turn.err != nil {
			t.Fatalf("prompts=%d err=%v", prompts, turn.err)
		}
		if !strings.Contains(strings.ToLower(toolRes), "declined") {
			t.Fatalf("expected declined tool result, got %q", toolRes)
		}
		if _, err := os.Stat(filepath.Join(sp.Root, "Diagrams/Arch.excalidraw.svg")); !os.IsNotExist(err) {
			t.Fatalf("whiteboard file must not be created when declined: err=%v", err)
		}
		afterWelcome, err := vault.Read(sp.Root, "Welcome.md")
		if err != nil || afterWelcome != origWelcome {
			t.Fatalf("Welcome.md modified despite denial:\ngot:\n%s\nwant:\n%s", afterWelcome, origWelcome)
		}
		if live := editor.ExportMarkdown(a.doc.ed.Committed()); strings.Contains(live, "Arch.excalidraw.svg") {
			t.Fatalf("live editor modified despite denial:\n%s", live)
		}
	})

	t.Run("edit_doc_declined_leaves_doc_untouched", func(t *testing.T) {
		model := &scripted{steps: []func(agent.Request) agent.Message{
			call(agent.ToolEditDoc, `{"path":"Welcome.md","mode":"append","content":"未经允许的追加"}`),
			reply("已取消修改。"),
		}}
		a, tt := assistantTestApp(t, model)
		a.toggleQA()
		tt.Frame()
		tt.Advance(slide)
		tt.Frame()

		sp := a.state.ActiveSpace()
		origWelcome, err := vault.Read(sp.Root, "Welcome.md")
		if err != nil {
			t.Fatal(err)
		}

		prompts := 0
		turn := runAsyncGuardTurn(t, a, tt, "看看 Welcome.md", func(turn *qaTurn, pa *qaPendingApproval) {
			prompts++
			if pa.Destructive || pa.Action != "doc.edit" || pa.Path != "Welcome.md" {
				t.Errorf("unexpected edit_doc approval: %+v", pa)
			}
			if err := tt.Click("拒绝"); err != nil {
				t.Fatalf("click 拒绝: %v", err)
			}
		})

		if prompts != 1 || turn.err != nil {
			t.Fatalf("prompts=%d err=%v", prompts, turn.err)
		}
		afterWelcome, err := vault.Read(sp.Root, "Welcome.md")
		if err != nil || afterWelcome != origWelcome {
			t.Fatalf("Welcome.md modified despite denial")
		}
	})
}

func TestAssistantSessionTrustAllowsNormalWritesButStillBlocksDestructive(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		// Step 1: non-destructive edit -> user clicks "本次会话允许".
		call(agent.ToolEditDoc, `{"path":"Welcome.md","mode":"append","content":"第一段追加"}`),
		// Step 2: another non-destructive create -> should pass without prompting.
		call(agent.ToolCreateDoc, `{"path":"SessionNote.md","content":"# 会话笔记\n"}`),
		// Step 3: destructive full replace -> must STILL prompt (and without session button).
		call(agent.ToolEditDoc, `{"path":"Welcome.md","mode":"replace","content":"# 被覆盖"}`),
		reply("已完成常规写入，并跳过全量替换。"),
	}}

	a, tt := assistantTestApp(t, model)
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()

	sp := a.state.ActiveSpace()
	var seen []*qaPendingApproval
	turn := runAsyncGuardTurn(t, a, tt, "帮我整理文档", func(turn *qaTurn, pa *qaPendingApproval) {
		seen = append(seen, pa)
		switch len(seen) {
		case 1:
			if pa.Destructive {
				t.Fatalf("first approval should be non-destructive: %+v", pa)
			}
			if err := tt.Click("本次会话允许"); err != nil {
				t.Fatalf("click 本次会话允许: %v", err)
			}
		case 2:
			if !pa.Destructive {
				t.Fatalf("second approval should be destructive full replace: %+v", pa)
			}
			if _, hasSession := tt.Find("本次会话允许"); hasSession {
				t.Fatalf("destructive approval must NOT show 本次会话允许 button: %q", tt.Texts())
			}
			if err := tt.Click("拒绝"); err != nil {
				t.Fatalf("click 拒绝: %v", err)
			}
		default:
			t.Fatalf("unexpected extra approval #%d: %+v", len(seen), pa)
		}
	})

	if turn.err != nil {
		t.Fatalf("turn err: %v", turn.err)
	}
	if len(seen) != 2 {
		t.Fatalf("expected exactly 2 approval prompts (normal #1 + destructive #3), got %d", len(seen))
	}
	if !a.qaSessionAllowsWrites(sp.ID) {
		t.Fatal("expected session trust active after clicking 本次会话允许")
	}
	tt.Frame()
	if !tt.HasText("本次会话已允许写入") {
		t.Fatalf("mode bar should reflect session trust: %q", tt.Texts())
	}

	// Step 1 and Step 2 succeeded; Step 3 destructive replace was blocked.
	welcomeAfter, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(welcomeAfter, "第一段追加") || strings.Contains(welcomeAfter, "被覆盖") {
		t.Fatalf("unexpected Welcome.md content:\n%s", welcomeAfter)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "SessionNote.md")); err != nil {
		t.Fatalf("SessionNote.md should have been created automatically under session trust: %v", err)
	}

	// Starting a new conversation resets session trust cleanly.
	a.clearQA()
	if a.qaSessionAllowsWrites(sp.ID) {
		t.Fatal("clearQA must reset session-wide write trust")
	}
}

func TestAssistantAutoWritePolicyAndSettingsMenu(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		// Non-destructive edit passes automatically under "auto".
		call(agent.ToolEditDoc, `{"path":"Welcome.md","mode":"append","content":"自动模式追加"}`),
		// Destructive full replace still prompts under "auto".
		call(agent.ToolEditDoc, `{"path":"Welcome.md","mode":"replace","content":"# 全量覆写"}`),
		reply("已完成。"),
	}}
	a, tt := assistantTestApp(t, model)

	// Switch WritePolicy via AI Settings UI dropdown and verify persistence.
	a.openSettings(tabAI)
	scrollSettingsTo(t, tt, "文档写入权限")
	if !tt.HasText("文档写入权限") || !tt.HasText("写入前询问") {
		t.Fatalf("AI settings missing write policy row: %q", tt.Texts())
	}
	if err := tt.Click("写入前询问"); err != nil {
		t.Fatalf("open write policy menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click("自动写入（仅危险操作确认）"); err != nil {
		t.Fatalf("select auto write policy: %v", err)
	}
	tt.Frame()
	if got := a.qaWritePolicy(); got != prefs.AIWriteAuto {
		t.Fatalf("qaWritePolicy = %q, want %q", got, prefs.AIWriteAuto)
	}
	saved, err := prefs.Store{Path: a.prefStore.Path}.Load()
	if err != nil || saved.AI.WritePolicy != prefs.AIWriteAuto {
		t.Fatalf("saved WritePolicy = %q (err=%v), want %q", saved.AI.WritePolicy, err, prefs.AIWriteAuto)
	}
	a.settingsOpen = false
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()

	prompts := 0
	turn := runAsyncGuardTurn(t, a, tt, "更新文档", func(turn *qaTurn, pa *qaPendingApproval) {
		prompts++
		if !pa.Destructive {
			t.Fatalf("auto policy should not prompt on non-destructive edit: %+v", pa)
		}
		a.resolveQAApproval(turn, false)
	})

	if turn.err != nil || prompts != 1 {
		t.Fatalf("prompts=%d err=%v (want 1 prompt for destructive replace)", prompts, turn.err)
	}
	sp := a.state.ActiveSpace()
	welcomeAfter, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(welcomeAfter, "自动模式追加") || strings.Contains(welcomeAfter, "全量覆写") {
		t.Fatalf("unexpected Welcome.md under auto policy:\n%s", welcomeAfter)
	}
}

func TestAssistantWhiteboardEmbedUndoRevertsBothBoardAndDoc(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		call(agent.ToolWriteWhiteboard, `{"path":"Diagrams/Flow.excalidraw.svg","mermaid":"flowchart LR\nA[开始] --> B[结束]","embedInDoc":"Welcome.md","caption":"流程图"}`),
		reply("已创建白板并插入到 Welcome.md。"),
	}}
	a, tt := assistantTestApp(t, model)
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()

	sp := a.state.ActiveSpace()
	origWelcome, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}

	turn := runAsyncGuardTurn(t, a, tt, "画一张流程图并插进 Welcome.md", func(turn *qaTurn, pa *qaPendingApproval) {
		if err := tt.Click("允许"); err != nil {
			t.Fatalf("click 允许: %v", err)
		}
	})
	if turn.err != nil {
		t.Fatalf("turn err: %v", turn.err)
	}
	if len(turn.actions) != 1 {
		t.Fatalf("actions = %d, want 1", len(turn.actions))
	}
	card := turn.actions[0]
	if !card.Undoable || !card.CreatedNew || !card.HasEmbedBefore || card.EmbedPath != "Welcome.md" {
		t.Fatalf("unexpected whiteboard embed card: %+v", card)
	}

	boardDisk := filepath.Join(sp.Root, "Diagrams/Flow.excalidraw.svg")
	if _, err := os.Stat(boardDisk); err != nil {
		t.Fatalf("expected whiteboard created at %s: %v", boardDisk, err)
	}
	embeddedWelcome, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil || !strings.Contains(embeddedWelcome, "Flow.excalidraw.svg") {
		t.Fatalf("Welcome.md did not receive whiteboard embed:\n%s", embeddedWelcome)
	}

	// Undo must remove BOTH the newly created whiteboard file AND the embed syntax in Welcome.md.
	a.undoQAActionCard(card)
	if !card.Undone {
		t.Fatal("card not marked undone")
	}
	if _, err := os.Stat(boardDisk); !os.IsNotExist(err) {
		t.Fatalf("whiteboard file still exists after undo: err=%v", err)
	}
	revertedWelcome, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil || strings.TrimSpace(revertedWelcome) != strings.TrimSpace(origWelcome) {
		t.Fatalf("Welcome.md did not revert embedded link on undo:\ngot:\n%s\nwant:\n%s", revertedWelcome, origWelcome)
	}
	if live := editor.ExportMarkdown(a.doc.ed.Committed()); strings.Contains(live, "Flow.excalidraw.svg") {
		t.Fatalf("live editor still contains embedded link after undo:\n%s", live)
	}
}

func TestAssistantDatabaseEmbedUndoAndNonUndoableRespectsNotice(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		call(agent.ToolManageDatabase, `{"op":"create","path":"Tasks.db.md","title":"任务"}`),
		call(agent.ToolManageDatabase, `{"op":"embed_view","path":"Tasks.db.md","embedInDoc":"Welcome.md"}`),
		reply("已创建数据库并嵌入视图。"),
	}}
	a, _ := assistantTestApp(t, model)
	a.prefs.AI.WritePolicy = prefs.AIWriteAuto
	sp := a.state.ActiveSpace()
	origWelcome, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil {
		t.Fatal(err)
	}

	a.qa.input = "建一个任务库并嵌入到 Welcome.md"
	a.askQA()

	s := a.qaSession(sp.ID)
	if len(s.turns) != 1 || s.turns[0].err != nil {
		t.Fatalf("unexpected turn: %+v", s.turns)
	}
	actions := s.turns[0].actions
	if len(actions) != 2 {
		t.Fatalf("expected 2 action cards, got %d", len(actions))
	}

	// database.schema(create) emits notice.Undoable=false and must NOT show Undo button.
	createDBCard := actions[0]
	if createDBCard.Undoable {
		t.Fatalf("non-undoable database create card should have Undoable=false, got %+v", createDBCard)
	}

	// database.schema(embed_view) backs up Welcome.md and reverts it cleanly on undo.
	embedCard := actions[1]
	if !embedCard.Undoable || !embedCard.HasEmbedBefore || embedCard.EmbedPath != "Welcome.md" {
		t.Fatalf("embed_view card should be undoable with embed snapshot: %+v", embedCard)
	}
	embeddedWelcome, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil || !strings.Contains(embeddedWelcome, "Tasks.db.md") {
		t.Fatalf("Welcome.md missing embedded database view:\n%s", embeddedWelcome)
	}
	a.undoQAActionCard(embedCard)
	revertedWelcome, err := vault.Read(sp.Root, "Welcome.md")
	if err != nil || strings.TrimSpace(revertedWelcome) != strings.TrimSpace(origWelcome) {
		t.Fatalf("Welcome.md not reverted after undoing embed_view:\ngot:\n%s\nwant:\n%s", revertedWelcome, origWelcome)
	}
}

func TestAssistantParallelWritesSessionTrustSkipsSecondPrompt(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		// Single step emits two parallel non-destructive write tool calls.
		func(agent.Request) agent.Message {
			return agent.Message{
				Role: agent.Assistant,
				Calls: []agent.ToolCall{
					{ID: "p1", Name: agent.ToolCreateDoc, Args: `{"path":"ParallelA.md","content":"# Parallel A\n"}`},
					{ID: "p2", Name: agent.ToolEditDoc, Args: `{"path":"Welcome.md","mode":"append","content":"并行写入验证"}`},
				},
			}
		},
		reply("已完成两项并行写入。"),
	}}

	a, tt := assistantTestApp(t, model)
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()

	prompts := 0
	turn := runAsyncGuardTurn(t, a, tt, "并行新建 ParallelA.md 并追加 Welcome.md", func(turn *qaTurn, pa *qaPendingApproval) {
		prompts++
		if pa.Destructive {
			t.Fatalf("expected non-destructive approval, got %+v", pa)
		}
		if err := tt.Click("本次会话允许"); err != nil {
			t.Fatalf("click 本次会话允许: %v", err)
		}
	})

	if turn.err != nil {
		t.Fatalf("turn err: %v", turn.err)
	}
	if prompts != 1 {
		t.Fatalf("expected exactly 1 approval prompt for parallel non-destructive writes after granting session trust, got %d", prompts)
	}
	sp := a.state.ActiveSpace()
	if got, err := vault.Read(sp.Root, "ParallelA.md"); err != nil || !strings.Contains(got, "Parallel A") {
		t.Fatalf("ParallelA.md missing or wrong: %q err=%v", got, err)
	}
	if got, err := vault.Read(sp.Root, "Welcome.md"); err != nil || !strings.Contains(got, "并行写入验证") {
		t.Fatalf("Welcome.md missing parallel append: %q err=%v", got, err)
	}
}
