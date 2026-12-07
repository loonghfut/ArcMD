package app

import (
	_ "embed"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/Ciao1019/ArcMD/internal/search"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/templates"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/Ciao1019/ArcMD/internal/wiki"
	uiglass "github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

//go:embed assets/beaver.png
var homeBeaverPNG []byte

var (
	homeBeaverBitmap = sync.OnceValue(func() *ui.Bitmap {
		bmp, _ := ui.DecodeBitmap(homeBeaverPNG)
		return bmp
	})
	homeCheckPath = ui.MustParsePath("M5.5 12.5 L9.7 16.7 L18.5 7.5")
)

type homeMorphView uint8

const (
	homeMorphFAB homeMorphView = iota
	homeMorphMenu
	homeMorphComposer
	homeMorphSuccess
)

type homeMorphAction uint8

const (
	homeActNote homeMorphAction = iota
	homeActDoc
	homeActBoard
	homeActAsk
	homeActCount
)

const (
	homeMorphFabW      = 112
	homeMorphFabH      = 32
	homeMorphMenuW     = 292
	homeMorphComposerW = 368
	homeMorphResetDur  = 1600 * time.Millisecond
)

type homeMorphDraft struct {
	text    string
	choice  int
	invalid bool
	shakeAt time.Time
}

type spaceHomeCacheKey struct {
	spaceID        string
	root, captured string
	docCount       int
	noteRev        uint64
	writeSeq       uint64
	indexedSeq     uint64
	liveRev        uint64
	indexPtr       *search.Index
	year           int
	yearDay        int
	english        bool
}

type spaceHomeDBRow struct {
	title  string
	status string
	accent bool
}

type spaceHomeCard struct {
	rel        string
	title      string
	folder     string
	modified   time.Time
	words      int
	kind       string // "md", "board", "db", "pdf", "book", "mdz"
	kindBadge  string
	kindDetail string
	excerpt    string
	boardScene *whiteboard.Scene
	dbRows     []spaceHomeDBRow
}

type spaceHomeCalCell struct {
	date     time.Time
	docs     int
	level    int
	isToday  bool
	isFuture bool
}

type spaceHomeMonthTick struct {
	label string
	col   int
}

type spaceHomeData struct {
	loading      bool
	err          error
	totalDocs    int
	totalWords   int
	totalLinks   int
	todayTouched int

	cards      []spaceHomeCard
	days7      [7]int
	dates7     [7]time.Time
	days30     [30]int
	dates30    [30]time.Time
	calCells   [26 * 7]spaceHomeCalCell
	calMonths  []spaceHomeMonthTick
	halfDocs   int
	halfActive int
	tags       []search.TagCount
	unlinked   []string
}

type spaceHomeState struct {
	scroll        ui.ScrollState
	rangeMode     string // "7d", "30d", "cal"
	morphView     homeMorphView
	morphGrowing  bool
	morphAction   homeMorphAction
	morphMenuIdx  int
	morphFocus    bool
	submitPending bool
	successText   string
	successAt     time.Time
	beaverNodAt   time.Time
	justCaptured  string

	unlinkedOpen bool
	hoverBarIdx  int
	hoverCalIdx  int

	building   bool
	indexDirty bool
	wanted     spaceHomeCacheKey
	cacheKey   spaceHomeCacheKey
	cache      spaceHomeData
}

func (s *spaceHomeState) morphOpen() bool {
	return s.morphView == homeMorphMenu || s.morphView == homeMorphComposer || s.unlinkedOpen
}

func (s *spaceHomeState) closeOverlays() {
	if s.morphView == homeMorphMenu || s.morphView == homeMorphComposer {
		s.morphView = homeMorphFAB
		s.morphGrowing = false
	}
	s.submitPending = false
	s.unlinkedOpen = false
}

// isSpaceDeskActive reports whether the main content card is currently showing
// the Space Desk home surface rather than an open document, split, or draft.
func (a *App) isSpaceDeskActive() bool {
	if a.updates.whatsNewOpen {
		return false
	}
	if a.spaceForm.open && a.spaceForm.id == "" {
		return false
	}
	if a.doc != nil || a.split != nil || a.treeErr != nil {
		return false
	}
	sp := a.state.ActiveSpace()
	return sp != nil && !sp.IsExternal()
}

// openSpaceHome leaves the active document (flushing or confirming unsaved edits
// and keeping pinned documents loaded in the background) to show the Space Desk.
func (a *App) openSpaceHome() {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() {
		return
	}
	if a.updates.whatsNewOpen {
		a.closeWhatsNew()
	}
	if a.doc == nil && a.split == nil {
		return
	}
	if a.autosaveEnabled() {
		if !a.flush() {
			return
		}
	} else if !a.confirmLeaveDocs(a.leavingCurrentDoc(), a.openSpaceHome) {
		return
	}
	if a.split != nil {
		a.suspendSplit()
	}
	prev := a.doc
	a.syncOpen()
	if len(a.history) > 0 && a.at < len(a.history) {
		a.history = a.history[:a.at+1]
	}
	a.at = len(a.history)
	a.doc = nil
	if s := a.sessions[sp.ID]; s != nil {
		s.doc = nil
	}
	if sp.LastOpen != "" {
		sp.LastOpen = ""
		a.saveState()
	}
	a.retireClosedDocuments(prev)
}

func (a *App) setMorphView(next homeMorphView, act homeMorphAction) {
	h := &a.home
	prev := h.morphView
	h.morphView = next
	h.morphAction = act
	h.submitPending = false
	switch next {
	case homeMorphMenu:
		h.morphGrowing = prev == homeMorphFAB || prev == homeMorphSuccess
	case homeMorphComposer:
		h.morphGrowing = true
		h.morphFocus = true
	default:
		h.morphGrowing = false
	}
}

type homeMorphActionSpec struct {
	id          homeMorphAction
	label       string
	desc        string
	icon        *ui.SVG
	shortcut    string
	key         ui.Key
	multiline   bool
	lines       int
	placeholder string
	choiceTitle string
	choices     []string
	submitLabel string
	emptyHint   string
}

func (a *App) homeMorphActions(hasDocs bool) []homeMorphActionSpec {
	all := []homeMorphActionSpec{
		{
			id:          homeActNote,
			label:       i18n.T("随手速记"),
			desc:        i18n.T("记入今日笔记或灵感摘录"),
			icon:        iconPencil,
			shortcut:    "N",
			key:         ui.KeyN,
			multiline:   true,
			lines:       3,
			placeholder: i18n.T("随手写下一句想法、摘录或待办…"),
			choiceTitle: i18n.T("归入"),
			choices:     []string{i18n.T("今日笔记"), i18n.T("灵感摘录"), i18n.T("待办事项")},
			submitLabel: i18n.T("记下"),
			emptyHint:   i18n.T("先写下一句内容再保存"),
		},
		{
			id:          homeActDoc,
			label:       i18n.T("新建文档"),
			desc:        i18n.T("空白或模板 Markdown 文稿"),
			icon:        iconFile,
			shortcut:    "D",
			key:         ui.KeyD,
			multiline:   false,
			lines:       1,
			placeholder: i18n.T("给新文稿起个标题…"),
			choiceTitle: i18n.T("模板"),
			choices:     []string{i18n.T("空白文稿"), i18n.T("读书笔记"), i18n.T("周复盘")},
			submitLabel: i18n.T("创建文稿"),
			emptyHint:   i18n.T("先给新文稿起个标题"),
		},
		{
			id:          homeActBoard,
			label:       i18n.T("新建白板"),
			desc:        i18n.T("Excalidraw 手绘白板草图"),
			icon:        iconWhiteboard,
			shortcut:    "B",
			key:         ui.KeyB,
			multiline:   false,
			lines:       1,
			placeholder: i18n.T("白板名称，例如：结构草图…"),
			choiceTitle: i18n.T("画布"),
			choices:     []string{i18n.T("点阵纸"), i18n.T("空白纸"), i18n.T("流程图")},
			submitLabel: i18n.T("创建白板"),
			emptyHint:   i18n.T("先输入白板名称"),
		},
	}
	if hasDocs {
		all = append(all, homeMorphActionSpec{
			id:          homeActAsk,
			label:       i18n.T("问问空间"),
			desc:        i18n.T("检索当前空间文稿并回答"),
			icon:        iconSparkles,
			shortcut:    "A",
			key:         ui.KeyA,
			multiline:   true,
			lines:       2,
			placeholder: i18n.T("想从当前空间的文稿里查什么？"),
			submitLabel: i18n.T("开始提问"),
			emptyHint:   i18n.T("先输入你想检索的问题"),
		})
	}
	return all
}

func (a *App) submitHomeMorph(c *ui.Context, sp *space.Space, spec homeMorphActionSpec) {
	if sp == nil || sp.IsExternal() {
		return
	}
	h := &a.home
	draft := &a.session(sp.ID).morphDrafts[spec.id]
	val := strings.TrimSpace(draft.text)
	if val == "" {
		draft.invalid = true
		draft.shakeAt = c.Now()
		h.morphFocus = true
		return
	}
	now := today()

	switch spec.id {
	case homeActNote:
		rel, err := a.appendQuickCapture(sp, val, draft.choice, now)
		if err != nil {
			a.notify("保存失败。%v", err)
			return
		}
		h.justCaptured = rel
		h.successText = i18n.T("已记下")
	case homeActDoc:
		rel, err := a.createDeskDoc(sp, val, draft.choice)
		if err != nil {
			a.notify("新建「%s」失败。%v", val, err)
			return
		}
		h.justCaptured = rel
		h.successText = i18n.T("已创建")
		c.ToastAction(fmt.Sprintf(i18n.T("已创建《%s》"), vault.Title(rel)), i18n.T("打开"), func() {
			a.openIn(sp, rel)
		})
	case homeActBoard:
		rel, err := a.createDeskBoard(sp, val, draft.choice)
		if err != nil {
			a.notify("新建白板失败。%v", err)
			return
		}
		h.justCaptured = rel
		h.successText = i18n.T("已创建")
		c.ToastAction(fmt.Sprintf(i18n.T("已创建《%s》"), vault.Title(rel)), i18n.T("打开"), func() {
			a.openIn(sp, rel)
		})
	case homeActAsk:
		a.qa.input = val
		a.qa.open = true
		a.qa.focusInput = true
		h.successText = i18n.T("已就绪")
	}

	draft.text = ""
	draft.invalid = false
	h.beaverNodAt = c.Now()
	h.successAt = c.Now()
	a.setMorphView(homeMorphSuccess, spec.id)
}

func (a *App) appendQuickCapture(sp *space.Space, text string, choice int, now time.Time) (string, error) {
	stamp := now.Format("15:04")
	entry := stamp + " · " + text
	separator := "\n\n"
	var rel string
	var created bool
	var err error
	if choice == 1 {
		rel = "灵感摘录.md"
		if i18n.English() {
			rel = "Ideas Inbox.md"
		}
		entry = "- **" + stamp + "** " + strings.ReplaceAll(text, "\n", " ")
		separator = "\n"
		created, err = a.createCaptureFile(sp, rel, "# "+vault.Title(rel)+"\n\n"+entry+"\n")
	} else {
		if choice == 2 {
			entry = "- [ ] " + strings.ReplaceAll(text, "\n", " ")
		}
		rel, created, err = a.ensureDailyNote(sp, now, entry)
	}
	if err != nil {
		return "", err
	}
	if !created {
		if err := a.appendDeskEntry(sp, rel, entry, separator); err != nil {
			return "", err
		}
	}
	if choice != 1 {
		sp.SetExpanded(templates.Folder(), true)
	}
	a.search.writeSeq++
	a.refreshTree()
	a.refreshSearch()
	return rel, nil
}

// appendDeskEntry saves only the capture target. The normal document save path
// checks for external edits, preserves line endings and records version history.
func (a *App) appendDeskEntry(sp *space.Space, rel, entry, separator string) error {
	d := a.residentDocument(sp.ID, rel)
	if d != nil {
		if d.ed.ReadOnly {
			return errors.New(i18n.T("只读"))
		}
		d.waitAsyncSave()
	}
	raw, err := vault.Read(sp.Root, rel)
	if err != nil {
		return err
	}
	if d == nil {
		// Keep the original Markdown bytes when appending to a closed file.
		d = a.openDoc(sp, rel, raw, vault.IsMarkdown(rel))
		defer d.close()
	}
	if d.loadErr != nil {
		return d.loadErr
	}
	if d.conflict || d.diskText != raw {
		return errConflict
	}
	if d.missing {
		return errMissing
	}
	if d.source && !d.isArcmd() {
		d.ensureSourceInit()
		d.flushSourcePreviewEdits(true)
		before := d.preview
		d.preview = strings.TrimRight(before, "\r\n") + separator + entry + "\n"
		if err := d.save(); err != nil {
			d.preview = before
			d.noteSourceText()
			return err
		}
	} else {
		d.ed.UnmarkText()
		d.syncSourceToModel()
		engine := d.ed.Engine
		anchor, caret := d.ed.Positions()
		engine.InsertAt(len(engine.Doc.Blocks), editor.ImportMarkdown(entry).Blocks...)
		engine.SetSelection(anchor, caret)
		d.refreshSourceFromModel()
		if err := d.save(); err != nil {
			engine.Undo()
			d.refreshSourceFromModel()
			return err
		}
	}
	return nil
}

func (a *App) createDeskDoc(sp *space.Space, title string, choice int) (string, error) {
	var body string
	switch choice {
	case 1:
		if i18n.English() {
			body = fmt.Sprintf("# %s\n\n## Key Ideas\n\n\n## Highlights & Notes\n\n", title)
		} else {
			body = fmt.Sprintf("# %s\n\n## 核心观点\n\n\n## 摘录与思考\n\n", title)
		}
	case 2:
		if i18n.English() {
			body = fmt.Sprintf("# %s\n\n## Highlights\n\n\n## Next Week\n\n", title)
		} else {
			body = fmt.Sprintf("# %s\n\n## 本周进展\n\n\n## 下周计划\n\n", title)
		}
	default:
		body = fmt.Sprintf("# %s\n\n", title)
	}
	rel, err := vault.CreateFile(sp.Root, "", title, ".md", a.formatNewMarkdown(body))
	if err != nil {
		return "", err
	}
	a.search.writeSeq++
	a.refreshTree()
	a.refreshSearch()
	return rel, nil
}

func (a *App) createDeskBoard(sp *space.Space, title string, choice int) (string, error) {
	scene := whiteboard.NewScene()
	if choice == 1 {
		scene.AppState.GridModeEnabled = new(false)
	} else if choice == 2 {
		scene = whiteboard.StarterScene()
	}
	content, err := whiteboard.ExportEmbeddedSVG(scene, whiteboardSVGPalette(pageStyle(false).Whiteboard))
	if err != nil {
		return "", err
	}
	rel, err := vault.CreateFile(sp.Root, "", title, vault.ExtWhiteboard, content)
	if err != nil {
		return "", err
	}
	a.search.writeSeq++
	a.refreshTree()
	a.refreshSearch()
	return rel, nil
}

// spaceHomeView renders the Space Desk inside the rounded paper card when no
// document is open in an ordinary Space.
func (a *App) spaceHomeView(c *ui.Context, sp *space.Space, cardWidth float32) {
	now := today()
	uiNow := c.Now()
	h := &a.home
	if h.rangeMode == "" {
		h.rangeMode = "7d"
	}
	if a.modalBlocksSidebarKeys() && (h.morphView == homeMorphMenu || h.morphView == homeMorphComposer) {
		h.morphView = homeMorphFAB
		h.morphGrowing = false
		h.submitPending = false
	}
	if h.morphView == homeMorphSuccess {
		if a.reduceMotion {
			if uiNow.Sub(h.successAt) >= homeMorphResetDur {
				h.morphView = homeMorphFAB
			} else {
				c.After(homeMorphResetDur - uiNow.Sub(h.successAt))
			}
		} else if rem := homeMorphResetDur - uiNow.Sub(h.successAt); rem > 0 {
			if uiNow.Sub(h.successAt) < 420*time.Millisecond {
				c.After(16 * time.Millisecond)
			} else {
				c.After(rem)
			}
		} else {
			h.morphView = homeMorphFAB
		}
	}

	// Single-key shortcuts directly on the Space Desk when no input has focus.
	if h.morphView == homeMorphFAB && !h.unlinkedOpen && !a.modalBlocksSidebarKeys() && !c.FocusTakesText() && c.Modifiers() == 0 {
		switch {
		case c.Shortcut(0, ui.KeyN):
			a.setMorphView(homeMorphComposer, homeActNote)
		case c.Shortcut(0, ui.KeyC):
			a.setMorphView(homeMorphMenu, h.morphAction)
		}
	}

	data := a.ensureSpaceHomeData(sp, now)
	pal := spaceDeskColors(a.look.Dark, a.look)
	compact := cardWidth < 940
	padX := float32(40)
	padTop := float32(34)
	if compact {
		padX = 24
		padTop = 22
	}
	if cardWidth < mobilePhoneWidth {
		padX = 14
		padTop = 14
	}
	innerMaxW := float32(960)
	contentW := min(innerMaxW, max(min(float32(280), max(200, cardWidth-2*padX)), cardWidth-2*padX))

	root := ui.Scroll(c.Key("space-desk-scroll")).Grow(1).MinHeight(0).
		TrackScroll(&h.scroll).Background(pal.deskBg)
	root.Children(func() {
		ui.Column(c.Key("space-desk-outer")).WidthPercent(100).MinHeightPercent(100).
			AlignItems(ui.Center).Padding(padTop, padX, 22, padX).Children(func() {
			desk := ui.Column(c.Key("space-desk")).Width(contentW).Grow(1)
			desk.Children(func() {
				a.renderDeskHeader(c, sp, data, pal, compact)

				if data.loading || data.err != nil {
					return
				}
				if data.totalDocs == 0 {
					a.renderDeskEmpty(c, pal)
					return
				}

				secGap := float32(26)
				if compact {
					secGap = 18
				}
				ui.Box(c).Height(secGap)
				a.renderDeskPapers(c, sp, data, pal, contentW, compact)

				ui.Box(c).Height(secGap)
				a.renderDeskRhythm(c, data, pal, contentW, compact, now)

				ui.Spacer(c)
				ui.Box(c).Height(18)
				a.renderDeskFooter(c, sp, data, pal)
			})
		})
	})
}

func (a *App) renderDeskHeader(c *ui.Context, sp *space.Space, data spaceHomeData, pal spaceDeskPalette, compact bool) {
	h := &a.home
	now := today()
	uiNow := c.Now()

	dateFont := "Songti SC"
	if i18n.English() {
		dateFont = "Georgia"
	}
	dateSize := float32(28)
	padBot := float32(15)
	if compact {
		dateSize = 24
		padBot = 12
	}

	var pulse string
	switch {
	case data.loading:
		pulse = i18n.T("正在读取空间…")
	case data.err != nil:
		pulse = fmt.Sprintf(i18n.T("无法读取空间。%v"), data.err)
	case data.totalDocs == 0:
		pulse = fmt.Sprintf(i18n.T("%s · 新空间 · 0 篇文稿"), sp.Name)
	case data.todayTouched > 0:
		pulse = fmt.Sprintf(i18n.T("今天修改了 %d 篇文稿"), data.todayTouched)
	default:
		pulse = fmt.Sprintf(i18n.T("共 %d 篇文稿"), data.totalDocs)
	}

	header := ui.Row(c.Key("desk-letterhead")).WidthPercent(100).AlignItems(ui.End).
		Justify(ui.SpaceBetween).Gap(16).Padding(0, 0, padBot, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(pal.line)

	var slot ui.Element
	header.Children(func() {
		ui.Column(c.Key("lh-copy")).Grow(1).MinWidth(0).Gap(6).Children(func() {
			ui.Text(c, formatHomeDate(now)).Font(dateFont).FontSize(dateSize).FontWeight(600).
				TextColor(pal.ink).SingleLine()
			ui.Text(c, pulse).FontSize(13).TextColor(pal.muted).SingleLine()
		})

		ui.Row(c.Key("lh-right")).AlignItems(ui.End).Gap(12).Shrink(0).Children(func() {
			if bmp := homeBeaverBitmap(); bmp != nil && !compact {
				nodY := float32(0)
				if !h.beaverNodAt.IsZero() && !a.reduceMotion {
					const nodDur = 400 * time.Millisecond
					if el := uiNow.Sub(h.beaverNodAt); el >= 0 && el < nodDur {
						t := float64(el) / float64(nodDur)
						nodY = float32(math.Sin(t*math.Pi)) * 5
						c.After(16 * time.Millisecond)
					} else {
						h.beaverNodAt = time.Time{}
					}
				}
				tint := ui.Color{}
				if pal.dark {
					tint = ui.RGB(218, 214, 220)
				}
				ui.Box(c.Key("lh-beaver")).Size(80, 52).Margin(0, 0, 6-padBot, 0).Clip().Children(func() {
					ui.Box(c.Key("lh-beaver-art")).Size(80, 52).Draw(func(p *ui.Painter, r ui.Rect) {
						bw, bh := bmp.Size()
						if bw <= 0 || bh <= 0 {
							return
						}
						dst := ui.Rect{X: r.X + 2, Y: r.Y + 2 + nodY, W: 76, H: 64}
						p.ImageRegion(bmp, ui.Rect{W: float32(bw), H: float32(bh)}, dst, ui.ImageOptions{Tint: tint})
					})
				})
			}

			slot = ui.Box(c.Key("home-morph-slot")).Size(homeMorphFabW, homeMorphFabH).Shrink(0)
		})
	})

	if slot.Valid() {
		a.renderActionMorphOverlay(c, sp, slot, data.totalDocs > 0, pal)
	}
}

func (a *App) renderActionMorphOverlay(c *ui.Context, sp *space.Space, slot ui.Element, hasDocs bool, pal spaceDeskPalette) {
	h := &a.home
	actions := a.homeMorphActions(hasDocs)
	if h.morphMenuIdx >= len(actions) {
		h.morphMenuIdx = 0
	}

	targetW := float32(homeMorphFabW)
	targetH := float32(homeMorphFabH)
	radius := float32(9)

	var activeSpec homeMorphActionSpec
	for _, s := range actions {
		if s.id == h.morphAction {
			activeSpec = s
			break
		}
	}
	if activeSpec.label == "" && len(actions) > 0 {
		activeSpec = actions[0]
		h.morphAction = activeSpec.id
		h.submitPending = false
	}

	_, _, _, _, availW, _ := safeWindowBox(c)
	menuW := min(float32(homeMorphMenuW), max(220, availW-24))
	compW := min(float32(homeMorphComposerW), max(240, availW-24))

	switch h.morphView {
	case homeMorphMenu:
		targetW = menuW
		targetH = 48 + float32(len(actions))*54 + 8
		radius = 22
	case homeMorphComposer:
		targetW = compW
		fieldH := float32(42)
		if activeSpec.multiline {
			fieldH = float32(activeSpec.lines)*22 + 20
		}
		choiceH := float32(0)
		if len(activeSpec.choices) > 0 {
			choiceH = 62
		}
		targetH = 48 + fieldH + choiceH + 46 + 22
		radius = 24
	}

	ui.Overlay(c, func() {
		surface := ui.Column(c.Key("home-morph-surface")).Absolute().
			AttachTo(slot, ui.AnchorTopRight, ui.AnchorTopRight).Clip()

		springOpt := ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0}
		if h.morphGrowing {
			springOpt = ui.SpringOptions{Duration: 360 * time.Millisecond, Bounce: 0.14}
		}
		animW, animH := targetW, targetH
		if !a.reduceMotion {
			animW = surface.Spring("morph-w", targetW, springOpt)
			animH = surface.Spring("morph-h", targetH, springOpt)
		}
		surface.Size(animW, animH).Radius(radius)

		switch h.morphView {
		case homeMorphFAB, homeMorphSuccess:
			surface.Background(pal.sheetBg).Shadow(0, 1, 3, 0, pal.sheetShadow).
				DrawOver(func(p *ui.Painter, r ui.Rect) { p.Stroke(r, pal.line, radius, 1) })
		default:
			r := radius
			surface.Background(ui.Transparent).
				Border(1, pal.morphCardBorder).
				Shadow(0, 20, 48, -4, pal.morphCardShadow).
				Draw(func(p *ui.Painter, box ui.Rect) {
					paintSpaceDeskPopoverGlass(p, box, r, pal)
				})
			if a.useGlassBlur() {
				surface.Material(uiglass.Blur{Radius: 28})
			}
		}

		// Dismiss open Menu or Composer on outside pointer press.
		if (h.morphView == homeMorphMenu || h.morphView == homeMorphComposer) && surface.PressedOutside() {
			a.setMorphView(homeMorphFAB, h.morphAction)
			return
		}

		compTheme := documentTheme(pal.dark).WithAccent(pal.accent)
		compTheme.Focus = pal.accent.Alpha(0.24)
		compTheme.FocusRingWidth = 2
		compTheme.FocusRingOffset = 0
		surface.Children(func() {
			switch h.morphView {
			case homeMorphFAB:
				label := i18n.T("记一笔")
				btn := a.button(c, "morph-fab-btn", "", sbtnGhost, false).Label(label).
					Size(homeMorphFabW, homeMorphFabH).Radius(radius).
					PaddingX(9).Gap(6).Justify(ui.Start).
					FocusRingColor(pal.accent).FocusRingOffset(-2).
					Tooltip(i18n.T("新建与速记") + " (N)")
				if btn.Pressed() {
					btn.Background(pal.accentSoft)
				} else if btn.Hovered() {
					btn.Background(pal.sheetHoverTop)
				}
				btn.Children(func() {
					ui.Icon(c, iconPlus).FontSize(14).TextColor(pal.accent)
					ui.Text(c, label).FontSize(12.5).FontWeight(550).TextColor(pal.ink).NoWrap()
					ui.Spacer(c)
					ui.Box(c).Size(17, 17).Radius(4).Border(1, pal.lineStrong).Center().Children(func() {
						ui.Text(c, "N").FontSize(10.5).FontWeight(500).TextColor(pal.muted).NoWrap()
					})
				})
				if btn.Clicked() {
					a.setMorphView(homeMorphMenu, h.morphAction)
				}

			case homeMorphSuccess:
				btn := ui.Row(c.Key("morph-ok-btn")).Size(homeMorphFabW, homeMorphFabH).
					PaddingX(14).Gap(7).Center().Cursor(ui.CursorPointer).
					Role(ui.RoleButton).Label(h.successText)
				prog := float32(1)
				if !a.reduceMotion {
					el := c.Now().Sub(h.successAt)
					prog = min(1, max(0, float32(el)/float32(320*time.Millisecond)))
				}
				btn.Children(func() {
					checkBox := ui.Box(c.Key("morph-check")).Size(18, 18)
					checkBox.Draw(func(p *ui.Painter, r ui.Rect) {
						scale := r.W / 24
						p.Transform(ui.Translation(r.X, r.Y), 0, 0, func() {
							p.Transform(ui.Scaling(scale, scale), 0, 0, func() {
								trimmed := homeCheckPath.Trim(0, prog)
								trimmed.Cap(ui.RoundCap).Join(ui.RoundJoin)
								p.StrokePath(trimmed, 2.4, pal.accent)
							})
						})
					})
					ui.Text(c, h.successText).FontSize(12.5).FontWeight(500).TextColor(pal.ink).NoWrap()
				})
				if btn.Clicked() {
					a.setMorphView(homeMorphMenu, h.morphAction)
				}

			case homeMorphMenu:
				if c.Shortcut(0, ui.KeyEscape) {
					a.setMorphView(homeMorphFAB, h.morphAction)
					return
				}
				if c.Shortcut(0, ui.KeyDown) && len(actions) > 0 {
					h.morphMenuIdx = (h.morphMenuIdx + 1) % len(actions)
				}
				if c.Shortcut(0, ui.KeyUp) && len(actions) > 0 {
					h.morphMenuIdx = (h.morphMenuIdx - 1 + len(actions)) % len(actions)
				}
				if c.Shortcut(0, ui.KeyHome) && len(actions) > 0 {
					h.morphMenuIdx = 0
				}
				if c.Shortcut(0, ui.KeyEnd) && len(actions) > 0 {
					h.morphMenuIdx = len(actions) - 1
				}
				for idx, act := range actions {
					if c.Modifiers() == 0 && c.Shortcut(0, act.key) {
						h.morphMenuIdx = idx
						a.setMorphView(homeMorphComposer, act.id)
						return
					}
				}

				ui.Column(c.Key("morph-menu-face")).Width(homeMorphMenuW).Padding(10, 8, 8, 8).Children(func() {
					ui.Row(c.Key("morph-menu-head")).Height(30).Padding(0, 4, 0, 8).
						AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						ui.Text(c, i18n.T("新建与速记")).FontSize(13).FontWeight(650).TextColor(pal.muted).NoWrap()
						closeBtn := ui.Box(c.Key("morph-menu-close")).Size(28, 28).Radius(8).Center().
							Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("关闭"))
						if closeBtn.Hovered() {
							closeBtn.Background(pal.subtleBg)
						}
						closeBtn.Children(func() {
							ui.Icon(c, iconX).FontSize(15).TextColor(pal.faint)
						})
						if closeBtn.Clicked() {
							a.setMorphView(homeMorphFAB, h.morphAction)
						}
					})

					listBox := ui.Column(c.Key("morph-menu-list")).Gap(2).Role(ui.RoleMenu).Label(i18n.T("快捷新建动作"))
					hlTargetY := float32(h.morphMenuIdx) * 54
					hlY := hlTargetY
					if !a.reduceMotion {
						hlY = listBox.Spring("hl-y", hlTargetY, ui.SpringOptions{Duration: 200 * time.Millisecond, Bounce: 0.08})
					}
					listBox.Draw(func(p *ui.Painter, r ui.Rect) {
						pill := ui.Rect{X: r.X, Y: r.Y + hlY, W: r.W, H: 52}
						p.Fill(pill, pal.subtleBg, 13)
					})
					listBox.Children(func() {
						for idx, act := range actions {
							item := act
							i := idx
							active := i == h.morphMenuIdx
							row := ui.Row(c.Key(fmt.Sprintf("morph-act-%d", item.id))).Height(52).
								Padding(0, 10).Radius(13).Gap(11).AlignItems(ui.Center).
								Cursor(ui.CursorPointer).Focusable().Role(ui.RoleMenuItem).Label(item.label)
							if row.Hovered() {
								h.morphMenuIdx = i
								active = true
							}
							row.Children(func() {
								ui.Box(c).Size(34, 34).Radius(10).Background(pal.accentSoft).Center().Shrink(0).Children(func() {
									ui.Icon(c, item.icon).FontSize(16).TextColor(pal.accent)
								})
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, item.label).FontSize(13.5).FontWeight(600).TextColor(pal.ink).SingleLine()
									ui.Text(c, item.desc).FontSize(12).TextColor(pal.faint).SingleLine()
								})
								kbdBg := pal.morphTrackBg
								kbdInk := pal.muted
								if active {
									kbdBg = pal.morphPillBg
									kbdInk = pal.ink
								}
								ui.Box(c).Padding(2, 7).Radius(6).Background(kbdBg).Shrink(0).Children(func() {
									ui.Text(c, item.shortcut).FontSize(12).FontWeight(600).TextColor(kbdInk).NoWrap()
								})
							})
							if row.Clicked() {
								h.morphMenuIdx = i
								a.setMorphView(homeMorphComposer, item.id)
							}
						}
					})
				})

			case homeMorphComposer:
				if c.Shortcut(0, ui.KeyEscape) {
					a.setMorphView(homeMorphMenu, h.morphAction)
					return
				}
				draft := &a.session(sp.ID).morphDrafts[activeSpec.id]
				if len(activeSpec.choices) > 0 && draft.choice >= len(activeSpec.choices) {
					draft.choice = 0
				}

				shakeX := float32(0)
				if !draft.shakeAt.IsZero() && !a.reduceMotion {
					const shakeDur = 280 * time.Millisecond
					if el := c.Now().Sub(draft.shakeAt); el >= 0 && el < shakeDur {
						u := float64(el) / float64(shakeDur)
						shakeX = float32(math.Sin(u*math.Pi*4)*(1-u)) * 4.5
						c.After(16 * time.Millisecond)
					} else {
						draft.shakeAt = time.Time{}
					}
				}

				ui.Themed(c.Key("morph-comp-theme"), compTheme).Background(ui.Transparent).Children(func() {
					comp := ui.Column(c.Key(fmt.Sprintf("morph-comp-%d", activeSpec.id))).
						Width(compW).Padding(12, 14, 14, 14).Translate(shakeX, 0)
					comp.Children(func() {
						// 1. Header: Back + Title + Close
						ui.Row(c.Key("comp-head")).Height(30).Margin(0, 0, 8, 0).
							AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								backBtn := ui.Box(c.Key("morph-back")).Size(28, 28).Radius(8).Center().
									Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).
									Label(i18n.T("返回动作菜单")).Tooltip("Esc")
								if backBtn.Hovered() {
									backBtn.Background(pal.subtleBg)
								}
								backBtn.Children(func() {
									ui.Icon(c, iconBack).FontSize(15).TextColor(pal.muted)
								})
								if backBtn.Clicked() {
									a.setMorphView(homeMorphMenu, h.morphAction)
								}
								ui.Text(c, activeSpec.label).FontSize(14).FontWeight(650).TextColor(pal.ink).NoWrap()
							})
							closeBtn := ui.Box(c.Key("morph-comp-close")).Size(28, 28).Radius(8).Center().
								Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("关闭"))
							if closeBtn.Hovered() {
								closeBtn.Background(pal.subtleBg)
							}
							closeBtn.Children(func() {
								ui.Icon(c, iconX).FontSize(15).TextColor(pal.faint)
							})
							if closeBtn.Clicked() {
								a.setMorphView(homeMorphFAB, h.morphAction)
							}
						})

						// 2. Input / TextArea field
						borderCol := pal.morphFieldBorder
						if draft.invalid {
							borderCol = pal.accent
						}
						var submitted bool
						if activeSpec.multiline {
							in := a.textArea(c.Key(fmt.Sprintf("morph-ta-%d", activeSpec.id)), &draft.text).
								Lines(activeSpec.lines, activeSpec.lines).
								Placeholder(activeSpec.placeholder).Label(activeSpec.label).
								FontSize(14).TextColor(pal.ink).
								Background(pal.morphFieldBg).Radius(12).
								Border(1, borderCol).Padding(9, 12).WidthPercent(100)
							in.OnTextKey(func(k ui.TextKey) bool {
								if k.Key == ui.KeyEnter && k.Mods == 0 {
									// OnTextKey runs between frames without a *ui.Context; defer
									// submission to the next frame so submitHomeMorph can run normally.
									h.submitPending = true
									return true
								}
								return false
							})
							if h.morphFocus {
								in.Focus(ui.FocusOptions{PreventScroll: true})
								h.morphFocus = false
							}
							if in.Focused() {
								in.Background(pal.morphFieldFocusBg).BorderColor(pal.accent)
							}
							if in.Changed() && draft.invalid && strings.TrimSpace(draft.text) != "" {
								draft.invalid = false
							}
							if h.submitPending {
								h.submitPending = false
								submitted = true
							} else if in.Shortcut(ui.Cmd, ui.KeyEnter) {
								submitted = true
							}
						} else {
							in := a.textInput(c.Key(fmt.Sprintf("morph-in-%d", activeSpec.id)), &draft.text).
								Height(40).
								Placeholder(activeSpec.placeholder).Label(activeSpec.label).
								FontSize(14).TextColor(pal.ink).
								Background(pal.morphFieldBg).Radius(12).
								Border(1, borderCol).Padding(8, 12).WidthPercent(100)
							if h.morphFocus {
								in.Focus(ui.FocusOptions{PreventScroll: true})
								h.morphFocus = false
							}
							if in.Focused() {
								in.Background(pal.morphFieldFocusBg).BorderColor(pal.accent)
							}
							if in.Changed() && draft.invalid && strings.TrimSpace(draft.text) != "" {
								draft.invalid = false
							}
							if in.Submitted() {
								submitted = true
							}
						}

						// 3. Optional Segmented Choices with Spring-Sliding Pill
						if n := len(activeSpec.choices); n > 0 {
							ui.Column(c.Key("comp-choices")).Margin(10, 0, 0, 0).Gap(5).Children(func() {
								ui.Text(c, activeSpec.choiceTitle).FontSize(12).FontWeight(500).TextColor(pal.faint)
								trackW := compW - 28
								segW := (trackW - 6) / float32(n)
								track := ui.Row(c.Key("choice-track")).Width(trackW).Height(34).Padding(3).
									Radius(17).Background(pal.morphTrackBg).
									Role(ui.RoleRadioGroup).Label(activeSpec.choiceTitle)
								pillXTarget := float32(draft.choice) * segW
								pillX := pillXTarget
								if !a.reduceMotion {
									pillX = track.Spring("choice-x", pillXTarget, ui.SpringOptions{Duration: 210 * time.Millisecond, Bounce: 0.08})
								}
								track.Draw(func(p *ui.Painter, r ui.Rect) {
									pr := ui.Rect{X: r.X + 3 + pillX, Y: r.Y + 3, W: segW, H: r.H - 6}
									p.Shadow(pr, 14, 0, 1, 4, 0, pal.morphPillShadow)
									p.Fill(pr, pal.morphPillBg, 14)
								})
								track.Children(func() {
									for idx, ch := range activeSpec.choices {
										ci := idx
										checked := ci == draft.choice
										cb := ui.Box(c.Key(fmt.Sprintf("ch-%d", ci))).Grow(1).Basis(0).Height(28).
											Radius(14).Center().Cursor(ui.CursorPointer).Focusable().
											Role(ui.RoleRadio).Checked(checked).Label(ch)
										ink := pal.muted
										weight := 500
										if checked {
											ink = pal.ink
											weight = 650
										}
										cb.Children(func() {
											ui.Text(c, ch).FontSize(12.5).FontWeight(weight).TextColor(ink).SingleLine()
										})
										if cb.Clicked() {
											draft.choice = ci
											h.morphFocus = true
										}
									}
								})
							})
						}

						// 4. Footer: Status/Error Hint + High-Contrast Submit Pill
						ui.Row(c.Key("comp-foot")).Margin(12, 0, 0, 0).AlignItems(ui.Center).
							Justify(ui.SpaceBetween).Gap(10).Children(func() {
							hint := i18n.T("按回车立即创建")
							if activeSpec.multiline {
								hint = i18n.T("回车直接提交 · Shift+回车换行")
							}
							hintCol := pal.faint
							hintWeight := 400
							if draft.invalid {
								hint = activeSpec.emptyHint
								hintCol = pal.accent
								hintWeight = 600
							}
							ui.Text(c, hint).FontSize(12).FontWeight(hintWeight).TextColor(hintCol).
								SingleLine().Shrink(1).MinWidth(0)

							sub := ui.Row(c.Key("morph-submit")).Height(34).Padding(0, 15).Radius(17).Gap(6).
								AlignItems(ui.Center).Shrink(0).Background(pal.morphSubmitBg).
								Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(activeSpec.submitLabel)
							if sub.Hovered() {
								sub.Opacity(0.92)
							}
							sub.Children(func() {
								ui.Text(c, activeSpec.submitLabel).FontSize(13).FontWeight(600).
									TextColor(pal.morphSubmitInk).NoWrap()
								ui.Icon(c, iconCornerDownLeft).FontSize(13.5).TextColor(pal.morphSubmitInk)
							})
							if sub.Clicked() {
								submitted = true
							}
						})

						if submitted {
							a.submitHomeMorph(c, sp, activeSpec)
						}
					})
				})
			}
		})
	})
}

