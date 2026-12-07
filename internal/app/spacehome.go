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
	homeCheckPath   = ui.MustParsePath("M5.5 12.5 L9.7 16.7 L18.5 7.5")
	homeArrowUpIcon = lucide(`<path d="m5 12 7-7 7 7"/><path d="M12 19V5"/>`)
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

type spaceHomeDocEntry struct {
	rel      string
	title    string
	folder   string
	kind     string
	modified time.Time
	words    int
	links    int
}

type spaceHomeFolder struct {
	rel          string
	name         string
	hueIdx       int
	docCount     int
	totalWords   int
	lastModified time.Time
	bars14       [14]int
	recentTitles []string
	items        []spaceHomeCard
	subfolders   []string
}

const homeCalWeeks = 53

type spaceHomeData struct {
	loading       bool
	err           error
	totalDocs     int
	totalWords    int
	totalLinks    int
	todayTouched  int
	longestStreak int

	allDocs    []spaceHomeDocEntry
	cards      []spaceHomeCard
	folders    []spaceHomeFolder
	days7      [7]int
	dates7     [7]time.Time
	days30     [30]int
	dates30    [30]time.Time
	calCells   [homeCalWeeks * 7]spaceHomeCalCell
	calMonths  []spaceHomeMonthTick
	halfDocs   int
	halfActive int
	tags       []search.TagCount
	unlinked   []string
}

type spaceHomeState struct {
	scroll           ui.ScrollState
	activeSpaceID    string
	rangeMode        string // "today", "week", "month"
	selectedDay      time.Time
	footprintOpen    bool
	footprintShown   bool
	footprintHeight  float32
	openFolder       string
	openSubfolder    string
	folderFilter     string
	rowShown         [4]string
	rowWasVisible    [4]bool
	rowMeasuredH     [4]float32
	drawerAnimating  bool
	lastOpenRowPlus1 int
	revealActive     bool
	revealPending    bool
	revealStart      time.Time
	revealAt         time.Time
	revealLastY      float32
	revealOverflow   float32
	revealHeadroom   float32
	morphView        homeMorphView
	morphGrowing     bool
	morphAction      homeMorphAction
	morphMenuIdx     int
	morphFocus       bool
	submitPending    bool
	successText      string
	successAt        time.Time
	beaverNodAt      time.Time
	justCaptured     string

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
	s.submitPending = false
	s.footprintOpen = false
	s.footprintShown = false
	s.footprintHeight = 0
	s.selectedDay = time.Time{}
	s.openSubfolder = ""
	s.openFolder = ""
	s.folderFilter = ""
	s.rowShown = [4]string{}
	s.rowWasVisible = [4]bool{}
	s.rowMeasuredH = [4]float32{}
	s.drawerAnimating = false
	s.lastOpenRowPlus1 = 0
	s.revealActive = false
	s.revealPending = false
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
	if h.activeSpaceID != sp.ID {
		h.activeSpaceID = sp.ID
		h.openFolder = ""
		h.openSubfolder = ""
		h.folderFilter = ""
		h.footprintOpen = false
		h.footprintShown = false
		h.footprintHeight = 0
		h.rowShown = [4]string{}
		h.rowWasVisible = [4]bool{}
		h.rowMeasuredH = [4]float32{}
		h.drawerAnimating = false
		h.lastOpenRowPlus1 = 0
		h.revealActive = false
		h.revealPending = false
		h.submitPending = false
		h.selectedDay = time.Time{}
	}
	if h.rangeMode == "" || h.rangeMode == "7d" || h.rangeMode == "30d" || h.rangeMode == "cal" {
		h.rangeMode = "week"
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
		case h.openFolder != "" && c.Shortcut(0, ui.KeyEscape):
			if h.openSubfolder != "" {
				h.openSubfolder = ""
				h.folderFilter = ""
			} else {
				h.openFolder = ""
				h.folderFilter = ""
				h.lastOpenRowPlus1 = 0
				h.revealActive = false
				h.revealPending = false
			}
		case h.footprintOpen && c.Shortcut(0, ui.KeyEscape):
			h.footprintOpen = false
		case c.Shortcut(0, ui.KeyN):
			a.setMorphView(homeMorphComposer, homeActNote)
		case c.Shortcut(0, ui.KeyC):
			a.setMorphView(homeMorphMenu, h.morphAction)
		}
	}

	data := a.ensureSpaceHomeData(sp, now)
	pal := spaceDeskColors(a.look.Dark, a.look)
	compact := cardWidth < 940
	padX := float32(36)
	padTop := float32(28)
	if compact {
		padX = 20
		padTop = 20
	}
	if cardWidth < mobilePhoneWidth {
		padX = 14
		padTop = 14
	}
	innerMaxW := float32(1080)
	contentW := min(innerMaxW, max(min(float32(280), max(200, cardWidth-2*padX)), cardWidth-2*padX))

	root := ui.Scroll(c.Key("space-desk-scroll")).Grow(1).MinHeight(0).
		TrackScroll(&h.scroll).Background(pal.deskBg)
	rootBounds := root.Bounds()
	if h.revealActive {
		if h.openFolder == "" {
			h.revealActive = false
			h.revealPending = false
		} else if !h.revealPending && math.Abs(float64(h.scroll.Y-h.revealLastY)) > 1.5 {
			h.revealActive = false
		} else {
			wantY := h.scroll.Y
			if h.revealOverflow > 0 && h.revealHeadroom > 0 {
				wantY = min(h.scroll.MaxY, h.scroll.Y+min(h.revealOverflow, h.revealHeadroom))
			}
			if a.reduceMotion {
				if h.revealPending {
					h.revealPending = false
					c.AnimationFrame()
				} else {
					h.scroll.Y = wantY
					h.revealLastY = h.scroll.Y
					h.revealActive = false
				}
			} else {
				if h.drawerAnimating {
					h.revealPending = false
				}
				dt := uiNow.Sub(h.revealAt).Seconds()
				if dt < 0 {
					dt = 0
				} else if dt > 0.25 {
					dt = 0.25
				}
				h.revealAt = uiNow
				if dt > 0 && wantY > h.scroll.Y+0.5 {
					alpha := 1 - float32(math.Exp(-dt/0.075))
					h.scroll.Y += (wantY - h.scroll.Y) * alpha
				}
				h.revealLastY = h.scroll.Y
				if uiNow.Sub(h.revealStart) > 950*time.Millisecond {
					h.scroll.Y = wantY
					h.revealLastY = h.scroll.Y
					h.revealActive = false
				} else if h.revealPending || h.drawerAnimating || wantY > h.scroll.Y+0.5 {
					c.AnimationFrame()
				} else {
					h.scroll.Y = wantY
					h.revealLastY = h.scroll.Y
					h.revealActive = false
				}
			}
		}
	}
	root.Children(func() {
		ui.Column(c.Key("space-desk-outer")).WidthPercent(100).MinHeightPercent(100).
			AlignItems(ui.Center).Padding(padTop, padX, 24, padX).Children(func() {
			desk := ui.Column(c.Key("space-desk")).Width(contentW).Grow(1)
			desk.Children(func() {
				a.renderDeskHeader(c, sp, data, pal, compact, now)

				if data.loading || data.err != nil {
					return
				}

				a.renderHomeFootprintSlot(c, sp, data, pal, contentW, compact, now)

				secGap := float32(20)
				if compact {
					secGap = 16
				}
				if len(data.cards) > 0 {
					ui.Box(c).Height(secGap)
					a.renderHomeRecentDocs(c, sp, data, pal, contentW, compact, now)
				}

				if len(data.folders) > 0 {
					ui.Box(c).Height(secGap)
					a.renderHomeFolders(c, sp, data, pal, contentW, rootBounds, compact, now)
				}
			})
		})
	})
}

func formatHomeGreeting(hour int) string {
	switch {
	case hour >= 5 && hour < 12:
		return i18n.T("早上好，这里是 ArcMD")
	case hour >= 12 && hour < 14:
		return i18n.T("中午好，这里是 ArcMD")
	case hour >= 14 && hour < 18:
		return i18n.T("下午好，这里是 ArcMD")
	default:
		return i18n.T("晚上好，这里是 ArcMD")
	}
}

func formatHomeHeaderDate(t time.Time) string {
	if i18n.English() {
		return t.Format("Jan 2 · Monday")
	}
	weekdays := [...]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}
	return fmt.Sprintf("%d 月 %d 日 · %s", int(t.Month()), t.Day(), weekdays[t.Weekday()])
}

