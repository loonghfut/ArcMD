package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

func TestQAMermaidStreamingAndIncompleteFallback(t *testing.T) {
	a, tt := qaApp(t, &scripted{})
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	a.toggleQA()
	tt.Frame()

	sp := a.state.ActiveSpace()
	s := a.qaSession(sp.ID)

	// 1. Streaming mid-flight: unclosed fence with incomplete Mermaid syntax.
	turn := &qaTurn{
		question:  "画一个流程图",
		running:   true,
		revealing: true,
		answer:    "```mermaid\nflowchart LR\n  A[开始] -->",
	}
	s.turns = []*qaTurn{turn}
	tt.Frame()

	if tt.HasText("插入文档") || tt.HasText("存为白板") || tt.HasText("图表语法有误") {
		t.Fatalf("incomplete streaming mermaid should quietly fall back to plain code card, got: %q", tt.Texts())
	}
	if !tt.HasText("折叠代码") && !tt.HasText("复制") {
		t.Fatalf("expected standard code card controls during streaming fallback, got: %q", tt.Texts())
	}

	// 2. Streaming mid-flight with parseable lines but fence still open.
	turn.answer = "```mermaid\nflowchart LR\n  A[开始] --> B[处理]"
	tt.Frame()
	if tt.HasText("插入文档") || tt.HasText("存为白板") {
		t.Fatalf("open streaming mermaid fence should wait until closed before previewing, got: %q", tt.Texts())
	}

	// 3. Fence closes and stream completes -> switches automatically to preview card.
	turn.answer = "```mermaid\nflowchart LR\n  A[开始] --> B[处理]\n```"
	turn.running = false
	turn.revealing = false
	tt.Frame()

	if !tt.HasText("Mermaid") || !tt.HasText("流程图") || !tt.HasText("源码") || !tt.HasText("插入文档") || !tt.HasText("存为白板") {
		t.Fatalf("expected Mermaid preview card once syntax and fence are complete, got: %q", tt.Texts())
	}

	// 4. Closed fence with broken/unsupported Mermaid -> quiet fallback, no error text or crash.
	broken := &qaTurn{
		question: "损坏的语法",
		answer:   "```mermaid\nsequenceDiagram\n  alt unclosed\n    A->>B: hello\n```",
	}
	s.turns = []*qaTurn{broken}
	tt.Frame()
	if tt.HasText("插入文档") || tt.HasText("存为白板") || tt.HasText("语法有误") {
		t.Fatalf("invalid mermaid should quietly fall back to code card without error UI, got: %q", tt.Texts())
	}
	if !tt.HasText("sequenceDiagram") {
		t.Fatalf("expected fallback code block to show raw mermaid source, got: %q", tt.Texts())
	}
}

func TestQAMermaidFlowchartAndSequencePreviewToggleAndCopy(t *testing.T) {
	flowSrc := "flowchart LR\n  A[客户端] --> B{网关}\n  B -->|通过| C[服务]"
	seqSrc := "sequenceDiagram\n  participant U as 用户\n  participant S as 服务端\n  U->>+S: 查询\n  S-->>-U: 返回"

	model := &scripted{steps: []func(agent.Request) agent.Message{
		reply("流程图如下：\n\n```mermaid\n" + flowSrc + "\n```"),
		reply("时序图如下：\n\n```MERMAID\n" + seqSrc + "\n```"),
	}}
	a, tt := qaApp(t, model)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	a.toggleQA()
	tt.Frame()

	// Turn 1: Flowchart preview card.
	tt.Type("画流程图")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if !tt.HasText("Mermaid") || !tt.HasText("流程图") || !tt.HasText("源码") {
		t.Fatalf("expected flowchart preview card with '源码' toggle, got: %q", tt.Texts())
	}
	// In preview mode by default, raw source text is hidden.
	if tt.HasText("flowchart") {
		t.Fatalf("expected flowchart source hidden in default preview mode, got: %q", tt.Texts())
	}

	// Toggle to source view.
	if err := tt.Click("源码"); err != nil {
		t.Fatalf("click '源码': %v", err)
	}
	tt.Frame()
	if !tt.HasText("预览") || !tt.HasText("flowchart") {
		t.Fatalf("expected source view with '预览' button and source text, got: %q", tt.Texts())
	}

	// Toggle back to preview mode.
	if err := tt.Click("预览"); err != nil {
		t.Fatalf("click '预览': %v", err)
	}
	tt.Frame()
	if !tt.HasText("源码") || tt.HasText("flowchart") {
		t.Fatalf("expected preview mode restored after clicking '预览', got: %q", tt.Texts())
	}

	// Copy button copies Mermaid source and shows feedback.
	if err := tt.Click("复制"); err != nil {
		t.Fatalf("click '复制': %v", err)
	}
	tt.Frame()
	if tt.Clipboard() != flowSrc {
		t.Fatalf("clipboard = %q, want %q", tt.Clipboard(), flowSrc)
	}
	if !tt.HasText("已复制") {
		t.Fatalf("expected '已复制' feedback, got: %q", tt.Texts())
	}
	tt.Advance(1600 * time.Millisecond)
	tt.Frame()
	if tt.HasText("已复制") || !tt.HasText("复制") {
		t.Fatalf("expected copy pill to reset after 1.5s, got: %q", tt.Texts())
	}

	// Dark paper toggle renders cleanly without panicking.
	a.paperDark = true
	tt.Frame()
	if !tt.HasText("流程图") {
		t.Fatalf("expected flowchart preview card in dark paper mode, got: %q", tt.Texts())
	}
	a.paperDark = false

	// Turn 2: Case-insensitive MERMAID sequenceDiagram.
	a.clearQA()
	tt.Frame()
	tt.Type("画时序图")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if !tt.HasText("Mermaid") || !tt.HasText("时序图") || !tt.HasText("源码") {
		t.Fatalf("expected sequenceDiagram preview card for MERMAID fence, got: %q", tt.Texts())
	}
	if err := tt.Click("源码"); err != nil {
		t.Fatalf("click '源码' on sequenceDiagram: %v", err)
	}
	tt.Frame()
	if !tt.HasText("sequenceDiagram") || !tt.HasText("预览") {
		t.Fatalf("expected sequenceDiagram source after toggling '源码', got: %q", tt.Texts())
	}
}

