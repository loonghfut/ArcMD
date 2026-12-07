package editor

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMobilePhoneMarginsAndSelectionBarClamp(t *testing.T) {
	e := New("Select this sample sentence for mobile formatting bar clamping")
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		View(c, e, Options{Width: w, CompactMargins: true, Theme: c.Theme()})
	}, 390, 844)
	tt.Frame()

	if e.Padding() != 24 {
		t.Fatalf("phone editor Padding() = %v, want 24", e.Padding())
	}

	focus(e, tt)
	e.SetSelection(0, 11)
	tt.Frame()

	r, ok := tt.Find("清除样式")
	if !ok {
		t.Fatal("expected selection bar item visible on mobile selection")
	}
	if r.X < 0 || r.X+r.W > 390 {
		t.Fatalf("selection bar item overflowed 390dp screen: %+v", r)
	}
}

func TestMobileTouchPointerCancelDoesNotActivatePendingLink(t *testing.T) {
	e, _ := newTester("[ArcMD](https://example.com)")
	e.dragging = true
	e.pendingLink = linkSpan{start: 0, end: 5, url: "https://example.com"}
	e.pendingToggleID = "toggle-1"
	e.blocks.marqueeArm = true

	opened := false
	handled := e.input(
		ui.InputEvent{Kind: ui.InputPointerUp, Canceled: true},
		func() string { return "" },
		func(string) {},
		func(string) { opened = true },
	)
	if !handled {
		t.Fatal("expected canceled pointer up to be handled")
	}
	if opened || e.dragging || e.pendingLink.url != "" || e.pendingToggleID != "" || e.blocks.marqueeArm {
		t.Fatalf("cancel did not reset interaction cleanly: opened=%v dragging=%v link=%q toggle=%q marquee=%v",
			opened, e.dragging, e.pendingLink.url, e.pendingToggleID, e.blocks.marqueeArm)
	}
}

func newTouchEditorTester(t *testing.T, markdown string, openLink func(string)) (*Editor, *ui.Tester) {
	t.Helper()
	e := New(markdown)
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		View(c, e, Options{
			Width:          w,
			CompactMargins: true,
			TouchMode:      true,
			OpenLink:       openLink,
			Theme:          c.Theme(),
		})
	}, 390, 844)
	tt.Frame()
	return e, tt
}

func TestMobileTouchDownAndThumbHoldDoNotSummonIME(t *testing.T) {
	e, tt := newTouchEditorTester(t, "Hello touch browse mode\n\nSecond paragraph", nil)
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("expected initial browse mode without focus: touchEditing=%v focused=%v", e.TouchEditing(), e.Focused())
	}

	r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: 2, End: 2})
	if !ok {
		t.Fatal("missing text bounds")
	}
	px, py := r.X+4, r.Y+r.H/2

	// 1. FingerDown alone never focuses IME.
	tt.FingerDown(px, py)
	tt.Frame()
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("FingerDown alone must not focus IME: touchEditing=%v focused=%v", e.TouchEditing(), e.Focused())
	}

	// 2. Resting a thumb (>350ms) and releasing does not count as a tap to open IME.
	tt.Advance(400 * time.Millisecond)
	tt.FingerUp(px, py)
	tt.Frame()
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("thumb hold release (>350ms) must not focus IME: touchEditing=%v focused=%v", e.TouchEditing(), e.Focused())
	}
}

func TestMobileTouchBrowseTogglesTaskAndOpensLinkWithoutIME(t *testing.T) {
	var opened string
	e, tt := newTouchEditorTester(t, "- [ ] Mobile Task\n\n[ArcMD](https://example.com)", func(u string) {
		opened = u
	})

	// Tap checkbox left of task text -> toggles without summoning IME.
	taskBounds, _, ok := e.BoundsForRange(ui.TextInputRange{Start: 0, End: 0})
	if !ok {
		t.Fatal("missing task bounds")
	}
	cx := taskBounds.X - 10
	cy := taskBounds.Y + taskBounds.H/2
	tt.FingerDown(cx, cy)
	tt.FingerUp(cx, cy)
	tt.Frame()

	if !strings.Contains(ExportMarkdown(e.Doc), "- [x] Mobile Task") {
		t.Fatalf("expected task toggled on tap, got %q", ExportMarkdown(e.Doc))
	}
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("toggling task should stay in browse mode: touchEditing=%v focused=%v", e.TouchEditing(), e.Focused())
	}

	// Tap link -> opens link directly without summoning IME.
	idx := strings.Index(e.Text(), "ArcMD")
	if idx < 0 {
		t.Fatal("missing link text")
	}
	linkBounds, _, ok := e.BoundsForRange(ui.TextInputRange{Start: idx + 1, End: idx + 2})
	if !ok {
		t.Fatal("missing link bounds")
	}
	lx, ly := linkBounds.X+linkBounds.W/2, linkBounds.Y+linkBounds.H/2
	tt.FingerDown(lx, ly)
	tt.FingerUp(lx, ly)
	tt.Frame()
	if opened != "https://example.com" {
		t.Fatalf("opened link = %q, want https://example.com", opened)
	}
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("tapping link should stay in browse mode: touchEditing=%v focused=%v", e.TouchEditing(), e.Focused())
	}
}

