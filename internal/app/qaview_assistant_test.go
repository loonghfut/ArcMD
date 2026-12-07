package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/egoist/mygo/ui"
)

func TestAssistantHeaderAndModeToggle(t *testing.T) {
	a, tt := qaApp(t, &scripted{})
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()

	if !tt.HasText("助手") {
		t.Fatalf("header missing 助手: %q", tt.Texts())
	}
	if a.qaMode() != agent.ModeAssistant {
		t.Fatalf("default mode = %q, want %q", a.qaMode(), agent.ModeAssistant)
	}
	if !tt.HasText("修改前会先确认") || !tt.HasText("根据最近修改的笔记起草一篇周报文档") {
		t.Fatalf("assistant empty state missing write-ask hint or action starters: %q", tt.Texts())
	}
	a.prefs.AI.WritePolicy = prefs.AIWriteAuto
	tt.Frame()
	if !tt.HasText("可读写空间文档") {
		t.Fatalf("assistant auto-write policy missing 可读写空间文档: %q", tt.Texts())
	}
	a.prefs.AI.WritePolicy = prefs.AIWriteAsk
	tt.Frame()

	if err := tt.Click("仅问答"); err != nil {
		t.Fatalf("click 仅问答: %v", err)
	}
	tt.Frame()
	if a.qaMode() != agent.ModeAsk {
		t.Fatalf("mode after clicking 仅问答 = %q, want %q", a.qaMode(), agent.ModeAsk)
	}
	if !tt.HasText("只读检索回答") || !tt.HasText("这个空间里有哪些还没完成的任务？") {
		t.Fatalf("ask mode empty state missing Q&A examples: %q", tt.Texts())
	}

	if err := tt.Click("助手"); err != nil {
		t.Fatalf("click 助手: %v", err)
	}
	tt.Frame()
	if a.qaMode() != agent.ModeAssistant {
		t.Fatalf("mode after clicking 助手 = %q, want %q", a.qaMode(), agent.ModeAssistant)
	}
}

func TestAssistantApprovalCardResolve(t *testing.T) {
	for _, allow := range []bool{true, false} {
		name := "deny"
		if allow {
			name = "allow"
		}
		t.Run(name, func(t *testing.T) {
			a, tt := qaApp(t, &scripted{})
			a.toggleQA()
			tt.Frame()
			tt.Advance(slide)

			sp := a.state.ActiveSpace().ID
			s := a.qaSession(sp)
			ch := make(chan bool, 1)
			ap := &qaPendingApproval{
				ID:          "ap-1",
				Tool:        agent.ToolOrganizeDoc,
				Action:      "doc.delete",
				Title:       "确认删除文档",
				Path:        "旧版草稿.md",
				Detail:      "文档将移入「最近删除」，30 天内可恢复。",
				Destructive: true,
				ch:          ch,
			}
			turn := &qaTurn{
				question:        "删掉旧版草稿",
				running:         true,
				pendingApproval: ap,
			}
			s.turns = []*qaTurn{turn}
			s.cancel = func() {}
			tt.Frame()

			for _, want := range []string{"确认删除文档", "旧版草稿.md", "允许", "拒绝"} {
				if !tt.HasText(want) {
					t.Fatalf("approval card missing %q: %q", want, tt.Texts())
				}
			}

			btn := "拒绝"
			wantBadge := "已拒绝 · 确认删除文档 · 旧版草稿.md"
			if allow {
				btn = "允许"
				wantBadge = "已允许 · 确认删除文档 · 旧版草稿.md"
			}
			if err := tt.Click(btn); err != nil {
				t.Fatalf("click %s: %v", btn, err)
			}
			tt.Frame()

			if !ap.resolved || ap.allowed != allow {
				t.Fatalf("approval state resolved=%v allowed=%v, want resolved=true allowed=%v", ap.resolved, ap.allowed, allow)
			}
			select {
			case got := <-ch:
				if got != allow {
					t.Fatalf("channel decision = %v, want %v", got, allow)
				}
			default:
				t.Fatal("approval decision not sent on channel")
			}
			if !tt.HasText(wantBadge) {
				t.Fatalf("resolved badge missing %q: %q", wantBadge, tt.Texts())
			}
			if _, hasAllow := tt.Find("允许"); hasAllow {
				t.Fatalf("allow button should disappear after resolution: %q", tt.Texts())
			}
			if _, hasDeny := tt.Find("拒绝"); hasDeny {
				t.Fatalf("deny button should disappear after resolution: %q", tt.Texts())
			}
		})
	}
}

