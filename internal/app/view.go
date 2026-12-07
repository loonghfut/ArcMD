package app

import (
	"fmt"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	// sidebarWidth matches the reference Zen profile's 230 CSS-pixel sidebar.
	sidebarWidth = 230
	// slide is how long the sidebar takes to fold and unfold.
	slide = 240 * time.Millisecond
	// peekDelay lets the pointer cross the floating panel's small outer gap.
	peekDelay = 160 * time.Millisecond
)

// Content returns the window's content: the view of the app.
func (a *App) Content() *ui.Content { return ui.View(a.View) }

// View builds the window from the state, every frame.
func (a *App) View(c *ui.Context) {
	a.services = c.Services()
	a.now, a.reduceMotion = c.Now(), c.Preferences().ReduceMotion
	a.applyPendingDatabasePeekMode()
	winW, _ := c.Size()
	if winW > 0 {
		a.winW = winW
		a.narrowTick(winW)
	}
	a.splitResizing = false
	a.qa.resizing = false
	a.carried, a.carrying = a.carrying, nil
	if a.carrying == nil && a.carried == nil && a.picksSpace != "" {
		if active := a.state.ActiveSpace(); active == nil || a.picksSpace != active.ID {
			a.clearPicks("")
		}
	}
	a.syncOpen()
	a.overClosed, a.overClose = a.overClose, place{}
	a.fileDrop.over = false
	a.fileDrop.targetKind = fileDropNone
	a.fileDrop.targetDir = ""
	a.fileDrop.targetName = ""
	clear(a.tour.marks)
	a.shortcuts(c)
	// Finish swipe and spring state before deriving the chrome and paper,
	// so even the landing frame uses one consistent space and position.
	a.pagerTick(c)
	a.tourTheme()
	sp := a.state.ActiveSpace()
	base := c.Theme()
	a.docTheme = base
	th := space.ThemeOf(sp)
	if f := &a.spaceForm; f.open && (f.id == "" || sp != nil && f.id == sp.ID) {
		f.syncTimeGradient()
		th = f.theme // the space being made or edited shows its look at once
	}
	sunNow := today()
	a.paperLook = lookOfAt(th, base.Dark, sunNow)
	a.look = a.paperLook
	a.paperDark = a.paperLook.Dark
	if th.IsTimeGradient() {
		a.paperDark = space.SunPaperDark(sunNow)
		c.After(time.Minute - time.Duration(sunNow.Second())*time.Second)
	}
	if !a.spaceForm.open && a.pager.moving() {
		// Paging, the window's tint is the two spaces either side mixed.
		pos := a.pagerShown(c.Now())
		last := float64(len(a.state.Spaces) - 1)
		pos = min(max(pos, 0), last)
		lo := int(pos)
		hi := min(lo+1, int(last))
		x := lookOfAt(space.ThemeOf(a.state.Spaces[lo]), base.Dark, sunNow)
		y := lookOfAt(space.ThemeOf(a.state.Spaces[hi]), base.Dark, sunNow)
		a.look = mixLooks(x, y, float32(pos-float64(lo)))
	}
	if isMobileOS(runtime.GOOS) || a.mobileUI {
		a.look.Noise = 0
		a.paperLook.Noise = 0
	}
	t := spaceTheme(base, a.look)
	c.SetTheme(t)
	c.SetMenuPresentation(ui.PopoverMenus)
	dbview.SetMenuAccent(accentFill(a.look))
	a.syncTree()
	a.syncWatches()
	post := a.asyncPost()
	visibleDocs := make(map[*document]bool, 4)
	for _, vd := range a.visibleDocuments() {
		visibleDocs[vd] = true
	}
	for _, d := range a.residentDocuments() {
		a.withDocument(d, func() {
			if a.autosaveEnabled() {
				d.autosaveWith(c, post)
			} else {
				d.pollAsyncSave()
			}
			a.syncSavedSearch(d)
			a.followTitle()
			a.syncExcerpts(a.doc)
		})
		if !visibleDocs[d] {
			d.evictBackgroundImages()
		} else if a.win != nil {
			d.releaseShownImagePixels(c.Now())
		}
		if d.justSaved {
			d.justSaved = false
			if d.space != nil {
				a.onDocumentSaved(d.space.ID)
				if !d.isDatabase() {
					a.refreshOpenDatabases(d.space.ID)
				}
			}
		}
	}
	a.pluginSyncTick(c)
	a.styleConfigTick(c)
	for _, n := range a.notices {
		c.Toast(n)
	}
	a.notices = a.notices[:0]
	for _, n := range a.deferredNotices {
		c.Toast(fmt.Sprintf(i18n.T(n.format), n.args...))
	}
	a.deferredNotices = a.deferredNotices[:0]
	for _, u := range a.undos {
		c.AddToast(u)
	}
	a.undos = a.undos[:0]
	a.updateTick(c)
	a.updateToastTick()

	frame := ui.Row(c).Fill().AlignItems(ui.Stretch)
	vibrant := c.Vibrancy()
	if vibrant {
		c.Root().Background(ui.Transparent)
	}
	look := a.look
	frame.Draw(func(p *ui.Painter, r ui.Rect) { look.paint(p, r, 0, vibrant) })
	if sp != nil && !a.modalBlocksSidebarKeys() {
		if frame.FileDragOver() {
			a.setFileDropOver(fileDropWindow, "", sp.Name)
		}
		if files := frame.DroppedFiles(); len(files) > 0 {
			a.importDroppedFiles(sp, "", files)
		}
	}
	mobileDrawer := a.isCompactMobile(winW)
	var docked float32
	frame.Children(func() {
		if a.focus {
			a.dockSliding = false
			a.focusView(c)
			return
		}
		// The docked sidebar slides as it folds: its column narrows while
		// what is in it keeps its width, cut by the column. On phones the
		// sidebar and library open in an overlay drawer instead of docking.
		dock := ui.Column(c.Key("dock")).Shrink(0).Clip()
		if mobileDrawer {
			a.dockSliding = false
			dock.Width(0).Hidden(true)
		} else {
			target := float32(sidebarWidth)
			if a.folded() {
				target = 0
			}
			inner := float32(sidebarWidth)
			if a.library.open {
				// The library takes over the sidebar, widened for its rail,
				// shown even when the sidebar is folded away.
				inner = a.libraryWidth(winW)
				target = inner
			}
			docked = dock.Animate("width", target, slide)
			a.dockSliding = docked != target
			dock.Width(docked).Hidden(docked < 0.5).Children(func() {
				if docked < 0.5 {
					return
				}
				if a.library.open {
					a.libraryView(c, inner)
					return
				}
				side := ui.Column(c.Key("side")).Width(sidebarWidth).Grow(1)
				// Back from the library, the spaces fade in again, as Arc's.
				pose := ui.Pose{}
				if a.library.frames == 0 {
					pose.Fade = 1
				}
				side.AnimatePose(pose, ui.Animation{Duration: librarySlideIn, Ease: ui.EaseOut})
				if a.library.frames++; a.library.frames == 1 {
					c.AnimationFrame()
				}
				side.Children(func() { a.sidebar(c, false) })
			})
		}
		a.main(c, docked)
	})
	a.mainWindowButtons(c)
	if a.folded() && docked < 0.5 && !a.library.open && !a.focus && !mobileDrawer && !isMobileOS(runtime.GOOS) {
		a.peekSidebar(c)
	} else {
		a.peek = false
		a.peekLeave = time.Time{}
	}
	a.mobileDrawerView(c)
	a.petView(c)
	a.dragOverlayView(c)
	a.fileDropOverlayView(c)
	a.previewView(c)
	a.paletteView(c)
	a.newModalView(c)
	a.webClipModalView(c)
	a.updateToast(c)
	a.settingsView(c)
	a.customToolbarView(c)
	a.replaceView(c)
	a.tagRenameView(c)
	a.versionsView(c)
	a.attachmentCleanupView(c)
	a.assetsDirNameView(c)
	a.updateWindowView(c)
	a.communityGroupView(c)
	a.sponsorView(c)
	a.pdfExportView(c)
	a.imageExportView(c)
	a.docxExportView(c)
	a.pluginSettingsView(c)
	a.pluginInstallConfirmView(c)
	a.pluginMarkdownView(c)
	a.gitChangesView(c)
	a.mergeView(c)
	a.unsavedPromptView(c)
	a.qaHistoryDeleteModal(c)
	a.databasePeekModal(c)
	a.tourView(c)
	a.handleMobileBack(c)
	if a.captureSplits() {
		a.saveState()
	}
	a.clearStartupGuard()
}