func TestMobileTouchDragScrollsWithoutOpeningLinkOrSelecting(t *testing.T) {
	var opened string
	e, tt := newTouchEditorTester(t, "[ArcMD](https://example.com) and trailing prose for scroll dragging", func(u string) {
		opened = u
	})

	linkBounds, _, ok := e.BoundsForRange(ui.TextInputRange{Start: 1, End: 2})
	if !ok {
		t.Fatal("missing link bounds")
	}
	lx, ly := linkBounds.X+linkBounds.W/2, linkBounds.Y+linkBounds.H/2
	tt.FingerDown(lx, ly)
	tt.FingerMove(lx, ly+20)
	tt.FingerUp(lx, ly+20)
	tt.Frame()

	if opened != "" {
		t.Fatalf("dragging past 6dp should not open link, got %q", opened)
	}
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("dragging should not enter touch edit mode: touchEditing=%v focused=%v", e.TouchEditing(), e.Focused())
	}

	// Even when already editing, bare finger dragging scrolls without drag-selecting text.
	e.EnterTouchEdit()
	tt.Frame()
	e.SetSelection(0, 0)
	tt.Frame()
	proseBounds, _, ok := e.BoundsForRange(ui.TextInputRange{Start: 12, End: 12})
	if !ok {
		t.Fatal("missing prose bounds")
	}
	px, py := proseBounds.X+4, proseBounds.Y+proseBounds.H/2
	tt.FingerDown(px, py)
	tt.FingerMove(px+40, py)
	tt.FingerUp(px+40, py)
	tt.Frame()
	if sel := e.Selection().Range; sel.Start != sel.End {
		t.Fatalf("bare finger drag while editing must not drag-select text, got %+v", sel)
	}
}

func TestMobileTouchCleanSingleTapEntersEditAndBlankOrMarginExits(t *testing.T) {
	e, tt := newTouchEditorTester(t, "Line one\n\nLine two\n\nLine three", nil)
	r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: 10, End: 10})
	if !ok {
		t.Fatal("missing text bounds")
	}
	px, py := r.X+4, r.Y+r.H/2

	// 1. Clean single tap on editable text enters edit mode and focuses writing-surface.
	tt.FingerDown(px, py)
	tt.Advance(40 * time.Millisecond)
	tt.FingerUp(px, py)
	tt.Frame()

	if !e.TouchEditing() || !e.Focused() {
		t.Fatalf("expected clean single tap on text to enter touch edit mode: touchEditing=%v focused=%v",
			e.TouchEditing(), e.Focused())
	}
	sel := e.Selection().Range
	if sel.Start != sel.End {
		t.Fatalf("expected caret placement without selection, got %+v", sel)
	}

	// 2. Tapping empty area far below content dismisses touch edit mode.
	tt.FingerDown(120, 600)
	tt.Advance(40 * time.Millisecond)
	tt.FingerUp(120, 600)
	tt.Frame()
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("tapping empty space below content should exit touch edit mode: touchEditing=%v focused=%v",
			e.TouchEditing(), e.Focused())
	}

	// 3. Tapping empty space below content while browsing does not open edit mode.
	tt.FingerDown(120, 600)
	tt.Advance(40 * time.Millisecond)
	tt.FingerUp(120, 600)
	tt.Frame()
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("tapping empty space while browsing must not enter touch edit mode: touchEditing=%v focused=%v",
			e.TouchEditing(), e.Focused())
	}

	// 4. Tapping side margin while editing exits touch edit mode.
	tt.FingerDown(px, py)
	tt.Advance(40 * time.Millisecond)
	tt.FingerUp(px, py)
	tt.Frame()
	if !e.TouchEditing() {
		t.Fatal("expected re-entering touch edit mode")
	}
	tt.FingerDown(6, py)
	tt.FingerUp(6, py)
	tt.Frame()
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("tapping side margin should exit touch edit mode: touchEditing=%v focused=%v",
			e.TouchEditing(), e.Focused())
	}
}