func (a *App) renderDeskHeader(c *ui.Context, sp *space.Space, data spaceHomeData, pal spaceDeskPalette, compact bool, now time.Time) {
	h := &a.home
	clockNow := a.now
	if clockNow.IsZero() {
		clockNow = time.Now()
	}

	greetFont := "Songti SC"
	if i18n.English() {
		greetFont = "Georgia"
	}
	greetSize := float32(30)
	if compact {
		greetSize = 24
	}

	header := ui.Row(c.Key("desk-letterhead")).WidthPercent(100).AlignItems(ui.End).
		Justify(ui.SpaceBetween).Gap(16).Wrap()

	var slot ui.Element
	header.Children(func() {
		ui.Column(c.Key("lh-copy")).Grow(1).MinWidth(220).Gap(4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
				ui.Text(c, formatHomeHeaderDate(clockNow)).FontSize(13).TextColor(pal.faint).SingleLine()

				if !data.loading && data.err == nil && data.totalDocs > 0 {
					wStart, wEnd := homeRangeBounds("week", time.Time{}, now)
					weekDocs, weekWords := 0, 0
					for _, doc := range data.allDocs {
						if dateWithinRange(doc.modified, wStart, wEnd) {
							weekDocs++
							weekWords += doc.words
						}
					}
					var pulse string
					if weekDocs > 0 {
						pulse = fmt.Sprintf(i18n.T("本周 %d 篇更新 · %s"), weekDocs, formatTotalWords(weekWords))
					} else {
						pulse = fmt.Sprintf(i18n.T("共 %d 篇文稿 · %s"), data.totalDocs, formatTotalWords(data.totalWords))
					}
					if data.longestStreak > 0 {
						pulse += " · " + fmt.Sprintf(i18n.T("连续 %d 天"), data.longestStreak)
					}

					toggle := ui.Row(c.Key("home-footprint-toggle")).Height(22).Padding(0, 7).Radius(6).Gap(4).
						AlignItems(ui.Center).Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).
						Label(i18n.T("写作足迹")).Tooltip(i18n.T("写作足迹"))
					ink := pal.faint
					if h.footprintOpen {
						toggle.Background(pal.accentSoft)
						ink = pal.accent
					} else if toggle.Hovered() {
						toggle.Background(pal.subtleBg)
						ink = pal.muted
					}
					toggle.Children(func() {
						ui.Text(c, pulse).FontSize(12).FontWeight(500).TextColor(ink).SingleLine()
						chev := iconChevronDown
						if h.footprintOpen {
							chev = iconChevronUp
						}
						ui.Icon(c, chev).FontSize(11.5).TextColor(ink).Shrink(0)
					})
					if toggle.Clicked() {
						h.footprintOpen = !h.footprintOpen
					}
				}
			})
			ui.Text(c, formatHomeGreeting(clockNow.Local().Hour())).Font(greetFont).FontSize(greetSize).FontWeight(600).
				TextColor(pal.ink).SingleLine()
		})

		ui.Row(c.Key("lh-right")).AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
			pillW := float32(228)
			if compact {
				pillW = 190
			}
			searchPill := ui.Row(c.Key("home-search-pill")).Width(pillW).Height(36).Radius(18).
				Padding(0, 4, 0, 13).Gap(8).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("搜索或打开文档…")).
				Background(pal.subtleBg).Border(1, pal.subtleBorder)
			if searchPill.Hovered() {
				searchPill.Background(pal.sheetBg).Border(1, pal.sheetBorderHover)
			}
			searchPill.Children(func() {
				ui.Icon(c, iconSearch).FontSize(13.5).TextColor(pal.faint).Shrink(0)
				ui.Text(c, i18n.T("搜索文档…")).FontSize(12.5).TextColor(pal.muted).SingleLine().Grow(1).MinWidth(0)
				ui.Box(c).Size(28, 28).Radius(14).Background(pal.accent).Center().Shrink(0).Children(func() {
					ui.Icon(c, homeArrowUpIcon).FontSize(13).TextColor(pal.successInk)
				})
			})
			if searchPill.Clicked() {
				a.openPalette()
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
	if h.morphView == homeMorphFAB && h.scroll.Y > 40 {
		return
	}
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

func homeRangeBounds(rangeMode string, selectedDay, now time.Time) (start, end time.Time) {
	if !selectedDay.IsZero() {
		d := time.Date(selectedDay.Year(), selectedDay.Month(), selectedDay.Day(), 0, 0, 0, 0, selectedDay.Location())
		return d, d
	}
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch rangeMode {
	case "today":
		return todayStart, todayStart
	case "month":
		return todayStart.AddDate(0, 0, -29), todayStart
	default:
		return todayStart.AddDate(0, 0, -6), todayStart
	}
}

func dateWithinRange(ts, start, end time.Time) bool {
	if ts.IsZero() {
		return false
	}
	d := time.Date(ts.Local().Year(), ts.Local().Month(), ts.Local().Day(), 0, 0, 0, 0, start.Location())
	return !d.Before(start) && !d.After(end)
}

func (a *App) renderHomeFootprintSlot(c *ui.Context, sp *space.Space, data spaceHomeData, pal spaceDeskPalette, contentW float32, compact bool, now time.Time) {
	h := &a.home
	slot := ui.Column(c.Key("home-footprint-slot")).WidthPercent(100).Shrink(0)
	if h.footprintOpen {
		h.footprintShown = true
	}
	targetOpen := b2f(h.footprintOpen)
	var openProg float32
	if a.reduceMotion {
		openProg = slot.Jump("open", targetOpen)
	} else {
		anim := homeDrawerCloseAnim
		if h.footprintOpen {
			anim = homeDrawerOpenAnim
		}
		openProg = slot.AnimateTo("open", targetOpen, anim)
	}
	if !h.footprintOpen && openProg <= 0.002 && slot.Settled("open") {
		h.footprintShown = false
		h.footprintHeight = 0
		slot.Height(0)
		return
	}
	if !h.footprintShown {
		slot.Height(0)
		return
	}

	var inner ui.Element
	slot.Children(func() {
		padTop := float32(14)
		if compact {
			padTop = 10
		}
		inner = ui.Column(c.Key("home-footprint-inner")).WidthPercent(100).Shrink(0).PaddingTop(padTop)
		if !h.footprintOpen {
			inner.IgnoreInput(true)
		}
		if !a.reduceMotion && openProg < 0.999 {
			fade := min(1, max(0, openProg*1.45))
			slideY := (1 - openProg) * -8
			inner.Opacity(fade).Translate(0, slideY)
		}
		inner.Children(func() {
			a.renderHomeHeatmapCard(c, sp, data, pal, contentW, compact, now)
		})
	})

	measuredH := inner.Bounds().H
	animH := measuredH
	if measuredH > 0 {
		if h.footprintHeight <= 0 || a.reduceMotion {
			animH = slot.Jump("content-h", measuredH)
		} else {
			animH = slot.AnimateTo("content-h", measuredH, homeDrawerResizeAnim)
		}
		h.footprintHeight = measuredH
	}
	animating := openProg < 0.999 || !slot.Settled("open") || (measuredH > 0 && !slot.Settled("content-h"))
	if !a.reduceMotion && animating {
		if measuredH <= 0 {
			c.AnimationFrame()
		}
		slot.ClipY().Height(max(0, openProg*animH))
	}
}

func (a *App) renderHomeRecentDocs(c *ui.Context, sp *space.Space, data spaceHomeData, pal spaceDeskPalette, contentW float32, compact bool, now time.Time) {
	h := &a.home
	cols := 4
	if contentW < 480 {
		cols = 1
	} else if contentW < 860 {
		cols = 2
	}
	const gap = float32(16)
	limit := min(4, len(data.cards))

	var unlinkedBtn ui.Element
	ui.Column(c.Key("home-recent")).WidthPercent(100).Gap(10).Children(func() {
		ui.Row(c.Key("recent-head")).WidthPercent(100).AlignItems(ui.Baseline).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, i18n.T("最近编辑")).FontSize(16.5).FontWeight(650).TextColor(pal.ink)
			if len(data.cards) > limit {
				moreBtn := ui.Box(c.Key("recent-all")).Padding(2, 6).Margin(0, -6, 0, 0).Radius(6).
					Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("全部文档"))
				if moreBtn.Hovered() {
					moreBtn.Background(pal.subtleBg)
				}
				moreBtn.Children(func() {
					ui.Text(c, i18n.T("全部文档")).FontSize(12.5).FontWeight(550).TextColor(pal.accent).NoWrap()
				})
				if moreBtn.Clicked() {
					a.openPalette()
				}
			}
		})

		ui.Grid(c.Key("recent-grid")).Columns(cols).Gap(gap).WidthPercent(100).Children(func() {
			for i := 0; i < limit; i++ {
				a.renderHomeRecentCard(c, sp, data.cards[i], pal, compact, now)
			}
		})

		if len(data.tags) > 0 || len(data.unlinked) > 0 {
			ui.Row(c.Key("recent-meta")).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
				if len(data.tags) > 0 {
					paper := documentTheme(pal.dark).Background
					deskBadges := spaceTagBadges(a.activeLookForBadges(pal.dark), paper, pal.ink, pal.dark)
					maxTags := min(5, len(data.tags))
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
				}
				if n := len(data.unlinked); n > 0 {
					label := fmt.Sprintf(i18n.T("%d 个双链待创建文档 →"), n)
					unlinkedBtn = ui.Box(c.Key("unlinked-trigger")).Padding(3, 8).Radius(6).
						Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(label)
					if unlinkedBtn.Hovered() || h.unlinkedOpen {
						unlinkedBtn.Background(pal.accentSoft)
					}
					unlinkedBtn.Children(func() {
						ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(pal.accent).NoWrap()
					})
					if unlinkedBtn.Clicked() {
						h.unlinkedOpen = !h.unlinkedOpen
					}
				} else {
					h.unlinkedOpen = false
				}
			})
		} else {
			h.unlinkedOpen = false
		}
	})

	a.renderUnlinkedPopover(c, sp, data, h, unlinkedBtn, pal)
}

