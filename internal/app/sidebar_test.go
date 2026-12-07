package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func TestSidebarDoubleClickDoesNotRename(t *testing.T) {
	for _, name := range []string{"Journal", "Ideas"} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			for click := 1; click <= 2; click++ {
				if err := tt.Click(name); err != nil {
					t.Fatal(err)
				}
				if a.renaming != "" || tt.Focused("名称") {
					t.Fatalf("click %d started renaming %q", click, a.renaming)
				}
				if name == "Journal" {
					if sp.IsExpanded("Journal") != (click == 2) {
						t.Fatalf("click %d did not toggle the folder", click)
					}
				} else if a.doc == nil || a.doc.rel != "Journal/Ideas.md" {
					t.Fatalf("click %d did not open the document", click)
				}
			}
			// Renaming remains an explicit action in the row's menu.
			if err := tt.RightClick(name); err != nil {
				t.Fatal(err)
			}
			if err := tt.ChooseMenuItem("重命名…"); err != nil {
				t.Fatal(err)
			}
			if a.renaming == "" || !tt.Focused("名称") {
				t.Fatal("the context menu did not focus the rename field")
			}
		})
	}
}

func TestSidebarRenameTextContrastOnSelectedRow(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			a, tt := newTestApp(t)
			tt.SetDark(dark)
			if err := tt.Click("Ideas"); err != nil {
				t.Fatal(err)
			}
			// Ideas is now the active, highlighted row (Selected=true).
			if err := tt.RightClick("Ideas"); err != nil {
				t.Fatal(err)
			}
			if err := tt.ChooseMenuItem("重命名…"); err != nil {
				t.Fatal(err)
			}
			if a.renaming == "" {
				t.Fatal("expected Ideas to enter rename state")
			}
			// Hide blinking caret at phase=blink so only glyph ink is sampled on the left half.
			tt.Advance(600 * time.Millisecond)
			tt.Frame()

			field, ok := tt.Find("名称")
			if !ok || field.W < 40 || field.H < 16 {
				t.Fatalf("rename field bounds invalid: %+v, ok=%v", field, ok)
			}
			img := tt.Image()
			bounds := img.Bounds()
			scaleX := float32(bounds.Dx()) / 1200
			scaleY := float32(bounds.Dy()) / 760
			// Sample interior of the input box where "Ideas" glyphs sit (excluding border & caret).
			x0 := bounds.Min.X + int((field.X+5)*scaleX)
			x1 := bounds.Min.X + int((field.X+42)*scaleX)
			y0 := bounds.Min.Y + int((field.Y+4)*scaleY)
			y1 := bounds.Min.Y + int((field.Y+field.H-4)*scaleY)

			minLum, maxLum := 255.0, 0.0
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					r, g, b, _ := img.At(x, y).RGBA()
					lum := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 257.0
					if lum < minLum {
						minLum = lum
					}
					if lum > maxLum {
						maxLum = lum
					}
				}
			}
			// Before the fix, Selected(true) set TextColor(AccentText=#ffffff) on the row,
			// drawing white text on a ~#f4f4f5 surface (maxLum-minLum < 15).
			if maxLum-minLum < 90 {
				t.Fatalf("%s rename field lacks readable text contrast: minLum=%.1f maxLum=%.1f", mode, minLum, maxLum)
			}
		})
	}
}