// shortcuts handles the window's keys.
func (a *App) shortcuts(c *ui.Context) {
	if a.recording != "" || a.tour.open {
		return // the settings take the next key, the tour its own
	}
	if a.qa.open && a.qa.historyOpen && a.qa.historyDeleteID == "" && !a.modalOrOverlayBlocksEsc() && c.Shortcut(0, ui.KeyEscape) {
		if a.qa.historySearchOpen {
			a.qa.historySearchOpen = false
			a.qa.historyQuery = ""
		} else {
			a.closeQAHistory()
		}
		return
	}
	if len(a.picks) > 0 && !a.modalOrOverlayBlocksEsc() && c.Shortcut(0, ui.KeyEscape) {
		a.clearPicks("")
		return
	}
	switch {
	case a.pressed(c, "palette"):
		a.openPalette()
	case a.pressed(c, "split-add"):
		a.addSplitPane()
	case a.pressed(c, "split-close"):
		if a.split != nil {
			a.closePane(a.split.active)
		}
	case a.pressed(c, "split-next"):
		a.cyclePane()
	case a.pressed(c, "new-doc"):
		a.newDoc(a.currentDir())
	case a.pressed(c, "new-board"):
		a.newWhiteboard(a.currentDir())
	case a.pressed(c, "new-database"):
		a.newDatabase(a.currentDir())
	case a.pressed(c, "new-folder"):
		a.newFolder(a.currentDir())
	case a.pressed(c, "daily"):
		a.openDaily()
	case a.pressed(c, "replace-all"):
		a.openReplaceAll()
	case a.pressed(c, "sidebar"):
		a.toggleSidebar()
	case a.pressed(c, "focus"):
		a.toggleFocus()
	case a.pressed(c, "source"):
		a.toggleSource()
	case a.pressed(c, "back"):
		a.goHistory(-1)
	case a.pressed(c, "forward"):
		a.goHistory(1)
	case a.pressed(c, "prev-space"):
		a.stepSpace(-1)
	case !isMobileOS(runtime.GOOS) && !a.isCompactMobile(a.winW) && c.Shortcut(0, ui.KeyBack):
		a.stepSpace(-1)
	case a.pressed(c, "next-space"), c.Shortcut(0, ui.KeyForward):
		a.stepSpace(1)
	case a.pressed(c, "reload"):
		a.reload()
	case a.pressed(c, "save"):
		a.saveNow()
	case a.pressed(c, "settings"):
		a.openSettings(tabGeneral)
	case a.pressed(c, "overview"):
		a.toggleOverview()
	case a.pressed(c, "space-home"):
		a.openSpaceHome()
	case a.pressed(c, "library"):
		a.toggleLibrary()
	case a.pressed(c, "outline"):
		a.toggleOutline()
	case a.pressed(c, "mindmap"):
		a.toggleActiveDocumentMap()
	case a.pressed(c, "minimap"):
		a.toggleMinimap()
	case a.pressed(c, "full-width"):
		a.toggleFullWidth()
	case !a.overlayBlocksZoom() && (a.updates.whatsNewOpen || a.canZoomPage(a.doc)) && a.pressed(c, "zoom-in"):
		a.stepPageZoom(1)
	case !a.overlayBlocksZoom() && (a.updates.whatsNewOpen || a.canZoomPage(a.doc)) && a.pressed(c, "zoom-out"):
		a.stepPageZoom(-1)
	case !a.overlayBlocksZoom() && (a.updates.whatsNewOpen || a.canZoomPage(a.doc)) && a.pressed(c, "zoom-reset"):
		a.resetPageZoom()
	case a.pressed(c, "bookmark"):
		a.toggleBookmarkAtCaret()
	case a.pressed(c, "bookmarks"):
		a.openBookmarks()
	case a.pressed(c, "prev-bookmark"):
		a.stepBookmark(-1)
	case a.pressed(c, "next-bookmark"):
		a.stepBookmark(1)
	case a.pressed(c, "history"):
		a.openVersions()
	case a.pressed(c, "ask"):
		a.toggleQA()
	case a.pressed(c, "export-pdf"):
		a.exportPDF()
	}
	keys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
	for i, k := range keys {
		if i < splitLimit && c.Shortcut(ui.Ctrl|ui.Shift, k) {
			a.focusPane(i, true)
		}
		if (!a.isComboBound(combo(ui.Cmd, k)) && c.Shortcut(ui.Cmd, k)) ||
			(ui.Cmd != ui.Ctrl && !a.isComboBound(combo(ui.Ctrl, k)) && c.Shortcut(ui.Ctrl, k)) {
			a.switchSpaceAt(i)
		}
	}
}