func (a *App) renderHomeRecentCard(c *ui.Context, sp *space.Space, item spaceHomeCard, pal spaceDeskPalette, compact bool, now time.Time) {
	detail := item.kindDetail
	if detail == "" {
		detail = fmt.Sprintf("%s %s", formatCommaInt(item.words), i18n.T("字"))
	}
	tip := item.rel + " · " + item.modified.Local().Format("2006-01-02 15:04") + " · " + detail
	cardH := float32(142)
	if compact {
		cardH = 134
	}
	dt := documentTheme(pal.dark)
	pg := pageStyle(pal.dark)

	card := ui.Column(c.Key("recent:"+item.rel)).WidthPercent(100).Height(cardH).Radius(16).
		Padding(11, 13, 10, 13).Gap(8).Background(ui.Transparent).
		Border(1, pal.sheetBorder).Shadow(0, 4, 14, 0, pal.sheetShadow).
		Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(item.title).Tooltip(tip)
	hovered := card.Hovered()
	hoverT := b2f(hovered)
	if !a.reduceMotion {
		hoverT = card.AnimateTo("hover", hoverT, ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut})
	}
	if hovered {
		card.Border(1, pal.sheetBorderHover).Shadow(0, 8, 20, -2, pal.sheetShadowHover)
	}
	if hoverT > 0.001 {
		card.Translate(0, -2.5*hoverT)
	}
	card.Draw(func(p *ui.Painter, r ui.Rect) {
		paintSpaceDeskSheet(p, r, 16, pal, hovered)
	})

	card.Children(func() {
		ui.Column(c).Grow(1).MinHeight(0).Clip().Children(func() {
			a.renderPaperSheetPreview(c, item, pal, dt, pg, true)
		})

		ui.Column(c).Gap(2).Shrink(0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				fileIcon(c, item.rel, a.iconTitle(sp.ID, item.rel), 13.5)
				ui.Text(c, item.title).FontSize(13.5).FontWeight(600).TextColor(pal.ink).SingleLine().MinWidth(0)
			})
			sub := homeTimeAgo(item.modified, now)
			if item.folder != "" {
				sub += " · " + item.folder
			} else if item.kindDetail != "" {
				sub += " · " + item.kindDetail
			} else if item.words > 0 {
				sub += " · " + detail
			}
			ui.Text(c, sub).FontSize(11).TextColor(pal.faint).SingleLine()
		})
	})

	if card.Clicked() {
		a.open(item.rel)
	}
}

func (a *App) renderHomeHeatmapCard(c *ui.Context, sp *space.Space, data spaceHomeData, pal spaceDeskPalette, contentW float32, compact bool, now time.Time) {
	h := &a.home
	padY, padX := float32(14), float32(20)
	if compact {
		padY, padX = 12, 16
	}
	availW := max(180, contentW-2*padX)
	rangeStart, rangeEnd := homeRangeBounds(h.rangeMode, h.selectedDay, now)

	card := ui.Column(c.Key("home-heatmap-card")).WidthPercent(100).Radius(20).
		Padding(padY, padX).Gap(8).Background(ui.Transparent).
		Border(1, pal.sheetBorder).Shadow(0, 4, 14, 0, pal.sheetShadow).
		Draw(func(p *ui.Painter, r ui.Rect) {
			paintSpaceDeskSheet(p, r, 20, pal, false)
		})
	card.Children(func() {
		ui.Row(c.Key("heat-head")).WidthPercent(100).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Wrap().Children(func() {
			ui.Row(c).AlignItems(ui.Baseline).Gap(8).Wrap().Children(func() {
				ui.Text(c, i18n.T("足迹")).FontSize(16).FontWeight(650).TextColor(pal.ink)
				ui.Text(c, i18n.T("点任意一天查看当天更新，再点一次取消。")).FontSize(11.5).TextColor(pal.faint)
			})
			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
				meta := fmt.Sprintf(i18n.T("近一年 %d 次更新 · 最长连续 %d 天"), data.halfDocs, data.longestStreak)
				ui.Text(c, meta).FontSize(11.5).TextColor(pal.faint).SingleLine()
				closeBtn := ui.Box(c.Key("footprint-close")).Size(24, 24).Radius(12).Center().
					Background(pal.subtleBg).Border(1, pal.subtleBorder).
					Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("收起足迹"))
				if closeBtn.Hovered() {
					closeBtn.Background(pal.sheetBg).Border(1, pal.sheetBorderHover)
				}
				closeBtn.Children(func() {
					ui.Icon(c, iconX).FontSize(12).TextColor(pal.muted)
				})
				if closeBtn.Clicked() {
					h.footprintOpen = false
				}
			})
		})

		a.renderHalfYearCalendar(c, sp, data, pal, availW, compact, now, rangeStart, rangeEnd)
	})
}

var (
	homeDrawerOpenAnim   = ui.Animation{Duration: 360 * time.Millisecond, Ease: ui.CubicBezier(0.32, 0.72, 0, 1)}
	homeDrawerCloseAnim  = ui.Animation{Duration: 280 * time.Millisecond, Ease: ui.CubicBezier(0.32, 0.72, 0, 1)}
	homeDrawerResizeAnim = ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.32, 0.72, 0, 1)}
	homeFolderLiftAnim   = ui.Animation{Duration: 340 * time.Millisecond, Ease: ui.CubicBezier(0.34, 1.3, 0.5, 1)}
)