func TestMobileSafeAreaKeyboardDismissAndLongPressBrowseSelect(t *testing.T) {
	e, tt := newTouchEditorTester(t, "Selectable phrase for long press testing", nil)

	// 1. Long press in browse mode selects word and shows selectionBar without entering TouchEditing.
	r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: 12, End: 12})
	if !ok {
		t.Fatal("missing word bounds")
	}
	px, py := r.X+4, r.Y+r.H/2
	tt.FingerDown(px, py)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	tt.FingerUp(px, py)
	tt.Frame()

	if e.TouchEditing() || e.Focused() {
		t.Fatalf("long press in browse mode should not open IME: touchEditing=%v focused=%v",
			e.TouchEditing(), e.Focused())
	}
	if sel := e.Selection().Range; sel.Start == sel.End {
		t.Fatalf("expected long press in browse mode to select word, got %+v", sel)
	}
	if _, ok := tt.Find("清除样式"); !ok {
		t.Fatal("expected selection bar visible for long-pressed selection in browse mode")
	}

	// 2. Android system keyboard collapse (SafeArea bottom drop > 120dp) exits TouchEditing.
	tt.SetInsets(0, 0, 320, 0)
	e.EnterTouchEdit()
	tt.Frame()
	if !e.TouchEditing() {
		t.Fatal("expected TouchEditing while keyboard inset is open")
	}
	tt.SetInsets(0, 0, 28, 0)
	tt.Frame()
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("collapsing SafeArea bottom inset should exit TouchEditing: touchEditing=%v focused=%v",
			e.TouchEditing(), e.Focused())
	}
}

func TestMobileKeyEscapeExitsTouchEditInsteadOfBlockSelect(t *testing.T) {
	e, tt := newTouchEditorTester(t, "Hello touch escape behavior\n\nSecond paragraph", nil)
	e.EnterTouchEdit()
	tt.Frame()
	if !e.TouchEditing() || !e.Focused() {
		t.Fatalf("expected TouchEditing and focus: touchEditing=%v focused=%v", e.TouchEditing(), e.Focused())
	}

	// First Escape with an active selection clears selection without block-selecting.
	e.SetSelection(0, 5)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if e.Anchor != e.Caret || len(e.BlockSelection()) != 0 {
		t.Fatalf("first KeyEscape should clear selection without selecting blocks: anchor=%d caret=%d blocks=%v",
			e.Anchor, e.Caret, e.BlockSelection())
	}

	// Escape with collapsed caret exits TouchEditing (dismissing soft keyboard) instead of block-selecting.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if e.TouchEditing() || e.Focused() || len(e.BlockSelection()) != 0 {
		t.Fatalf("second KeyEscape should exit TouchEditing cleanly: touchEditing=%v focused=%v blocks=%v",
			e.TouchEditing(), e.Focused(), e.BlockSelection())
	}
}