// currentDir is the folder new documents go in: the open document's.
func (a *App) currentDir() string {
	if a.doc == nil || a.doc.space != a.state.ActiveSpace() {
		return ""
	}
	if dir := path.Dir(a.doc.rel); dir != "." {
		return dir
	}
	return ""
}

// peekSidebar shows the folded sidebar over the content while the pointer
// is at the window's left edge or over it, as Arc does.
func (a *App) peekSidebar(c *ui.Context) {
	t := c.Theme()
	x, _, inside := c.Root().PointerPosition()
	// Test the final panel area, so moving into it during the slide does
	// not close it before the animated panel reaches the pointer.
	over := inside && (x < 8 || a.peek && x < sidebarWidth+12)
	switch {
	case a.palette.open || a.settingsOpen:
		a.peek = false
		a.peekLeave = time.Time{}
	case over || a.renaming != "":
		a.peek = true
		a.peekLeave = time.Time{}
	case a.peek:
		if a.peekLeave.IsZero() {
			a.peekLeave = c.Now().Add(peekDelay)
		}
		if wait := a.peekLeave.Sub(c.Now()); wait > 0 {
			c.After(wait)
		} else {
			a.peek = false
			a.peekLeave = time.Time{}
		}
	}
	look := a.look
	ui.Overlay(c, func() {
		_, h := c.Size()
		panel := ui.Column(c.Key("peek")).Absolute().Left(6).Top(6).Width(sidebarWidth).Height(h-12).
			Radius(12).Background(a.look.opaqueTop()).Border(1, t.Border.Alpha(0.5)).
			Draw(func(p *ui.Painter, r ui.Rect) { look.paint(p, r, 12, false) }).
			Shadow(0, 10, 32, 0, black.Alpha(0.28)).Clip()
		target := float32(0)
		if a.peek {
			target = 1
		}
		v := panel.Animate("in", target, 150*time.Millisecond)
		panel.Translate(-(sidebarWidth+24)*(1-v), 0).Hidden(v < 0.01 && !a.peek)
		panel.Children(func() { a.sidebar(c, true) })
	})
}