func TestQAMermaidParseCacheReuse(t *testing.T) {
	src := "flowchart TD\n  CacheStart[Start] --> CacheEnd[End]"
	qaMermaidCacheMu.Lock()
	delete(qaMermaidCache, src)
	hitsBefore := qaMermaidHits
	missesBefore := qaMermaidMisses
	qaMermaidCacheMu.Unlock()

	d1, err := qaParseMermaid(src)
	if err != nil {
		t.Fatalf("first qaParseMermaid: %v", err)
	}
	d2, err := qaParseMermaid("  " + src + "\n")
	if err != nil {
		t.Fatalf("second qaParseMermaid: %v", err)
	}
	if d1.Kind != "flowchart" || d2.W != d1.W || d2.H != d1.H {
		t.Fatalf("cached diagram mismatch: d1=%+v d2=%+v", d1, d2)
	}

	qaMermaidCacheMu.Lock()
	gotHits := qaMermaidHits - hitsBefore
	gotMisses := qaMermaidMisses - missesBefore
	qaMermaidCacheMu.Unlock()
	if gotMisses != 1 || gotHits != 1 {
		t.Fatalf("cache counters: misses=%d hits=%d, want misses=1 hits=1", gotMisses, gotHits)
	}
}

func TestQAMermaidInsertIntoCurrentDocAndUndo(t *testing.T) {
	flowSrc := "flowchart LR\n  Start[开始] --> Finish[完成]"
	model := &scripted{steps: []func(agent.Request) agent.Message{
		reply("```mermaid\n" + flowSrc + "\n```"),
	}}
	a, tt := qaApp(t, model)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})

	// Create and open a Markdown document.
	sp := a.state.ActiveSpace()
	origMD := "# 架构说明\n\n正文段落。\n"
	if err := vault.Write(sp.Root, "架构说明.md", origMD); err != nil {
		t.Fatalf("write doc: %v", err)
	}
	a.refreshTree()
	a.open("架构说明.md")
	if a.doc == nil || a.doc.ed == nil {
		t.Fatal("expected markdown document to be open")
	}

	// Place caret at the end of the body paragraph.
	endPos := a.doc.ed.Engine.TextLength()
	a.doc.ed.SetSelection(endPos, endPos)

	a.toggleQA()
	tt.Frame()
	tt.Type("生成流程图")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if err := tt.Click("插入文档"); err != nil {
		t.Fatalf("click '插入文档': %v", err)
	}
	tt.Frame()

	if !tt.HasText("已插入到当前文档") {
		t.Fatalf("expected toast '已插入到当前文档', got: %q", tt.Texts())
	}
	exported := editor.ExportMarkdown(a.doc.ed.Committed())
	if !strings.Contains(exported, "```mermaid\n"+flowSrc+"\n```") {
		t.Fatalf("expected inserted mermaid block in document markdown, got:\n%s", exported)
	}
	if !a.doc.dirty() {
		t.Fatal("expected document to be marked dirty after inserting mermaid block")
	}

	// Undo must cleanly revert the inserted Mermaid block.
	if !a.doc.ed.Engine.CanUndo() {
		t.Fatal("expected CanUndo() to be true after inserting mermaid block")
	}
	a.doc.ed.Engine.Undo()
	afterUndo := editor.ExportMarkdown(a.doc.ed.Committed())
	if strings.Contains(afterUndo, "```mermaid") {
		t.Fatalf("expected undo to remove inserted mermaid block, got:\n%s", afterUndo)
	}
	if !strings.Contains(afterUndo, "正文段落。") {
		t.Fatalf("expected original paragraph intact after undo, got:\n%s", afterUndo)
	}
}