func (a *App) renderDeskEmpty(c *ui.Context, pal spaceDeskPalette) {
	ui.Column(c.Key("desk-empty")).Grow(1).Center().Gap(10).Padding(48, 24).Children(func() {
		ui.Box(c).Size(48, 58).Radius(8).Background(pal.sheetBg).
			Border(1, pal.lineStrong).Shadow(0, 4, 12, 0, pal.sheetShadow).Center().
			Margin(0, 0, 4, 0).Children(func() {
			ui.Icon(c, iconPencil).FontSize(20).TextColor(pal.accent)
		})
		font := "Songti SC"
		if i18n.English() {
			font = "Georgia"
		}
		ui.Text(c, i18n.T("这是一张尚未落墨的新书桌")).Font(font).FontSize(17).FontWeight(600).
			TextColor(pal.ink).TextAlign(ui.Center)
		ui.Text(c, i18n.T("点击右上角「+ 记一笔」（或按快捷键 N）展开速记面板，写下第一句话会自动创建今日笔记。")).
			FontSize(13).LineHeight(1.6).TextColor(pal.faint).MaxWidth(380).TextAlign(ui.Center)
		btn := ui.Row(c.Key("desk-empty-start")).Height(34).Padding(0, 16).Radius(17).Gap(6).
			Margin(6, 0, 0, 0).AlignItems(ui.Center).Background(pal.accentSoft).
			Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("随手记下第一句"))
		btnInk := pal.accent
		if btn.Hovered() {
			btn.Background(pal.accent)
			btnInk = pal.successInk
		}
		btn.Children(func() {
			ui.Icon(c, iconPencil).FontSize(14).TextColor(btnInk)
			ui.Text(c, i18n.T("随手记下第一句")).FontSize(13).FontWeight(600).TextColor(btnInk).NoWrap()
		})
		if btn.Clicked() {
			a.setMorphView(homeMorphComposer, homeActNote)
		}
	})
}