func (a *App) mobileDrawerView(c *ui.Context) {
	if !a.isCompactMobile(a.winW) {
		return
	}
	winW, winH := c.Size()
	top, right, bottom, left := c.SafeArea()
	usableW := max(220, winW-left-right)
	usableH := max(240, winH-top-bottom)
	open := !a.focus && (a.narrowShown || a.library.open)
	ui.Overlay(c, func() {
		root := ui.Box(c.Key("mobile-drawer")).Fill().PassThrough()
		v := root.Animate("in", b2f(open), 200*time.Millisecond)
		if !open && v < 0.01 {
			root.Hidden(true)
			return
		}
		scrim := ui.Box(c.Key("mobile-drawer-scrim")).Fill().
			Background(modalScrim(c.Theme().Dark).Alpha(v))
		if !open {
			scrim.PassThrough()
		} else if scrim.Clicked() {
			a.finishSpaceEdit()
			a.closeLibrary()
			a.narrowShown = false
		}
		panelW := min(float32(sidebarWidth), max(220, usableW-24))
		if a.library.open {
			panelW = min(usableW-8, a.libraryWidth(usableW))
		}
		look := a.look
		panel := ui.Column(c.Key("mobile-drawer-panel")).Absolute().
			Left(left+6).Top(top+6).Width(panelW).Height(max(200, usableH-12)).
			Radius(14).Background(look.opaqueTop()).
			Border(1, c.Theme().Border.Alpha(0.5)).
			Draw(func(p *ui.Painter, r ui.Rect) { look.paint(p, r, 14, false) }).
			Shadow(0, 12, 36, 0, black.Alpha(0.32*v)).
			Translate(-(panelW+left+18)*(1-v), 0).Clip()
		panel.Children(func() {
			if a.library.open {
				a.libraryView(c, panelW)
				return
			}
			a.sidebar(c, true)
		})
	})
}

func (a *App) hasTopOverlayOrModal() bool {
	return a.palette.open || a.newModal.open || a.webClipModal.open || a.settingsOpen || a.toolbarModal.open ||
		a.replace.open || a.tagRename.open || a.versions.open || a.cleanupModal.open || a.assetsNameModal.open ||
		a.updates.window || a.updates.communityOpen || a.updates.sponsorOpen ||
		a.pdfExport != nil || a.imgExport != nil || a.docxExport != nil ||
		a.pluginModalOpen() || a.gitChanges.open || (a.mergeUI.open && a.mergeUI.session != nil) ||
		a.unsaved.open || a.qa.historyDeleteID != "" || a.tour.open || (a.dbPeek.open && a.dbPeek.mode == dbview.OpenCenterPeek) ||
		a.mainDocHasFullscreenModal() || (a.preview.shown != nil && !a.preview.closing) ||
		a.home.morphOpen() || a.spaceForm.open || a.renaming != ""
}

func (a *App) mobileBackTarget() (useEscape, useBack bool) {
	if a.recording != "" || a.tour.open || (!isMobileOS(runtime.GOOS) && !a.isCompactMobile(a.winW)) {
		return false, false
	}
	if a.hasTopOverlayOrModal() {
		return false, false
	}
	if a.isMobileDrawerMode() && (a.library.open || a.narrowShown) {
		return true, true
	}
	if a.focus || a.qa.open {
		return true, true
	}
	if a.doc != nil && a.doc.ed != nil && (a.doc.ed.TouchEditing() || a.doc.ed.Anchor != a.doc.ed.Caret) {
		return true, true
	}
	if a.updates.whatsNewOpen {
		return false, true
	}
	if a.doc != nil && a.canGo(-1) {
		return false, true
	}
	if sp := a.state.ActiveSpace(); a.doc != nil && sp != nil && !sp.IsExternal() {
		return false, true
	}
	return false, false
}

func (a *App) handleMobileBack(c *ui.Context) {
	useEsc, useBack := a.mobileBackTarget()
	if !useEsc && !useBack {
		return
	}
	esc := useEsc && c.Shortcut(0, ui.KeyEscape)
	back := useBack && c.Shortcut(0, ui.KeyBack)
	if !esc && !back {
		return
	}
	switch {
	case a.isMobileDrawerMode() && a.library.open:
		a.closeLibrary()
	case a.isMobileDrawerMode() && a.narrowShown:
		a.narrowShown = false
	case a.focus:
		a.focus = false
	case a.qa.open && a.qa.historyOpen:
		if a.qa.historySearchOpen {
			a.qa.historySearchOpen = false
			a.qa.historyQuery = ""
		} else {
			a.closeQAHistory()
		}
	case a.qa.open:
		a.qa.open = false
	case a.doc != nil && a.doc.ed != nil && a.doc.ed.Anchor != a.doc.ed.Caret:
		a.doc.ed.SetSelection(a.doc.ed.Caret, a.doc.ed.Caret)
	case a.doc != nil && a.doc.ed != nil && a.doc.ed.TouchEditing():
		a.doc.ed.ExitTouchEdit()
	case back && a.updates.whatsNewOpen:
		a.closeWhatsNew()
	case back && a.doc != nil && a.canGo(-1):
		a.goHistory(-1)
	case back && a.doc != nil:
		a.openSpaceHome()
	}
}