func TestQAMermaidSaveAsWhiteboard(t *testing.T) {
	flowSrc := "flowchart LR\n  A([请求]) --> B{鉴权}\n  B -->|通过| C[(数据库)]"
	model := &scripted{steps: []func(agent.Request) agent.Message{
		reply("```mermaid\n" + flowSrc + "\n```"),
	}}
	a, tt := qaApp(t, model)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	a.toggleQA()
	tt.Frame()

	tt.Type("生成架构图")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if err := tt.Click("存为白板"); err != nil {
		t.Fatalf("click '存为白板': %v", err)
	}
	tt.Frame()

	sp := a.state.ActiveSpace()
	firstRel := "图表" + vault.ExtWhiteboard
	full1 := filepath.Join(sp.Root, filepath.FromSlash(firstRel))
	raw1, err := os.ReadFile(full1)
	if err != nil {
		t.Fatalf("expected whiteboard file %s on disk: %v", firstRel, err)
	}
	if !strings.Contains(string(raw1), "<svg") {
		t.Fatalf("expected valid SVG wrapper in %s", firstRel)
	}
	scene1, err := whiteboard.Decode(string(raw1))
	if err != nil {
		t.Fatalf("whiteboard.Decode(%s): %v", firstRel, err)
	}
	if len(scene1.Elements) < 5 {
		t.Fatalf("expected converted whiteboard elements >= 5, got %d", len(scene1.Elements))
	}
	if a.doc == nil || !a.doc.isWhiteboard() || a.doc.rel != firstRel {
		t.Fatalf("expected newly saved whiteboard %q to be opened, got doc=%v", firstRel, a.doc)
	}
	if !tt.HasText("已另存为白板：图表") {
		t.Fatalf("expected toast for saved whiteboard, got: %q", tt.Texts())
	}

	// Saving a second time generates a non-colliding filename ("图表 2.excalidraw.svg").
	if err := tt.Click("存为白板"); err != nil {
		t.Fatalf("second click '存为白板': %v", err)
	}
	tt.Frame()

	secondRel := "图表 2" + vault.ExtWhiteboard
	full2 := filepath.Join(sp.Root, filepath.FromSlash(secondRel))
	raw2, err := os.ReadFile(full2)
	if err != nil {
		t.Fatalf("expected second non-colliding whiteboard file %s: %v", secondRel, err)
	}
	if _, err := whiteboard.Decode(string(raw2)); err != nil {
		t.Fatalf("whiteboard.Decode(%s): %v", secondRel, err)
	}
	if a.doc == nil || a.doc.rel != secondRel {
		t.Fatalf("expected second whiteboard %q opened, got %v", secondRel, a.doc)
	}
}

func TestQAMermaidInsertWithoutMarkdownDocIsSafe(t *testing.T) {
	flowSrc := "flowchart LR\n  A[输入] --> B[输出]"
	model := &scripted{steps: []func(agent.Request) agent.Message{
		reply("```mermaid\n" + flowSrc + "\n```"),
	}}
	a, tt := qaApp(t, model)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})

	// Case 1: Empty state (no document open at all).
	a.doc = nil
	a.toggleQA()
	tt.Frame()
	tt.Type("画图")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if err := tt.Click("插入文档"); err != nil {
		t.Fatalf("click '插入文档' with no open doc: %v", err)
	}
	tt.Frame()
	if !tt.HasText("请先打开一篇 Markdown 文档") {
		t.Fatalf("expected prompt toast when no markdown doc is open, got: %q", tt.Texts())
	}
	if a.doc != nil {
		t.Fatalf("expected a.doc to remain nil, got %v", a.doc)
	}

	// Case 2: Non-Markdown document open (whiteboard).
	a.newWhiteboard("")
	tt.Frame()
	if a.doc == nil || !a.doc.isWhiteboard() {
		t.Fatalf("expected whiteboard document open, got %v", a.doc)
	}
	boardRel := a.doc.rel
	elemsBefore := len(a.doc.board.Scene.Elements)

	if err := tt.Click("插入文档"); err != nil {
		t.Fatalf("click '插入文档' while whiteboard is open: %v", err)
	}
	tt.Frame()
	if !tt.HasText("请先打开一篇 Markdown 文档") {
		t.Fatalf("expected prompt toast when whiteboard is open, got: %q", tt.Texts())
	}
	if a.doc.rel != boardRel || len(a.doc.board.Scene.Elements) != elemsBefore {
		t.Fatalf("whiteboard document should remain untouched")
	}
}