func (a *App) renderDeskPapers(c *ui.Context, sp *space.Space, data spaceHomeData, pal spaceDeskPalette, contentW float32, compact bool) {
	ui.Column(c.Key("desk-papers")).Gap(11).Children(func() {
		ui.Row(c.Key("papers-head")).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, i18n.T("最近文档")).FontSize(14.5).FontWeight(650).TextColor(pal.ink)
			allBtn := ui.Row(c.Key("papers-all")).Height(26).Padding(0, 7).Margin(0, -7, 0, 0).
				Radius(6).Gap(3).AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Focusable().Role(ui.RoleButton).Label(fmt.Sprintf(i18n.T("浏览全部 %d 篇"), data.totalDocs))
			if allBtn.Hovered() {
				allBtn.Background(pal.subtleBg)
			}
			allBtn.Children(func() {
				ui.Text(c, fmt.Sprintf(i18n.T("浏览全部 %d 篇"), data.totalDocs)).FontSize(12.5).
					FontWeight(500).TextColor(pal.muted).NoWrap()
				ui.Icon(c, iconChevronRight).FontSize(13.5).TextColor(pal.muted)
			})
			if allBtn.Clicked() {
				a.openPalette()
			}
		})

		cols := 4
		if contentW < 700 {
			cols = 2
		}
		gap := float32(16)
		sheetH := float32(140)
		if compact {
			gap = 14
			sheetH = 120
		}

		grid := ui.Grid(c.Key("papers-grid")).Columns(cols).Gap(gap)
		grid.Children(func() {
			now := today()
			for _, item := range data.cards {
				detail := item.kindDetail
				if detail == "" {
					detail = fmt.Sprintf("%s %s", formatCommaInt(item.words), i18n.T("字"))
				}
				tip := item.rel + " · " + item.modified.Local().Format("2006-01-02 15:04") + " · " + detail
				wrap := ui.Column(c.Key("paper:" + item.rel)).Gap(8).
					Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(item.title).Tooltip(tip)
				hovered := wrap.Hovered()
				dt := documentTheme(pal.dark)
				pg := pageStyle(pal.dark)

				wrap.Children(func() {
					isHov := hovered
					sheet := ui.Column(c.Key("sheet")).Height(sheetH).Padding(12, 13, 10, 13).
						Radius(10).Clip().
						Background(ui.Transparent).
						Draw(func(p *ui.Painter, r ui.Rect) {
							paintSpaceDeskSheet(p, r, 10, pal, isHov)
						})
					if hovered {
						sheet.Border(1, pal.sheetBorderHover).Shadow(0, 8, 20, -2, pal.sheetShadowHover).Translate(0, -2)
					} else {
						sheet.Border(1, pal.sheetBorder).Shadow(0, 2, 7, 0, pal.sheetShadow)
					}
					sheet.Children(func() {
						a.renderPaperSheetPreview(c, item, pal, dt, pg, compact)
					})

					ui.Row(c.Key("cap")).Gap(7).AlignItems(ui.Start).Children(func() {
						ui.Box(c).Size(16, 20).Center().Shrink(0).Children(func() {
							fileIcon(c, item.rel, a.iconTitle(sp.ID, item.rel), 14.5)
						})
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, item.title).FontSize(13.5).FontWeight(600).
								TextColor(pal.ink).SingleLine()
							sub := homeTimeAgo(item.modified, now) + " · " + item.folder
							ui.Text(c, sub).FontSize(12).TextColor(pal.faint).SingleLine()
						})
					})
				})

				if wrap.Clicked() {
					a.open(item.rel)
				}
			}
		})
	})
}

