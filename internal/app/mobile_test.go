package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func newMobileTestApp(t testing.TB) (*App, *ui.Tester) {
	t.Helper()
	a, tt := newTestApp(t)
	a.mobileUI = true
	tt.SetTitleBar(ui.TitleBar{})
	tt.SetSize(390, 844)
	tt.SetInsets(44, 0, 28, 0)
	tt.Frame()
	return a, tt
}

func assertInsideRect(t testing.TB, name string, r ui.Rect, minX, minY, maxX, maxY float32) {
	t.Helper()
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("%s has empty bounds %+v", name, r)
	}
	if r.X < minX-0.5 || r.Y < minY-0.5 || r.X+r.W > maxX+0.5 || r.Y+r.H > maxY+0.5 {
		t.Fatalf("%s bounds %+v overflow safe box [%.1f, %.1f, %.1f, %.1f]", name, r, minX, minY, maxX, maxY)
	}
}

func TestMobileOS(t *testing.T) {
	cases := []struct {
		goos string
		want bool
	}{
		{goos: "android", want: true},
		{goos: "ios", want: true},
		{goos: "darwin", want: false},
		{goos: "linux", want: false},
		{goos: "windows", want: false},
	}
	for _, tc := range cases {
		if got := isMobileOS(tc.goos); got != tc.want {
			t.Errorf("isMobileOS(%q) = %v, want %v", tc.goos, got, tc.want)
		}
	}
}

func TestMobileFlushOnSuspend(t *testing.T) {
	a, tt := newTestApp(t)
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.ReplaceText(nil, "Mobile ")
	tt.Frame()
	if !a.doc.dirty() {
		t.Fatal("expected dirty document before suspend flush")
	}

	var nilApp *App
	nilApp.flushOnSuspend()
	a.flushOnSuspend()

	got, err := vault.Read(root(a), "Welcome.md")
	if err != nil {
		t.Fatalf("read after suspend flush: %v", err)
	}
	if a.doc.dirty() || !strings.Contains(got, "Mobile Welcome to ArcMD") {
		t.Fatalf("after flushOnSuspend: dirty=%v, content=%q", a.doc.dirty(), got)
	}
}