func TestMobileSingleFingerVerticalScrollAndFling(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Touch Scroll Doc\n\n")
	b.WriteString("- [ ] Scroll Task\n\n")
	b.WriteString("[ArcMD Link](https://example.com) and intro prose.\n\n")
	for i := range 45 {
		b.WriteString("Paragraph line for mobile vertical scrolling test ")
		b.WriteString(strings.Repeat("word ", 6))
		if i%5 == 0 {
			b.WriteString("end.")
		}
		b.WriteString("\n\n")
	}

	var opened string
	e, tt := newTouchEditorTester(t, b.String(), func(u string) { opened = u })
	if e.Scroll.MaxY <= 300 {
		t.Fatalf("expected scrollable tall document, got MaxY=%v", e.Scroll.MaxY)
	}

	// 1. Quick single-finger swipe up scrolls vertically without opening link or IME.
	tt.FingerDown(200, 620)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(200, 560)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(200, 420)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(200, 260)
	tt.FingerUp(200, 260)
	tt.Frame()

	yAfterLift := e.Scroll.Y
	if yAfterLift <= 100 {
		t.Fatalf("expected single-finger vertical swipe to scroll document (>100dp), got Scroll.Y=%v", yAfterLift)
	}
	if opened != "" || e.TouchEditing() || e.Focused() {
		t.Fatalf("scrolling must not open link or focus IME: opened=%q touchEditing=%v focused=%v",
			opened, e.TouchEditing(), e.Focused())
	}

	// 2. Momentum fling continues scrolling after finger lifts.
	for range 3 {
		tt.Advance(32 * time.Millisecond)
	}
	if e.Scroll.Y <= yAfterLift+20 {
		t.Fatalf("expected fling momentum after lift: before=%v after=%v", yAfterLift, e.Scroll.Y)
	}

	// 3. Tapping while flinging stops momentum without triggering IME.
	tt.FingerDown(200, 400)
	tt.Advance(20 * time.Millisecond)
	tt.FingerUp(200, 400)
	tt.Frame()
	yStopped := e.Scroll.Y
	tt.Advance(64 * time.Millisecond)
	if e.Scroll.Y != yStopped {
		t.Fatalf("expected tap during fling to arrest momentum: stopped=%v now=%v", yStopped, e.Scroll.Y)
	}
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("stopping fling with a tap must not summon IME: touchEditing=%v focused=%v",
			e.TouchEditing(), e.Focused())
	}

	// 4. Resting thumb > pressDelay (100ms) then scrolling cancels pending tap and still scrolls cleanly.
	yBeforeHoldScroll := e.Scroll.Y
	tt.FingerDown(200, 540)
	tt.Advance(150 * time.Millisecond)
	tt.FingerMove(200, 480)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(200, 340)
	tt.FingerUp(200, 340)
	tt.Frame()
	if e.Scroll.Y <= yBeforeHoldScroll+80 {
		t.Fatalf("expected scroll after thumb rest (>100ms): before=%v after=%v", yBeforeHoldScroll, e.Scroll.Y)
	}
	if e.TouchEditing() || e.Focused() {
		t.Fatalf("scroll after thumb rest must not trigger false tap/IME: touchEditing=%v focused=%v",
			e.TouchEditing(), e.Focused())
	}

	// Arrest any remaining fling before testing edit-mode margin scroll.
	tt.Advance(2 * time.Second)
	tt.Frame()

	// 5. While TouchEditing, dragging vertically from the right side margin scrolls without blurring or selecting.
	e.Scroll.Y = 100
	tt.Frame()
	e.EnterTouchEdit()
	tt.Frame()
	if !e.TouchEditing() {
		t.Fatal("expected TouchEditing active")
	}
	yBeforeMarginScroll := e.Scroll.Y
	tt.FingerDown(372, 540)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(372, 460)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(372, 320)
	tt.FingerUp(372, 320)
	tt.Frame()
	if e.Scroll.Y <= yBeforeMarginScroll+80 {
		t.Fatalf("expected vertical scroll from right margin while editing: before=%v after=%v (maxY=%v)",
			yBeforeMarginScroll, e.Scroll.Y, e.Scroll.MaxY)
	}
	if !e.TouchEditing() {
		t.Fatal("scrolling from right margin must not exit TouchEditing")
	}
	if e.Anchor != e.Caret {
		t.Fatalf("scrolling while editing must not create drag selection: anchor=%d caret=%d", e.Anchor, e.Caret)
	}
}