func (a *App) renderPaperSheetPreview(c *ui.Context, item spaceHomeCard, pal spaceDeskPalette, dt *ui.Theme, pg editor.Page, compact bool) {
	switch item.kind {
	case "board":
		canvas := ui.Box(c.Key("wb-canvas")).Grow(1).WidthPercent(100)
		canvas.Draw(func(p *ui.Painter, r ui.Rect) {
			// Respect the stored canvas background in the thumbnail, too.
			if item.boardScene == nil || item.boardScene.AppState.GridVisible() {
				for y := r.Y + 4; y < r.Y+r.H-2; y += 10 {
					for x := r.X + 4; x < r.X+r.W-2; x += 10 {
						p.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: 1.5}, pal.wbDot, 0.75)
					}
				}
			}
			if item.boardScene != nil && len(item.boardScene.Elements) > 0 {
				editor.PaintSceneFit(p, r, item.boardScene, pg.Whiteboard, dt, 6)
				return
			}
			// Minimal schematic motif when a whiteboard is freshly created and empty
			cx, cy := r.X+r.W*0.5, r.Y+r.H*0.5
			leftBox := ui.Rect{X: cx - 58, Y: cy - 22, W: 48, H: 26}
			botBox := ui.Rect{X: cx - 18, Y: cy + 8, W: 54, H: 22}
			p.Fill(leftBox, pal.accentSoft, 6)
			p.Stroke(leftBox, pal.accent, 6, 1.3)
			p.Fill(botBox, pal.sheetBg, 6)
			p.Stroke(botBox, pal.muted, 6, 1.3)
			var cir ui.Path
			cir.Circle(cx+44, cy-9, 13)
			p.StrokePath(&cir, 1.3, pal.muted)
			p.Line(leftBox.X+leftBox.W, cy-9, cx+31, cy-9, 1.2, pal.muted)
		})

	case "db":
		ui.Column(c.Key("db-mini")).Grow(1).Gap(0).Children(func() {
			ui.Row(c).Height(20).AlignItems(ui.Center).Justify(ui.SpaceBetween).
				BorderWidth(0, 0, 1, 0).BorderColor(pal.line).Padding(0, 2, 3, 2).Children(func() {
				ui.Text(c, i18n.T("条目")).FontSize(11.5).FontWeight(500).TextColor(pal.faint)
				ui.Text(c, i18n.T("状态")).FontSize(11.5).FontWeight(500).TextColor(pal.faint)
			})
			maxR := min(3, len(item.dbRows))
			for i := 0; i < maxR; i++ {
				r := item.dbRows[i]
				rowEl := ui.Row(c.Key(fmt.Sprintf("dbr-%d", i))).Height(26).AlignItems(ui.Center).
					Justify(ui.SpaceBetween).Gap(8).Padding(0, 2)
				if i < maxR-1 {
					rowEl.BorderWidth(0, 0, 1, 0).BorderColor(pal.line)
				}
				rowEl.Children(func() {
					ui.Text(c, r.title).FontSize(11.5).TextColor(pal.ink).SingleLine().Shrink(1).MinWidth(0)
					if r.status != "" {
						bg, ink := pal.subtleBg, pal.muted
						w := 500
						if r.accent {
							bg, ink = pal.accentSoft, pal.accent
							w = 600
						}
						ui.Box(c).Padding(1, 6).Radius(5).Background(bg).Shrink(0).Children(func() {
							ui.Text(c, r.status).FontSize(11).FontWeight(w).TextColor(ink).SingleLine()
						})
					}
				})
			}
		})

	case "pdf", "book", "mdz":
		ui.Column(c.Key("doc-badge-preview")).Grow(1).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Box(c).Padding(1, 6).Radius(4).Background(pal.accentSoft).Children(func() {
					ui.Text(c, item.kindBadge).FontSize(11).FontWeight(700).TextColor(pal.accent).NoWrap()
				})
				if item.kindDetail != "" {
					ui.Text(c, item.kindDetail).FontSize(11.5).TextColor(pal.faint).SingleLine()
				}
			})
			ex := item.excerpt
			if ex == "" {
				ex = item.title
			}
			lines := 3
			if compact {
				lines = 2
			}
			ui.Text(c, ex).FontSize(12).LineHeight(1.5).TextColor(pal.muted).MaxLines(lines)
		})

	default:
		lines := 5
		if compact {
			lines = 4
		}
		spans := buildExcerptSpans(item.excerpt, pal)
		if len(spans) == 0 {
			spans = []ui.Span{{Text: item.title, Color: pal.faint, Size: 12.5}}
		}
		ui.RichText(c, spans...).FontSize(12.5).LineHeight(1.58).MaxLines(lines)
	}
}