func TestSidebarWidthAndPinning(t *testing.T) {
	a, tt := newTestApp(t)
	back, ok := tt.Find("后退")
	if !ok || back.X != 230 || a.sidebarHidden {
		t.Fatalf("default sidebar: back %+v, hidden %v", back, a.sidebarHidden)
	}
	tt.Click("收起侧边栏")
	tt.Advance(time.Second)
	folded, _ := tt.Find("文档路径")
	tt.Move(3, 400)
	if !a.peek {
		t.Fatal("edge hover did not start opening without another input")
	}
	// Cross into the panel before its opening animation has finished.
	tt.Move(180, 400)
	tt.Advance(time.Second)
	if !a.peek || !tt.HasText("Journal") {
		t.Fatal("moving ahead of the animation closed the panel")
	}
	floating, _ := tt.Find("文档路径")
	if floating != folded {
		t.Fatalf("peek moved the document: %+v -> %+v", folded, floating)
	}
	tt.Move(500, 400)
	tt.Advance(peekDelay / 2)
	tt.Move(180, 400)
	tt.Advance(peekDelay)
	if !a.peek {
		t.Fatal("briefly leaving the floating panel made it disappear")
	}
	if err := tt.Click("固定侧边栏"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Move(900, 400)
	tt.Advance(time.Second)
	if a.sidebarHidden || a.peek || !tt.HasText("Journal") {
		t.Fatal("pinned sidebar did not remain open")
	}
}

func TestSidebarPeekRenameAndModal(t *testing.T) {
	a, tt := newTestApp(t)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Key(ui.Cmd, ui.KeyBackslash)
	tt.Move(3, 400)
	if !a.peek || !tt.HasText("Journal") {
		t.Fatal("reduced-motion peek did not open immediately")
	}
	if err := tt.RightClick("Ideas"); err != nil {
		t.Fatal(err)
	}
	tt.Move(450, 400)
	tt.Advance(time.Second)
	if err := tt.ChooseMenuItem("重命名…"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !a.peek || !tt.Focused("名称") {
		t.Fatal("rename lost its floating sidebar or focus")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if a.peek || a.renaming != "" {
		t.Fatal("canceling rename did not release the sidebar")
	}
	tt.Key(ui.Cmd, ui.KeyP)
	tt.Move(3, 400)
	if a.peek || !a.palette.open {
		t.Fatal("edge hover opened a sidebar behind the command bar")
	}
}

func TestSpaceSwitchWhilePeeking(t *testing.T) {
	a, tt := newTestApp(t)
	a.state.Favorites = nil // a favorite would stay open across the switch
	first := a.state.ActiveSpace()
	work := a.state.Add("Work", t.TempDir())
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyBackslash)
	tt.Advance(time.Second)
	tt.Move(3, 400)
	tt.Advance(time.Second)
	if err := tt.Click("切换到 Work"); err != nil {
		t.Fatal(err)
	}
	if a.state.ActiveSpace() != work || a.doc != nil || !a.sidebarHidden || !a.peek {
		t.Fatal("space switch changed the peek mode or showed another space's document")
	}
	if err := tt.Click("切换到 Personal"); err != nil {
		t.Fatal(err)
	}
	if a.state.ActiveSpace() != first || a.doc.rel != "Welcome.md" || !a.peek {
		t.Fatal("switching back did not restore Personal in the floating sidebar")
	}
	tt.Move(900, 400)
	tt.Advance(time.Second)
	if a.peek || !a.sidebarHidden || tt.HasText("Journal") {
		t.Fatal("space switch pinned the floating sidebar")
	}
}

func TestSpaceBarOverflowAndKeyboard(t *testing.T) {
	a, tt := newTestApp(t)
	for i := 1; i < 12; i++ {
		a.state.Add(fmt.Sprintf("Space %d", i), t.TempDir())
	}
	tt.SetSize(640, 420)
	for _, label := range []string{"新建空间", "资料库"} {
		r, ok := tt.Find(label)
		if !ok || r.X < 0 || r.X+r.W > sidebarWidth {
			t.Fatalf("%s overflowed the sidebar: %+v", label, r)
		}
	}
	if err := tt.Click("切换到 Personal"); err != nil {
		t.Fatal(err)
	}
	// The active icon opens its picker. Dismissing it must return the
	// keyboard to the space bar, including its overflow navigation.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(0, ui.KeyEnd)
	tt.Key(0, ui.KeyEnter)
	if a.state.ActiveSpace().Name != "Space 11" || a.spaceScroll.X == 0 {
		t.Fatalf("keyboard could not reach the last space: %s, scroll %v", a.state.ActiveSpace().Name, a.spaceScroll.X)
	}
	tt.Key(ui.Cmd, ui.Key1)
	if a.state.ActiveSpace().Name != "Personal" || a.spaceScroll.X != 0 {
		t.Fatal("switching with a shortcut did not reveal the active space")
	}
}

func TestSpaceRestoresEditorAndTreeScroll(t *testing.T) {
	a, tt := newTestApp(t)
	first := a.state.ActiveSpace()
	work := a.state.Add("Work", t.TempDir())
	for i := 0; i < 35; i++ {
		if err := vault.Write(first.Root, fmt.Sprintf("Note %02d.md", i), "# Note\n"); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshTree()
	tt.Frame()
	tt.Scroll(120, 400, 0, 350)
	tt.Advance(time.Second)
	scrolled := a.session(first.ID).tree.Y
	if scrolled == 0 {
		t.Fatal("test did not scroll the file tree")
	}
	original := a.doc
	original.ed.ReplaceText(nil, "Saved ")
	original.ed.SetSelection(2, 5)
	tt.Key(ui.Cmd, ui.Key2)
	if a.state.ActiveSpace() != work || original.dirty() {
		t.Fatal("leaving the space did not save the edited document")
	}
	tt.Key(ui.Cmd, ui.Key1)
	anchor, caret := a.doc.ed.Positions()
	if a.doc != original || !a.doc.ed.CanUndo() || anchor != 2 || caret != 5 {
		t.Fatal("space switch discarded the editor's undo or selection")
	}
	if a.session(first.ID).tree.Y != scrolled {
		t.Fatal("space switch discarded the file tree's scroll position")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	source := a.doc.ed
	tt.Key(ui.Cmd, ui.Key2)
	tt.Key(ui.Cmd, ui.Key1)
	if !a.doc.source || a.doc.ed != source {
		t.Fatal("space switch discarded source mode")
	}
	tt.Key(ui.Cmd, ui.KeyBackslash)
	tt.Advance(time.Second)
	tt.Move(3, 400)
	tt.Advance(time.Second)
	if a.session(first.ID).tree.Y != scrolled {
		t.Fatal("floating sidebar discarded the file tree's scroll position")
	}
}

func TestSpaceRestoreUsesChangedFile(t *testing.T) {
	a, tt := newTestApp(t)
	a.state.Favorites = nil // a favorite would stay open across the switch
	first := a.state.ActiveSpace()
	a.state.Add("Work", t.TempDir())
	original := a.doc
	tt.Key(ui.Cmd, ui.Key2)
	changed := "# Changed externally\n"
	if err := vault.Write(first.Root, "Welcome.md", changed); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.Key1)
	if a.doc == original || a.doc.diskText != changed || a.doc.dirty() {
		t.Fatal("restored a stale editor over an externally changed file")
	}
	tt.Key(ui.Cmd, ui.Key2)
	if err := os.Remove(filepath.Join(first.Root, "Welcome.md")); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.Key1)
	if a.doc != nil || first.LastOpen != "" {
		t.Fatal("restored an externally deleted document")
	}
}

func TestSpaceKeepsCollapsedFolders(t *testing.T) {
	a, tt := newTestApp(t)
	first := a.state.ActiveSpace()
	a.state.Add("Work", t.TempDir())
	if err := tt.Click("Ideas"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Journal"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.Key2)
	tt.Key(ui.Cmd, ui.Key1)
	if a.doc.rel != "Journal/Ideas.md" || first.IsExpanded("Journal") {
		t.Fatal("restoring the last document changed the space's collapsed folders")
	}
}

func TestSpaceSwitchStopsOnSaveFailure(t *testing.T) {
	a, tt := newTestApp(t)
	first := a.state.ActiveSpace()
	a.state.Add("Work", t.TempDir())
	original, originalRoot, at := a.doc, first.Root, a.at
	original.ed.ReplaceText(nil, "Unsaved ")
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("blocks directory creation"), 0o600); err != nil {
		t.Fatal(err)
	}
	first.Root = filepath.Join(blocker, "space")
	tt.Key(ui.Cmd, ui.Key2)
	if a.state.ActiveSpace() != first || a.doc != original || !a.doc.dirty() || a.at != at || a.doc.saveErr == nil {
		t.Fatal("failed save discarded the document or changed the space")
	}
	first.Root = originalRoot
	tt.Key(ui.Cmd, ui.Key2)
	tt.Key(ui.Cmd, ui.Key1)
	if a.doc != original || a.doc.dirty() || a.doc.saveErr != nil {
		t.Fatal("retry did not save and restore the original editor")
	}
}

func TestSidebarHeaderNewAndDensitySetting(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	for i := 0; i < 30; i++ {
		if err := vault.Write(sp.Root, fmt.Sprintf("Doc %02d.md", i), "# Doc\n"); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshTree()
	tt.Frame()

	// The single dashed "+ 新建" row sits in the sidebar (sticky when overflowing),
	// and the space header no longer holds a duplicate "+" button.
	if _, ok := tt.Find("快速新建"); ok {
		t.Fatal("unexpected quick-new '+' button in space header")
	}
	if _, ok := tt.Find("空间菜单"); !ok {
		t.Fatal("space menu button missing")
	}
	addRect, ok := tt.Find("新建")
	if !ok || addRect.W <= 0 || addRect.H != 32 {
		t.Fatalf("sidebar 新建 row missing or unexpected size: %+v", addRect)
	}
	if err := tt.Click("新建"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.newModal.open {
		t.Fatal("clicking sidebar 新建 row did not open the new modal")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	rowHeightOf := func(name string) float32 {
		t.Helper()
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("row %q not found", name)
		}
		return r.H
	}
	if got := rowHeightOf("Journal"); got != 32 {
		t.Fatalf("default sidebar row height = %v, want 32", got)
	}

	// Switch sidebar row height in Settings -> Appearance.
	a.openSettings(tabAppearance)
	tt.Frame()
	scrollSettingsTo(t, tt, "紧凑")
	if err := tt.Click("紧凑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.prefs.SidebarDensity != "compact" || rowHeightOf("Journal") != 28 {
		t.Fatalf("compact density: pref=%q height=%v", a.prefs.SidebarDensity, rowHeightOf("Journal"))
	}
	scrollSettingsTo(t, tt, "舒适")
	if err := tt.Click("舒适"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.prefs.SidebarDensity != "comfortable" || rowHeightOf("Journal") != 40 {
		t.Fatalf("comfortable density: pref=%q height=%v", a.prefs.SidebarDensity, rowHeightOf("Journal"))
	}
	scrollSettingsTo(t, tt, "恢复默认外观")
	if err := tt.Click("恢复默认外观"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.prefs.SidebarDensity != "" || rowHeightOf("Journal") != 32 {
		t.Fatalf("reset appearance: pref=%q height=%v", a.prefs.SidebarDensity, rowHeightOf("Journal"))
	}
}

func TestSidebarNewDocStickyOnOverflow(t *testing.T) {
	a, tt := newTestApp(t)
	tt.SetSize(1200, 760)
	sp := a.state.ActiveSpace()
	tt.Frame()
	sess := a.session(sp.ID)
	if sess.stickyNewDoc {
		t.Fatalf("expected inline new-doc slot when list fits (MaxY=%v)", sess.tree.MaxY)
	}
	inlineRect, ok := tt.Find("新建")
	if !ok {
		t.Fatal("inline 新建 row missing")
	}
	journalRect, ok := tt.Find("Journal")
	if !ok {
		t.Fatal("Journal row missing")
	}
	if inlineRect.Y <= journalRect.Y {
		t.Fatalf("inline 新建 (%+v) should sit below Journal (%+v)", inlineRect, journalRect)
	}

	for i := 0; i < 35; i++ {
		name := fmt.Sprintf("Doc-%02d.md", i)
		if err := os.WriteFile(filepath.Join(sp.Root, name), []byte("# Note\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshTree()
	for range 4 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
	}

	if !sess.stickyNewDoc {
		t.Fatalf("expected stickyNewDoc=true when list overflows (MaxY=%v)", sess.tree.MaxY)
	}
	newRect1, ok := tt.Find("新建")
	if !ok {
		t.Fatal("sticky 新建 row missing")
	}
	sess.tree.Y = 200
	tt.Frame()
	if !sess.stickyNewDoc {
		t.Fatalf("stickyNewDoc oscillated off after scrolling (MaxY=%v)", sess.tree.MaxY)
	}
	newRect2, ok := tt.Find("新建")
	if !ok {
		t.Fatal("sticky 新建 row missing after scroll")
	}
	if newRect1.Y != newRect2.Y {
		t.Fatalf("sticky 新建 moved on scroll: before=%+v after=%+v", newRect1, newRect2)
	}
	if newRect2.Y+newRect2.H > 760 {
		t.Fatalf("sticky 新建 overflowed viewport: %+v", newRect2)
	}
}