func TestAssistantActionResultCardOpenAndUndo(t *testing.T) {
	a, tt := qaApp(t, &scripted{})
	sp := a.state.ActiveSpace()
	notePath := filepath.Join(sp.Root, "周报.md")
	before := "# 周报\n\n原始内容。\n"
	after := "# 周报\n\n原始内容。\n\n- 完成助手界面升级。\n"
	if err := os.WriteFile(notePath, []byte(after), 0o644); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()

	card := &qaActionCard{
		ID:            "card-1",
		Tool:          agent.ToolEditDoc,
		Action:        "doc.edit",
		Op:            "append",
		Title:         "已更新周报",
		Path:          "周报.md",
		Detail:        "追加本周进展",
		SpaceID:       sp.ID,
		Undoable:      true,
		HasBefore:     true,
		BeforeContent: before,
	}
	s := a.qaSession(sp.ID)
	s.turns = []*qaTurn{{
		question: "把助手升级进度追加到周报",
		answer:   "已经把本周助手升级进展追加到周报里了。",
		actions:  []*qaActionCard{card},
	}}
	tt.Frame()

	for _, want := range []string{"已更新周报", "周报.md · 追加本周进展", "打开", "撤销"} {
		if !tt.HasText(want) {
			t.Fatalf("action card missing %q: %q", want, tt.Texts())
		}
	}

	if err := tt.Click("打开"); err != nil {
		t.Fatalf("click 打开: %v", err)
	}
	tt.Frame()
	tt.Advance(slide)
	if a.doc == nil || a.doc.rel != "周报.md" {
		t.Fatalf("open action card did not open 周报.md: %+v", a.doc)
	}

	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("click 撤销: %v", err)
	}
	tt.Frame()
	if !card.Undone {
		t.Fatal("clicking 撤销 did not mark card undone")
	}
	if !tt.HasText("已撤销") {
		t.Fatalf("undone badge missing: %q", tt.Texts())
	}
	gotBytes, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotBytes), "原始内容") || strings.Contains(string(gotBytes), "完成助手界面升级") {
		t.Fatalf("undo did not revert file content: %q", string(gotBytes))
	}
}

func TestAssistantSelectionChipDismissAndQuickAction(t *testing.T) {
	model := &scripted{steps: []func(agent.Request) agent.Message{
		reply("已为你润色这段文字。"),
	}}
	a, tt := qaApp(t, model)
	a.doc.ed = editor.New("# 笔记\n\n这段草稿需要润色得更自然流畅，让读者一眼抓住重点。\n")
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()

	// Select the paragraph in the editor.
	focusDocument(a, tt)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()

	sel := a.qaSelection()
	if sel == "" {
		t.Fatal("expected non-empty selection after Cmd+A")
	}
	if !tt.HasText("润色") || !tt.HasText("改写") || !tt.HasText("翻译") || !tt.HasText("总结") {
		t.Fatalf("selection quick action pills missing: %q", tt.Texts())
	}
	foundChip := false
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "已选中 · ") {
			foundChip = true
			break
		}
	}
	if !foundChip {
		t.Fatalf("selection context chip missing: %q", tt.Texts())
	}

	// Clicking 润色 triggers the quick action and dispatches a turn.
	if err := tt.Click("润色"); err != nil {
		t.Fatalf("click 润色: %v", err)
	}
	tt.Frame()
	sp := a.state.ActiveSpace().ID
	turns := a.qaSession(sp).turns
	if len(turns) != 1 {
		t.Fatalf("expected 1 turn after quick action 润色, got %d", len(turns))
	}
	qaSettle(t, tt, turns[0])

	// Dismissing the selection chip hides it until selection changes.
	if err := tt.Click("清除选中上下文"); err != nil {
		t.Fatalf("click dismiss selection chip: %v", err)
	}
	tt.Frame()
	if a.qaSelection() != "" {
		t.Fatalf("expected dismissed selection to be empty, got %q", a.qaSelection())
	}
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "已选中 · ") {
			t.Fatalf("selection chip should be hidden after dismiss: %q", txt)
		}
	}
}