func TestMobileCodeBlockAxisLockAndKeyboardCaretReveal(t *testing.T) {
	var b strings.Builder
	b.WriteString("```go\n")
	b.WriteString(`const longLine = "` + strings.Repeat("abcdefghij", 14) + `"`)
	b.WriteString("\n```\n\n")
	for range 30 {
		b.WriteString("Trailing paragraph below code block for vertical scroll verification.\n\n")
	}

	// 1. Slightly diagonal vertical swipe inside non-wrapped code block scrolls page vertically (not horizontally).
	e := New(b.String())
	tt := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		View(c, e, Options{
			Width:          w,
			CompactMargins: true,
			TouchMode:      true,
			CodeNoWrap:     true,
			Theme:          c.Theme(),
		})
	}, 390, 844)
	tt.Frame()

	codeIdx := strings.Index(e.Text(), "const longLine")
	if codeIdx < 0 {
		t.Fatal("missing code line")
	}
	cr, _, ok := e.BoundsForRange(ui.TextInputRange{Start: codeIdx + 6, End: codeIdx + 6})
	if !ok {
		t.Fatal("missing code block bounds")
	}
	sx, sy := cr.X+40, cr.Y+cr.H/2
	tt.FingerDown(sx, sy)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(sx+2, sy-50)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(sx+4, sy-130)
	tt.FingerUp(sx+4, sy-130)
	tt.Frame()

	if e.Scroll.Y <= 60 {
		t.Fatalf("expected diagonal vertical swipe over code block to scroll page vertically, got Scroll.Y=%v", e.Scroll.Y)
	}

	// 2. Deliberate horizontal swipe inside non-wrapped code block scrolls horizontally.
	e2 := New(b.String())
	tt2 := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		View(c, e2, Options{
			Width:          w,
			CompactMargins: true,
			TouchMode:      true,
			CodeNoWrap:     true,
			Theme:          c.Theme(),
		})
	}, 390, 844)
	tt2.Frame()

	sx2, sy2 := float32(260), cr.Y+cr.H/2
	tt2.FingerDown(sx2, sy2)
	tt2.Advance(16 * time.Millisecond)
	tt2.FingerMove(sx2-50, sy2+1)
	tt2.Advance(16 * time.Millisecond)
	tt2.FingerMove(sx2-120, sy2+2)
	tt2.FingerUp(sx2-120, sy2+2)
	tt2.Frame()

	codeScrolled := false
	for _, off := range e2.codeScrollX {
		if off > 20 {
			codeScrolled = true
			break
		}
	}
	if !codeScrolled {
		t.Fatalf("expected horizontal swipe inside CodeNoWrap block to scroll code horizontally, got codeScrollX=%v", e2.codeScrollX)
	}

	// 3. Soft keyboard expanding bottom SafeArea reveals caret above keyboard when TouchEditing.
	var doc strings.Builder
	for range 30 {
		doc.WriteString("Line of editable text for soft keyboard reveal verification.\n\n")
	}
	e3 := New(doc.String())
	tt3 := ui.NewTester(func(c *ui.Context) {
		w, _ := c.Size()
		_, _, safeB, _ := c.SafeArea()
		padB := max(float32(0), safeB)
		ui.Column(c).Grow(1).Padding(0, 0, padB, 0).Children(func() {
			View(c, e3, Options{
				Width:          w,
				CompactMargins: true,
				TouchMode:      true,
				Theme:          c.Theme(),
			})
		})
	}, 390, 844)
	tt3.Frame()

	// Find a rune positioned near y=660 (visible in 844dp viewport, covered by a 320dp keyboard).
	targetAt := -1
	for i := 0; i < e3.Len(); i += 10 {
		r, _, ok := e3.BoundsForRange(ui.TextInputRange{Start: i, End: i})
		if ok && r.Y >= 620 && r.Y <= 720 {
			targetAt = i
			break
		}
	}
	if targetAt < 0 {
		t.Fatal("failed to locate rune around y=620..720")
	}
	e3.SetSelection(targetAt, targetAt)
	e3.EnterTouchEdit()
	tt3.Frame()
	scrollBefore := e3.Scroll.Y

	tt3.SetInsets(0, 0, 320, 0)
	for range 8 {
		tt3.Advance(30 * time.Millisecond)
	}
	if e3.Scroll.Y <= scrollBefore+40 {
		t.Fatalf("expected keyboard inset expansion to reveal caret upward: before=%v after=%v viewport=%v",
			scrollBefore, e3.Scroll.Y, e3.viewport)
	}
}

