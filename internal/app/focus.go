package app

import (
	"image"
	"runtime"
	"time"

	"github.com/Ciao1019/ArcMD/internal/bookdoc"
	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

// narrowWidth is the window width below which the sidebar folds away by
// itself, as Arc's does. Widening again waits until narrowUnfoldWidth so
// re-opening the sidebar never makes the document narrower than before.
const (
	narrowWidth            = 900
	narrowUnfoldWidth      = narrowWidth + sidebarWidth + 10
	mobilePhoneWidth       = 460
	mobileTabletPhoneWidth = 720
)

// isCompactMobile reports whether a window width w should use the phone
// overlay drawer, full-width overlays, and compact toolbar rather than
// docking the sidebar beside the document.
func (a *App) isCompactMobile(w float32) bool {
	if !isMobileOS(runtime.GOOS) && !a.mobileUI {
		return false
	}
	return w <= 0 || w < mobileTabletPhoneWidth
}

func (a *App) isMobileDrawerMode() bool {
	return a.isCompactMobile(a.winW)
}

func (a *App) closeMobileDrawer() {
	if a.isMobileDrawerMode() {
		a.narrowShown = false
	}
}

func (a *App) exitMobileTouchEdit() {
	if a.doc != nil && a.doc.ed != nil {
		a.doc.ed.ExitTouchEdit()
	}
}

// narrowTick notes whether the window is narrow; crossing the threshold
// forgets the sidebar shown while narrow.
func (a *App) narrowTick(w float32) {
	narrow := a.narrow
	switch {
	case !a.narrowReady:
		narrow = w < narrowWidth
		a.narrowReady = true
	case !a.narrow && w < narrowWidth:
		narrow = true
	case a.narrow && w >= narrowUnfoldWidth:
		narrow = false
	}
	if narrow != a.narrow {
		a.narrow, a.narrowShown = narrow, false
	}
}

// folded reports whether the sidebar is folded away: by ⌘\, or by a
// narrow window unless shown there.
func (a *App) folded() bool {
	return a.sidebarHidden || a.narrow && !a.narrowShown
}

func (a *App) toggleSidebar() {
	a.finishSpaceEdit()
	if a.narrow {
		if a.folded() {
			a.exitMobileTouchEdit()
			a.sidebarHidden, a.narrowShown = false, true
		} else {
			a.narrowShown = false
		}
	} else {
		a.sidebarHidden = !a.sidebarHidden
	}
	a.peek = false
	a.peekLeave = time.Time{}
}

// toggleFocus enters or leaves focus mode, as Zen's: the document alone,
// nothing of the window around it, the other paragraphs faded.
func (a *App) toggleFocus() {
	a.finishSpaceEdit()
	a.focus = !a.focus
	if a.updates.whatsNewOpen && a.updates.whatsNewEd != nil {
		a.updates.whatsNewEd.RequestFocus = true
	} else if a.doc != nil {
		if a.doc.isWhiteboard() {
			a.doc.board.RequestFocus = true
		} else if a.doc.isPDF() {
			a.doc.pdf.RequestFocus = true
		} else if a.doc.isBook() {
			a.doc.book.RequestFocus = true
		} else if a.doc.isMDZ() {
			a.doc.mdz.requestFocus = true
		} else if a.doc.isDatabase() {
			a.doc.dbView.RequestFocus = true
		} else if a.doc.source {
			a.doc.sourceFocusPending = true
		} else {
			a.doc.ed.RequestFocus = true
		}
	}
}

// toggleTypewriter keeps the line being written in the middle of the page,
// or lets it go.
func (a *App) toggleTypewriter() {
	a.prefs.Typewriter = !a.prefs.Typewriter
	a.savePrefs()
}

// toggleMinimap shows or hides the document overview strip at the editor's
// right edge.
func (a *App) toggleMinimap() {
	a.prefs.Minimap = !a.prefs.Minimap
	a.savePrefs()
}

// setOutline opens or collapses the outline beside the page, in every
// document.
func (a *App) setOutline(open bool) {
	a.prefs.OutlineClosed = !open
	a.savePrefs()
}

func (a *App) setOutlineWidth(width float32) {
	w := prefs.NormalizeOutlineWidth(width)
	if w == prefs.DefaultOutlineWidth {
		w = 0
	}
	if a.prefs.OutlineWidth == w {
		return
	}
	a.prefs.OutlineWidth = w
	a.savePrefs()
}

// toggleOutline opens or collapses the outline of the document in front.
func (a *App) toggleOutline() {
	if a.updates.whatsNewOpen && a.updates.whatsNewEd != nil {
		a.updates.whatsNewEd.ToggleOutline()
		return
	}
	if a.doc == nil || a.doc.loadErr != nil {
		return
	}
	if a.doc.isPDF() {
		a.doc.pdf.ToggleOutline()
		return
	}
	if a.doc.isBook() {
		a.doc.book.ToggleOutline()
		return
	}
	if a.doc.isMDZ() {
		m := a.doc.mdz
		if m.hasActivePage() {
			if len(m.pages) > 1 && m.sidebarOpen && !a.focus {
				m.sidebarOpen = false
				m.pendingOutline = true
				a.setOutline(true)
				return
			}
			if ed := m.activeEditor(); ed != nil {
				ed.ToggleOutline()
			}
		}
		return
	}
	if !a.doc.source && !a.doc.isWhiteboard() && !a.doc.isDatabase() {
		a.doc.ed.ToggleOutline()
	}
}

// outlineOpen reports whether the document in front shows its outline.
func (a *App) outlineOpen() bool {
	if a.updates.whatsNewOpen && a.updates.whatsNewEd != nil {
		return a.updates.whatsNewEd.OutlineOpen()
	}
	if a.doc == nil || a.doc.isWhiteboard() || a.doc.isDatabase() {
		return false
	}
	if a.doc.isPDF() {
		return a.doc.pdf.SidebarOpen
	}
	if a.doc.isBook() {
		return a.doc.book.SidebarOpen
	}
	if a.doc.isMDZ() {
		if len(a.doc.mdz.pages) > 1 && a.doc.mdz.sidebarOpen && !a.focus {
			return false
		}
		if ed := a.doc.mdz.activeEditor(); ed != nil {
			return ed.OutlineOpen()
		}
		return false
	}
	return a.doc.ed.OutlineOpen()
}

// toggleDim fades the paragraphs but the caret's in focus mode, or not.
func (a *App) toggleDim() {
	a.prefs.NoDim = !a.prefs.NoDim
	a.savePrefs()
}

// focusView is focus mode: the card over the whole window, a strip at its
// top to drag the window by and to leave.
func (a *App) focusView(c *ui.Context) {
	t := c.Theme()
	ui.Column(c.Key("focus")).Grow(1).MinWidth(0).Padding(0, 8, 8, 8).Children(func() {
		bar := c.TitleBar()
		top := ui.Row(c.Key("focus-bar")).Height(max(bar.Height, 36)).Padding(0, bar.Right+a.captionWidth(), 0, bar.Left).Gap(2).AlignItems(ui.Center).DragWindow()
		show := isMobileOS(runtime.GOOS) || a.isCompactMobile(a.winW)
		if !show {
			_, py, inside := c.Root().PointerPosition()
			show = inside && py < 60
		}
		top.Children(func() {
			ui.Spacer(c)
			if a.updates.whatsNewOpen {
				words := ui.Text(c, a.whatsNewTitle()).FontSize(12).TextColor(t.TextMuted).SingleLine()
				words.Opacity(words.Animate("shown", b2f(show), 150*time.Millisecond))
			} else if a.doc != nil {
				words := ui.Text(c, a.doc.title()).FontSize(12).TextColor(t.TextMuted).SingleLine()
				words.Opacity(words.Animate("shown", b2f(show), 150*time.Millisecond))
			}
			ui.Spacer(c)
			if a.updates.whatsNewOpen {
				if a.pageZoom() != prefs.DefaultPageZoom {
					zb := a.pageZoomButton(c, nil)
					zb.Opacity(zb.Animate("shown", b2f(show || zb.Focused()), 150*time.Millisecond))
				}
				pw := a.pageWidthButton(c, nil)
				pw.Opacity(pw.Animate("shown", b2f(show || pw.Focused()), 150*time.Millisecond))
			} else {
				if a.showPageZoomButton(a.doc) {
					zb := a.pageZoomButton(c, a.doc)
					zb.Opacity(zb.Animate("shown", b2f(show || zb.Focused()), 150*time.Millisecond))
				}
				if a.canAdjustPageWidth(a.doc) {
					pw := a.pageWidthButton(c, a.doc)
					pw.Opacity(pw.Animate("shown", b2f(show || pw.Focused()), 150*time.Millisecond))
				}
			}
			exit := iconButton(c, "focus-exit", iconMinimize, i18n.T("退出专注模式"), a.withKey(i18n.T("退出专注模式"), "focus"), false)
			exit.Opacity(exit.Animate("shown", b2f(show || exit.Focused()), 150*time.Millisecond))
			if exit.Clicked() {
				a.toggleFocus()
			}
		})
		card := ui.Themed(c.Key("card"), a.documentTheme(a.paperDark)).Grow(1).MinHeight(0).Radius(10).
			Shadow(0, 1, 4, 0, cardShadow(t)).Border(1, t.Border.Alpha(0.35)).Clip()
		card.Children(func() {
			if a.updates.whatsNewOpen {
				w, _ := c.Size()
				a.whatsNewDocumentView(c, w-18)
				return
			}
			if a.doc == nil || a.doc.loadErr != nil {
				ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
					ui.Text(c, i18n.T("专注模式下没有可编辑的文档。")).TextColor(c.Theme().TextMuted)
					if a.button(c, "focus-leave", i18n.T("退出专注模式"), sbtnSecondary, false).Clicked() {
						a.toggleFocus()
					}
				})
				return
			}
			if a.doc.source {
				w, _ := c.Size()
				a.sourceView(c, a.doc, w-18)
				return
			}
			w, _ := c.Size()
			ui.Column(c.Key("page")).Grow(1).MinHeight(0).Children(func() {
				a.conflictBar(c)
				if a.doc.isWhiteboard() {
					editor.BoardView(c.Key(a.doc.viewKey()), a.doc.board, a.boardOptionsFor(c, a.doc))
				} else if a.doc.isPDF() {
					editor.PDFView(c.Key(a.doc.viewKey()), a.doc.pdf, a.pdfOptionsFor(c, a.doc))
				} else if a.doc.isBook() {
					editor.BookView(c.Key(a.doc.viewKey()), a.doc.book, a.bookOptionsFor(c, a.doc))
				} else if a.doc.isMDZ() {
					a.mdzView(c, a.doc, w-18, true)
				} else if a.doc.isDatabase() {
					a.databaseWorkspace(c, a.doc, w-18)
				} else {
					editor.View(c.Key(a.doc.viewKey()), a.doc.ed, a.editorOptions(c, w-18, true))
				}
			})
		})
	})
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// editorOptions are the open document's editor's, width wide; focus mode
// fades the other paragraphs.
func (a *App) editorOptions(c *ui.Context, width float32, focus bool) editor.Options {
	return a.editorOptionsFor(c, width, focus, a.doc)
}