func TestAssistantStepMetaLocalizedLabels(t *testing.T) {
	calls := []agent.ToolCall{
		{Name: agent.ToolCreateDoc, Args: `{"path":"周报.md"}`},
		{Name: agent.ToolEditDoc, Args: `{"path":"周报.md","op":"patch"}`},
		{Name: agent.ToolOrganizeDoc, Args: `{"path":"旧稿.md","op":"delete"}`},
		{Name: agent.ToolDailyNote, Args: `{"op":"append","heading":"今日进展"}`},
		{Name: agent.ToolManageTasks, Args: `{"op":"list","status":"todo"}`},
		{Name: agent.ToolSpaceGraph, Args: `{"op":"orphans"}`},
		{Name: agent.ToolDocProperties, Args: `{"op":"set","path":"周报.md","name":"status"}`},
		{Name: agent.ToolWriteWhiteboard, Args: `{"path":"架构.excalidraw.svg"}`},
		{Name: agent.ToolManageDatabase, Args: `{"op":"add_record","path":"项目.db.md"}`},
		{Name: agent.ToolHistoryExport, Args: `{"op":"export","path":"周报.md","format":"pdf"}`},
	}

	for _, lang := range []string{"zh-Hans", "en"} {
		i18n.SetLanguage(lang)
		for _, c := range calls {
			m := assistantStepMeta(c)
			if m.verb == "" || m.active == "" {
				t.Fatalf("[%s] %s empty verb/active: %+v", lang, c.Name, m)
			}
			if m.verb == c.Name || strings.Contains(m.verb, "_") {
				t.Fatalf("[%s] %s leaked raw snake_case tool name in verb %q", lang, c.Name, m.verb)
			}
		}
	}
	i18n.SetLanguage("zh-Hans")
}