func (a *App) renderHomeFolders(c *ui.Context, sp *space.Space, data spaceHomeData, pal spaceDeskPalette, contentW float32, rootBounds ui.Rect, compact bool, now time.Time) {
	h := &a.home
	h.drawerAnimating = false
	h.revealOverflow = 0
	h.revealHeadroom = 0
	rangeStart, rangeEnd := homeRangeBounds(h.rangeMode, h.selectedDay, now)
	highlightDays := 7
	if !h.selectedDay.IsZero() || h.rangeMode == "today" {
		highlightDays = 1
	} else if h.rangeMode == "month" {
		highlightDays = 14
	}

	ui.Column(c.Key("home-folders")).WidthPercent(100).Gap(10).Children(func() {
		ui.Row(c.Key("folders-head")).WidthPercent(100).AlignItems(ui.Baseline).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, i18n.T("文件夹近况")).FontSize(16.5).FontWeight(650).TextColor(pal.ink)
			allBtn := ui.Box(c.Key("folders-all")).Padding(2, 6).Margin(0, -6, 0, 0).Radius(6).
				Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("全部文档"))
			if allBtn.Hovered() {
				allBtn.Background(pal.subtleBg)
			}
			allBtn.Children(func() {
				ui.Text(c, i18n.T("全部文档")).FontSize(12.5).FontWeight(550).TextColor(pal.accent).NoWrap()
			})
			if allBtn.Clicked() {
				a.openPalette()
			}
		})

		cols := 4
		if contentW < 480 {
			cols = 1
		} else if contentW < 860 {
			cols = 2
		}
		const gap = float32(16)
		colW := (contentW - gap*float32(max(0, cols-1))) / float32(max(1, cols))

		for start := 0; start < len(data.folders); start += cols {
			rowIdx := start / cols
			end := min(len(data.folders), start+cols)
			rowFolders := data.folders[start:end]

			rowGroup := ui.Column(c.Key(fmt.Sprintf("folder-row-group-%d", start))).WidthPercent(100)
			var wantOpen bool
			rowGroup.Children(func() {
				ui.Grid(c.Key(fmt.Sprintf("folder-row-%d", start))).Columns(cols).Gap(gap).WidthPercent(100).Children(func() {
					for _, f := range rowFolders {
						a.renderFolderCard(c, f, rowIdx, pal, highlightDays, rangeStart, rangeEnd, now)
					}
				})

				slot := ui.Column(c.Key(fmt.Sprintf("folder-drawer-slot-%d", start))).WidthPercent(100).Shrink(0)
				openColIdx := -1
				for ci := range rowFolders {
					if rowFolders[ci].rel == h.openFolder {
						openColIdx = ci
						break
					}
				}
				if openColIdx >= 0 {
					wantOpen = true
					h.rowShown[rowIdx] = h.openFolder
				} else if h.rowShown[rowIdx] != "" {
					found := false
					for ci := range rowFolders {
						if rowFolders[ci].rel == h.rowShown[rowIdx] {
							found = true
							break
						}
					}
					if !found {
						h.rowShown[rowIdx] = ""
						h.rowWasVisible[rowIdx] = false
						h.rowMeasuredH[rowIdx] = 0
					}
				}

				targetOpen := float32(0)
				if wantOpen {
					targetOpen = 1
				}
				var openProg float32
				if a.reduceMotion {
					openProg = slot.Jump("open", targetOpen)
				} else {
					anim := homeDrawerCloseAnim
					if wantOpen {
						anim = homeDrawerOpenAnim
					}
					openProg = slot.AnimateTo("open", targetOpen, anim)
				}
				if !wantOpen && openProg <= 0.002 && slot.Settled("open") {
					h.rowShown[rowIdx] = ""
					h.rowWasVisible[rowIdx] = false
					h.rowMeasuredH[rowIdx] = 0
				}

				shownRel := h.rowShown[rowIdx]
				shownColIdx := -1
				if shownRel != "" {
					for ci := range rowFolders {
						if rowFolders[ci].rel == shownRel {
							shownColIdx = ci
							break
						}
					}
				}

				if shownColIdx < 0 {
					h.rowShown[rowIdx] = ""
					h.rowWasVisible[rowIdx] = false
					h.rowMeasuredH[rowIdx] = 0
					slot.Height(0)
					return
				}

				targetArrowX := colW*(float32(shownColIdx)+0.5) + float32(shownColIdx)*gap
				var arrowX float32
				if !h.rowWasVisible[rowIdx] || a.reduceMotion {
					arrowX = slot.Jump("caret-x", targetArrowX)
				} else {
					arrowX = slot.Spring("caret-x", targetArrowX, ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.06})
				}
				h.rowWasVisible[rowIdx] = true

				var inner ui.Element
				slot.Children(func() {
					inner = a.renderExpandedFolderDrawer(c, sp, rowFolders[shownColIdx], arrowX, contentW, pal, compact, now, openProg, wantOpen)
				})

				measuredH := inner.Bounds().H
				animContentH := measuredH
				if measuredH > 0 {
					if h.rowMeasuredH[rowIdx] <= 0 || a.reduceMotion {
						animContentH = slot.Jump("content-h", measuredH)
					} else {
						animContentH = slot.AnimateTo("content-h", measuredH, homeDrawerResizeAnim)
					}
					h.rowMeasuredH[rowIdx] = measuredH
				}

				animating := openProg < 0.999 || !slot.Settled("open") ||
					(h.rowWasVisible[rowIdx] && !slot.Settled("caret-x")) ||
					(measuredH > 0 && !slot.Settled("content-h"))
				if !a.reduceMotion && animating {
					if measuredH <= 0 {
						c.AnimationFrame()
					}
					clipH := max(0, openProg*animContentH)
					slot.ClipY().Height(clipH)
					h.drawerAnimating = true
				}
			})

			if wantOpen {
				rb := rowGroup.Bounds()
				if rb.H > 0 && rootBounds.H > 0 {
					h.revealOverflow = (rb.Y + rb.H + 20) - (rootBounds.Y + rootBounds.H)
					h.revealHeadroom = (rb.Y - 16) - rootBounds.Y
				}
			}
		}
	})
}

func homeFolderStatus(f spaceHomeFolder, now time.Time) (string, bool) {
	if f.docCount == 0 || f.lastModified.IsZero() {
		return i18n.T("还没有文档"), false
	}
	if sameCalendarDay(f.lastModified, now) {
		return i18n.T("今天更新"), true
	}
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	modDay := time.Date(f.lastModified.Local().Year(), f.lastModified.Local().Month(), f.lastModified.Local().Day(), 0, 0, 0, 0, now.Location())
	days := int(todayStart.Sub(modDay) / (24 * time.Hour))
	if days <= 6 {
		return i18n.T("本周更新"), true
	}
	return fmt.Sprintf(i18n.T("%d 天前"), days), true
}

func (a *App) renderFolderCard(c *ui.Context, f spaceHomeFolder, rowIdx int, pal spaceDeskPalette, highlightDays int, rangeStart, rangeEnd, now time.Time) {
	h := &a.home
	fc := homeFolderPalette(f.hueIdx, pal.dark)
	expanded := h.openFolder == f.rel

	card := ui.Column(c.Key("folder:" + f.rel)).PaddingTop(14).
		Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(f.name)
	hovered := card.Hovered()
	lifted := hovered || expanded
	lift := b2f(lifted)
	if !a.reduceMotion {
		lift = card.AnimateTo("lift", lift, homeFolderLiftAnim)
	}

	card.Draw(func(p *ui.Painter, r ui.Rect) {
		// Top-left folder tab
		p.Fill(ui.Rect{X: r.X + 14, Y: r.Y, W: 64, H: 20}, fc.tab, 8)
		// Top-right peeking paper sheets
		liftY := -3.5 * lift
		sheet1 := ui.Rect{X: max(r.X+88, r.X+r.W-72), Y: r.Y + 4 + liftY, W: 34, H: 20}
		sheet2 := ui.Rect{X: max(r.X+98, r.X+r.W-52), Y: r.Y + 2 + liftY*1.2, W: 34, H: 22}
		p.Fill(sheet1, fc.paper, 5)
		p.Stroke(sheet1, fc.paperRule, 5, 1)
		p.Fill(sheet2, fc.paper, 5)
		p.Stroke(sheet2, fc.paperRule, 5, 1)
	})

	card.Children(func() {
		edge := fc.edge
		edgeW := float32(1)
		if expanded {
			edge = fc.edgeActive
			edgeW = 1.5
		} else if hovered {
			edge = fc.edgeActive.Alpha(0.55)
		}
		body := ui.Column(c.Key("folder-body")).WidthPercent(100).Radius(16).Padding(16).Gap(10).
			Background(ui.Transparent).Border(edgeW, edge).Shadow(0, 4, 14, 0, pal.sheetShadow).
			Draw(func(p *ui.Painter, r ui.Rect) {
				p.FillGradient(r, ui.LinearGradient{
					Angle: 170,
					Stops: []ui.GradientStop{
						{Color: fc.plateTop, At: 0},
						{Color: fc.plateBot, At: 1},
					},
				}, 16)
			})
		body.Children(func() {
			statusText, activeStatus := homeFolderStatus(f, now)
			dotColor := pal.faint
			if activeStatus {
				dotColor = fc.statusDot
			}
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
				ui.Text(c, f.name).FontSize(15).FontWeight(650).TextColor(pal.ink).SingleLine().MinWidth(0)
				ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(0).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(dotColor)
					ui.Text(c, statusText).FontSize(11).FontWeight(500).TextColor(dotColor).NoWrap()
				})
			})

			meta := fmt.Sprintf(i18n.T("%d 篇文稿 · %s"), f.docCount, formatTotalWords(f.totalWords))
			ui.Text(c, meta).FontSize(12).TextColor(pal.muted).SingleLine()

			// 14-day activity sparkbars
			ui.Box(c.Key("folder-bars")).WidthPercent(100).Height(28).Draw(func(p *ui.Painter, r ui.Rect) {
				maxBar := 1
				for _, v := range f.bars14 {
					if v > maxBar {
						maxBar = v
					}
				}
				const barGap = float32(3)
				bw := max(3, (r.W-13*barGap)/14)
				for i, v := range f.bars14 {
					bh := float32(3)
					if v > 0 {
						bh = max(5, (float32(v)/float32(maxBar))*r.H)
					}
					col := fc.bar
					if v == 0 {
						col = fc.bar.Alpha(0.32)
					} else if i < 14-highlightDays {
						col = fc.bar.Alpha(0.48)
					}
					bx := r.X + float32(i)*(bw+barGap)
					by := r.Y + r.H - bh
					p.Fill(ui.Rect{X: bx, Y: by, W: bw, H: bh}, col, 2)
				}
			})

			growth := 0
			for _, it := range f.items {
				if dateWithinRange(it.modified, rangeStart, rangeEnd) {
					growth++
				}
			}
			chipText := i18n.T("这段时间没动")
			if growth > 0 {
				chipText = fmt.Sprintf(i18n.T("+%d 篇更新"), growth)
			}
			ui.Row(c).Children(func() {
				ui.Box(c).Padding(2, 8).Radius(6).Background(pal.subtleBg).Children(func() {
					ui.Text(c, chipText).FontSize(11.5).FontWeight(500).TextColor(pal.muted).NoWrap()
				})
			})

			recentText := i18n.T("还没有文档，点进去新建一篇吧")
			if len(f.recentTitles) > 0 {
				recentText = fmt.Sprintf(i18n.T("最近：%s"), strings.Join(f.recentTitles, "、"))
			}
			ui.Text(c, recentText).FontSize(11.5).TextColor(pal.faint).SingleLine()
		})
	})

	if card.Clicked() {
		if expanded {
			h.openFolder = ""
			h.lastOpenRowPlus1 = 0
			h.revealActive = false
			h.revealPending = false
		} else {
			h.openFolder = f.rel
			if h.lastOpenRowPlus1 != rowIdx+1 {
				h.lastOpenRowPlus1 = rowIdx + 1
				h.revealActive = true
				h.revealPending = true
				h.revealStart = c.Now()
				h.revealAt = c.Now()
				h.revealLastY = h.scroll.Y
				c.AnimationFrame()
			}
		}
		h.openSubfolder = ""
		h.folderFilter = ""
	}
}