// main is the toolbar over the card holding the open document.
func (a *App) main(c *ui.Context, docked float32) {
	t := c.Theme()
	w, _ := c.Size()
	_, safeR, _, safeL := c.SafeArea()
	availW := max(0, w-safeL-safeR)
	mobileDrawer := a.isCompactMobile(w)
	captionWidth := a.captionWidth()
	dockTarget := float32(sidebarWidth)
	if a.folded() || mobileDrawer {
		dockTarget = 0
	}
	if a.library.open && !mobileDrawer {
		dockTarget = a.libraryWidth(w)
	}
	main := ui.Row(c.Key("main")).Grow(1).MinWidth(0).AlignItems(ui.Stretch)
	qaVisible := a.qa.open && a.state.ActiveSpace() != nil && (!a.spaceForm.open || a.spaceForm.id != "")
	if !qaVisible {
		a.qa.dragging = false
		a.qa.dragDist = 0
	}
	openTarget := float32(0)
	if qaVisible && !mobileDrawer {
		openTarget = 1
	}
	targetW := a.qaTargetWidth(availW, dockTarget)
	if captionWidth > 0 {
		targetW = min(targetW, max(0, availW-docked))
	}
	// Animate open/close progress (0..1) independently of the user's preferred
	// width so left-edge drag-to-resize tracks the pointer 1:1 with zero lag.
	openProgress := main.Animate("qa-open", openTarget, slide)
	if a.qa.dragging && qaVisible && !mobileDrawer {
		openProgress = 1
	}
	a.qa.shown = targetW * openProgress
	if mobileDrawer {
		a.qa.shown = 0
	}
	if captionWidth > 0 {
		a.qa.shown = min(a.qa.shown, max(0, availW-docked))
	}
	a.qa.resizing = a.qa.dragging || (!mobileDrawer && openProgress != openTarget)
	left := float32(8)
	if docked > 0.5 {
		left = 0
	}
	// The question panel, when open, stands right of the document and its
	// toolbar, which then leaves the window buttons' room to it.
	panel := a.qa.shown
	right := float32(8)
	if panel > 0.5 {
		right = 0
	}
	main.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Padding(0, right, 8, left).Children(func() {
			if a.splitViewActive() {
				a.splitView(c)
				return
			}
			const compactToolbarWidth = 400
			caption := max(0, captionWidth-panel)
			cardW := availW - docked - right - left - 2 - panel
			a.toolbar(c, !mobileDrawer && a.library.open && panel <= 0.5 && caption > 0 && availW-docked < compactToolbarWidth, caption, cardW)
			card := ui.Themed(c.Key("card"), a.documentTheme(a.paperDark)).Grow(1).MinHeight(0).Radius(10).
				Shadow(0, 1, 4, 0, cardShadow(t)).Border(1, t.Border.Alpha(0.35)).Clip()
			if a.isSpaceDeskActive() {
				deskPal := spaceDeskColors(a.look.Dark, a.look)
				// Space Desk sits over the static window gradient, so skipping
				// full-card realtime backdrop blur prevents AddBackdrops from
				// expanding overlay/menu hover damage into a full-screen redraw.
				card.Background(ui.Transparent).
					BorderWidth(1).
					BorderLinearGradient(spaceDeskCardRim(deskPal)).
					Shadow(0, 8, 28, -6, deskPal.cardShadow).
					Draw(func(p *ui.Painter, r ui.Rect) {
						paintSpaceDeskGlass(p, r, 10, deskPal)
					})
			}
			a.splitDropTarget(c, card)
			a.tourMark("bookmarks", card)
			card.Children(func() { a.documentContent(c, a.doc, cardW) })
		})
		if !a.spaceForm.open || a.spaceForm.id != "" {
			a.qaPanel(c, targetW)
		}
		if qaVisible && panel > 0.5 {
			a.qaResizeHandle(c, w, dockTarget, panel)
		}
	})
}