func TestAssistantPanelDragResizeClampResetAndPersist(t *testing.T) {
	a, tt := qaApp(t, &scripted{})
	tt.SetSize(1280, 760)
	a.toggleQA()
	tt.Frame()
	tt.Advance(slide)
	tt.Frame()

	if a.qa.shown != qaWidth {
		t.Fatalf("initial shown width = %v, want %v", a.qa.shown, qaWidth)
	}
	listBefore, ok := tt.Find("助手对话")
	if !ok {
		t.Fatal("missing assistant list before resize")
	}

	// Drag left edge left by 120 DIP -> widens panel to 500 DIP and reflows content immediately.
	h, ok := tt.Find("调整助手宽度")
	if !ok {
		t.Fatalf("resize handle not found: %q", tt.Texts())
	}
	hx, hy := h.X+h.W/2, h.Y+h.H/2
	tt.Press(hx, hy)
	tt.Move(hx-120, hy)
	tt.Frame()
	if !a.qa.dragging || !a.qa.resizing {
		t.Fatalf("expected dragging & resizing true during drag: dragging=%v resizing=%v", a.qa.dragging, a.qa.resizing)
	}
	if a.qa.shown != 500 {
		t.Fatalf("width during drag = %v, want 500 (1:1 tracking)", a.qa.shown)
	}
	listWider, ok := tt.Find("助手对话")
	if !ok || listWider.W <= listBefore.W+100 {
		t.Fatalf("panel content did not reflow wider: before=%v after=%v", listBefore.W, listWider.W)
	}
	tt.Release(hx-120, hy)
	tt.Frame()
	if a.qa.dragging || a.qa.resizing {
		t.Fatalf("expected dragging & resizing false after release: dragging=%v resizing=%v", a.qa.dragging, a.qa.resizing)
	}
	if a.prefs.AssistantWidth != 500 {
		t.Fatalf("prefs.AssistantWidth = %v, want 500", a.prefs.AssistantWidth)
	}

	// Saved width persists across fresh app startup.
	saved, err := prefs.Store{Path: a.prefStore.Path}.Load()
	if err != nil || saved.AssistantWidth != 500 {
		t.Fatalf("saved prefs AssistantWidth = %v (err=%v), want 500", saved.AssistantWidth, err)
	}
	reloaded, err := New(a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.qaPreferredWidth(); got != 500 {
		t.Fatalf("reloaded preferred width = %v, want 500", got)
	}

	// Drag right past minimum -> clamps cleanly at qaMinWidth (300) even after small reverse.
	h, _ = tt.Find("调整助手宽度")
	hx, hy = h.X+h.W/2, h.Y+h.H/2
	tt.Press(hx, hy)
	tt.Move(hx+500, hy)
	tt.Move(hx+490, hy)
	tt.Frame()
	if a.qa.shown != qaMinWidth {
		t.Fatalf("min clamp width = %v, want %v", a.qa.shown, qaMinWidth)
	}
	tt.Release(hx+490, hy)
	tt.Frame()
	if a.prefs.AssistantWidth != qaMinWidth {
		t.Fatalf("prefs.AssistantWidth after min clamp = %v, want %v", a.prefs.AssistantWidth, qaMinWidth)
	}

	// Drag left far past maximum -> clamps at min(qaMaxWidth, avail - qaMinDocWidth).
	h, _ = tt.Find("调整助手宽度")
	hx, hy = h.X+h.W/2, h.Y+h.H/2
	tt.Press(hx, hy)
	tt.Move(hx-900, hy)
	tt.Frame()
	if a.qa.shown != qaMaxWidth {
		t.Fatalf("max clamp width = %v, want %v", a.qa.shown, qaMaxWidth)
	}
	tt.Release(hx-900, hy)
	tt.Frame()
	if a.prefs.AssistantWidth != qaMaxWidth {
		t.Fatalf("prefs.AssistantWidth after max clamp = %v, want %v", a.prefs.AssistantWidth, qaMaxWidth)
	}

	// Narrow windows clamp safely without overflowing (w - dockTarget).
	for _, winW := range []int{640, 320} {
		tt.SetSize(winW, 500)
		tt.Frame()
		tt.Advance(slide)
		tt.Frame()
		dockTarget := float32(sidebarWidth)
		if a.folded() {
			dockTarget = 0
		}
		avail := max(float32(0), float32(winW)-dockTarget)
		if a.qa.shown > avail || a.qa.shown <= 0 {
			t.Fatalf("narrow window (w=%v) overflow: shown=%v avail=%v", winW, a.qa.shown, avail)
		}
	}

	// Restore wide window and double-click handle -> resets to default qaWidth (380) and saves prefs.
	tt.SetSize(1280, 760)
	tt.Frame()
	if a.qa.shown != qaMaxWidth {
		t.Fatalf("width after restoring wide window = %v, want %v", a.qa.shown, qaMaxWidth)
	}
	h, _ = tt.Find("调整助手宽度")
	hx, hy = h.X+h.W/2, h.Y+h.H/2
	tt.ClickAt(hx, hy)
	tt.Advance(50 * time.Millisecond)
	tt.ClickAt(hx, hy)
	tt.Frame()
	if a.qa.shown != qaWidth {
		t.Fatalf("double-click reset width = %v, want %v", a.qa.shown, qaWidth)
	}
	if a.prefs.AssistantWidth != 0 || a.prefs.EffectiveAssistantWidth() != qaWidth {
		t.Fatalf("prefs after reset = %v (effective %v), want 0 (effective %v)", a.prefs.AssistantWidth, a.prefs.EffectiveAssistantWidth(), qaWidth)
	}
}

func TestAssistantPanelSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render upgraded Assistant panel")
	for _, mode := range []string{"light", "dark"} {
		t.Run(mode, func(t *testing.T) {
			a, tt := qaApp(t, &scripted{})
			tt.SetSize(1280, 820)
			if mode == "dark" {
				tt.SetDark(true)
			}
			sp := a.state.ActiveSpace()
			_ = os.WriteFile(filepath.Join(sp.Root, "Q4 产品路线图.md"), []byte("# Q4 产品路线图\n\n## 本周核心进展\n\nArcMD 内置助手已完成从只读问答向完整空间行动引擎的升级，支持原地编辑、白板绘制与危险操作审批。\n\n## 待办事项\n\n- [ ] 完成上线前跨平台构建验收\n- [x] 上线助手结果卡片与一键撤销\n"), 0o644)
			a.refreshTree()
			a.openAnywhere(sp.ID, "Q4 产品路线图.md")
			a.toggleQA()
			tt.Frame()
			tt.Advance(slide)

			// Create an active editor selection so the selection context chip + quick pills render.
			focusDocument(a, tt)
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Frame()

			s := a.qaSession(sp.ID)
			s.turns = []*qaTurn{
				{
					question: "把本周助手进展补充到 Q4 产品路线图，并画一张架构白板图",
					steps: []*qaStep{
						{call: agent.ToolCall{ID: "1", Name: agent.ToolRead, Args: `{"path":"Q4 产品路线图.md","start_line":1,"end_line":20}`}, done: true, result: "1→# Q4 产品路线图\n2→..."},
						{call: agent.ToolCall{ID: "2", Name: agent.ToolEditDoc, Args: `{"path":"Q4 产品路线图.md","op":"patch"}`}, done: true, result: "ok"},
						{call: agent.ToolCall{ID: "3", Name: agent.ToolWriteWhiteboard, Args: `{"path":"系统架构.excalidraw.svg"}`}, done: true, result: "ok"},
					},
					answer: "已更新路线图文档，并生成了对应的系统架构手绘白板 [Q4 产品路线图.md#L5]。",
					actions: []*qaActionCard{
						{
							ID:        "a1",
							Tool:      agent.ToolEditDoc,
							Action:    "doc.edit",
							Op:        "patch",
							Title:     "已更新 Q4 产品路线图",
							Path:      "Q4 产品路线图.md",
							Detail:    "补充助手进展",
							SpaceID:   sp.ID,
							Undoable:  true,
							HasBefore: true,
						},
						{
							ID:         "a2",
							Tool:       agent.ToolWriteWhiteboard,
							Action:     "whiteboard.write",
							Title:      "已绘制系统架构白板",
							Path:       "系统架构.excalidraw.svg",
							Detail:     "Mermaid 架构图",
							SpaceID:    sp.ID,
							Undoable:   true,
							CreatedNew: true,
						},
					},
				},
				{
					question: "清理掉过期的草稿文档",
					running:  true,
					steps: []*qaStep{
						{call: agent.ToolCall{ID: "4", Name: agent.ToolOrganizeDoc, Args: `{"path":"旧版路线图草稿.md","op":"delete"}`}},
					},
					pendingApproval: &qaPendingApproval{
						ID:          "ap-snap",
						Tool:        agent.ToolOrganizeDoc,
						Action:      "doc.delete",
						Title:       "确认删除文档",
						Path:        "旧版路线图草稿.md",
						Detail:      "删除后将移入「最近删除」，30 天内可随时恢复。",
						Destructive: true,
						ch:          make(chan bool, 1),
					},
				},
			}
			s.cancel = func() {}
			tt.Frame()
			tt.Advance(240 * time.Millisecond)
			tt.Frame()
			savePNG(t, filepath.Join(dir, "assistant-panel-"+mode+".png"), tt)
		})
	}
}