func TestMobileLongPressSelectsInBrowseEditReadOnlyAndDragsHandles(t *testing.T) {
	var b strings.Builder
	b.WriteString("alpha, beta gamma delta epsilon.\n\n")
	for range 35 {
		b.WriteString("Filler paragraph so the editor scroll container is scrollable.\n\n")
	}
	e, tt := newTouchEditorTester(t, b.String(), nil)

	// 1. Browse mode long-press on "alpha" (before trailing comma) selects clean word "alpha".
	alphaIdx := strings.Index(e.Text(), "alpha")
	rAlpha, _, ok := e.BoundsForRange(ui.TextInputRange{Start: alphaIdx + 2, End: alphaIdx + 2})
	if !ok {
		t.Fatal("missing alpha bounds")
	}
	px, py := rAlpha.X+2, rAlpha.Y+rAlpha.H/2
	tt.FingerDown(px, py)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	tt.FingerUp(px, py)
	tt.Frame()

	sel := e.Selection().Range
	if got := e.slice(sel.Start, sel.End); got != "alpha" {
		t.Fatalf("long-press selected %q, want %q", got, "alpha")
	}
	if e.TouchEditing() || e.Focused() || e.ctxMenuOpen {
		t.Fatalf("browse long-press must stay in browse mode without context menu: touchEditing=%v focused=%v ctxMenu=%v",
			e.TouchEditing(), e.Focused(), e.ctxMenuOpen)
	}
	if _, ok := tt.Find("复制"); !ok {
		t.Fatal("expected 复制 button on mobile selectionBar")
	}
	if _, ok := tt.Find("全选"); !ok {
		t.Fatal("expected 全选 button on mobile selectionBar")
	}
	if _, ok := tt.Find("选区起点"); !ok {
		t.Fatal("expected touch-handle-start visible")
	}
	endHandleRect, ok := tt.Find("选区终点")
	if !ok {
		t.Fatal("expected touch-handle-end visible")
	}

	// 2. Dragging end teardrop handle expands selection without triggering page scroll.
	betaIdx := strings.Index(e.Text(), "gamma")
	rGamma, _, ok := e.BoundsForRange(ui.TextInputRange{Start: betaIdx + 4, End: betaIdx + 4})
	if !ok {
		t.Fatal("missing gamma bounds")
	}
	hx, hy := endHandleRect.X+endHandleRect.W/2, endHandleRect.Y+endHandleRect.H/2
	targetX := rGamma.X + 4
	scrollBefore := e.Scroll.Y
	tt.FingerDown(hx, hy)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove((hx+targetX)/2, hy+6)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(targetX, hy)
	tt.FingerUp(targetX, hy)
	tt.Frame()

	expanded := e.Selection().Range
	if expanded.End <= sel.End+4 {
		t.Fatalf("expected dragging end teardrop handle to expand selection: before=%+v after=%+v", sel, expanded)
	}
	if e.Scroll.Y != scrollBefore {
		t.Fatalf("dragging handle must not scroll page: before=%v after=%v", scrollBefore, e.Scroll.Y)
	}
	if e.TouchEditing() {
		t.Fatal("dragging handle in browse mode should not open IME")
	}

	// 3. Tapping 复制 copies selected text and dismisses selection.
	wantCopy := e.slice(expanded.Start, expanded.End)
	if err := tt.Click("复制"); err != nil {
		t.Fatalf("click 复制: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != wantCopy {
		t.Fatalf("clipboard = %q, want %q", got, wantCopy)
	}
	if e.Anchor != e.Caret {
		t.Fatalf("expected 复制 to collapse selection, got anchor=%d caret=%d", e.Anchor, e.Caret)
	}

	// 4. Edit mode long-press selects word without opening desktop context menu.
	e.EnterTouchEdit()
	tt.Frame()
	tt.FingerDown(px, py)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	tt.FingerUp(px, py)
	tt.Frame()

	if selEdit := e.Selection().Range; e.slice(selEdit.Start, selEdit.End) != "alpha" {
		t.Fatalf("edit mode long-press selected %q, want %q", e.slice(selEdit.Start, selEdit.End), "alpha")
	}
	if e.ctxMenuOpen {
		t.Fatal("edit mode long-press must not open context menu")
	}
	if _, ok := tt.Find("剪切"); !ok {
		t.Fatal("expected 剪切 button in editable mode")
	}

	// 5. ReadOnly mode long-press selects text and offers 复制/全选 without 剪切.
	e.ExitTouchEdit()
	e.ReadOnly = true
	e.SetSelection(0, 0)
	tt.Frame()
	tt.FingerDown(px, py)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	tt.FingerUp(px, py)
	tt.Frame()

	if selRO := e.Selection().Range; e.slice(selRO.Start, selRO.End) != "alpha" {
		t.Fatalf("read-only long-press selected %q, want %q", e.slice(selRO.Start, selRO.End), "alpha")
	}
	if _, ok := tt.Find("复制"); !ok {
		t.Fatal("expected 复制 button in read-only mobile selection")
	}
	if _, ok := tt.Find("剪切"); ok {
		t.Fatal("cut button must not appear in read-only mode")
	}
}