func homeParentDir(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return "."
}

func (a *App) renderExpandedFolderDrawer(c *ui.Context, sp *space.Space, f spaceHomeFolder, arrowX, contentW float32, pal spaceDeskPalette, compact bool, now time.Time, openProg float32, wantOpen bool) ui.Element {
	h := &a.home
	activeDir := f.rel
	if h.openSubfolder != "" && within(h.openSubfolder, f.rel) {
		activeDir = h.openSubfolder
	} else {
		h.openSubfolder = ""
	}
	createDir := activeDir
	if createDir == "." {
		createDir = ""
	}

	// Collect immediate child subfolders of activeDir (root "." only lists its direct files to keep folder cards distinct)
	var childDirs []string
	if activeDir != "." {
		seenSub := make(map[string]bool)
		for _, sub := range f.subfolders {
			if homeParentDir(sub) == activeDir && !seenSub[sub] {
				seenSub[sub] = true
				childDirs = append(childDirs, sub)
			}
		}
	}

	var dirDocs []spaceHomeCard
	kindCounts := map[string]int{}
	for _, it := range f.items {
		if homeParentDir(it.rel) == activeDir {
			dirDocs = append(dirDocs, it)
			kindCounts[it.kind]++
		}
	}
	kindTypes := 0
	for _, k := range []string{"md", "board", "db", "pdf", "book", "mdz"} {
		if kindCounts[k] > 0 {
			kindTypes++
		}
	}
	otherCount := kindCounts["pdf"] + kindCounts["book"] + kindCounts["mdz"]

	var shownDocs []spaceHomeCard
	for _, it := range dirDocs {
		switch h.folderFilter {
		case "md":
			if it.kind != "md" {
				continue
			}
		case "board":
			if it.kind != "board" {
				continue
			}
		case "db":
			if it.kind != "db" {
				continue
			}
		case "other":
			if it.kind != "pdf" && it.kind != "book" && it.kind != "mdz" {
				continue
			}
		}
		shownDocs = append(shownDocs, it)
	}

	fc := homeFolderPalette(f.hueIdx, pal.dark)

	wrap := ui.Column(c.Key("folder-drawer-inner")).WidthPercent(100).Shrink(0).PaddingTop(18).Draw(func(p *ui.Painter, r ui.Rect) {
		// Diamond caret pointing up to the active folder card
		tipX := min(max(r.X+24, r.X+arrowX), r.X+r.W-24)
		tipY := r.Y + 10
		var caret ui.Path
		caret.MoveTo(tipX-8, r.Y+18)
		caret.LineTo(tipX, tipY)
		caret.LineTo(tipX+8, r.Y+18)
		caret.Close()
		p.FillPath(&caret, pal.sheetGlassTop)
		p.StrokePath(&caret, 1, pal.sheetBorder)
	})
	if !wantOpen {
		wrap.IgnoreInput(true)
	}
	if !a.reduceMotion && openProg < 0.999 {
		fade := min(1, max(0, openProg*1.45))
		slideY := (1 - openProg) * -10
		scale := 0.975 + 0.025*openProg
		originX := float32(0.5)
		if contentW > 0 {
			originX = min(1, max(0, arrowX/contentW))
		}
		wrap.TransformOrigin(originX, 0).Opacity(fade).Translate(0, slideY).Scale(scale, scale)
	}
	wrap.Children(func() {
		drawer := ui.Column(c.Key("folder-drawer")).WidthPercent(100).Radius(20).
			Padding(18, 20).Gap(14).Background(ui.Transparent).
			Border(1, pal.sheetBorder).Shadow(0, 8, 24, 0, pal.cardShadow).
			Draw(func(p *ui.Painter, r ui.Rect) {
				paintSpaceDeskSheet(p, r, 20, pal, false)
			})
		drawer.Children(func() {
			// Header bar: breadcrumb/title + count on left, actions + close on right
			ui.Row(c.Key("drawer-head")).WidthPercent(100).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Wrap().Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).MinWidth(0).Children(func() {
					ui.Icon(c, iconFolderOpen).FontSize(17).TextColor(fc.bar).Shrink(0)
					if activeDir != f.rel {
						back := ui.Box(c.Key("drawer-back")).Padding(2, 6).Radius(6).
							Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("返回上一级"))
						if back.Hovered() {
							back.Background(pal.subtleBg)
						}
						back.Children(func() {
							ui.Text(c, f.name).FontSize(14.5).FontWeight(600).TextColor(pal.muted).SingleLine()
						})
						if back.Clicked() {
							parent := homeParentDir(activeDir)
							if parent == "." || parent == f.rel {
								h.openSubfolder = ""
							} else {
								h.openSubfolder = parent
							}
							h.folderFilter = ""
						}
						ui.Text(c, "/").FontSize(14).TextColor(pal.faint)
						ui.Text(c, path.Base(activeDir)).FontSize(15).FontWeight(650).TextColor(pal.ink).SingleLine()
					} else {
						ui.Text(c, f.name).FontSize(15.5).FontWeight(650).TextColor(pal.ink).SingleLine()
					}
					ui.Text(c, fmt.Sprintf(i18n.T("%d 篇文稿"), len(dirDocs))).FontSize(12).TextColor(pal.faint).NoWrap()
				})

				ui.Row(c.Key("drawer-actions")).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
					newDirBtn := ui.Row(c.Key("drawer-new-folder")).Height(30).Padding(0, 11).Radius(15).Gap(5).
						AlignItems(ui.Center).Background(pal.subtleBg).Border(1, pal.subtleBorder).
						Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("新建文件夹"))
					if newDirBtn.Hovered() {
						newDirBtn.Background(pal.sheetBg).Border(1, pal.sheetBorderHover)
					}
					newDirBtn.Children(func() {
						ui.Icon(c, iconFolderPlus).FontSize(13.5).TextColor(pal.ink)
						ui.Text(c, i18n.T("新建文件夹")).FontSize(12).FontWeight(550).TextColor(pal.ink).NoWrap()
					})
					if newDirBtn.Clicked() {
						a.newFolder(createDir)
					}

					newDocBtn := ui.Row(c.Key("drawer-new-doc")).Height(30).Padding(0, 12).Radius(15).Gap(5).
						AlignItems(ui.Center).Background(pal.accentSoft).Border(1, pal.accent.Alpha(0.35)).
						Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("新建文稿"))
					newDocInk := pal.accent
					if newDocBtn.Hovered() {
						newDocBtn.Background(pal.accent)
						newDocInk = pal.successInk
					}
					newDocBtn.Children(func() {
						ui.Icon(c, iconFilePlus).FontSize(13.5).TextColor(newDocInk)
						ui.Text(c, i18n.T("新建文稿")).FontSize(12).FontWeight(600).TextColor(newDocInk).NoWrap()
					})
					if newDocBtn.Clicked() {
						a.newDoc(createDir)
					}

					closeBtn := ui.Box(c.Key("drawer-close")).Size(30, 30).Radius(15).Center().
						Background(pal.subtleBg).Border(1, pal.subtleBorder).
						Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("关闭展开面板"))
					if closeBtn.Hovered() {
						closeBtn.Background(pal.sheetBg).Border(1, pal.sheetBorderHover)
					}
					closeBtn.Children(func() {
						ui.Icon(c, iconX).FontSize(14).TextColor(pal.muted)
					})
					if closeBtn.Clicked() {
						h.openFolder = ""
						h.openSubfolder = ""
						h.folderFilter = ""
						h.lastOpenRowPlus1 = 0
						h.revealActive = false
						h.revealPending = false
					}
				})
			})

			// Type filter pills (shown only when >1 type exists in this folder)
			if kindTypes > 1 {
				ui.Row(c.Key("drawer-filters")).Wrap().Gap(6).Children(func() {
					type filterOpt struct {
						id, label string
						count     int
					}
					opts := []filterOpt{{"", i18n.T("全部"), len(dirDocs)}}
					if kindCounts["md"] > 0 {
						opts = append(opts, filterOpt{"md", i18n.T("文档"), kindCounts["md"]})
					}
					if kindCounts["board"] > 0 {
						opts = append(opts, filterOpt{"board", i18n.T("白板"), kindCounts["board"]})
					}
					if kindCounts["db"] > 0 {
						opts = append(opts, filterOpt{"db", i18n.T("数据库"), kindCounts["db"]})
					}
					if otherCount > 0 {
						opts = append(opts, filterOpt{"other", i18n.T("阅读"), otherCount})
					}
					for _, opt := range opts {
						oid := opt.id
						active := h.folderFilter == oid
						chip := ui.Row(c.Key("dfilter:"+oid)).Height(26).Padding(0, 10).Radius(13).Gap(5).
							AlignItems(ui.Center).Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(opt.label)
						if active {
							chip.Background(pal.accentSoft).Border(1, pal.accent.Alpha(0.45))
						} else {
							chip.Background(pal.subtleBg).Border(1, pal.subtleBorder)
							if chip.Hovered() {
								chip.Background(pal.sheetBg)
							}
						}
						ink := pal.muted
						if active {
							ink = pal.accent
						}
						chip.Children(func() {
							ui.Text(c, opt.label).FontSize(12).FontWeight(550).TextColor(ink).NoWrap()
							ui.Text(c, fmt.Sprintf("%d", opt.count)).FontSize(11).TextColor(ink.Alpha(0.8)).NoWrap()
						})
						if chip.Clicked() {
							h.folderFilter = oid
						}
					}
				})
			}

			if len(childDirs) == 0 && len(shownDocs) == 0 {
				ui.Column(c.Key("drawer-empty")).WidthPercent(100).Padding(24, 16).Gap(10).Center().Children(func() {
					ui.Text(c, i18n.T("这个文件夹里还没有文稿")).FontSize(13.5).TextColor(pal.muted)
					btn := ui.Row(c.Key("drawer-empty-new")).Height(32).Padding(0, 14).Radius(16).Gap(6).
						AlignItems(ui.Center).Background(pal.accentSoft).
						Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("新建第一篇文稿"))
					ink := pal.accent
					if btn.Hovered() {
						btn.Background(pal.accent)
						ink = pal.successInk
					}
					btn.Children(func() {
						ui.Icon(c, iconFilePlus).FontSize(13.5).TextColor(ink)
						ui.Text(c, i18n.T("新建第一篇文稿")).FontSize(12.5).FontWeight(600).TextColor(ink).NoWrap()
					})
					if btn.Clicked() {
						a.newDoc(createDir)
					}
				})
				return
			}

			tileCols := max(2, min(6, int((contentW-40+14)/148)))
			if contentW < 420 {
				tileCols = 2
			}
			ui.Grid(c.Key("drawer-grid")).Columns(tileCols).Gap(14).WidthPercent(100).Children(func() {
				for _, sub := range childDirs {
					subCount := 0
					for _, it := range f.items {
						if within(it.rel, sub) {
							subCount++
						}
					}
					a.renderFolderSubTile(c, sub, subCount, f.hueIdx, pal)
				}
				for _, item := range shownDocs {
					a.renderFolderFileTile(c, sp, item, pal, compact, now)
				}
			})
		})
	})
	return wrap
}