func buildExcerptSpans(text string, pal spaceDeskPalette) []ui.Span {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	links := wiki.Links(text)
	if len(links) == 0 {
		return []ui.Span{{Text: text, Color: pal.muted, Size: 12.5}}
	}
	var spans []ui.Span
	pos := 0
	for _, l := range links {
		if l.Start > pos {
			spans = append(spans, ui.Span{Text: text[pos:l.Start], Color: pal.muted, Size: 12.5})
		}
		spans = append(spans, ui.Span{Text: text[l.Start:l.End], Color: pal.accent, Size: 12.5, Weight: 550})
		pos = l.End
	}
	if pos < len(text) {
		spans = append(spans, ui.Span{Text: text[pos:], Color: pal.muted, Size: 12.5})
	}
	return spans
}

func (a *App) renderDeskRhythm(c *ui.Context, data spaceHomeData, pal spaceDeskPalette, contentW float32, compact bool, now time.Time) {
	h := &a.home
	ui.Column(c.Key("desk-rhythm")).Gap(14).Padding(18, 0, 0, 0).
		BorderWidth(1, 0, 0, 0).BorderColor(pal.line).Children(func() {
		// Header + [近 7 天 | 30 天 | 日历] tabs
		ui.Row(c.Key("rhythm-head")).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, i18n.T("写作节奏")).FontSize(14.5).FontWeight(650).TextColor(pal.ink)
			ui.Row(c.Key("rhythm-tabs")).Gap(12).AlignItems(ui.Center).
				Role(ui.RoleRadioGroup).Label(i18n.T("统计视图")).Children(func() {
				for _, tab := range []struct {
					id, label string
				}{
					{"7d", i18n.T("近 7 天")},
					{"30d", i18n.T("30 天")},
					{"cal", i18n.T("日历")},
				} {
					tid := tab.id
					on := h.rangeMode == tid
					tb := ui.Box(c.Key("rtab-"+tid)).Padding(2, 1).
						BorderWidth(0, 0, 1.5, 0).BorderColor(ui.Transparent).
						Cursor(ui.CursorPointer).Focusable().Role(ui.RoleRadio).Checked(on).Label(tab.label)
					ink := pal.faint
					weight := 500
					if on {
						tb.BorderColor(pal.accentFill)
						ink = pal.ink
						weight = 650
					} else if tb.Hovered() {
						ink = pal.ink
					}
					tb.Children(func() {
						ui.Text(c, tab.label).FontSize(12).FontWeight(weight).TextColor(ink).NoWrap()
					})
					if tb.Clicked() {
						h.rangeMode = tid
					}
				}
			})
		})

		counts, dates := data.days7[:], data.dates7[:]
		activityLabel := i18n.T("近 7 天有 %d 天更新")
		if h.rangeMode == "30d" {
			counts, dates = data.days30[:], data.dates30[:]
			activityLabel = i18n.T("近 30 天有 %d 天更新")
		}
		docs, activeDays := 0, 0
		if h.rangeMode == "cal" {
			docs, activeDays = data.halfDocs, data.halfActive
			activityLabel = i18n.T("近半年有 %d 天更新")
		} else {
			for _, count := range counts {
				docs += count
				if count > 0 {
					activeDays++
				}
			}
		}

		stacked := contentW < 640
		body := ui.Row(c.Key("rhythm-body")).Gap(28).AlignItems(ui.Center)
		if stacked {
			body.Column().Gap(12).AlignItems(ui.Stretch)
		}
		body.Children(func() {
			summary := ui.Column(c.Key("rhythm-summary")).Gap(4).
				Tooltip(i18n.T("按文档最后修改日期统计"))
			if stacked {
				summary.Row().AlignItems(ui.Baseline).Gap(12).Wrap()
			} else {
				summary.Width(184).Shrink(0)
			}
			summary.Children(func() {
				ui.Row(c).AlignItems(ui.Baseline).Gap(5).Children(func() {
					ui.Text(c, formatCommaInt(docs)).FontSize(30).FontWeight(650).
						FontFeatures("tnum").TextColor(pal.ink).NoWrap()
					ui.Text(c, i18n.T("篇文档更新")).FontSize(13).TextColor(pal.muted).NoWrap()
				})
				ui.Text(c, fmt.Sprintf(activityLabel, activeDays)).FontSize(12.5).TextColor(pal.muted)
			})
			plot := ui.Column(c.Key("rhythm-plot")).MinWidth(0)
			if !stacked {
				plot.Grow(1)
			}
			plot.Children(func() {
				if h.rangeMode == "cal" {
					a.renderHalfYearCalendar(c, data, pal, compact, now)
				} else {
					a.renderCapsuleBarChart(c, counts, dates, pal, compact, now)
				}
			})
		})
	})
}