func (a *App) editorOptionsFor(c *ui.Context, width float32, focus bool, d *document) editor.Options {
	run := func(fn func()) {
		switch {
		case a.activateDocument(d):
			fn()
		case a.dbPeek.open && a.dbPeek.doc == d:
			a.withDocument(d, fn)
		case a.inWindow(d):
			// A document in its own window acts as the document.
			a.withDocument(d, fn)
		}
	}
	docTitle := ""
	hasDB := false
	if d != nil {
		docTitle = d.title()
		store, _, _, _ := a.owningDatabaseFor(d)
		hasDB = store != nil
	}
	var htmlWVFn func(url, slot string, scrollToContainer bool) editor.HTMLWebView
	if a.hostWindowFor(d) != nil || a.makeHTMLWebView != nil {
		htmlWVFn = func(url, slot string, scrollToContainer bool) editor.HTMLWebView {
			return a.htmlWebViewForEmbed(d, url, slot, scrollToContainer)
		}
	}

	var uploadToHost func(id string, inlineAt int, url string)
	if p, _ := a.activeImageHost(); p != nil {
		uploadToHost = func(id string, inlineAt int, url string) { a.uploadSingleImageToHost(d, id, inlineAt, url) }
	}

	return editor.Options{
		FontSize:           a.prefs.ReadingSize(),
		LineHeight:         a.prefs.ReadingLine(),
		Zoom:               a.pageZoom(),
		OnZoom:             a.setPageZoom,
		OnActivity:         a.petOnActivity,
		FontFamily:         a.prefs.BodyFamily(),
		DocTitle:           docTitle,
		HideFrontmatter:    hasDB,
		ShowWordBadge:      true,
		Column:             a.prefs.Column(),
		FullWidth:          a.prefs.FullWidth(),
		CompactMargins:     a.isCompactMobile(a.winW),
		TouchMode:          isMobileOS(runtime.GOOS) || a.isCompactMobile(a.winW),
		NoAutoPair:         a.prefs.NoAutoPair,
		AutoSpace:          a.prefs.AutoSpace,
		CopyPlainText:      a.prefs.CopyPlainText,
		CodeNoWrap:         a.prefs.CodeNoWrap,
		CodeMaxHeight:      a.prefs.CodeMaxHeight,
		ImageMaxHeight:     a.prefs.ImageMaxHeight,
		EmojiSuggest:       suggestEmoji,
		Resizing:           a.splitResizing || a.qa.resizing || a.dockSliding,
		Width:              width,
		Theme:              c.Theme(),
		Page:               a.pageStyleFor(d, a.paperDark),
		OnCustomizeToolbar: a.openCustomToolbar,
		OnAskAssistant:     func(action, selection string) { run(func() { a.handleEditorAskAssistant(action, selection) }) },
		Attach:             func() { run(a.pickImages) },
		DropFiles:          func(paths []string, at int) { run(func() { a.handleEditorFileDrop(paths, at) }) },
		PasteImage:         func(data []byte) { run(func() { a.pasteImage(data) }) },
		LoadImage:          func(url string) editor.ImageResource { return a.imageResourceFor(d, url) },
		ProbeImage:         func(url string) editor.ImageResource { return a.probeImageResourceFor(d, url) },
		TrimImages:         d.trimImages,
		LoadRawImage:       d.rawImage,
		LoadNoteSection:    func(ref string) (editor.NoteSection, error) { return a.loadNoteSectionFor(d, ref) },
		OpenNoteSection:    func(ref string) { a.openNoteSectionFrom(d, ref) },
		RevealNoteSection:  func(ref string) { a.revealNoteSectionFrom(d, ref) },
		ReplaceImage:       func(id, url string) { a.pickReplacementImage(d, id, url) },
		ReplaceInlineImage: func(at int, url string) { a.pickReplacementInlineImage(d, at, url) },
		RevealImage:        func(url string) { a.revealImage(d, url) },
		CropImage:          func(id, url string, r image.Rectangle, overwrite bool) { a.cropImage(d, id, url, r, overwrite) },
		TransformImage: func(id string, inlineAt int, url string, op editor.ImageTransform) {
			a.transformImage(d, id, inlineAt, url, op)
		},
		CanOverwriteImage:     func(url string) bool { _, _, ok := a.canSafelyMutateSpaceImage(d, url); return ok },
		CopyImage:             func(url string) { a.copyImageToClipboard(d, url) },
		SaveImageAs:           func(url string) { a.saveImageAs(d, url) },
		OpenImageExternal:     func(url string) { a.openImageExternal(d, url) },
		ResolveImagePath:      func(url string) string { return a.resolveImageAbsPath(d, url) },
		ReloadImage:           func(url string) { a.reloadImage(d, url) },
		DownloadImageLocal:    func(id string, inlineAt int, url string) { a.downloadRemoteImageToLocal(d, id, inlineAt, url) },
		UploadImageToHost:     uploadToHost,
		CanTrashImage:         func(url string) bool { _, _, ok := a.canSafelyMutateSpaceImage(d, url); return ok },
		TrashImageFile:        func(url string) bool { return a.trashImageFile(d, url) },
		OpenLink:              func(url string) { a.navigateInPane(d, func() { a.followLink(url) }) },
		OpenWiki:              func(name string) { a.navigateInPane(d, func() { a.openWiki(name) }) },
		OpenTag:               func(tag string) { run(func() { a.openTag(tag) }) },
		PreviewWiki:           func(name string) editor.WikiPreview { return a.previewWikiFor(d, name) },
		WikiSuggest:           func(typed string) []editor.WikiItem { return a.wikiSuggestFor(d, typed) },
		WikiHeadingSuggest:    func(target, typed string) []editor.WikiItem { return a.wikiHeadingsFor(d, target, typed) },
		Footer:                func(c *ui.Context) { a.pageFooterFor(c, d) },
		Typewriter:            a.prefs.Typewriter,
		DrawAnnotations:       a.prefs.DrawAnnotations,
		Dim:                   focus && !a.prefs.NoDim,
		PickCover:             func(done func(string)) { run(func() { a.pickCover(done) }) },
		Bindings:              a.editorBindings(),
		Outline:               !a.prefs.OutlineClosed,
		SetOutline:            a.setOutline,
		OutlineWidth:          a.prefs.EffectiveOutlineWidth(),
		SetOutlineWidth:       a.setOutlineWidth,
		OutlineDensity:        a.prefs.OutlineDensity,
		OutlineRight:          a.prefs.OutlineOnRight(),
		Minimap:               a.prefs.Minimap,
		Bookmarks:             a.marksOf(d),
		LoadWhiteboard:        func(url string) (*whiteboard.Scene, uint64, error) { return a.loadWhiteboardFor(d, url) },
		CreateWhiteboard:      func(scene *whiteboard.Scene) (string, error) { return a.createWhiteboardAssetFor(d, scene) },
		SaveWhiteboard:        func(url string, scene *whiteboard.Scene) uint64 { return a.saveWhiteboardFor(d, url, scene) },
		OpenWhiteboard:        func(url string, split bool) { a.openWhiteboardFrom(d, url, split) },
		SaveBlockAsWhiteboard: func(blockID string, scene *whiteboard.Scene) { a.saveBlockAsWhiteboard(d, blockID, scene) },
		BoardWikiSuggest:      func(q string) []string { return a.boardWikiNames(d, q) },
		OpenWikiSplit:         func(name string, split bool) { a.openWikiFromBoard(d, name, split) },
		UserWhiteboardLib:     a.userWhiteboardLibrary,
		SaveWhiteboardLib:     a.saveWhiteboardLibrary,
		ImportWhiteboardLib:   a.importWhiteboardLibrary,
		LoadPDF:               func(url string) (*pdfdoc.Document, uint64, error) { return a.loadPDFFor(d, url) },
		OpenPDF:               func(url string, split bool) { a.openPDFFrom(d, url, split) },
		AttachPDF:             func() { run(a.pickPDFs) },
		AsyncPDF:              a.win != nil,
		LoadBook:              func(url string) (*bookdoc.Document, uint64, error) { return a.loadBookFor(d, url) },
		OpenBook:              func(url string, split bool) { a.openBookFrom(d, url, split) },
		OpenBookInBrowser:     func(url string) { a.openBookInBrowserFor(d, url) },
		LoadBookExternalImg: func(bookURL, imgSrc string) editor.ImageResource {
			return a.loadBookExternalImageFor(d, bookURL, imgSrc)
		},
		HTMLWebView: htmlWVFn,
		AttachHTML:  func() { run(a.pickHTMLFiles) },
		AttachEPUB:  func() { run(a.pickEPUBFiles) },
		LoadDatabase: func(target string) (*database.Store, dbview.Options, uint64, error) {
			return a.loadDatabaseFor(d, target)
		},
		OpenDatabase: func(target, viewID string, split bool) { a.openDatabaseFrom(d, target, viewID, split) },
		ListDatabases: func() []database.SpaceDBInfo {
			if d.space == nil || d.space.IsExternal() || d.space.Root == "" {
				return nil
			}
			dbs, _ := database.ListSpaceDatabases(d.space.Root)
			for i := range dbs {
				if res := a.residentDocument(d.space.ID, dbs[i].RelPath); res != nil && res.loadErr == nil && res.isDatabase() {
					liveDB := res.dbView.Store.Database()
					if liveDB != nil {
						dbs[i].Title = liveDB.Title
						dbs[i].Icon = liveDB.Icon
						views := make([]database.SpaceDBViewInfo, 0, len(liveDB.Views))
						for _, v := range liveDB.Views {
							views = append(views, database.SpaceDBViewInfo{
								ID:   v.ID,
								Name: v.Name,
								Type: v.Type,
							})
						}
						dbs[i].Views = views
					}
				}
			}
			return dbs
		},
		CreateDatabase:   func(title string) (string, string, string, error) { return a.createEmbeddedDatabaseFor(d, title) },
		DatabaseSnapshot: func(target, viewID string) string { return a.databaseSnapshotFor(d, target, viewID) },
		ToggleBookmark: func(id string) {
			a.toggleBookmark(d, id)
		},
		LabelBookmark: func(id, label string) { a.labelBookmark(d.space.ID, d.rel, id, label) },
		BookmarkKey:   a.cachedBookmarkShortKey(),
		Reserved:      a.reservedKeys(),
	}
}