func (a *App) renderFolderSubTile(c *ui.Context, subRel string, itemCount, hueIdx int, pal spaceDeskPalette) {
	h := &a.home
	fc := homeFolderPalette(hueIdx, pal.dark)
	name := path.Base(subRel)
	tile := ui.Column(c.Key("dsub:" + subRel)).Gap(7).Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(name)
	hovered := tile.Hovered()
	lift := b2f(hovered)
	if !a.reduceMotion {
		lift = tile.AnimateTo("lift", lift, homeFolderLiftAnim)
	}
	tile.Children(func() {
		sheet := ui.Box(c.Key("sub-art")).WidthPercent(100).Height(138).PaddingTop(12).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X + 8, Y: r.Y, W: 44, H: 14}, fc.tab, 6)
			liftY := -3.5 * lift
			p.Fill(ui.Rect{X: r.X + 14, Y: r.Y + 6 + liftY, W: max(20, r.W-28), H: 38}, fc.paper, 5)
			body := ui.Rect{X: r.X, Y: r.Y + 12, W: r.W, H: max(40, r.H-12)}
			p.FillGradient(body, ui.LinearGradient{
				Angle: 170,
				Stops: []ui.GradientStop{
					{Color: fc.plateTop, At: 0},
					{Color: fc.plateBot, At: 1},
				},
			}, 12)
			border := fc.edge
			if hovered {
				border = fc.edgeActive
			}
			p.Stroke(body, border, 12, 1)
		})
		sheet.Children(func() {
			ui.Column(c).Grow(1).Padding(18, 12, 10, 12).Justify(ui.End).Children(func() {
				ui.Text(c, fmt.Sprintf(i18n.T("%d 项"), itemCount)).FontSize(11.5).FontWeight(550).TextColor(pal.muted)
			})
		})
		ui.Column(c).Gap(1).Children(func() {
			ui.Text(c, name).FontSize(13).FontWeight(600).TextColor(pal.ink).SingleLine()
			ui.Text(c, i18n.T("文件夹")).FontSize(11).TextColor(pal.faint).SingleLine()
		})
	})
	if tile.Clicked() {
		h.openSubfolder = subRel
		h.folderFilter = ""
	}
}

func (a *App) renderFolderFileTile(c *ui.Context, sp *space.Space, item spaceHomeCard, pal spaceDeskPalette, compact bool, now time.Time) {
	tileBg, tileBorder, badgeBg, badgeInk := homeFileTileColors(item.kind, pal.dark)
	badgeLabel := item.kindBadge
	if badgeLabel == "" {
		switch item.kind {
		case "board":
			badgeLabel = i18n.T("白板")
		case "db":
			badgeLabel = "DB"
		default:
			badgeLabel = "MD"
		}
	}
	detail := item.kindDetail
	if detail == "" {
		detail = fmt.Sprintf("%s %s", formatCommaInt(item.words), i18n.T("字"))
	}
	tip := item.rel + " · " + item.modified.Local().Format("2006-01-02 15:04") + " · " + detail
	wrap := ui.Column(c.Key("dfile:" + item.rel)).Gap(7).
		Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(item.title).Tooltip(tip)
	hovered := wrap.Hovered()
	hoverT := b2f(hovered)
	if !a.reduceMotion {
		hoverT = wrap.AnimateTo("hover", hoverT, ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut})
	}
	dt := documentTheme(pal.dark)
	pg := pageStyle(pal.dark)

	wrap.Children(func() {
		sheet := ui.Column(c.Key("tile-sheet")).WidthPercent(100).Height(138).Radius(12).
			Padding(11, 11, 9, 11).Clip().Background(tileBg).Border(1, tileBorder).
			Shadow(0, 2, 7, 0, pal.sheetShadow)
		if hovered {
			sheet.Border(1, pal.sheetBorderHover).Shadow(0, 6, 16, -2, pal.sheetShadowHover)
		}
		if hoverT > 0.001 {
			sheet.Translate(0, -2.5*hoverT)
		}
		sheet.Children(func() {
			ui.Column(c).Grow(1).MinHeight(0).Clip().Children(func() {
				switch item.kind {
				case "board", "db":
					a.renderPaperSheetPreview(c, item, pal, dt, pg, true)
				default:
					ui.Box(c).WidthPercent(44).Height(5).Radius(2.5).Background(pal.lineStrong).Margin(0, 0, 7, 0)
					ex := strings.TrimSpace(item.excerpt)
					if ex == "" {
						ex = item.title
					}
					ui.Text(c, ex).FontSize(11.5).LineHeight(1.48).TextColor(pal.muted).MaxLines(4)
				}
			})
			ui.Row(c).WidthPercent(100).Justify(ui.End).Margin(4, 0, 0, 0).Children(func() {
				ui.Box(c).Padding(1, 6).Radius(4).Background(badgeBg).Children(func() {
					ui.Text(c, badgeLabel).FontSize(10.5).FontWeight(700).TextColor(badgeInk).NoWrap()
				})
			})
		})

		ui.Column(c).Gap(1).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				fileIcon(c, item.rel, a.iconTitle(sp.ID, item.rel), 13.5)
				ui.Text(c, item.title).FontSize(13).FontWeight(550).TextColor(pal.ink).SingleLine().MinWidth(0)
			})
			sub := homeTimeAgo(item.modified, now)
			if item.words > 0 {
				sub += " · " + detail
			}
			ui.Text(c, sub).FontSize(11).TextColor(pal.faint).SingleLine()
		})
	})

	if wrap.Clicked() {
		a.open(item.rel)
	}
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
		fontSize := float32(12.5)
		lineH := float32(1.58)
		if compact {
			lines = 3
			fontSize = 12
			lineH = 1.5
		}
		spans := buildExcerptSpans(item.excerpt, pal)
		if len(spans) == 0 {
			spans = []ui.Span{{Text: item.title, Color: pal.faint, Size: fontSize}}
		} else {
			for i := range spans {
				spans[i].Size = fontSize
			}
		}
		ui.RichText(c, spans...).FontSize(fontSize).LineHeight(lineH).MaxLines(lines)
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