func (a *App) renderCapsuleBarChart(c *ui.Context, vals []int, dates []time.Time, pal spaceDeskPalette, compact bool, now time.Time) {
	h := &a.home
	n := len(vals)
	if n == 0 {
		return
	}
	maxVal := 0
	sum := 0
	for _, v := range vals {
		sum += v
		if v > maxVal {
			maxVal = v
		}
	}
	top := niceChartCeiling(maxVal)
	avg := float32(sum) / float32(n)

	plotH := float32(112)
	if compact {
		plotH = 92
	}
	const rightAxisW = 50
	const xAxisH = 22

	chart := ui.Box(c.Key(fmt.Sprintf("bar-chart-%d", n))).WidthPercent(100).Height(plotH + xAxisH).
		Role(ui.RoleImage).Label(i18n.T("按日更新的文档数"))
	hoverIdx := -1
	if !compact && !isMobileOS(runtime.GOOS) {
		px, py, inside := chart.PointerPosition()
		if inside {
			b := chart.LayoutBounds()
			plotW := max(40, b.W-rightAxisW)
			localX, localY := px, py
			if localX >= 0 && localX <= plotW && localY >= 0 && localY <= plotH {
				hoverIdx = min(n-1, max(0, int((localX/plotW)*float32(n))))
			}
		}
	}
	h.hoverBarIdx = hoverIdx

	chart.Draw(func(p *ui.Painter, r ui.Rect) {
		plotW := max(40, r.W-rightAxisW)
		slot := plotW / float32(n)
		bw := float32(14)
		if n > 20 {
			bw = max(5.5, slot*0.54)
		}

		// Top ceiling dashed line
		drawDashedHLine(p, r.X, r.X+plotW, r.Y+1, pal.line, 3, 3)

		// Average line
		avgY := r.Y + plotH
		if avg > 0 {
			avgY = r.Y + plotH - (avg/float32(top))*plotH
			drawDashedHLine(p, r.X, r.X+plotW, avgY, pal.muted.Alpha(0.45), 2, 3)
		}

		// Y-axis labels
		topLabel := formatAxisK(top)
		tl := ui.ShapeText(topLabel, ui.Font{Family: "system-ui", Size: 11.5}, rightAxisW)
		tw, _ := tl.Size()
		p.TextLayout(tl, r.X+r.W-tw, r.Y, pal.faint)

		if avg > 0 {
			avgText := fmt.Sprintf(i18n.T("均 %s"), strings.TrimSuffix(fmt.Sprintf("%.1f", avg), ".0"))
			al := ui.ShapeText(avgText, ui.Font{Family: "system-ui", Size: 11.5, Weight: 600}, rightAxisW)
			aw, ah := al.Size()
			ay := min(r.Y+plotH-ah, max(r.Y+16, avgY-ah*0.5))
			p.TextLayout(al, r.X+r.W-aw, ay, pal.muted)
		}

		// Bars
		for i, v := range vals {
			bh := float32(4)
			if v > 0 {
				bh = max(4, (float32(v)/float32(top))*plotH)
			}
			bx := r.X + float32(i)*slot + (slot-bw)*0.5
			by := r.Y + plotH - bh
			fill := pal.barZero
			if i == n-1 {
				fill = pal.accentFill
			} else if v > 0 {
				fill = pal.barRest
			}
			p.Fill(ui.Rect{X: bx, Y: by, W: bw, H: bh}, fill, bw*0.5)
		}

		// X-axis ticks
		var ticks []int
		if n == 7 {
			ticks = []int{0, 1, 2, 3, 4, 5, 6}
		} else {
			ticks = []int{0, 9, 19, 29}
		}
		for _, idx := range ticks {
			if idx < 0 || idx >= len(dates) {
				continue
			}
			label := shortDayTick(dates[idx], now, n == 7)
			xl := ui.ShapeText(label, ui.Font{Family: "system-ui", Size: 11.5}, 60)
			lw, _ := xl.Size()
			cx := r.X + (float32(idx)+0.5)*slot
			lx := min(r.X+plotW-lw, max(r.X, cx-lw*0.5))
			p.TextLayout(xl, lx, r.Y+plotH+6, pal.faint)
		}

		// Hover tooltip pill
		if hoverIdx >= 0 && hoverIdx < n {
			v := vals[hoverIdx]
			bh := float32(4)
			if v > 0 {
				bh = max(4, (float32(v)/float32(top))*plotH)
			}
			valStr := i18n.T("无更新")
			if v > 0 {
				valStr = fmt.Sprintf(i18n.T("修改 %d 篇"), v)
			}
			tipText := fmt.Sprintf("%s · %s", shortDateLabel(dates[hoverIdx], now), valStr)
			tl := ui.ShapeText(tipText, ui.Font{Family: "system-ui", Size: 11.5, Weight: 500}, 220)
			tw, th := tl.Size()
			padX, padY := float32(8), float32(4)
			boxW, boxH := tw+2*padX, th+2*padY
			cx := r.X + (float32(hoverIdx)+0.5)*slot
			tx := min(r.X+plotW-boxW, max(r.X, cx-boxW*0.5))
			ty := max(r.Y, r.Y+plotH-bh-boxH-6)
			tipRect := ui.Rect{X: tx, Y: ty, W: boxW, H: boxH}
			p.Shadow(tipRect, 7, 0, 4, 12, 0, black.Alpha(0.18))
			p.Fill(tipRect, pal.tipBg, 7)
			p.TextLayout(tl, tx+padX, ty+padY, pal.tipInk)
		}
	})
}

func (a *App) renderHalfYearCalendar(c *ui.Context, data spaceHomeData, pal spaceDeskPalette, compact bool, now time.Time) {
	h := &a.home
	cellH := float32(11)
	gap := float32(3)
	if compact {
		cellH = 9.5
		gap = 2.5
	}
	const leftLabelW = 22
	const monthTrackH = 18
	gridH := 7*cellH + 6*gap

	calBox := ui.Box(c.Key("half-year-cal")).WidthPercent(100).Height(monthTrackH + gridH).
		Role(ui.RoleImage).Label(i18n.T("文档更新日历"))
	hoverCell := -1
	if !compact && !isMobileOS(runtime.GOOS) {
		px, py, inside := calBox.PointerPosition()
		if inside {
			b := calBox.LayoutBounds()
			gx := px - leftLabelW
			gy := py - monthTrackH
			gridW := max(60, b.W-leftLabelW)
			if gx >= 0 && gx <= gridW && gy >= 0 && gy <= gridH {
				col := min(25, max(0, int((gx/gridW)*26)))
				row := min(6, max(0, int((gy/gridH)*7)))
				idx := col*7 + row
				if idx >= 0 && idx < len(data.calCells) && !data.calCells[idx].isFuture {
					hoverCell = idx
				}
			}
		}
	}
	h.hoverCalIdx = hoverCell

	calBox.Draw(func(p *ui.Painter, r ui.Rect) {
		gridX := r.X + leftLabelW
		gridY := r.Y + monthTrackH
		gridW := max(60, r.W-leftLabelW)
		cellW := (gridW - 25*gap) / 26

		// Month labels along top
		prevCol := -3
		for _, m := range data.calMonths {
			if m.col-prevCol < 3 {
				continue
			}
			prevCol = m.col
			ml := ui.ShapeText(m.label, ui.Font{Family: "system-ui", Size: 11.5}, 52)
			mw, _ := ml.Size()
			mx := gridX + float32(m.col)*(cellW+gap)
			if m.col >= 24 {
				mx = r.X + r.W - mw
			}
			p.TextLayout(ml, mx, r.Y, pal.faint)
		}

		// Left weekday labels: Mon (1), Wed (3), Fri (5)
		for _, wd := range []struct {
			row   int
			label string
		}{
			{1, i18n.T("一")},
			{3, i18n.T("三")},
			{5, i18n.T("五")},
		} {
			wl := ui.ShapeText(wd.label, ui.Font{Family: "system-ui", Size: 11}, leftLabelW)
			_, wh := wl.Size()
			wy := gridY + float32(wd.row)*(cellH+gap) + (cellH-wh)*0.5
			p.TextLayout(wl, r.X, wy, pal.faint)
		}

		// 26 x 7 ink cells
		for idx, cell := range data.calCells {
			col := idx / 7
			row := idx % 7
			cx := gridX + float32(col)*(cellW+gap)
			cy := gridY + float32(row)*(cellH+gap)
			cr := ui.Rect{X: cx, Y: cy, W: cellW, H: cellH}
			if cell.isFuture {
				p.Stroke(cr, pal.line, 2.5, 1)
				continue
			}
			p.Fill(cr, pal.heat[cell.level], 2.5)
			if cell.isToday {
				p.Stroke(cr, pal.accent, 2.5, 1.5)
			}
			if idx == hoverCell {
				p.Stroke(cr, pal.ink, 2.5, 1.5)
			}
		}
	})

	// Bottom readout + Less/More legend
	selected := spaceHomeCalCell{date: now, docs: data.todayTouched, isToday: true}
	for _, cell := range data.calCells {
		if cell.isToday {
			selected = cell
			break
		}
	}
	if hoverCell >= 0 && hoverCell < len(data.calCells) {
		selected = data.calCells[hoverCell]
	}

	ui.Row(c.Key("cal-foot")).Margin(7, 0, 0, 0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
		dStr := shortDateLabel(selected.date, now)
		var readout string
		if selected.docs > 0 {
			readout = fmt.Sprintf(i18n.T("%s · 修改 %s 篇"), dStr, formatCommaInt(selected.docs))
		} else {
			readout = fmt.Sprintf(i18n.T("%s · 无更新"), dStr)
		}
		ui.Text(c, readout).FontSize(12).FontWeight(550).TextColor(pal.ink).SingleLine().Shrink(1).MinWidth(0)

		ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, i18n.T("少")).FontSize(11.5).TextColor(pal.faint).Margin(0, 2, 0, 0)
			for lv := 0; lv < 5; lv++ {
				ui.Box(c).Size(9, 9).Radius(2).Background(pal.heat[lv])
			}
			ui.Text(c, i18n.T("多")).FontSize(11.5).TextColor(pal.faint).Margin(0, 0, 0, 2)
		})
	})
}