func TestMobileDrawerOverlayAndAutoClose(t *testing.T) {
	a, tt := newMobileTestApp(t)
	if err := vault.Write(root(a), "Note2.md", "# Note Two\n\nMobile drawer body\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	tt.Frame()

	if !a.isCompactMobile(a.winW) || !a.folded() {
		t.Fatalf("expected compact mobile folded state, compact=%v folded=%v", a.isCompactMobile(a.winW), a.folded())
	}
	// Edge hover does not trigger desktop peek sidebar on phones.
	tt.Move(2, 200)
	tt.Frame()
	if a.peek {
		t.Fatal("peekSidebar should be disabled on mobile viewport")
	}

	// Tap sidebar toggle to open mobile overlay drawer without squishing document margins.
	if err := tt.Click("展开侧边栏"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if !a.narrowShown {
		t.Fatal("expected mobile drawer open")
	}
	if pad := a.doc.ed.Padding(); pad != 24 {
		t.Fatalf("phone editor left padding = %v, want 24", pad)
	}
	if _, ok := tt.Find("空间菜单"); !ok {
		t.Fatal("expected space menu button available in mobile drawer without hover")
	}

	// Opening a document inside the mobile drawer opens it and auto-closes the drawer.
	if err := tt.Click("Note2"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if a.doc == nil || a.doc.rel != "Note2.md" {
		t.Fatalf("expected Note2.md opened, got %v", a.doc)
	}
	if a.narrowShown {
		t.Fatal("expected mobile drawer to auto-close after selecting document")
	}
}

func TestMobileCompactToolbarAddressAndMoreMenu(t *testing.T) {
	a, tt := newMobileTestApp(t)
	if _, ok := tt.Find("前进"); ok {
		t.Fatal("expected forward button omitted on compact phone toolbar")
	}
	if _, ok := tt.Find("空间书桌"); ok {
		t.Fatal("expected space-home button moved off compact phone toolbar")
	}
	if !tt.HasText("Welcome.md") {
		t.Fatalf("expected filename in mobile address pill, texts=%q", tt.Texts())
	}
	if tt.HasText("Personal /") {
		t.Fatalf("expected space prefix hidden in compact mobile address pill, texts=%q", tt.Texts())
	}

	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.moreMenuOpen || !tt.HasText("空间书桌") || !tt.HasText("只读模式") {
		t.Fatalf("expected compact phone actions in moreMenu, open=%v texts=%q", a.moreMenuOpen, tt.Texts())
	}
	r, ok := tt.Find("只读模式")
	if !ok {
		t.Fatal("只读模式 item missing")
	}
	assertInsideRect(t, "mobile moreMenu item", r, 0, 0, 390, 844)
	if err := tt.Click("只读模式"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.doc.ed.ReadOnly {
		t.Fatal("expected 只读模式 item to toggle ReadOnly")
	}
}

func TestMobileSafeAreaModalsLibraryAndQAOverlay(t *testing.T) {
	a, tt := newMobileTestApp(t)

	// Settings adapts to 390dp width with top tabs and stays within SafeArea (top=44, bottom=28).
	a.openSettings(tabGeneral)
	tt.Frame()
	if r, ok := tt.Find("快捷键"); !ok {
		t.Fatal("expected settings tab 快捷键 visible")
	} else {
		assertInsideRect(t, "settings tab 快捷键", r, 0, 44, 390, 844-28)
	}
	if err := tt.Click("快捷键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("命令栏") {
		t.Fatal("expected settings tab click to switch to shortcuts")
	}
	a.settingsOpen = false
	tt.Frame()

	// Library opens cleanly within phone drawer width instead of overflowing 417dp rail+list.
	a.openLibrary(libSpaces)
	tt.Advance(250 * time.Millisecond)
	if lw := a.libraryWidth(390); lw >= 390 {
		t.Fatalf("libraryWidth(390) = %v, want < 390", lw)
	}
	if err := tt.Click("插件"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.library.page != libPlugins {
		t.Fatalf("library.page = %v, want libPlugins", a.library.page)
	}
	if err := tt.Click("退出资料库"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if a.library.open {
		t.Fatal("expected library closed")
	}

	// QA assistant opens in mobile overlay sheet inside SafeArea without shrinking doc card.
	if err := tt.Click("问答"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if !a.qa.open || a.qa.shown != 0 {
		t.Fatalf("expected QA mobile overlay open without docking (open=%v shown=%v)", a.qa.open, a.qa.shown)
	}
	r, ok := tt.Find("关闭助手")
	if !ok {
		t.Fatal("expected 关闭助手 in QA mobile overlay")
	}
	assertInsideRect(t, "qa close button", r, 0, 44, 390, 844-28)

	// QA history drawer opens inside the mobile overlay and dismisses before the QA overlay on KeyBack.
	if err := tt.Click("历史对话"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if !a.qa.historyOpen {
		t.Fatal("expected QA history drawer to open inside mobile overlay")
	}
	tt.Key(0, ui.KeyBack)
	tt.Advance(250 * time.Millisecond)
	if a.qa.historyOpen || !a.qa.open {
		t.Fatalf("first KeyBack should close history drawer only: historyOpen=%v qa.open=%v", a.qa.historyOpen, a.qa.open)
	}
	tt.Key(0, ui.KeyBack)
	tt.Advance(250 * time.Millisecond)
	if a.qa.open {
		t.Fatal("second KeyBack should close QA mobile overlay")
	}

	// Web clip modal fits within phone SafeArea and blocks underlying mobileBackTarget.
	a.openWebClipModal("", "")
	tt.Frame()
	if r, ok := tt.Find("导入"); !ok {
		t.Fatal("expected 导入 button in webClipModal")
	} else {
		assertInsideRect(t, "webClipModal submit", r, 0, 44, 390, 844-28)
	}
	if useEsc, useBack := a.mobileBackTarget(); useEsc || useBack {
		t.Fatalf("expected webClipModal to block mobileBackTarget, got (%v, %v)", useEsc, useBack)
	}
	a.closeWebClipModal()
	tt.Frame()
}

func TestMobileKeyBackNavigation(t *testing.T) {
	a, tt := newMobileTestApp(t)
	if err := vault.Write(root(a), "Second.md", "# Second\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Second.md")
	tt.Frame()

	initialSpace := a.state.ActiveSpace().ID

	// 1. KeyBack closes open mobile drawer instead of switching spaces.
	a.narrowShown = true
	tt.Frame()
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.narrowShown || a.state.ActiveSpace().ID != initialSpace {
		t.Fatalf("KeyBack drawer close failed: narrowShown=%v space=%q", a.narrowShown, a.state.ActiveSpace().ID)
	}

	// 2. KeyBack closes QA overlay instead of switching spaces.
	a.qa.open = true
	tt.Frame()
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.qa.open || a.state.ActiveSpace().ID != initialSpace {
		t.Fatalf("KeyBack QA close failed: qa=%v space=%q", a.qa.open, a.state.ActiveSpace().ID)
	}

	// 3. KeyBack navigates document history back instead of switching spaces.
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.doc == nil || a.doc.rel != "Welcome.md" || a.state.ActiveSpace().ID != initialSpace {
		t.Fatalf("KeyBack history navigation failed: doc=%v space=%q", a.doc, a.state.ActiveSpace().ID)
	}
}

func TestMobilePerformanceGuardsAndTouchEditWorkflow(t *testing.T) {
	a, tt := newMobileTestApp(t)

	// 1. Mobile performance guards: pet disabled, realtime glass blur disabled, background grain disabled.
	if a.petEnabled() {
		t.Fatal("expected petEnabled() == false on mobile UI")
	}
	if a.useGlassBlur() {
		t.Fatal("expected useGlassBlur() == false on mobile UI")
	}
	if a.look.Noise != 0 || a.paperLook.Noise != 0 {
		t.Fatalf("expected mobile background noise disabled, got look=%v paper=%v", a.look.Noise, a.paperLook.Noise)
	}

	// 2. Opening an existing document starts in browse mode (no soft keyboard popup).
	if a.doc == nil || a.doc.ed == nil {
		t.Fatal("expected active Welcome.md document")
	}
	if a.doc.ed.TouchEditing() || a.doc.ed.Focused() {
		t.Fatalf("expected opened doc to start in browse mode: touchEditing=%v focused=%v",
			a.doc.ed.TouchEditing(), a.doc.ed.Focused())
	}

	// 3. Toolbar Edit button enters TouchEditing and flips to Done; KeyBack exits TouchEditing without navigating.
	if err := tt.Click("编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.doc.ed.TouchEditing() || !a.doc.ed.Focused() {
		t.Fatalf("expected toolbar Edit button to enter TouchEditing and focus editor: touchEditing=%v focused=%v",
			a.doc.ed.TouchEditing(), a.doc.ed.Focused())
	}
	if _, ok := tt.Find("完成"); !ok {
		t.Fatal("expected toolbar Done button while TouchEditing")
	}

	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.doc.ed.TouchEditing() || a.doc.ed.Focused() || a.doc.rel != "Welcome.md" {
		t.Fatalf("expected KeyBack to exit TouchEditing without leaving Welcome.md: touchEditing=%v focused=%v rel=%q",
			a.doc.ed.TouchEditing(), a.doc.ed.Focused(), a.doc.rel)
	}

	// 4. Toolbar Done button also exits TouchEditing cleanly.
	if err := tt.Click("编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("完成"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.doc.ed.TouchEditing() || a.doc.ed.Focused() {
		t.Fatalf("expected toolbar Done button to exit TouchEditing: touchEditing=%v focused=%v",
			a.doc.ed.TouchEditing(), a.doc.ed.Focused())
	}

	// 5. Creating a new document on mobile enters TouchEditing automatically for immediate typing.
	a.newDoc("")
	tt.Frame()
	if a.doc == nil || a.doc.ed == nil || !a.doc.ed.TouchEditing() {
		t.Fatalf("expected newDoc on mobile to enter TouchEditing immediately: doc=%v", a.doc)
	}
}

func TestMobileAndroidEdgeBackSequence(t *testing.T) {
	a, tt := newMobileTestApp(t)
	if err := vault.Write(root(a), "Second.md", "# Second\n\nBody paragraph"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Second.md")
	tt.Frame()

	// Simulate MyGo mobile surface.back() + tellBack():
	// MyGo sends KeyEscape first and stops if anything consumes KeyEscape;
	// only if KeyEscape is unhandled does MyGo send KeyBack;
	// if neither KeyEscape nor KeyBack is registered, SetBackAvailable is false.
	androidEdgeBack := func() bool {
		useEsc, useBack := a.mobileBackTarget()
		if !useEsc && !useBack {
			return false
		}
		if useEsc {
			tt.Key(0, ui.KeyEscape)
		} else {
			tt.Key(0, ui.KeyBack)
		}
		tt.Frame()
		return true
	}

	// 1. Open drawer -> edge back closes drawer, stays in Second.md.
	a.narrowShown = true
	tt.Frame()
	if !androidEdgeBack() || a.narrowShown || a.doc == nil || a.doc.rel != "Second.md" {
		t.Fatalf("edge back should close drawer: narrowShown=%v doc=%v", a.narrowShown, a.doc)
	}

	// 2. Open QA -> edge back closes QA, stays in Second.md.
	a.qa.open = true
	tt.Frame()
	if !androidEdgeBack() || a.qa.open || a.doc == nil || a.doc.rel != "Second.md" {
		t.Fatalf("edge back should close QA: qa=%v doc=%v", a.qa.open, a.doc)
	}

	// 3. TouchEditing -> edge back exits TouchEditing, stays in Second.md.
	a.doc.ed.EnterTouchEdit()
	tt.Frame()
	if !a.doc.ed.TouchEditing() {
		t.Fatal("expected TouchEditing active before edge back")
	}
	if !androidEdgeBack() || a.doc.ed.TouchEditing() || a.doc.rel != "Second.md" {
		t.Fatalf("edge back should exit TouchEditing: touchEditing=%v doc=%v", a.doc.ed.TouchEditing(), a.doc)
	}

	// 4. Browse mode with history -> must register ONLY KeyBack (not KeyEscape) and go back to Welcome.md.
	if useEsc, useBack := a.mobileBackTarget(); useEsc || !useBack {
		t.Fatalf("expected browse mode with history to use (esc=false, back=true), got (%v, %v)", useEsc, useBack)
	}
	if !androidEdgeBack() || a.doc == nil || a.doc.rel != "Welcome.md" {
		t.Fatalf("edge back should navigate back to Welcome.md: doc=%v", a.doc)
	}

	// 5. Browse mode at start of history -> registers ONLY KeyBack and returns to Space Desk (doc == nil).
	if a.canGo(-1) {
		t.Fatal("expected no prior history at Welcome.md")
	}
	if useEsc, useBack := a.mobileBackTarget(); useEsc || !useBack {
		t.Fatalf("expected root doc to use (esc=false, back=true), got (%v, %v)", useEsc, useBack)
	}
	if !androidEdgeBack() || a.doc != nil {
		t.Fatalf("edge back from root doc should return to Space Desk (doc == nil), got %v", a.doc)
	}

	// 6. On Space Desk with no overlays open -> registers neither key so Android exits to launcher.
	if useEsc, useBack := a.mobileBackTarget(); useEsc || useBack {
		t.Fatalf("expected Space Desk root to register neither key, got (%v, %v)", useEsc, useBack)
	}
	if androidEdgeBack() {
		t.Fatal("expected edge back on Space Desk root to yield to system launcher")
	}
}