type homeCalLabelKey struct {
	label string
	size  float32
	maxW  float32
}

var homeCalLabelCache = struct {
	mu      sync.Mutex
	entries map[homeCalLabelKey]*ui.TextLayout
}{
	entries: map[homeCalLabelKey]*ui.TextLayout{},
}

func homeCalTextLayout(label string, size, maxW float32) *ui.TextLayout {
	key := homeCalLabelKey{label: label, size: size, maxW: maxW}
	homeCalLabelCache.mu.Lock()
	if tl, ok := homeCalLabelCache.entries[key]; ok {
		homeCalLabelCache.mu.Unlock()
		return tl
	}
	homeCalLabelCache.mu.Unlock()

	tl := ui.ShapeText(label, ui.Font{Family: "system-ui", Size: size}, maxW)

	homeCalLabelCache.mu.Lock()
	if len(homeCalLabelCache.entries) >= 64 {
		homeCalLabelCache.entries = map[homeCalLabelKey]*ui.TextLayout{}
	}
	homeCalLabelCache.entries[key] = tl
	homeCalLabelCache.mu.Unlock()
	return tl
}

func (a *App) renderHalfYearCalendar(c *ui.Context, sp *space.Space, data spaceHomeData, pal spaceDeskPalette, availW float32, compact bool, now, rangeStart, rangeEnd time.Time) {
	h := &a.home
	const (
		rows        = 7
		leftLabelW  = float32(24)
		monthTrackH = float32(17)
	)
	visibleCols := homeCalWeeks
	startCol := 0
	if availW < 580 {
		visibleCols = 26
		startCol = homeCalWeeks - visibleCols
	}
	maxGridW := max(120, availW-leftLabelW)
	gap := float32(3)
	if maxGridW >= 900 {
		gap = 3.5
	} else if maxGridW < 420 {
		gap = 2.5
	}
	cell := (maxGridW - float32(visibleCols-1)*gap) / float32(visibleCols)
	cell = min(14.5, max(7, float32(math.Floor(float64(cell*2)))/2))
	stride := cell + gap
	gridW := float32(visibleCols)*cell + float32(visibleCols-1)*gap
	gridH := float32(rows)*cell + float32(rows-1)*gap
	totalW := leftLabelW + gridW
	totalH := monthTrackH + gridH
	cellRadius := min(float32(3), max(1.8, cell*0.22))

	var calBox ui.Element
	ui.Row(c.Key("half-year-cal-wrap")).WidthPercent(100).Justify(ui.Center).Children(func() {
		calBox = ui.Box(c.Key("half-year-cal")).Size(totalW, totalH).
			Cursor(ui.CursorPointer).Focusable().Role(ui.RoleImage).Label(i18n.T("文档更新日历"))
	})
	px, py, inside := calBox.PointerPosition()
	pointerCell := -1
	if inside {
		gx := px - leftLabelW
		gy := py - monthTrackH
		if gx >= 0 && gx <= gridW && gy >= 0 && gy <= gridH {
			col := min(visibleCols-1, max(0, int(gx/stride)))
			row := min(rows-1, max(0, int(gy/stride)))
			idx := (startCol+col)*7 + row
			if idx >= 0 && idx < len(data.calCells) && !data.calCells[idx].isFuture {
				pointerCell = idx
			}
		}
	}
	hoverCell := pointerCell
	if isMobileOS(runtime.GOOS) {
		hoverCell = -1
	}
	h.hoverCalIdx = hoverCell
	if pointerCell >= 0 && calBox.Clicked() {
		clickedDate := data.calCells[pointerCell].date
		if !h.selectedDay.IsZero() && sameCalendarDay(h.selectedDay, clickedDate) {
			h.selectedDay = time.Time{}
		} else {
			h.selectedDay = clickedDate
		}
	}

	calBox.Draw(func(p *ui.Painter, r ui.Rect) {
		gridX := r.X + leftLabelW
		gridY := r.Y + monthTrackH

		// Month labels along top
		prevCol := -4
		for _, m := range data.calMonths {
			if m.col < startCol {
				continue
			}
			relCol := m.col - startCol
			if relCol-prevCol < 3 {
				continue
			}
			prevCol = relCol
			ml := homeCalTextLayout(m.label, 10.5, 52)
			mw, _ := ml.Size()
			mx := gridX + float32(relCol)*stride
			if mx+mw > r.X+r.W {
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
			wl := homeCalTextLayout(wd.label, 10.5, leftLabelW)
			_, wh := wl.Size()
			wy := gridY + float32(wd.row)*stride + (cell-wh)*0.5
			p.TextLayout(wl, r.X, wy, pal.faint)
		}

		// 53 x 7 (or 26 x 7 on narrow viewports) GitHub-style square cells
		for col := 0; col < visibleCols; col++ {
			for row := 0; row < rows; row++ {
				idx := (startCol+col)*7 + row
				if idx < 0 || idx >= len(data.calCells) {
					continue
				}
				cellData := data.calCells[idx]
				if cellData.isFuture {
					continue
				}
				cx := gridX + float32(col)*stride
				cy := gridY + float32(row)*stride
				cr := ui.Rect{X: cx, Y: cy, W: cell, H: cell}
				fill := pal.heat[cellData.level]
				if cellData.level > 0 && !dateWithinRange(cellData.date, rangeStart, rangeEnd) {
					fill = fill.Mix(pal.heat[0], 0.45)
				}
				p.Fill(cr, fill, cellRadius)
				p.Stroke(cr, pal.heatBorder, cellRadius, 1)
				if !h.selectedDay.IsZero() && sameCalendarDay(cellData.date, h.selectedDay) {
					p.Stroke(cr, pal.ink, cellRadius, 1.8)
				} else if cellData.isToday {
					p.Stroke(cr, pal.accent, cellRadius, 1.6)
				}
				if idx == hoverCell {
					p.Stroke(cr, pal.ink, cellRadius, 1.6)
				}
			}
		}
	})

	// Bottom readout + Less/More legend
	selected := spaceHomeCalCell{date: now, docs: data.todayTouched, isToday: true}
	for _, cellData := range data.calCells {
		if (!h.selectedDay.IsZero() && sameCalendarDay(cellData.date, h.selectedDay)) || (h.selectedDay.IsZero() && cellData.isToday) {
			selected = cellData
			break
		}
	}
	if hoverCell >= 0 && hoverCell < len(data.calCells) {
		selected = data.calCells[hoverCell]
	}

	ui.Row(c.Key("cal-foot")).Margin(1, 0, 0, 0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Wrap().Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Shrink(1).MinWidth(0).Children(func() {
			dStr := shortDateLabel(selected.date, now)
			var readout string
			if selected.docs > 0 {
				readout = fmt.Sprintf(i18n.T("%s · 修改 %s 篇"), dStr, formatCommaInt(selected.docs))
			} else {
				readout = fmt.Sprintf(i18n.T("%s · 无更新"), dStr)
			}
			ui.Text(c, readout).FontSize(11.5).FontWeight(550).TextColor(pal.ink).SingleLine()

			if !h.selectedDay.IsZero() {
				for i, count := 0, 0; i < len(data.allDocs) && count < 3; i++ {
					doc := data.allDocs[i]
					if !sameCalendarDay(doc.modified, h.selectedDay) {
						continue
					}
					count++
					pill := ui.Box(c.Key("cal-doc:"+doc.rel)).Padding(1, 7).Radius(5).
						Background(pal.subtleBg).Border(1, pal.subtleBorder).
						Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(doc.title)
					if pill.Hovered() {
						pill.Background(pal.sheetBg).Border(1, pal.sheetBorderHover)
					}
					pill.Children(func() {
						ui.Text(c, doc.title).FontSize(11).FontWeight(500).TextColor(pal.ink).SingleLine().MaxWidth(130)
					})
					if pill.Clicked() {
						a.open(doc.rel)
					}
				}

				clearBtn := ui.Row(c.Key("clear-day-chip")).Height(22).Padding(0, 7).Radius(11).Gap(4).
					AlignItems(ui.Center).Background(pal.accentSoft).Border(1, pal.accent.Alpha(0.45)).
					Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("取消选中日期"))
				clearBtn.Children(func() {
					ui.Text(c, i18n.T("取消选中日期")).FontSize(11).FontWeight(550).TextColor(pal.accent).NoWrap()
					ui.Icon(c, iconX).FontSize(10).TextColor(pal.accent)
				})
				if clearBtn.Clicked() {
					h.selectedDay = time.Time{}
				}
			}
		})

		ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, i18n.T("少")).FontSize(11).TextColor(pal.faint).Margin(0, 2, 0, 0)
			for lv := 0; lv < 5; lv++ {
				ui.Box(c).Size(10, 10).Radius(2.5).Background(pal.heat[lv]).Border(1, pal.heatBorder)
			}
			ui.Text(c, i18n.T("多")).FontSize(11).TextColor(pal.faint).Margin(0, 0, 0, 2)
		})
	})
}