func (a *App) renderDeskFooter(c *ui.Context, sp *space.Space, data spaceHomeData, pal spaceDeskPalette) {
	h := &a.home
	bar := ui.Row(c.Key("desk-footer")).WidthPercent(100).Padding(13, 0, 0, 0).
		BorderWidth(1, 0, 0, 0).BorderColor(pal.line).
		AlignItems(ui.Center).Wrap().Gap(14)

	var unlinkedBtn ui.Element
	bar.Children(func() {
		stats := fmt.Sprintf(i18n.T("空间累计 %s · %d 条双链"), formatTotalWords(data.totalWords), data.totalLinks)
		ui.Text(c, stats).FontSize(12.5).FontWeight(550).TextColor(pal.muted).NoWrap()

		if len(data.tags) > 0 {
			// The desk is transparent over the window gradient. Badge tints need an opaque base.
			paper := documentTheme(pal.dark).Background
			deskBadges := spaceTagBadges(a.activeLookForBadges(pal.dark), paper, pal.ink, pal.dark)
			ui.Row(c.Key("foot-tags")).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				maxTags := min(3, len(data.tags))
				for i := 0; i < maxTags; i++ {
					tc := data.tags[i]
					bs := deskBadges[wiki.TagSlot(tc.Name, editor.TagPaletteSize)]
					bg := bs.Fill
					chip := ui.Row(c.Key("ftag:" + tc.Name)).Height(24).PaddingStart(9).PaddingEnd(10).Radius(6).Gap(5).
						AlignItems(ui.Center).Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label("#" + tc.Name)
					if chip.Hovered() {
						bg = bs.HoverFill
					}
					chip.Background(bg)
					chip.Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(bs.Dot)
						ui.Text(c, tc.Name).FontSize(12).FontWeight(500).TextColor(bs.Text).SingleLine()
						ui.Text(c, fmt.Sprintf("%d", tc.Count)).FontSize(11.5).TextColor(bs.Text.Alpha(0.86)).NoWrap()
					})
					if chip.Clicked() {
						a.openPalette()
						a.palette.query = "#" + tc.Name
					}
				}
			})
		}

		ui.Spacer(c)
		if n := len(data.unlinked); n > 0 {
			label := fmt.Sprintf(i18n.T("%d 个双链待创建文档 →"), n)
			unlinkedBtn = ui.Box(c.Key("unlinked-trigger")).Padding(4, 8).Margin(0, -8, 0, 0).Radius(6).
				Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(label)
			if unlinkedBtn.Hovered() || h.unlinkedOpen {
				unlinkedBtn.Background(pal.accentSoft)
			}
			unlinkedBtn.Children(func() {
				ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(pal.accent).NoWrap()
			})
			if unlinkedBtn.Clicked() {
				h.unlinkedOpen = !h.unlinkedOpen
			}
		} else {
			h.unlinkedOpen = false
		}
	})

	if h.unlinkedOpen && unlinkedBtn.Valid() && len(data.unlinked) > 0 {
		ui.Overlay(c, func() {
			ui.PopoverBase(c.Key("home-unlinked-pop"), unlinkedBtn, &h.unlinkedOpen, func(panel ui.Element) {
				panel.Width(304).Padding(12).Radius(12).
					Background(ui.Transparent).
					Border(1, pal.morphCardBorder).
					Shadow(0, 12, 32, 0, pal.morphCardShadow).
					AttachTo(unlinkedBtn, ui.AnchorTopRight, ui.AnchorBottomRight).Margin(0, 0, 8, 0).
					Role(ui.RoleDialog).Label(i18n.T("尚未创建文档的双链")).
					Draw(func(p *ui.Painter, r ui.Rect) {
						paintSpaceDeskPopoverGlass(p, r, 12, pal)
					})
				if a.useGlassBlur() {
					panel.Material(uiglass.Blur{Radius: 26})
				}
				panel.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(0, 0, 8, 0).Children(func() {
						ui.Text(c, i18n.T("尚未创建文档的双链")).FontSize(12.5).FontWeight(650).TextColor(pal.ink)
						ui.Text(c, fmt.Sprintf(i18n.T("%d 个"), len(data.unlinked))).FontSize(12).TextColor(pal.faint)
					})
					maxItems := min(6, len(data.unlinked))
					ui.Column(c).Gap(2).Children(func() {
						for i := 0; i < maxItems; i++ {
							target := data.unlinked[i]
							row := ui.Row(c.Key("unlinked:"+target)).Height(32).Padding(0, 6).Radius(7).
								AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8)
							if row.Hovered() {
								row.Background(pal.subtleBg)
							}
							row.Children(func() {
								ui.Text(c, "[["+target+"]]").FontSize(12.5).TextColor(pal.ink).SingleLine().Shrink(1).MinWidth(0)
								mk := ui.Box(c.Key("mk:"+target)).Padding(2, 8).Radius(5).
									Background(pal.accentSoft).Cursor(ui.CursorPointer).
									Focusable().Role(ui.RoleButton).Label(i18n.T("新建") + " " + target).Shrink(0)
								mkInk := pal.accent
								if mk.Hovered() {
									mk.Background(pal.accent)
									mkInk = pal.successInk
								}
								mk.Children(func() {
									ui.Text(c, i18n.T("新建")).FontSize(12).FontWeight(600).TextColor(mkInk).NoWrap()
								})
								if mk.Clicked() {
									h.unlinkedOpen = false
									a.newDocNamed("", target)
									_ = sp
								}
							})
						}
					})
				})
			})
		})
	}
}

// ensureSpaceHomeData computes and caches all Space Desk cards, daily document counts,
// 26-week activity calendar, tags, and uncreated wikilinks for sp.
func (a *App) ensureSpaceHomeData(sp *space.Space, now time.Time) spaceHomeData {
	if a.home.indexDirty || (a.search.index == nil && !a.search.busy) {
		if a.home.indexDirty {
			a.search.writeSeq++
			a.home.indexDirty = false
		}
		a.refreshSearch()
	}
	ix := a.liveIndex()
	key := spaceHomeCacheKey{
		spaceID:    sp.ID,
		root:       sp.Root,
		captured:   a.home.justCaptured,
		docCount:   len(a.docs),
		noteRev:    a.noteRevision,
		writeSeq:   a.search.writeSeq,
		indexedSeq: a.search.indexedSeq,
		liveRev:    a.search.liveRevision,
		indexPtr:   ix,
		year:       now.Year(),
		yearDay:    now.YearDay(),
		english:    i18n.English(),
	}
	h := &a.home
	h.wanted = key
	if h.cacheKey == key {
		return h.cache
	}
	if !h.building {
		snapshot := space.Space{
			ID:              sp.ID,
			Root:            sp.Root,
			Pins:            slices.Clone(sp.Pins),
			AttachmentsDir:  sp.AttachmentsDir,
			PerDocAssets:    sp.PerDocAssets,
			DocSubdirAssets: sp.DocSubdirAssets,
			AssetsDirName:   sp.AssetsDirName,
		}
		if post := a.asyncPost(); post != nil {
			h.building = true
			go func() {
				data := buildSpaceHomeData(&snapshot, ix, now, key.captured)
				post(func() {
					h.building = false
					if h.wanted == key {
						h.cacheKey, h.cache = key, data
					}
				})
			}()
		} else {
			h.cache = buildSpaceHomeData(&snapshot, ix, now, key.captured)
			h.cacheKey = key
			return h.cache
		}
	}
	if h.cacheKey.spaceID == key.spaceID && h.cacheKey.root == key.root && h.cacheKey.english == key.english {
		return h.cache
	}
	return spaceHomeData{loading: true}
}

// buildSpaceHomeData only reads immutable inputs. Desktop callers run it off the UI thread.
func buildSpaceHomeData(sp *space.Space, ix *search.Index, now time.Time, captured string) spaceHomeData {
	stats, err := vault.ListStat(sp.Root)
	if err != nil {
		return spaceHomeData{err: err}
	}
	if folder := sp.AttachmentsDir; folder != "" && folder != "." {
		stats = slices.DeleteFunc(stats, func(st vault.DocStat) bool { return within(st.Path, folder) })
	}
	if sp.AssetsDirName != "" {
		stats = slices.DeleteFunc(stats, func(st vault.DocStat) bool {
			return slices.Contains(strings.Split(path.Dir(st.Path), "/"), sp.AssetsDirName)
		})
	}
	out := spaceHomeData{totalDocs: len(stats)}
	if len(stats) == 0 {
		return out
	}
	// Sort most-recently modified first; pin freshly captured doc to index 0 if timestamps tie.
	slices.SortStableFunc(stats, func(x, y vault.DocStat) int {
		if !x.Modified.Equal(y.Modified) {
			if x.Modified.After(y.Modified) {
				return -1
			}
			return 1
		}
		if captured != "" {
			if x.Path == captured && y.Path != captured {
				return -1
			}
			if y.Path == captured && x.Path != captured {
				return 1
			}
		}
		return strings.Compare(x.Path, y.Path)
	})

	existingTitles := make(map[string]bool, len(stats))
	for id, rel := range ix.Paths {
		if id != sp.ID {
			existingTitles[strings.ToLower(vault.Title(rel))] = true
		}
	}
	var dbPrefixes []string
	for _, st := range stats {
		existingTitles[strings.ToLower(st.Title())] = true
		if vault.IsDatabase(st.Path) {
			if mdir := strings.TrimSuffix(st.Path, vault.ExtDatabase); mdir != "" && !sp.IsPinned(mdir) {
				dbPrefixes = append(dbPrefixes, mdir+"/")
			}
		}
	}
	isManagedDBRow := func(rel string) bool {
		for _, pref := range dbPrefixes {
			if strings.HasPrefix(rel, pref) {
				return true
			}
		}
		return false
	}

	dayDocs := make(map[[3]int]int, 64)
	tagMap := make(map[string]*search.TagCount)
	var tagOrder []string
	unlinkedSeen := make(map[string]bool)

	docWords := make([]int, len(stats))
	for i, st := range stats {
		txt, ok := ix.TextOf(sp.ID, st.Path)
		if !ok && i < 8 && st.Size < 256<<10 && !vault.IsPDF(st.Path) && !vault.IsBook(st.Path) && !vault.IsMDZ(st.Path) {
			if raw, err := vault.Read(sp.Root, st.Path); err == nil {
				ex, _ := extractText(st.Path, raw)
				txt = ex.Text
			}
		}
		w := countHomeWords(txt)
		docWords[i] = w
		out.totalWords += w

		dk := dayKeyOf(st.Modified)
		dayDocs[dk]++
		if sameCalendarDay(st.Modified, now) {
			out.todayTouched++
		}

		if strings.Contains(txt, "[[") {
			links := wiki.Links(txt)
			out.totalLinks += len(links)
			for _, l := range links {
				target := strings.TrimSpace(l.Target)
				if target == "" {
					continue
				}
				low := strings.ToLower(target)
				if !existingTitles[low] && !unlinkedSeen[low] {
					unlinkedSeen[low] = true
					out.unlinked = append(out.unlinked, target)
				}
			}
		}
		if strings.Contains(txt, "#") {
			for _, tn := range wiki.TagNames(txt) {
				low := strings.ToLower(tn)
				tc := tagMap[low]
				if tc == nil {
					tc = &search.TagCount{Name: tn}
					tagMap[low] = tc
					tagOrder = append(tagOrder, low)
				}
				tc.Count++
			}
		}
	}

	for _, k := range tagOrder {
		out.tags = append(out.tags, *tagMap[k])
	}
	slices.SortStableFunc(out.tags, func(x, y search.TagCount) int {
		if x.Count != y.Count {
			return y.Count - x.Count
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})

	// Build top 4 Amphibious Paper Cards (skipping internal row pages inside .db.md backing folders)
	out.cards = make([]spaceHomeCard, 0, 4)
	for i, st := range stats {
		if isManagedDBRow(st.Path) {
			continue
		}
		out.cards = append(out.cards, buildSpaceHomeCard(sp, ix, st, docWords[i]))
		if len(out.cards) >= 4 {
			break
		}
	}
	if len(out.cards) == 0 {
		for i := 0; i < min(4, len(stats)); i++ {
			out.cards = append(out.cards, buildSpaceHomeCard(sp, ix, stats[i], docWords[i]))
		}
	}

	// 7-day & 30-day arrays ending at today
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for i := range 7 {
		d := todayStart.AddDate(0, 0, -(6 - i))
		out.dates7[i] = d
		out.days7[i] = dayDocs[dayKeyOf(d)]
	}
	for i := range 30 {
		d := todayStart.AddDate(0, 0, -(29 - i))
		out.dates30[i] = d
		out.days30[i] = dayDocs[dayKeyOf(d)]
	}

	// 26-week (182-day) heatmap grid starting from Sunday 25 weeks ago
	startSunday := todayStart.AddDate(0, 0, -int(todayStart.Weekday())-25*7)
	lastMonth := time.Month(0)
	for i := range 26 * 7 {
		d := startSunday.AddDate(0, 0, i)
		col := i / 7
		if d.Month() != lastMonth && d.Day() <= 7 {
			out.calMonths = append(out.calMonths, spaceHomeMonthTick{
				label: monthTickLabel(d.Month()),
				col:   col,
			})
			lastMonth = d.Month()
		}
		isFuture := d.After(todayStart)
		isToday := sameCalendarDay(d, todayStart)
		w := 0
		if !isFuture {
			w = dayDocs[dayKeyOf(d)]
		}
		lv := 0
		switch {
		case w >= 8:
			lv = 4
		case w >= 4:
			lv = 3
		case w >= 2:
			lv = 2
		case w > 0:
			lv = 1
		}
		if !isFuture && w > 0 {
			out.halfDocs += w
			out.halfActive++
		}
		out.calCells[i] = spaceHomeCalCell{
			date:     d,
			docs:     w,
			level:    lv,
			isToday:  isToday,
			isFuture: isFuture,
		}
	}

	return out
}

func buildSpaceHomeCard(sp *space.Space, ix *search.Index, st vault.DocStat, words int) spaceHomeCard {
	folder := st.Dir()
	if folder == "" {
		folder = i18n.T("根目录")
	}
	card := spaceHomeCard{
		rel:      st.Path,
		title:    st.Title(),
		folder:   folder,
		modified: st.Modified,
		words:    words,
		kind:     "md",
	}

	switch {
	case vault.IsWhiteboard(st.Path):
		card.kind = "board"
		card.kindDetail = i18n.T("白板")
		if raw, err := vault.Read(sp.Root, st.Path); err == nil {
			if sc, decErr := whiteboard.Decode(raw); decErr == nil {
				card.boardScene = sc
			}
		}
	case vault.IsDatabase(st.Path):
		card.kind = "db"
		card.kindDetail = i18n.T("数据库")
		if raw, err := vault.Read(sp.Root, st.Path); err == nil {
			card.dbRows = extractHomeDBRows(sp.Root, st.Path, raw)
		}
	case vault.IsPDF(st.Path):
		card.kind = "pdf"
		card.kindBadge = "PDF"
		card.kindDetail = i18n.T("只读 PDF")
		if full, err := vault.Resolve(sp.Root, st.Path); err == nil {
			if doc, pErr := pdfdoc.Open(full); pErr == nil {
				pages := doc.PageCount()
				if pages > 0 {
					card.kindDetail = fmt.Sprintf(i18n.T("%s · 共 %d 页"), "PDF", pages)
				}
				card.excerpt = cleanHomeExcerpt(doc.PlainText(3), card.title)
				doc.Close()
			}
		}
	case vault.IsBook(st.Path):
		card.kind = "book"
		card.kindBadge = strings.ToUpper(strings.TrimPrefix(path.Ext(st.Path), "."))
		card.kindDetail = i18n.T("电子书")
		if txt, ok := ix.TextOf(sp.ID, st.Path); ok {
			card.excerpt = cleanHomeExcerpt(txt, card.title)
		}
	case vault.IsMDZ(st.Path):
		card.kind = "mdz"
		card.kindBadge = "MDZ"
		card.kindDetail = i18n.T("归档包")
		if txt, ok := ix.TextOf(sp.ID, st.Path); ok {
			card.excerpt = cleanHomeExcerpt(txt, card.title)
		}
	default:
		txt, ok := ix.TextOf(sp.ID, st.Path)
		if !ok && st.Size < 256<<10 {
			if raw, err := vault.Read(sp.Root, st.Path); err == nil {
				ex, _ := extractText(st.Path, raw)
				txt = ex.Text
			}
		}
		card.excerpt = cleanHomeExcerpt(txt, card.title)
	}
	return card
}

func extractHomeDBRows(spaceRoot, dbRel, raw string) []spaceHomeDBRow {
	var rows []spaceHomeDBRow
	// Only parse the header, separator and three visible rows with the same
	// Markdown table parser as the editor (including escaped pipes and links).
	if table := database.SnapshotMarkdown(raw); table != "" {
		lines := strings.SplitN(table, "\n", 6)
		preview := editor.ImportMarkdown(strings.Join(lines[:min(5, len(lines))], "\n"))
		for _, block := range preview.Blocks {
			if block.Kind != "table" || len(block.Children) < 2 {
				continue
			}
			for _, row := range block.Children[1:] {
				if len(row.Children) == 0 {
					continue
				}
				item := spaceHomeDBRow{title: cleanWikiCell(row.Children[0].Text()), accent: len(rows) == 0}
				if len(row.Children) > 1 {
					item.status = cleanWikiCell(row.Children[1].Text())
				}
				rows = append(rows, item)
			}
			return rows
		}
	}

	// Fallback: inspect schema or sibling backing folder when snapshot table is empty.
	if db, err := database.DecodeDatabaseMarkdown(raw); err == nil && db != nil {
		backingDir := strings.TrimSuffix(dbRel, vault.ExtDatabase)
		if fullDir, rErr := vault.Resolve(spaceRoot, backingDir); rErr == nil {
			if entries, dErr := os.ReadDir(fullDir); dErr == nil {
				for _, e := range entries {
					if !e.IsDir() && vault.IsMarkdown(e.Name()) {
						rows = append(rows, spaceHomeDBRow{
							title:  vault.Title(e.Name()),
							accent: len(rows) == 0,
						})
						if len(rows) >= 3 {
							break
						}
					}
				}
			}
		}
	}
	return rows
}

func cleanWikiCell(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[[") && strings.HasSuffix(s, "]]") {
		inner := s[2 : len(s)-2]
		if _, alias, ok := strings.Cut(inner, "|"); ok {
			return strings.TrimSpace(alias)
		}
		return path.Base(strings.TrimSpace(inner))
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, ")") {
		if idx := strings.Index(s, "]("); idx > 1 {
			return strings.TrimSpace(s[1:idx])
		}
	}
	if dec, err := url.PathUnescape(s); err == nil {
		s = dec
	}
	return s
}