func (a *App) documentContent(c *ui.Context, d *document, cardWidth float32) {

	if a.spaceForm.open && a.spaceForm.id == "" {
		a.draftState(c)
		return
	}
	if a.updates.whatsNewOpen {
		a.whatsNewDocumentView(c, cardWidth)
		return
	}
	if d == nil {
		if sp := a.state.ActiveSpace(); sp != nil && !sp.IsExternal() && a.treeErr == nil {
			a.spaceHomeView(c, sp, cardWidth)
			return
		}
		a.emptyState(c)
		return
	}
	if d.loadErr != nil {
		ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
			ui.Text(c, i18n.T("文档无法打开")).FontSize(20)
			ui.Text(c, d.loadErr.Error()).TextColor(c.Theme().Danger).MaxWidth(460)
			if a.button(c, "reload-document", i18n.T("重新载入"), sbtnSecondary, false).Clicked() {
				a.activateDocument(d)
				a.reload()
			}
		})
		return
	}
	applyModeFade := func(el ui.Element) {
		if d.modeSwitchPending {
			d.modeSwitchPending = false
			if !a.reduceMotion {
				d.modeAt = c.Now()
			}
		}
		if !d.modeAt.IsZero() && !a.reduceMotion {
			const dur = 90 * time.Millisecond
			if elapsed := c.Now().Sub(d.modeAt); elapsed >= 0 && elapsed < dur {
				p := float32(elapsed) / float32(dur)
				k := 1 - (1-p)*(1-p)
				el.Opacity(0.84 + 0.16*k)
				c.After(0)
			} else {
				d.modeAt = time.Time{}
			}
		}
	}
	if d.source {
		box := a.sourceView(c, d, cardWidth)
		applyModeFade(box)
		return
	}
	// One column always, so that the bar coming and going keeps the
	// editor's place in the tree, and with it its scroll and focus.
	page := ui.Column(c.Key("page")).Grow(1).MinHeight(0)
	applyModeFade(page)
	if d == a.doc && a.navDir != 0 && !a.reduceMotion {
		if a.navAt.IsZero() {
			a.navAt = c.Now()
		}
		elapsed := c.Now().Sub(a.navAt)
		const dur = 90 * time.Millisecond
		if elapsed >= 0 && elapsed < dur {
			p := float32(elapsed) / float32(dur)
			k := 1 - (1-p)*(1-p)
			page.Opacity(0.86+0.14*k).Translate(float32(a.navDir)*6*(1-k), 0)
			c.After(0)
		} else {
			a.navDir = 0
			a.navAt = time.Time{}
		}
	} else if d == a.doc && !a.fileDrop.landAt.IsZero() {
		if a.reduceMotion {
			a.fileDrop.landAt = time.Time{}
		} else {
			elapsed := c.Now().Sub(a.fileDrop.landAt)
			if elapsed >= 0 && elapsed < fileDropLandDur {
				u := float32(elapsed) / float32(fileDropLandDur)
				inv := 1 - u
				k := 1 - inv*inv*inv
				s := 0.975 + 0.025*k
				page.Opacity(0.72+0.28*k).Translate(0, 10*(1-k)).Scale(s, s)
				c.After(0)
			} else {
				a.fileDrop.landAt = time.Time{}
			}
		}
	}
	page.Children(func() {
		a.conflictBarFor(c, d)
		a.syncConflictBarFor(c, d)
		if d.isWhiteboard() {
			editor.BoardView(c.Key(d.viewKey()), d.board, a.boardOptionsFor(c, d))
		} else if d.isPDF() {
			editor.PDFView(c.Key(d.viewKey()), d.pdf, a.pdfOptionsFor(c, d))
		} else if d.isBook() {
			editor.BookView(c.Key(d.viewKey()), d.book, a.bookOptionsFor(c, d))
		} else if d.isMDZ() {
			a.mdzView(c, d, cardWidth, false)
		} else if d.isDatabase() {
			a.databaseWorkspace(c, d, cardWidth)
		} else {
			a.documentMapWorkspace(c, d, cardWidth)
		}
	})
}

// toolbar is the row above the card: the history's arrows, the address
// of the document, as Arc's, the editor's word count and format menu,
// and the more menu. It drags the window.
func (a *App) toolbar(c *ui.Context, compact bool, caption, cardWidth float32) {
	bar := c.TitleBar()
	// The sidebar reserves the left controls; Windows and Linux can keep
	// their window buttons on the right, over this toolbar instead.
	right := bar.Right
	if a.qa.shown > 0.5 {
		right = 0 // the question panel's header holds the window buttons' room
	}
	right += caption
	phone := a.isCompactMobile(a.winW)
	minBarH := float32(46)
	if phone || isMobileOS(runtime.GOOS) {
		minBarH = 48
	}
	toolbar := ui.Row(c.Key("toolbar")).Height(max(bar.Height, minBarH)).Padding(0, right, 0, 0).Gap(2).AlignItems(ui.Center).DragWindow()
	if !a.updates.whatsNewOpen && a.doc != nil && a.doc.loadErr == nil && !a.doc.isPDF() && !a.doc.isBook() && !a.doc.isMDZ() && !a.doc.isDatabase() && !a.doc.isWhiteboard() {
		a.contextMenu(c, toolbar, a.customToolbarContextMenu)
	}
	if a.qa.shown > 0.5 {
		// A narrow document's controls must not paint or receive clicks over
		// the question panel while it takes room beside the document.
		toolbar.Clip()
	}
	toolbar.Children(func() {
		if compact {
			ui.Spacer(c)
			a.moreMenu(c)
			return
		}
		if a.folded() {
			ui.Box(c).Width(bar.Left + 4)
			if iconButton(c, "show-sidebar", iconSidebar, i18n.T("展开侧边栏"), a.withKey(i18n.T("展开侧边栏"), "sidebar"), false).Clicked() {
				a.toggleSidebar()
			}
		}
		if iconButton(c, "back", iconBack, i18n.T("后退"), a.withKey(i18n.T("后退"), "back"), !a.canGo(-1)).Clicked() {
			a.goHistory(-1)
		}
		if !phone {
			if iconButton(c, "forward", iconForward, i18n.T("前进"), a.withKey(i18n.T("前进"), "forward"), !a.canGo(1)).Clicked() {
				a.goHistory(1)
			}
			if sp := a.state.ActiveSpace(); sp != nil && !sp.IsExternal() {
				homeBtn := iconButton(c, "space-home", iconHome, i18n.T("空间书桌"), a.withKey(i18n.T("空间书桌"), "space-home"), false)
				if !a.updates.whatsNewOpen && a.doc == nil && a.split == nil && !(a.spaceForm.open && a.spaceForm.id == "") {
					homeBtn.Background(glass(c.Theme()))
				}
				if homeBtn.Clicked() {
					a.openSpaceHome()
				}
			}
		}
		ui.Box(c).Width(6)
		// Keep the address pill sized to its content inside a flex slot so the
		// remaining toolbar strip stays an unobstructed native DragWindow area.
		// When the toolbar has enough net width, cap long paths at 80% of the
		// slot so even very long filenames leave an easy-to-grab drag strip.
		usable := cardWidth - right
		if a.folded() {
			usable -= bar.Left + 4
		}
		ui.Row(c.Key("address-slot")).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Children(func() {
			a.address(c, usable >= 520, phone)
		})
		ui.Box(c).Width(6)
		if a.updates.whatsNewOpen {
			a.whatsNewCorner(c)
		} else {
			a.documentCornerWidth(c, a.doc, cardWidth)
			a.gitToolbarButton(c)
		}
		if phone && !a.updates.whatsNewOpen && a.doc != nil && a.doc.loadErr == nil && a.doc.ed != nil && !a.doc.source && !a.doc.isPDF() && !a.doc.isBook() && !a.doc.isMDZ() && !a.doc.isDatabase() && !a.doc.isWhiteboard() && !a.doc.ed.ReadOnly {
			if a.doc.ed.TouchEditing() {
				done := iconButton(c, "mobile-done", iconCheck, i18n.T("完成"), i18n.T("完成编辑"), false)
				done.Background(glass(c.Theme()))
				if done.Clicked() {
					a.doc.ed.ExitTouchEdit()
				}
			} else if iconButton(c, "mobile-edit", iconPencil, i18n.T("编辑"), i18n.T("开始编辑"), false).Clicked() {
				a.doc.ed.EnterTouchEdit()
			}
		}
		ask := iconButton(c, "ask", iconAsk, i18n.T("问答"), a.withKey(i18n.T("向当前空间提问"), "ask"), a.state.ActiveSpace() == nil)
		if a.qa.open {
			ask.Background(glass(c.Theme()))
		}
		if ask.Clicked() {
			a.toggleQA()
		}
		a.moreMenu(c)
	})
}