func TestQAMermaidRenderPixelsHeightCapAndSourceModeInsert(t *testing.T) {
	// Verify all three supported diagram kinds render non-blank vector pixels
	// in both light and dark paper modes.
	diagrams := []struct {
		name string
		src  string
		kind string
	}{
		{"flowchart", "flowchart LR\n  A([Start]) --> B{Check}\n  B -->|OK| C[(DB)]", "flowchart"},
		{"sequence", "sequenceDiagram\n  participant A as Client\n  participant B as Server\n  A->>+B: Request\n  B-->>-A: Response", "sequence"},
		{"state", "stateDiagram-v2\n  [*] --> Idle\n  Idle --> Running: start\n  Running --> [*]", "state"},
	}
	for _, tc := range diagrams {
		diag, err := qaParseMermaid(tc.src)
		if err != nil {
			t.Fatalf("%s parse failed: %v", tc.name, err)
		}
		if diag.Kind != tc.kind {
			t.Fatalf("%s kind = %q, want %q", tc.name, diag.Kind, tc.kind)
		}
		for _, dark := range []bool{false, true} {
			dt := documentTheme(dark)
			pg := pageStyle(dark)
			img := ui.Render(func(c *ui.Context) {
				c.SetTheme(dt)
				ui.Box(c).Fill().Background(dt.Background).Draw(func(p *ui.Painter, r ui.Rect) {
					paintQAMermaidDiagram(p, diag, r.X+8, r.Y+8, dt, pg)
				})
			}, 360, 220, 1)
			bgR, bgG, bgB, _ := img.At(0, 0).RGBA()
			nonBg := 0
			b := img.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					r, g, bl, _ := img.At(x, y).RGBA()
					if r != bgR || g != bgG || bl != bgB {
						nonBg++
					}
				}
			}
			if nonBg < 100 {
				t.Fatalf("%s dark=%v rendered too few non-background pixels: %d", tc.name, dark, nonBg)
			}
		}
	}

	// Tall sequence diagram must stay capped at qaMermaidMaxHeight inside the card.
	var tall strings.Builder
	tall.WriteString("sequenceDiagram\n  participant A\n  participant B\n")
	for i := range 24 {
		tall.WriteString("  A->>B: step ")
		tall.WriteByte(byte('A' + i%26))
		tall.WriteByte('\n')
	}
	blk := &qaBlock{kind: qaCodeBlock, language: "mermaid", text: tall.String(), fade: &qaFade{}}
	var canvasH float32
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(documentTheme(false))
		ui.Column(c).Width(320).Children(func() {
			var a *App
			a.qaMermaidCard(c, nil, blk)
		})
	}, 360, 600)
	tt.Frame()
	if r, ok := tt.Find("Mermaid 图表预览"); ok {
		canvasH = r.H
	}
	if canvasH <= 0 || canvasH > qaMermaidMaxHeight+0.5 {
		t.Fatalf("tall mermaid canvas height = %v, want in (0, %v]", canvasH, qaMermaidMaxHeight)
	}

	// Source-mode document insert keeps source buffer synchronized and undoable.
	a, tt2 := qaApp(t, &scripted{})
	tt2.SetPreferences(ui.Preferences{ReduceMotion: true})
	sp := a.state.ActiveSpace()
	if err := vault.Write(sp.Root, "源码模式.md", "# 标题\n\n原始正文\n"); err != nil {
		t.Fatalf("write source-mode doc: %v", err)
	}
	a.refreshTree()
	a.open("源码模式.md")
	a.doc.source = true
	a.doc.initSourceBuffer("# 标题\n\n原始正文\n", false)

	src := "flowchart TD\n  S[开始] --> E[结束]"
	if !a.insertMermaidIntoCurrentDoc(src) {
		t.Fatal("insertMermaidIntoCurrentDoc returned false in source mode")
	}
	if !strings.Contains(a.doc.preview, "```mermaid\n"+src+"\n```") {
		t.Fatalf("expected source-mode buffer to contain inserted mermaid block, got:\n%s", a.doc.preview)
	}
	if !a.doc.ed.Engine.CanUndo() {
		t.Fatal("expected CanUndo() true after source-mode insert")
	}
}