func cleanHomeExcerpt(text, title string) string {
	const limit = 140
	var excerpt strings.Builder
	length := 0
	first := true
	for line := range strings.SplitSeq(text, "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		s = strings.TrimLeft(s, "#>-* \t")
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if first {
			first = false
			if strings.EqualFold(s, strings.TrimSpace(title)) {
				continue
			}
		}
		if length > 0 {
			if length+1 == limit {
				break
			}
			excerpt.WriteByte(' ')
			length++
		}
		for _, r := range s {
			excerpt.WriteRune(r)
			length++
			if length == limit {
				return excerpt.String()
			}
		}
	}
	return excerpt.String()
}

func countHomeWords(text string) int {
	count := 0
	inWord := false
	for _, r := range text {
		switch {
		case isHomeCJK(r):
			inWord = false
			count++
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			if !inWord {
				inWord = true
				count++
			}
		case r == '\'' || r == '’' || r == '-':
			// Keep contractions/hyphenated words together
		default:
			inWord = false
		}
	}
	return count
}

func isHomeCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x3040 && r <= 0x30FF) ||
		(r >= 0xAC00 && r <= 0xD7AF)
}

func dayKeyOf(t time.Time) [3]int {
	if t.IsZero() {
		return [3]int{}
	}
	loc := t.Local()
	return [3]int{loc.Year(), int(loc.Month()), loc.Day()}
}

func sameCalendarDay(a, b time.Time) bool {
	if a.IsZero() || b.IsZero() {
		return false
	}
	return dayKeyOf(a) == dayKeyOf(b)
}

func drawDashedHLine(p *ui.Painter, x0, x1, y float32, c ui.Color, dash, gap float32) {
	for x := x0; x < x1; x += dash + gap {
		end := min(x1, x+dash)
		p.Line(x, y, end, y, 1, c)
	}
}

func niceChartCeiling(maxVal int) int {
	target := max(1, int(math.Ceil(float64(maxVal)*1.15)))
	for _, step := range []int{1, 2, 5, 10, 20, 50, 100, 200, 400, 600, 900, 1200, 1600, 2400, 3600, 6000, 9000, 12000, 16000} {
		if step >= target {
			return step
		}
	}
	return ((target + 999) / 1000) * 1000
}

func formatAxisK(v int) string {
	if v >= 1000 {
		k := float64(v) / 1000
		if v%1000 == 0 {
			return fmt.Sprintf("%dk", v/1000)
		}
		return fmt.Sprintf("%.1fk", k)
	}
	return fmt.Sprintf("%d", v)
}

func formatCommaInt(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	s := fmt.Sprintf("%d", n)
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		if len(s) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func formatTotalWords(n int) string {
	if i18n.English() {
		if n >= 10000 {
			return fmt.Sprintf("%.1fk words", float64(n)/1000)
		}
		return fmt.Sprintf("%s words", formatCommaInt(n))
	}
	if n >= 10000 {
		return fmt.Sprintf("%.1f 万字", float64(n)/10000)
	}
	return fmt.Sprintf("%s 字", formatCommaInt(n))
}

func formatHomeDate(t time.Time) string {
	if i18n.English() {
		return t.Format("Monday, January 2")
	}
	months := [...]string{"", "一月", "二月", "三月", "四月", "五月", "六月", "七月", "八月", "九月", "十月", "十一月", "十二月"}
	weekdays := [...]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}
	return fmt.Sprintf("%s%s日，%s", months[t.Month()], chineseDayNum(t.Day()), weekdays[t.Weekday()])
}

func chineseDayNum(d int) string {
	digits := [...]string{"", "一", "二", "三", "四", "五", "六", "七", "八", "九"}
	switch {
	case d <= 0 || d > 31:
		return fmt.Sprintf("%d", d)
	case d < 10:
		return digits[d]
	case d == 10:
		return "十"
	case d < 20:
		return "十" + digits[d%10]
	case d == 20:
		return "二十"
	case d < 30:
		return "二十" + digits[d%10]
	case d == 30:
		return "三十"
	default:
		return "三十" + digits[d%10]
	}
}

func monthTickLabel(m time.Month) string {
	if i18n.English() {
		names := [...]string{"", "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
		return names[m]
	}
	return fmt.Sprintf("%d 月", int(m))
}

func shortDayTick(d, now time.Time, weekMode bool) string {
	if sameCalendarDay(d, now) {
		if i18n.English() {
			return "Today"
		}
		return "今天"
	}
	if weekMode {
		if i18n.English() {
			return d.Format("Mon")
		}
		wd := [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
		return wd[d.Weekday()]
	}
	return fmt.Sprintf("%d/%d", int(d.Month()), d.Day())
}

func shortDateLabel(d, now time.Time) string {
	if sameCalendarDay(d, now) {
		if i18n.English() {
			return d.Format("Jan 2 (Today)")
		}
		return fmt.Sprintf("%d 月 %d 日（今天）", int(d.Month()), d.Day())
	}
	if i18n.English() {
		return d.Format("Jan 2")
	}
	return fmt.Sprintf("%d 月 %d 日", int(d.Month()), d.Day())
}

func homeTimeAgo(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	diff := now.Sub(t)
	switch {
	case diff < time.Minute:
		return i18n.T("刚刚")
	case diff < time.Hour:
		return fmt.Sprintf(i18n.T("%d 分钟前"), max(1, int(diff.Minutes())))
	case sameCalendarDay(t, now):
		return fmt.Sprintf(i18n.T("%d 小时前"), max(1, int(diff.Hours())))
	case sameCalendarDay(t, now.AddDate(0, 0, -1)):
		return i18n.T("昨天")
	default:
		return shortDateLabel(t, now)
	}
}