// address shows where the document is as a compact clickable title pill: the
// space, its folders and its name; a click opens the command bar, while the
// empty strip to its right remains part of the toolbar's DragWindow region.
func (a *App) address(c *ui.Context, reserveDrag, shortPath bool) {
	t := c.Theme()
	f := ui.Row(c.Key("address")).Shrink(1).MinWidth(0).Height(30).Radius(8).PaddingX(8).Gap(7).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("文档路径"))
	if reserveDrag {
		f.MaxWidthPercent(80)
	}
	if f.Hovered() {
		f.Background(hoverFill(t))
	}
	f.Children(func() {
		if a.spaceForm.open && a.spaceForm.id == "" {
			ui.Icon(c, iconSearch).FontSize(14).TextColor(t.TextMuted).Shrink(0)
			ui.Text(c, i18n.T("新空间")).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0)
			return
		}
		if a.updates.whatsNewOpen {
			ver := a.updates.whatsNewVersion
			if ver == "" {
				ver = Version
			}
			ui.Icon(c, iconFile).FontSize(15).TextColor(t.TextMuted).Shrink(0)
			if !shortPath {
				ui.Text(c, "ArcMD /").TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0)
			}
			ui.Text(c, "v"+ver+" "+i18n.T("更新日志")+".md").FontWeight(500).SingleLine().Shrink(1).MinWidth(0)
			return
		}
		if a.doc == nil {
			if sp := a.state.ActiveSpace(); sp != nil {
				spaceGlyph(c, sp.Icon, sp.Symbol, sp.Name, 14, t.Accent)
				ui.Text(c, sp.Name+" /").TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0)
				ui.Text(c, i18n.T("主页")).FontWeight(500).SingleLine().Shrink(0)
			} else {
				ui.Icon(c, iconSearch).FontSize(14).TextColor(t.TextMuted).Shrink(0)
				ui.Text(c, i18n.T("主页")).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0)
			}
			return
		}
		fileIcon(c, a.doc.rel, a.iconTitle(a.doc.space.ID, a.doc.rel), 16)
		sp := a.doc.space
		if !shortPath {
			parts := []string{sp.Name}
			if dir := path.Dir(a.doc.rel); dir != "." {
				parts = append(parts, strings.Split(dir, "/")...)
			}
			ui.Text(c, strings.Join(parts, " / ")+" /").TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0)
		}
		tip := a.doc.rel
		if sp.IsExternal() {
			tip = sp.ExternalFiles[a.doc.rel]
		}
		ui.Text(c, path.Base(a.doc.rel)).FontWeight(500).SingleLine().Shrink(1).MinWidth(0).Tooltip(tip)
		status, color := "", t.TextMuted
		switch {
		case a.doc.saveErr != nil:
			status, color = i18n.T("保存失败"), t.Danger
		case a.doc.dirty():
			status = i18n.T("已修改")
		}
		if status != "" {
			ui.Text(c, status).FontSize(12).TextColor(color).NoWrap().Shrink(0).Tooltip(errText(a.doc.saveErr))
		}
	})
	if f.Clicked() {
		a.openPalette()
	}
}

// iconButton is a quiet square button showing an icon, as in Arc's
// toolbar.
func iconButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, disabled bool) ui.Element {
	return iconButtonWithTheme(c, c.Theme(), key, icon, label, tip, disabled)
}

func iconButtonWithTheme(c *ui.Context, t *ui.Theme, key string, icon *ui.SVG, label, tip string, disabled bool) ui.Element {
	b := ui.Box(c.Key(key)).Size(30, 30).Radius(8).Center().Focusable().Role(ui.RoleButton).
		Label(label).Tooltip(tip).Disabled(disabled)
	color := t.Text.Alpha(0.72)
	if disabled {
		color = t.Text.Alpha(0.25)
	} else {
		b.Cursor(ui.CursorPointer)
		if b.Hovered() {
			b.Background(hoverFill(t))
		}
	}
	b.Children(func() { ui.Icon(c, icon).FontSize(16).TextColor(color) })
	return b
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return i18n.T(err.Error())
}