func (a *App) renderUnlinkedPopover(c *ui.Context, sp *space.Space, data spaceHomeData, h *spaceHomeState, unlinkedBtn ui.Element, pal spaceDeskPalette) {
	if h.unlinkedOpen && unlinkedBtn.Valid() && len(data.unlinked) > 0 {
		ui.Overlay(c, func() {
			ui.PopoverBase(c.Key("home-unlinked-pop"), unlinkedBtn, &h.unlinkedOpen, func(panel ui.Element) {
				panel.Width(304).Padding(12).Radius(12).
					Background(ui.Transparent).
					Border(1, pal.morphCardBorder).
					Shadow(0, 12, 32, 0, pal.morphCardShadow).
					AttachTo(unlinkedBtn, ui.AnchorTopLeft, ui.AnchorBottomLeft).Margin(0, 0, 8, 0).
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
			Name:            sp.Name,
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
		fillHomeCalendar(&out, nil, now)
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
	docLinks := make([]int, len(stats))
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
			docLinks[i] = len(links)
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

	out.allDocs = make([]spaceHomeDocEntry, 0, len(stats))
	for i, st := range stats {
		if isManagedDBRow(st.Path) {
			continue
		}
		folderName := st.Dir()
		if folderName == "" {
			folderName = i18n.T("根目录")
		}
		out.allDocs = append(out.allDocs, spaceHomeDocEntry{
			rel:      st.Path,
			title:    st.Title(),
			folder:   folderName,
			kind:     homeDocKind(st.Path),
			modified: st.Modified,
			words:    docWords[i],
			links:    docLinks[i],
		})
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

	out.folders = buildSpaceHomeFolders(sp, ix, stats, docWords, isManagedDBRow, now)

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

	fillHomeCalendar(&out, dayDocs, now)
	return out
}

func fillHomeCalendar(out *spaceHomeData, dayDocs map[[3]int]int, now time.Time) {
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	// 53-week (371-day) GitHub-style heatmap grid starting from Sunday 52 weeks ago
	startSunday := todayStart.AddDate(0, 0, -int(todayStart.Weekday())-(homeCalWeeks-1)*7)
	lastMonth := time.Month(0)
	curStreak := 0
	for i := range homeCalWeeks * 7 {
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
		if !isFuture && dayDocs != nil {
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
		if !isFuture {
			if w > 0 {
				out.halfDocs += w
				out.halfActive++
				curStreak++
				if curStreak > out.longestStreak {
					out.longestStreak = curStreak
				}
			} else {
				curStreak = 0
			}
		}
		out.calCells[i] = spaceHomeCalCell{
			date:     d,
			docs:     w,
			level:    lv,
			isToday:  isToday,
			isFuture: isFuture,
		}
	}
}

func homeDocKind(rel string) string {
	switch {
	case vault.IsWhiteboard(rel):
		return "board"
	case vault.IsDatabase(rel):
		return "db"
	case vault.IsPDF(rel):
		return "pdf"
	case vault.IsBook(rel):
		return "book"
	case vault.IsMDZ(rel):
		return "mdz"
	default:
		return "md"
	}
}

func firstPathSegment(rel string) string {
	if i := strings.IndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return "."
}

func homeFolderHueIndex(rel string) int {
	h := uint32(0)
	for i := 0; i < len(rel); i++ {
		h = h*31 + uint32(rel[i])
	}
	return int(h % 4)
}

func buildSpaceHomeFolders(sp *space.Space, ix *search.Index, stats []vault.DocStat, docWords []int, isManagedDBRow func(string) bool, now time.Time) []spaceHomeFolder {
	type bucket struct {
		rel          string
		name         string
		dirModified  time.Time
		modified     time.Time
		docCount     int
		totalWords   int
		bars14       [14]int
		recentTitles []string
		items        []spaceHomeCard
		subfolders   []string
	}
	buckets := make(map[string]*bucket)
	getBucket := func(rel, name string) *bucket {
		b := buckets[rel]
		if b == nil {
			b = &bucket{rel: rel, name: name}
			buckets[rel] = b
		}
		return b
	}

	isHiddenTopDir := func(p string) bool {
		if sp.AttachmentsDir != "" && sp.AttachmentsDir != "." && within(p, sp.AttachmentsDir) {
			return true
		}
		if sp.AssetsDirName != "" && slices.Contains(strings.Split(p, "/"), sp.AssetsDirName) {
			return true
		}
		for _, st := range stats {
			if vault.IsDatabase(st.Path) {
				if mdir := strings.TrimSuffix(st.Path, vault.ExtDatabase); mdir != "" && !sp.IsPinned(mdir) && (p == mdir || within(p, mdir)) {
					return true
				}
			}
		}
		return false
	}

	var collectSubfolders func(node *vault.Node, out *[]string)
	collectSubfolders = func(node *vault.Node, out *[]string) {
		for _, child := range node.Children {
			if child.Dir && !isHiddenTopDir(child.Path) {
				*out = append(*out, child.Path)
				collectSubfolders(child, out)
			}
		}
	}

	var realTopDirs []string
	if nodes, err := vault.Tree(sp.Root); err == nil {
		for _, n := range nodes {
			if !n.Dir || isHiddenTopDir(n.Path) {
				continue
			}
			realTopDirs = append(realTopDirs, n.Path)
			b := getBucket(n.Path, n.Name)
			b.dirModified = n.Modified
			collectSubfolders(n, &b.subfolders)
		}
	}

	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for i, st := range stats {
		if isManagedDBRow(st.Path) {
			continue
		}
		top := firstPathSegment(st.Path)
		name := top
		if top == "." {
			if len(realTopDirs) == 0 && strings.TrimSpace(sp.Name) != "" {
				name = sp.Name
			} else {
				name = i18n.T("根目录")
			}
		}
		b := getBucket(top, name)
		b.docCount++
		b.totalWords += docWords[i]
		if st.Modified.After(b.modified) {
			b.modified = st.Modified
		}
		dayStart := time.Date(st.Modified.Local().Year(), st.Modified.Local().Month(), st.Modified.Local().Day(), 0, 0, 0, 0, todayStart.Location())
		diffDays := int(todayStart.Sub(dayStart) / (24 * time.Hour))
		if diffDays >= 0 && diffDays < 14 {
			b.bars14[13-diffDays]++
		}
		if len(b.recentTitles) < 3 {
			b.recentTitles = append(b.recentTitles, st.Title())
		}
		if len(b.items) < 24 {
			b.items = append(b.items, buildSpaceHomeCard(sp, ix, st, docWords[i]))
		} else {
			folder := st.Dir()
			if folder == "" {
				folder = i18n.T("根目录")
			}
			b.items = append(b.items, spaceHomeCard{
				rel:      st.Path,
				title:    st.Title(),
				folder:   folder,
				modified: st.Modified,
				words:    docWords[i],
				kind:     homeDocKind(st.Path),
			})
		}
	}

	var dirs []*bucket
	var rootBucket *bucket
	for rel, b := range buckets {
		if b.docCount == 0 && b.modified.IsZero() {
			b.modified = b.dirModified
		}
		if rel == "." {
			rootBucket = b
			continue
		}
		dirs = append(dirs, b)
	}
	slices.SortStableFunc(dirs, func(x, y *bucket) int {
		if !x.modified.Equal(y.modified) {
			if x.modified.After(y.modified) {
				return -1
			}
			return 1
		}
		if x.docCount != y.docCount {
			return y.docCount - x.docCount
		}
		return strings.Compare(strings.ToLower(x.name), strings.ToLower(y.name))
	})

	if len(dirs) > 4 {
		dirs = dirs[:4]
	}
	if len(dirs) < 4 && rootBucket != nil && (rootBucket.docCount > 0 || len(dirs) == 0) {
		dirs = append(dirs, rootBucket)
	}

	out := make([]spaceHomeFolder, 0, len(dirs))
	var usedHues [4]bool
	for _, b := range dirs {
		hue := homeFolderHueIndex(b.rel)
		for step := 0; step < 4; step++ {
			cand := (hue + step) % 4
			if !usedHues[cand] {
				hue = cand
				usedHues[cand] = true
				break
			}
		}
		out = append(out, spaceHomeFolder{
			rel:          b.rel,
			name:         b.name,
			hueIdx:       hue,
			docCount:     b.docCount,
			totalWords:   b.totalWords,
			lastModified: b.modified,
			bars14:       b.bars14,
			recentTitles: b.recentTitles,
			items:        b.items,
			subfolders:   b.subfolders,
		})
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