// followLink opens a link of the document: another document of the space,
// a heading of this document or of another one, or a web address in the
// browser.
func (a *App) followLink(url string) {
	if a.doc != nil {
		if editor.IsPDFURL(url) && !strings.Contains(url, "://") {
			a.openPDFFrom(a.doc, url, false)
			return
		}
		atHeading := func(fragment string) func(*document) {
			return func(d *document) { a.jumpToHeading(d, fragment) }
		}
		if a.doc.space.IsExternal() {
			file, fragment, _ := strings.Cut(url, "#")
			if vault.IsDocument(file) {
				if full, err := a.doc.localImage(file); err == nil {
					a.openSystemFile(full, atHeading(fragment))
					return
				}
			}
		}
		if fragment, ok := strings.CutPrefix(url, "#"); ok {
			a.jumpToHeading(a.doc, fragment)
			return
		}
		if rel, fragment, ok := a.doc.resolveLink(url); ok {
			a.openIn(a.doc.space, rel, atHeading(fragment))
			return
		}
	}
	if ui.SafeToOpen(url) {
		if a.openExternal != nil {
			a.openExternal(url)
			return
		}
		mygo.Shell.OpenExternal(url)
	}
}

// jumpToHeading brings the heading fragment names to the top of d,
// unfolding what hides it; a heading matches by its text or anchor slug.
// Without one it says so and leaves d as it is.
func (a *App) jumpToHeading(d *document, fragment string) {
	if fragment == "" || d == nil || d.loadErr != nil || d.ed == nil || d.isWhiteboard() || d.isPDF() || d.isBook() || d.isMDZ() || d.isDatabase() {
		return
	}
	id := findHeadingByFragment(d.committedForRead(), fragment)
	if id == "" {
		a.notify("文档中找不到链接目标：%s", "#"+fragment)
		return
	}
	if d.source {
		d.toggleMode()
		// Leaving source mode rebuilds the model from its text.
		id = findHeadingByFragment(d.ed.Doc, fragment)
	}
	d.ed.Engine.Reveal(id)
	d.ed.ScrollToBlock(id)
}

// emptyState shows when no document is open.
func (a *App) emptyState(c *ui.Context) {
	t := c.Theme()
	sp := a.state.ActiveSpace()
	ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
		if sp != nil {
			spaceGlyph(c, sp.Icon, sp.Symbol, sp.Name, 40, t.Accent)
			ui.Text(c, sp.Name).FontSize(20).Bold()
		}
		switch {
		case a.treeErr != nil && sp != nil && !sp.IsExternal():
			ui.Text(c, i18n.T("无法读取空间文件夹")).FontSize(14).FontWeight(600).TextColor(t.Danger)
			ui.Text(c, shortPath(sp.Root)).FontSize(12).TextColor(t.TextMuted).MaxWidth(420).SingleLine().Tooltip(sp.Root)
			ui.Text(c, a.treeErr.Error()).FontSize(12).TextColor(t.TextMuted).MaxWidth(420).TextAlign(ui.Center)
		case a.treeErr != nil:
			ui.Text(c, i18n.T("读取空间文件夹失败。")+a.treeErr.Error()).TextColor(t.Danger).MaxWidth(420).TextAlign(ui.Center)
		case sp.IsExternal() && len(a.docs) == 0:
			ui.Text(c, i18n.T("打开的外部文档会显示在这里，文件保留在原位置。")).TextColor(t.TextMuted).MaxWidth(360).TextAlign(ui.Center)
		case len(a.docs) == 0:
			ui.Text(c, i18n.T("此空间暂无文档。")).TextColor(t.TextMuted)
		default:
			ui.Text(c, i18n.T("选择一篇文档，或按 ⌘K 搜索。")).TextColor(t.TextMuted)
		}
		ui.Row(c).Gap(8).Children(func() {
			switch {
			case a.treeErr != nil && sp != nil && !sp.IsExternal():
				if a.button(c, "empty-relocate", i18n.T("重新定位文件夹…"), sbtnPrimary, false).Clicked() {
					a.relocateSpaceFolder(sp)
				}
				if a.button(c, "empty-retry", i18n.T("重试"), sbtnSecondary, false).Clicked() {
					a.refreshSpaceFolder(sp, true)
				}
			case sp.IsExternal():
				if a.button(c, "empty-open", i18n.T("打开文件…"), sbtnPrimary, false).Clicked() {
					a.chooseExternalFiles()
				}
				if a.button(c, "empty-palette", i18n.T("命令栏"), sbtnSecondary, false).Tooltip("⌘K").Clicked() {
					a.openPalette()
				}
			default:
				if a.button(c, "empty-new", i18n.T("新建文档"), sbtnPrimary, false).Tooltip("⌘N").Clicked() {
					a.newDoc("")
				}
				if a.button(c, "empty-palette", i18n.T("命令栏"), sbtnSecondary, false).Tooltip("⌘K").Clicked() {
					a.openPalette()
				}
			}
		})
	})
}
