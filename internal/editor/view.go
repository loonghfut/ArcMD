package editor

import (
	"fmt"
	"image"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/bookdoc"
	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/mermaid"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/Ciao1019/ArcMD/internal/tex"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

type layoutPageKey struct {
	has                           bool
	page                          Page
	fontSize, lineHeight, column  float32
	zoom                          float32
	fullWidth                     bool
	fontFamily                    string
	noteKey                       string
	codeNoWrap                    bool
	codeMaxHeight, imageMaxHeight float32
	compactMargins                bool
}

func sameLayoutPageKey(a, b layoutPageKey) bool {
	return a.has == b.has &&
		a.fontSize == b.fontSize &&
		a.lineHeight == b.lineHeight &&
		a.fontFamily == b.fontFamily &&
		a.column == b.column &&
		a.zoom == b.zoom &&
		a.fullWidth == b.fullWidth &&
		a.noteKey == b.noteKey &&
		a.codeNoWrap == b.codeNoWrap &&
		a.codeMaxHeight == b.codeMaxHeight &&
		a.imageMaxHeight == b.imageMaxHeight &&
		a.compactMargins == b.compactMargins &&
		samePage(a.page, b.page)
}

const (
	blurIdle uint8 = iota
	blurClear
	blurHold
)

type databaseResourceState struct {
	target, viewID string
	revision       uint64
	snapshot       string
}

type Editor struct {
	noteSectionRows []int
	noteSections    map[string]*noteSectionCache
	loadNoteSection func(string) (NoteSection, error)
	openNoteSection func(string)
	notePendingID   string
	notePendingAt   time.Time
	notePendingWait bool
	noteAncestors   map[string]bool
	notesDoc        *document.Document
	notesRevision   uint64
	notesKey        string
	noteRefs        []noteReferences
	noteOrder       []string
	imageResize     imageResize
	linkRevision    uint64
	wikiHover       wikiHoverState
	services        ui.Services
	pairs           []autoPair
	pairRevision    uint64
	noAutoPair      bool
	hoverID         string
	*Buffer
	Scroll                                         ui.ScrollState
	RequestFocus                                   bool
	blurStage                                      uint8
	handleIDs, decorationIDs                       map[string]int
	rowIDs                                         map[string]int
	rowSpace, decorationSpace                      spatialIndex
	rowYOff, decYOff                               fenwick64
	handleYOff, foldYOff                           fenwick64
	resizerYOff, outlineYOff                       fenwick64
	handleEnds                                     []blockSliceEnd
	hasLazyY                                       bool
	rows                                           []row
	decorations                                    []decoration
	handles                                        []blockHandle
	resizers                                       []columnHandle
	cache                                          map[string]cachedShape
	cacheClock                                     uint64
	heightHints                                    map[string]heightHint
	images                                         map[string]ImageResource
	loadImage                                      func(string) ImageResource
	imageCaptionID                                 string
	imageViewer                                    imageViewer
	width, height, viewport, padding, rightPadding float32
	cacheRevision                                  uint64
	resizePending                                  bool
	resizeScroll                                   float32
	windowResize                                   windowResize
	resizeBatch                                    bool
	resizeRemaining                                int
	layoutInputs                                   layoutInputs
	cacheTheme                                     ui.Theme
	ready, focused, dragging, reveal               bool
	selectionDrag                                  selectionDrag
	pressedCodeID, contextCodeID                   string
	preferredX                                     float32
	vertical                                       bool
	lastInput                                      time.Time
	dragID                                         string
	dropIndex                                      int
	resizing                                       *columnHandle
	resizeX                                        float32
	menuOpen                                       bool
	ctxMenuOpen                                    bool
	selTurnOpen, selAlignOpen                      bool
	menuID                                         string
	menuSub                                        string
	menuScroll                                     ui.ScrollState
	tableSel                                       tableSelection
	cellFillOpen, cellFillOpened                   bool
	foldButtons                                    []foldButton
	revealKey                                      [2]uint64
	find                                           finder
	revealAt                                       *ui.TextInputRange
	// lastAnnotation is the hand-drawn mark the bar's pen applies;
	// drawIn the new mark drawing itself; annotatePanel the mark picker.
	lastAnnotation, lastAnnotationColor string
	drawIn                              annotationReveal
	annotatePanel, annotatePanelOpened  bool
	reduceMotion                        bool
	markPop                             markPopover
	openReveal                          openReveal
	// refusedAt is when typing last reached the locked page.
	refusedAt   time.Time
	tableDanger bool
	attach      func()
	// pasteImage takes a picture pasted from the clipboard; dropFiles takes
	// files dragged in from another app or pasted, to go before the top-level
	// block at the index (-1: at the caret). fileOver is where files dragged
	// over the page would go, the y of the line showing it, or -1.
	pasteImage func([]byte)
	// contentEnd is the bottom of the last block; laidBlank whether the
	// layout left room for the starter.
	contentEnd                float32
	laidBlank                 bool
	dropFiles                 func([]string, int)
	fileOver                  float32
	fileDragInside            bool
	slashOpen                 bool
	slashQuery                string
	slashIndex                int
	slashSub                  string
	slashSubIndex             int
	slashSubKey               bool
	slashDismissed            [2]string
	slashReveal               bool
	slashScroll               ui.ScrollState
	linkOpen                  bool
	linkURL                   string
	linkText                  string
	linkImage                 bool
	linkImageAt               int
	linkHasInlineImage        bool
	linkRange                 ui.TextInputRange
	linkOpened                bool
	pendingLink               linkSpan
	pendingLinkDown           ui.Point
	pendingToggleID           string
	pendingToggleDown         ui.Point
	inlineEditing, laidInline string
	notes                     map[string]noteTarget
	noteReturn                int
	noteHasReturn             bool
	noteOriginID              string
	noteOriginOffset          int
	readingSize, readingLine  float32
	pageZoom                  float32
	onZoom                    func(float32)
	onActivity                func(InputActivity)
	zoomWheelAccum            float32
	fontFamily                string
	openLink                  func(string)
	directLinks               bool
	disableFind               bool
	hideReadOnlyNotice        bool
	readOnlyNotice            string
	hideFrontmatter           bool
	laidFM                    frontmatterLayoutKey
	outline                   []outlineItem
	outlineState              outlineState
	minimap                   minimapState
	pointer                   ui.Point
	pointerInside             bool
	clickSeq                  uint64
	clickPoint                ui.Point
	copiedID                  string
	copiedAt                  time.Time
	page                      Page
	laidPage                  layoutPageKey
	colorOpen                 bool
	colorID                   string
	langOpen                  bool
	langID                    string
	langAt                    ui.Rect
	colorAt                   ui.Rect
	listNumOpen               bool
	listNumOpened             bool
	listNumID                 string
	listNumAt                 ui.Rect
	listNumText               string
	listNumFocusInput         bool
	listNumRevision           uint64
	words                     int
	wordsRevision             uint64
	wordsReady                bool
	wordCache                 map[string]cachedWordCount
	accessDoc                 *document.Document
	accessRev                 uint64
	accessStart               int
	accessEnd                 int
	accessVal                 string
	// wiki completes the [[link]] being typed (wikilinks.go).
	wiki wikiState
	// footerH is the height the host's footer took the last frame.
	footerH float32
	// printing paints for paper: no caret, hints, controls or hover
	// (print.go).
	printing         bool
	noteSectionChild bool
	printPageH       float32
	mapTablePreview  bool // compact cell metrics for read-only document map previews
	mapMathPreview   bool // compact formula width (no full-column \tag stretch) in document map
	mapListNumber    int  // explicit numbered-list ordinal for single-block document map previews
	mapListIndent    int  // original list indent level for numbered-list marker style (1., a., i.)
	// typewriter keeps the caret's line at the middle of the page; dim
	// fades the blocks but the caret's, as focus mode does.
	typewriter, dim bool
	// header is the page's icon and cover (header.go).
	header                      headerState
	sourcePreview               sourcePreview
	mathEditing, laidMath       string
	mermaidEditing, laidMermaid string
	boardEditing, laidBoard     string
	boardHoverID                string
	boardFocusPending           bool
	boardModalID                string
	laidModalBoard              string
	boardModalFocusPending      bool
	boardHeights                map[string]float32
	boardDragID                 string
	boardDragStartH             float32
	boards                      map[string]*Board
	boardSynced                 map[string]string
	boardEmbedRev               map[string]uint64
	boardScenes                 map[string]boardSceneCache
	embedBoards                 map[string]embedBoardCache
	loadWhiteboard              func(string) (*whiteboard.Scene, uint64, error)
	createWhiteboard            func(*whiteboard.Scene) (string, error)
	saveWhiteboard              func(string, *whiteboard.Scene) uint64
	openWhiteboard              func(string, bool)
	saveBlockAsWhiteboard       func(string, *whiteboard.Scene)
	boardWikiSuggest            func(string) []string
	openWikiSplit               func(string, bool)
	pdfBrowsing, laidPDF        string
	pdfFocusPending             bool
	asyncPDF                    bool
	pdfModalID, laidModalPDF    string
	pdfModalFocusPending        bool
	pdfHeights                  map[string]float32
	pdfRestPages                map[string]int
	pdfDragID                   string
	pdfDragStartH               float32
	pdfs                        map[string]*PDFViewer
	pdfEmbedRev                 map[string]uint64
	embedPDFs                   map[string]embedPDFCache
	loadPDF                     func(string) (*pdfdoc.Document, uint64, error)
	openPDF                     func(string, bool)
	attachPDF                   func()
	bookBrowsing, laidBook      string
	bookFocusPending            bool
	bookModalID, laidModalBook  string
	bookModalFocusPending       bool
	bookHeights                 map[string]float32
	bookRestChapters            map[string]int
	bookDragID                  string
	bookDragStartH              float32
	books                       map[string]*BookViewer
	bookEmbedRev                map[string]uint64
	embedBooks                  map[string]embedBookCache
	databaseSnapshots           map[string]databaseResourceState
	loadBook                    func(string) (*bookdoc.Document, uint64, error)
	openBook                    func(string, bool)
	openBookInBrowser           func(string)
	loadBookExternalImg         func(string, string) ImageResource
	htmlWebView                 func(bookURL, slot string, scrollToContainer bool) HTMLWebView
	attachHTML                  func()
	attachEPUB                  func()
	dbHeights                   map[string]float32
	dbDragID                    string
	dbDragStartH                float32
	dbStates                    map[string]*dbview.State
	dbSyncedView                map[string]string
	dbPickerOpen                bool
	dbPickerQuery               string
	loadDatabase                func(string) (*database.Store, dbview.Options, uint64, error)
	openDatabase                func(string, string, bool)
	listDatabases               func() []database.SpaceDBInfo
	createDatabase              func(string) (string, string, string, error)
	databaseSnapshot            func(string, string) string
	laidFindKey                 string
	bindings                    map[string]Combo
	onCustomizeToolbar          func()
	openWiki, openTag           func(string)
	maths                       map[string]mathShape
	mathGlyphs                  map[mathGlyphKey]mathGlyph
	tableWidths                 map[string]cachedTableWidths
	mermaids                    map[string]mermaidShape
	mermaidLayouts              map[string]*ui.TextLayout
	mermaidViewer               mermaidViewer
	codeLex                     map[string]*codeLexCache
	spaceWidths                 map[ui.Font]float32
	codeNoWrap                  bool
	codeWrapOverride            map[string]bool
	codeScrollX                 map[string]float32
	codeBarDrag                 string
	codeBarGrab                 float32
	codeMaxHeight               float32
	imageMaxHeight              float32
	codeExpanded                map[string]bool
	imageExpanded               map[string]bool
	codeScrollY                 map[string]float32
	imageScrollY                map[string]float32
	codeVBarDrag, imageVBarDrag string
	codeVBarGrab, imageVBarGrab float32
	// bookmarks are the host's marks on the page (bookmarks.go).
	bookmarks bookmarkState
	// reserved are keys the host takes, which the page leaves alone.
	reserved []Combo
	// blocks is the block selection (blockselect.go).
	blocks blockSelection
	// column is the text column's width as last laid out.
	column float32
	// complete is the list of emoji and mentions being typed (complete.go);
	// autoSpace puts a space between Chinese and Latin text as it is typed.
	complete      completion
	autoSpace     bool
	copyPlainText bool
	// goalEditing shows the box that takes a word goal of the writer's own.
	goalEditing bool
	goalText    string
	// cropper is the crop dialog (crop.go); cropImage the host's cut.
	cropper           imageCropper
	cropImage         func(id, url string, r image.Rectangle, overwrite bool)
	canOverwriteImage func(url string) bool
	probeImage        func(string) ImageResource
	loadRawImage      func(string) image.Image
	ctxInlineImg      inlineImageContext

	motion          motionState
	dragStartY      float32
	dragY           float32
	dragActive      bool
	inlineMath      inlineMathEdit
	inlineValidBox  tex.Box
	inlineValidID   string
	inlinePopRect   ui.Rect
	inlinePopSource ui.Rect
	inlinePopLayout *ui.TextLayout
	inlinePopStart  int
	inlinePopLen    int
	inlineScroll    inlineSourceScroll
	smartBack       smartRollback
	mathFence       mathFenceRollback
	tableDrag       tableRowDrag
	tableColDrag    tableColDrag
	resizeMoved     bool
	scrollGlide     scrollGlideState
	unfoldPending   bool
	taskAnim        map[string]time.Time
	imageEnter      imageEnterState
	captionedImages map[string]bool
	scrollBounds    ui.Rect
	surfaceReserve  float32

	touchMode         bool
	touchEditing      bool
	touchTapActive    bool
	touchTapMoved     bool
	touchTapReleased  bool
	touchTapCanceled  bool
	touchTapMargin    bool
	touchTapInContent bool
	touchTapDown      ui.Point
	touchTapUp        ui.Point
	touchTapTime      time.Time
	touchTapUpTime    time.Time
	touchTapScrollY   float32
	touchTapAt        int
	touchTapWiki      string
	touchTapTag       string
	prevSafeBottom    float32
	touchHandleDrag   touchHandleDragState
}

type touchHandleDragState struct {
	active int // 0=none, 1=start handle, 2=end handle
	fixed  int
	pt     ui.Point
}

type row struct {
	noteSection    *noteSectionCache
	noteSectionKey string
	leafRevision   uint64
	leaf           document.Leaf
	layout         *textLayout
	rect           ui.Rect
	x, y           float32
	picture        *imageFigure
	// number is the position of a numbered item in its list, from 1.
	number int
	// size is the font size, which sizes the row's hand-drawn marks.
	size        float32
	tableHeader bool
	// emptyColumn uses its outline as the hint, keeping the writing area clear.
	emptyColumn bool
	// Math geometry is relative to rect, so moving preceding paragraphs
	// also moves the formula and its preview without reshaping them.
	math       *tex.Box
	mathTop    float32
	mathScale  float32
	mathPanel  float32
	mathHidden bool
	mathErr    string
	mathError  *ui.TextLayout

	mermaid       *mermaid.Diagram
	mermaidTop    float32
	mermaidScale  float32
	mermaidPanel  float32
	mermaidHidden bool
	mermaidErr    string
	mermaidError  *ui.TextLayout

	boardScene   *whiteboard.Scene
	boardRect    ui.Rect
	boardEditing bool
	boardEmbed   bool
	boardErr     string
	boardError   *ui.TextLayout

	pdfDoc       *pdfdoc.Document
	pdfRect      ui.Rect
	pdfBrowsing  bool
	pdfEmbed     bool
	pdfErr       string
	pdfError     *ui.TextLayout
	dbEmbed      bool
	dbRect       ui.Rect
	dbPrintTitle string
	dbPrintRows  [][]string

	bookDoc      *bookdoc.Document
	bookRect     ui.Rect
	bookBrowsing bool
	bookEmbed    bool
	bookErr      string
	bookError    *ui.TextLayout

	codeContentH   float32
	codeViewH      float32
	codeCompact    bool
	codeExpandable bool
	codeFolded     bool

	yApplied float64
}

// decoration is what the page draws behind its text: the fill of a code
// block or callout, the bar of a quote, a table's cells.
type decoration struct {
	kind   string
	rect   ui.Rect
	header bool
	// table is the whole table a cell belongs to, which clips its header's
	// fill to the table's rounded corners; right and below draw the cell's
	// inner rules, so neighbouring cells share one hairline.
	table        ui.Rect
	right, below bool
	label        string
	// tone is a callout's or cell's color; bg is a text block's background color.
	tone     string
	bg       string
	inColumn bool
	// id is the block of a code block or table, whose hover controls act
	// on it.
	id      string
	ownerID string
	rowIdx  int
	colIdx  int
	rowSpan int
	colSpan int
	// cols and rows are a table's column and row edges.
	cols, rows []float32
	// column identifies a column container; empty keeps its writing area
	// visible without focus.
	column         *document.Block
	empty          bool
	mermaidHidden  bool
	mermaidWellOff float32
	boardEditing   bool
	boardEmbed     bool
	boardURL       string
	pdfBrowsing    bool
	pdfEmbed       bool
	pdfURL         string
	bookBrowsing   bool
	bookEmbed      bool
	bookURL        string
	dbEmbed        bool
	codeZoom       float32
	codeFolded     bool
	codeCompact    bool
	codeExpandable bool
	codeLineCount  int
	codeNoWrap     bool
	yApplied       float64
}

// blockBackgroundRect returns the tight text-body rectangle for a block's
// background decoration while keeping rect.Y >= y for incremental shifting.
func blockBackgroundRect(b *document.Block, x, y, w, top, bottom, total, gap, z float32) ui.Rect {
	bx, bw := x, w
	switch b.Kind {
	case "bullet", "numbered", "task":
		if b.Indent > 0 {
			off := min(float32(b.Indent)*24*z, max(0, w-24))
			bx += off
			bw -= off
		}
	case "toggle":
		if b.Indent > 0 {
			off := min(float32(b.Indent)*20*z, max(0, w-24))
			bx += off
			bw -= off
		}
	}
	by := y
	bh := max(0, total-gap)
	switch b.Kind {
	case "heading":
		by = y + top
		bh = max(0, total-top-bottom)
	case "footnote":
		by = y + top
		bh = max(0, total-top-gap)
	}
	return ui.Rect{X: bx, Y: by, W: bw, H: bh}
}

// blockBackgroundPaintRect expands a block's tight decoration rect outward by a
// subtle breathing margin without altering text alignment or line wrapping.
func blockBackgroundPaintRect(r ui.Rect, z float32, inColumn bool) (ui.Rect, float32) {
	padX := 8 * z
	if inColumn {
		padX = min(padX, columnInset-2)
	}
	padY := 3 * z
	return ui.Rect{
		X: r.X - padX,
		Y: r.Y - padY,
		W: r.W + 2*padX,
		H: r.H + 2*padY,
	}, 6 * z
}

// hovered reports whether the pointer is over r, with slack around it for
// controls drawn just outside, as a table's add bars are.
func (e *Editor) hovered(r ui.Rect, slack float32) bool {
	p := e.pointer
	return e.pointerInside && !e.dragging && e.dragID == "" && p.X >= r.X-slack && p.X <= r.X+r.W+slack && p.Y >= r.Y-slack && p.Y <= r.Y+r.H+slack
}

// copyButton is where a code block shows its copy button.
func copyButton(d decoration) ui.Rect {
	z := codeDecZoom(d)
	w := codeCopyPillWidth(z)
	h := 24 * z
	return ui.Rect{X: d.rect.X + d.rect.W - 10*z - w, Y: d.rect.Y + (codeHeaderHeight(z)-h)/2, W: w, H: h}
}

// languageButton is where a code block shows and picks its language.
func languageButton(d decoration) ui.Rect {
	if d.kind == "mermaid" {
		return mermaidLanguageButton(d)
	}
	return codeLanguagePillRect(d, false)
}

// codeLanguages are the languages the picker offers, by fence name.
var codeLanguages = []struct{ name, label string }{
	{"", "纯文本"}, {"go", "Go"}, {"javascript", "JavaScript"}, {"typescript", "TypeScript"}, {"python", "Python"},
	{"rust", "Rust"}, {"java", "Java"}, {"c", "C"}, {"cpp", "C++"}, {"csharp", "C#"}, {"swift", "Swift"},
	{"kotlin", "Kotlin"}, {"ruby", "Ruby"}, {"php", "PHP"}, {"bash", "Shell"}, {"sql", "SQL"},
	{"html", "HTML"}, {"css", "CSS"}, {"json", "JSON"}, {"yaml", "YAML"}, {"toml", "TOML"}, {"markdown", "Markdown"}, {"mermaid", "Mermaid"}, {"excalidraw", "Excalidraw"},
}

// languageLabel names a fence language for people.
func languageLabel(name string) string {
	for _, l := range codeLanguages {
		if strings.EqualFold(l.name, name) {
			return i18n.T(l.label)
		}
	}
	return name
}

// paintLanguage draws a code block's language button.
func (e *Editor) paintLanguage(p *ui.Painter, r ui.Rect, d decoration, t *ui.Theme) {
	label := languageLabel(d.label)
	if label == i18n.T("纯文本") || label == "" {
		label = "Plain Text"
	}
	span := ui.Span{Text: label, Size: 14, Color: t.Text}
	w, h := p.MeasureText(0, span)
	if e.langOpen && e.langID == d.id || e.hovered(languageButton(d), 0) {
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: w + 26, H: r.H}, e.page.Hover, 4)
	}
	p.RichText(r.X+4, r.Y+(r.H-h)/2, 0, span)
	p.Icon(iconChevron, ui.Rect{X: r.X + 6 + w, Y: r.Y + 4, W: 14, H: 14}, e.page.Placeholder)
}

// calloutIconRect is a callout's icon at 100% zoom, which picks its color.
func calloutIconRect(d decoration) ui.Rect {
	return ui.Rect{X: d.rect.X + 16, Y: d.rect.Y + 17, W: 24, H: 24}
}

func (e *Editor) calloutIconBox(d decoration) ui.Rect {
	z := e.zoomFactor()
	return ui.Rect{X: d.rect.X + 16*z, Y: d.rect.Y + 17*z, W: 24 * z, H: 24 * z}
}

// calloutHue is the color of a callout's tone.
func (e *Editor) calloutHue(tone string, t *ui.Theme) ui.Color {
	return e.page.Callouts[tone].Icon
}

// calloutIcon tells the tones apart by more than color, as GitHub's alerts
// do: a note, a tip, something important, a warning, a caution.
func calloutIcon(tone string) *ui.SVG {
	switch tone {
	case "green":
		return iconBulb
	case "purple":
		return iconNotice
	case "yellow":
		return iconWarn
	case "red":
		return iconStop
	}
	return iconInfo
}

// CalloutName names a callout color for menus and the command bar.
func CalloutName(tone string) string {
	switch tone {
	case "green":
		return i18n.T("绿色 · 提示")
	case "purple":
		return i18n.T("紫色 · 重要")
	case "yellow":
		return i18n.T("黄色 · 警告")
	case "red":
		return i18n.T("红色 · 危险")
	}
	return i18n.T("蓝色 · 说明")
}

// blockHandle is the grip beside a top-level block, with the add button
// before it; top is where the block begins, where a dragged block drops.
type blockSliceEnd struct {
	rowEnd, decEnd, resEnd, foldEnd, outEnd int
}

type blockHandle struct {
	id       string
	index    int
	rect     ui.Rect
	top      float32
	yApplied float64
}

// plus is the add button left of the grip, as Notion's.
func (h blockHandle) plus() ui.Rect {
	r := h.rect
	r.X -= 26
	return r
}

// foldButton is the triangle that folds a heading or list item.
type foldButton struct {
	id     string
	rect   ui.Rect
	folded bool
	// always shows the triangle, as a toggle's, not only under the pointer.
	always   bool
	yApplied float64
}

func isList(kind string) bool { return kind == "bullet" || kind == "numbered" || kind == "task" }

type columnHandle struct {
	id             string
	col            int
	x, y, h, width float32
	widths         []float32
	yApplied       float64
}

// outlineDrag is a heading of the outline dragged to move its section.
type outlineDrag struct{ id string }

// outlineItem is a heading of the outline beside the page; the page
// title is one too.
type outlineItem struct {
	id, text string
	level    int
	y        float32
	yApplied float64
}

// pageTop is the room above the first block, as a page's top margin.
const pageTop = 48

// pageBottom is the room left below the last block, and starterRoom the
// more a blank document leaves for the starter.
const (
	pageBottom  = 140
	starterRoom = 120
)

// Keep exact, immutable inputs instead of JSON-encoding every paragraph on
// each resize frame. Runs are copied only when the shape actually changes.
type shapeStyle struct {
	font                                   ui.Font
	align, kind, language, revealed, notes string
	checked, header, noWrap                bool
}

type cachedShape struct {
	key      shapeStyle
	runs     []document.Run
	width    float32
	layout   *textLayout
	lastUsed uint64
}

type ImageTransform uint8

const (
	ImageRotateCW ImageTransform = iota + 1
	ImageRotateCCW
	ImageRotate180
	ImageFlipH
	ImageFlipV
)

// InputActivity identifies an interactive editing action in the editor.
type InputActivity uint8

const (
	ActivityType InputActivity = iota + 1
	ActivityEnter
	ActivityDelete
)

type Options struct {
	// Resizing keeps offscreen shaping cached during an interactive resize.
	// Hosts must clear it on release; the final layout is always exact.
	Resizing             bool
	NoAutoPair           bool
	CodeNoWrap           bool
	CodeMaxHeight        float32
	ImageMaxHeight       float32
	FontSize, LineHeight float32
	// Zoom scales the entire document page proportionally (0.50–2.00; 0 means 1.0).
	// OnZoom, when set, receives updated zoom values from ⌘/Ctrl+wheel and trackpad pinch.
	Zoom   float32
	OnZoom func(float32)
	// OnActivity, when set, receives lightweight typing/enter/delete signals.
	OnActivity func(InputActivity)
	// Column is the text column's width, 0 for 820. FullWidth spans the full
	// viewport width, keeping only the side gutters. Code keeps its monospace.
	FontFamily   string
	DocTitle     string
	Column       float32
	FullWidth    bool
	Width        float32
	Theme        *ui.Theme
	LoadImage    func(string) ImageResource
	ProbeImage   func(string) ImageResource
	TrimImages   func(keep map[string]bool) []string
	LoadRawImage func(string) image.Image
	// ReplaceImage selects a new file for a stable block ID. RevealImage
	// opens its local file (or nearest existing folder) in the file manager.
	ReplaceImage       func(id, url string)
	ReplaceInlineImage func(at int, url string)
	RevealImage        func(url string)
	// CropImage, when set, lets a picture be cropped: the host keeps the
	// part r, in the picture's pixels, either overwriting in place or as a new file.
	CropImage         func(id, url string, r image.Rectangle, overwrite bool)
	TransformImage    func(id string, inlineAt int, url string, op ImageTransform)
	CanOverwriteImage func(url string) bool
	// Image context menu actions provided by the host.
	CopyImage          func(url string)
	SaveImageAs        func(url string)
	OpenImageExternal  func(url string)
	ResolveImagePath   func(url string) string
	ReloadImage        func(url string)
	DownloadImageLocal func(id string, inlineAt int, url string)
	UploadImageToHost  func(id string, inlineAt int, url string)
	CanTrashImage      func(url string) bool
	TrashImageFile     func(url string) bool
	// Attach, when set, lets the slash menu insert images: the host picks
	// them and inserts them at the caret.
	Attach func()
	// DropFiles, when set, makes the page take files dragged in from other
	// apps and files pasted from the clipboard: at is the top-level block
	// they go before, len(Doc.Blocks) for the end, or -1 for the caret.
	// The host decides which files it can insert.
	DropFiles func(paths []string, at int)
	// PasteImage, when set, takes a picture pasted from the clipboard, as
	// PNG.
	PasteImage func(png []byte)
	// Page are the page's colors beyond Theme; empty ones follow Theme.
	Page     Page
	OpenLink func(string)
	// OpenWiki opens the document a [[link]] names, ⌘-clicked; OpenTag
	// shows the documents of a #tag. WikiSuggest lists the documents to
	// complete a [[link]] being typed with, by what is typed of its name.
	OpenWiki    func(name string)
	OpenTag     func(tag string)
	WikiSuggest func(typed string) []WikiItem
	// WikiHeadingSuggest lists the headings of target, by what is typed
	// after its "#", to complete an embed being typed.
	WikiHeadingSuggest func(target, typed string) []WikiItem
	// EmojiSuggest lists the emoji whose shortcodes match what is typed
	// after a colon, the best first.
	EmojiSuggest func(typed string) []EmojiItem
	// AutoSpace puts a space between Chinese and Latin letters or digits
	// as they are typed next to each other.
	AutoSpace bool
	// CopyPlainText puts stripped plain text (without Markdown syntax) on the
	// clipboard during standard copy and omits external HTML/Markdown formats
	// so external apps paste plain text while ArcMD keeps fragmentFormat for
	// in-app rich paste.
	CopyPlainText bool
	PreviewWiki   func(name string) WikiPreview
	// Footer, when set, draws below the document, in the page's text
	// column: the host's backlinks.
	Footer func(c *ui.Context)
	// DrawAnnotations lets the marks in view draw themselves, one after
	// another, the first time this editor shows its document.
	DrawAnnotations bool
	// Typewriter keeps the caret's line in the middle of the page; Dim
	// fades every block but the caret's.
	Typewriter, Dim bool
	// PickCover, when set, lets the cover be a picture: the host picks one,
	// puts it beside the document and returns its URL.
	PickCover func(done func(url string))
	// Bindings rebind the editor's commands (DefaultBindings) to other
	// keys; a command left out keeps its default.
	Bindings           map[string]Combo
	OnCustomizeToolbar func()
	// OnAskAssistant invokes the Space Assistant from the editor context menu.
	// action is one of "polish", "rewrite", "translate", "summarize", or "ask";
	// selection is the editor's current SelectedText() (empty when collapsed).
	OnAskAssistant func(action, selection string)
	// Outline opens the outline beside the page; SetOutline, when set,
	// shows the outline's buttons and keeps what the reader picks. Without
	// it the page has no outline, as in thumbnails.
	Outline         bool
	SetOutline      func(open bool)
	OutlineWidth    float32
	SetOutlineWidth func(width float32)
	OutlineDensity  string
	OutlineRight    bool
	// Minimap draws a scaled overview of the document at the editor's right
	// edge, with a thumb for the viewport, when there is room beside the page.
	Minimap bool
	// Bookmarks are the top-level blocks bookmarked, by ID, with the label
	// the reader gave each ("" for none). ToggleBookmark, when set, shows
	// them: a mark beside each, which takes it away, and a section of the
	// outline; LabelBookmark names one. BookmarkKey is the key that toggles
	// one, for tooltips.
	Bookmarks      map[string]string
	ToggleBookmark func(id string)
	LabelBookmark  func(id, label string)
	BookmarkKey    string
	// Reserved are keys the host handles, which the page does not take
	// even where it would, as ⌃⌘↑ would move the caret.
	Reserved []Combo
	// Whiteboard integration callbacks.
	LoadWhiteboard        func(url string) (*whiteboard.Scene, uint64, error)
	CreateWhiteboard      func(scene *whiteboard.Scene) (url string, err error)
	SaveWhiteboard        func(url string, scene *whiteboard.Scene) uint64
	OpenWhiteboard        func(url string, split bool)
	SaveBlockAsWhiteboard func(blockID string, scene *whiteboard.Scene)
	BoardWikiSuggest      func(query string) []string
	OpenWikiSplit         func(name string, split bool)
	UserWhiteboardLib     func() []whiteboard.LibraryItem
	SaveWhiteboardLib     func([]whiteboard.LibraryItem)
	ImportWhiteboardLib   func(onLoad func([]whiteboard.LibraryItem))
	// PDF embed integration callbacks.
	LoadPDF           func(url string) (*pdfdoc.Document, uint64, error)
	LoadNoteSection   func(ref string) (NoteSection, error)
	OpenNoteSection   func(ref string)
	RevealNoteSection func(ref string)
	OpenPDF           func(url string, split bool)
	AttachPDF         func()
	AsyncPDF          bool
	// HTML / EPUB embed integration callbacks.
	LoadBook            func(url string) (*bookdoc.Document, uint64, error)
	OpenBook            func(url string, split bool)
	OpenBookInBrowser   func(url string)
	LoadBookExternalImg func(bookURL, imgSrc string) ImageResource
	HTMLWebView         func(bookURL, slot string, scrollToContainer bool) HTMLWebView
	AttachHTML          func()
	AttachEPUB          func()
	// Reader behavior flags (used by BookView's embedded read-only chapter editors).
	DirectLinks        bool
	DisableFind        bool
	HideReadOnlyNotice bool
	ReadOnlyNotice     string
	HideFrontmatter    bool
	CompactMargins     bool
	ShowWordBadge      bool
	TouchMode          bool
	// Database Linked View embed integration callbacks.
	LoadDatabase     func(target string) (*database.Store, dbview.Options, uint64, error)
	OpenDatabase     func(target, viewID string, split bool)
	ListDatabases    func() []database.SpaceDBInfo
	CreateDatabase   func(title string) (targetRel, viewID, snapshotMD string, err error)
	DatabaseSnapshot func(target, viewID string) string
}

func New(markdown string) *Editor { return FromOwnedDocument(ImportMarkdown(markdown)) }
func FromDocument(doc *document.Document) *Editor {
	return newEditorWithBuffer(newBuffer(doc))
}

// FromOwnedDocument creates an Editor that takes ownership of doc without cloning
// it. Callers must not mutate or reuse doc elsewhere.
func FromOwnedDocument(doc *document.Document) *Editor {
	return newEditorWithBuffer(newOwnedBuffer(doc))
}

func newEditorWithBuffer(buf *Buffer) *Editor {
	// The color button starts out as a yellow highlighter.
	return &Editor{Buffer: buf, cache: make(map[string]cachedShape), images: make(map[string]ImageResource), dropIndex: -1, lastAnnotation: "wavy",
		wiki: wikiState{dismissed: -1}, complete: completion{dismissed: -1}}
}

// SelectedText returns the plain text of the current non-empty selection
// (supporting single-block, multi-block, table cell range, and block selection),
// or "" when the selection is collapsed or empty.
func (e *Editor) SelectedText() string {
	if e == nil || e.Buffer == nil || e.Engine == nil {
		return ""
	}
	e.sync()
	if len(e.blocks.ids) > 0 {
		fragment := e.Engine.BlocksFragment(e.BlockSelection())
		if fragment == nil {
			return ""
		}
		fragment.ImportSource = ""
		return exportFragmentPlainText(fragment)
	}
	r := e.Selection().Range
	if r.Start == r.End {
		return ""
	}
	slice := strings.ReplaceAll(e.slice(r.Start, r.End), "\u2028", "\n")
	fragment := e.Engine.Fragment()
	if fragment == nil {
		return slice
	}
	fragment.ImportSource = ""
	return e.selectionPlainText(r, fragment, slice)
}
func (e *Editor) insertParagraphAfterLeaf(leaf document.Leaf) {
	if leaf.Parent == nil {
		return
	}
	e.Engine.Edit(func() {
		next := document.NewBlock("paragraph", "")
		next.Indent = leaf.Block.Indent
		*leaf.Parent = append((*leaf.Parent)[:leaf.Index+1], append([]*document.Block{next}, (*leaf.Parent)[leaf.Index+1:]...)...)
		e.Engine.FocusBlock(next.ID)
	})
	e.sync()
}

func (e *Editor) revealFoldedCodeForEdit(r *ui.TextInputRange) {
	unfoldAt := func(pos int) {
		if leaf := e.Engine.LeafAt(pos); e.isCodeFolded(leaf.Block) {
			if e.Engine.Reveal(leaf.Block.ID) {
				e.unfoldPending = true
				e.sync()
				e.ready = false
			}
		}
	}
	unfoldAt(e.Caret)
	if e.Anchor != e.Caret {
		unfoldAt(e.Anchor)
	}
	if r != nil {
		unfoldAt(r.Start)
		if r.End != r.Start {
			unfoldAt(r.End)
		}
	}
}

func (e *Editor) ReplaceText(r *ui.TextInputRange, text string) {
	if e.ReadOnly {
		if e.readOnlySpace && text == " " && r == nil {
			e.readOnlySpace = false
			return
		}
		e.readOnlySpace = false
		e.refused = true
		return
	}
	e.readOnlySpace = false
	e.sourcePreview = sourcePreview{}
	e.revealFoldedCodeForEdit(r)
	if !e.Composing() && r == nil && e.Anchor == e.Caret && text != "" {
		if leaf := e.Engine.LeafAt(e.Caret); isAtomicVisualBlock(leaf.Block) {
			e.insertParagraphAfterLeaf(leaf)
		}
	}
	e.editImageCaption()
	e.clearBlocks()
	if e.autoSpace {
		// Typed at the caret, or committed by an input method in place of
		// what it was composing.
		if m, composing := e.MarkedRange(); composing && (r == nil || *r == m) {
			text = e.spaced(text, m.Start)
		} else if r == nil && e.Anchor == e.Caret {
			text = e.spaced(text, e.Caret)
		}
	}
	if !e.skipNoteSectionCloser(r, text) && !e.pairInput(r, text) {
		e.Buffer.ReplaceText(r, text)
	}
	if strings.HasSuffix(text, ")") {
		e.compileTypedImage(e.Caret)
	}
	e.promoteNoteSection()
	e.reveal, e.vertical = true, false
	leaf := e.Engine.LeafAt(e.Caret)
	if e.isSlashDismissed(leaf.Block.ID) && (!strings.HasPrefix(leaf.Block.Text(), "/") || (text == "/" && leaf.Block.Text() == "/")) {
		e.clearSlashDismissed(leaf.Block.ID)
	}
	if text != "" {
		e.emitActivity(ActivityType)
	}
}
func (e *Editor) SetMarkedText(r *ui.TextInputRange, text string, selected ui.TextInputRange) {
	if e.ReadOnly {
		e.readOnlySpace = false
		e.refused = e.refused || text != ""
		return
	}
	e.readOnlySpace = false
	e.sourcePreview = sourcePreview{}
	e.revealFoldedCodeForEdit(r)
	if !e.Composing() && r == nil && e.Anchor == e.Caret && text != "" {
		if leaf := e.Engine.LeafAt(e.Caret); isAtomicVisualBlock(leaf.Block) {
			e.insertParagraphAfterLeaf(leaf)
		}
	}
	e.editImageCaption()
	// The IME edits the visible preedit range before it commits. Keep a
	// surrounding auto-pair at its new offsets during each replacement.
	trackPairs := len(e.pairs) > 0 && e.pairRevision == e.Revision()
	if trackPairs {
		if _, ok := e.pendingImagePair(); ok && !e.Composing() {
			// Capture the committed path before the IME displays its preedit.
			e.Committed()
		}
		target := e.Selection().Range
		if e.mark != nil {
			target = *e.mark
		}
		if r != nil {
			target = e.validRange(*r)
		}
		e.shiftPairs(target, document.Len(text))
	}
	e.Buffer.SetMarkedText(r, text, selected)
	if trackPairs && e.Composing() {
		e.pairRevision = e.Revision()
	}
	e.reveal = true
	if text != "" {
		e.emitActivity(ActivityType)
	}
}

func (e *Editor) emitActivity(kind InputActivity) {
	if e.onActivity != nil {
		e.onActivity(kind)
	}
}

func View(c *ui.Context, e *Editor, o Options) ui.Element {
	e.services = c.Services()
	if p, ok := e.pendingImagePair(); ok && (e.Caret <= p.start || e.Caret > p.end) {
		e.compileTypedImage(p.end + 1)
	}
	e.promoteIdleNoteSection(c)
	e.asyncPDF = o.AsyncPDF && !c.Instant()
	// Native window drags do not go through a split divider or the host's
	// panel animation. Detect them here, including in detached windows.
	if e.windowResize.active(c) {
		e.windowResize.pending = true
		o.Resizing = true
	}
	e.noAutoPair, e.autoSpace, e.copyPlainText, e.codeNoWrap = o.NoAutoPair, o.AutoSpace, o.CopyPlainText, o.CodeNoWrap
	e.codeMaxHeight, e.imageMaxHeight = o.CodeMaxHeight, o.ImageMaxHeight
	if e.ReadOnly {
		o.Attach = nil
		o.DropFiles = nil
		o.PasteImage = nil
		o.ReplaceImage = nil
		o.ReplaceInlineImage = nil
		o.PickCover = nil
		o.CropImage = nil
		o.TransformImage = nil
		o.CanOverwriteImage = nil
		o.DownloadImageLocal = nil
		o.UploadImageToHost = nil
		o.CanTrashImage = nil
		o.TrashImageFile = nil
	}
	e.page = pageOf(o.Page, o.Theme)
	e.attach = o.Attach
	e.cropImage = o.CropImage
	e.canOverwriteImage = o.CanOverwriteImage
	e.probeImage = o.ProbeImage
	e.loadRawImage = o.LoadRawImage
	e.dropFiles, e.pasteImage = o.DropFiles, o.PasteImage
	e.typewriter, e.dim, e.bindings = o.Typewriter, o.Dim, o.Bindings
	e.onCustomizeToolbar = o.OnCustomizeToolbar
	e.onZoom = o.OnZoom
	e.onActivity = o.OnActivity
	if !e.openReveal.checked {
		e.openReveal = openReveal{checked: true, pending: o.DrawAnnotations && hasAnnotations(e.Doc.Blocks)}
	}
	e.openWiki, e.openTag, e.openLink = o.OpenWiki, o.OpenTag, o.OpenLink
	e.directLinks, e.disableFind, e.hideReadOnlyNotice, e.hideFrontmatter = o.DirectLinks, o.DisableFind, o.HideReadOnlyNotice, o.HideFrontmatter
	e.touchMode = o.TouchMode
	if e.ReadOnly {
		e.touchEditing = false
	}
	_, _, safeBottom, _ := c.SafeArea()
	if e.touchMode && e.touchEditing && e.prevSafeBottom-safeBottom > 120 {
		e.ExitTouchEdit()
	} else if e.touchMode && e.touchEditing && safeBottom-e.prevSafeBottom > 80 {
		e.reveal = true
	}
	e.prevSafeBottom = safeBottom
	e.readOnlyNotice = o.ReadOnlyNotice
	e.loadWhiteboard = o.LoadWhiteboard
	e.createWhiteboard = o.CreateWhiteboard
	e.saveWhiteboard = o.SaveWhiteboard
	e.openWhiteboard = o.OpenWhiteboard
	e.saveBlockAsWhiteboard = o.SaveBlockAsWhiteboard
	e.boardWikiSuggest = o.BoardWikiSuggest
	e.openWikiSplit = o.OpenWikiSplit
	e.loadPDF = o.LoadPDF
	e.loadNoteSection, e.openNoteSection = o.LoadNoteSection, o.OpenNoteSection
	e.openPDF = o.OpenPDF
	e.attachPDF = o.AttachPDF
	e.loadBook = o.LoadBook
	e.openBook = o.OpenBook
	e.openBookInBrowser = o.OpenBookInBrowser
	e.loadBookExternalImg = o.LoadBookExternalImg
	e.htmlWebView = o.HTMLWebView
	e.attachHTML = o.AttachHTML
	e.attachEPUB = o.AttachEPUB
	e.loadDatabase = o.LoadDatabase
	e.openDatabase = o.OpenDatabase
	e.listDatabases = o.ListDatabases
	e.createDatabase = o.CreateDatabase
	e.databaseSnapshot = o.DatabaseSnapshot
	e.header.pickCover = o.PickCover
	e.bookmarks.marks, e.bookmarks.toggle, e.bookmarks.label, e.bookmarks.key = o.Bookmarks, o.ToggleBookmark, o.LabelBookmark, o.BookmarkKey
	e.reserved = o.Reserved
	e.sync()
	if e.imageCaptionID != "" && e.Engine.LeafAt(e.Caret).Block.ID != e.imageCaptionID {
		e.imageCaptionID, e.ready = "", false
	}
	if !e.disableFind {
		e.findShortcuts(c)
	}
	e.revealCaret()
	e.watchSourcePreview()
	e.watchMath()
	e.watchMermaid()
	e.watchInline()
	pane := ui.Column(c).Grow(1).MinHeight(0).MinWidth(0)
	// The outline, open, takes room beside the page: the page slides over
	// as it opens, keeping offscreen shaping while it moves.
	paneWidth := o.Width
	reserve := e.outlineReserve(c, o)
	leftReserve, rightReserve := reserve, float32(0)
	if e.outlineState.right {
		leftReserve, rightReserve = 0, reserve
	}
	if reserve > 0 {
		o.Width -= reserve
	}
	if reserve != e.outlineState.target || e.outlineState.resizing {
		o.Resizing = true
	}
	// The minimap takes room right of the page, after the outline: the
	// outline keeps its priority and the strip hides when the page left
	// between them is too narrow.
	minimapRoom := e.minimapReserve(o)
	if minimapRoom > 0 {
		o.Width -= minimapRoom
	}
	e.reduceMotion = c.Preferences().ReduceMotion
	if e.viewport <= 0 {
		_, e.viewport = c.Size()
	}
	e.layoutForView(c, o)
	e.updateMotion(c.Now(), o)
	e.pruneBlocks()
	e.announceBlocks(c)
	e.watchSlash()
	e.watchWiki(o.WikiSuggest, o.WikiHeadingSuggest)
	e.watchComplete(c.Now(), o.EmojiSuggest, o.WikiSuggest)
	var surface ui.Element
	var inlineBoard, inlinePDF, inlineBook string
	pane.Children(func() {
		if e.viewport > 0 {
			height := e.scrollContentHeight(o.Footer != nil)
			e.outlineState.scrollMax = max(0, max(height, e.viewport)-e.viewport)
		}
		e.stepJump(c)
		e.stepScrollGlide(c)
		if e.revealAt != nil && e.viewport > 0 {
			e.revealCodeOffsetV(e.revealAt.Start)
			// A find match scrolls to a third of the way down the page.
			if r, _, ok := e.BoundsForRange(*e.revealAt); ok && (r.Y < e.Scroll.Y+20 || r.Y+r.H > e.Scroll.Y+e.viewport-32) {
				e.glideScrollTo(c, max(0, r.Y-e.viewport/3), 0.055)
			}
			e.revealAt = nil
		} else if e.revealAt != nil {
			c.After(0)
		}
		if e.reveal && e.viewport > 0 {
			e.revealCodeCaret()
			e.revealCodeOffsetV(e.Caret)
		}
		if e.reveal && e.viewport > 0 && e.typewriter {
			// The caret's line stays in the middle of the page.
			if r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: e.Caret, End: e.Caret}); ok {
				e.glideScrollTo(c, max(0, r.Y+r.H/2-e.viewport/2), 0.050)
			}
			e.reveal = false
		}
		if e.reveal && e.viewport > 0 {
			r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: e.Caret, End: e.Caret})
			if ok {
				if r.Y < e.Scroll.Y+20 {
					e.glideScrollTo(c, max(0, r.Y-20), 0.042)
				} else if r.Y+r.H > e.Scroll.Y+e.viewport-32 {
					e.glideScrollTo(c, max(0, r.Y+r.H-e.viewport+32), 0.042)
				}
			}
			e.reveal = false
		}
		scroll := ui.Scroll(c.Key("page-scroll")).Grow(1).MinHeight(0)
		if rightReserve > 0 {
			scroll.MarginEnd(rightReserve)
		}
		if minimapRoom > 0 {
			// The minimap is the vertical indicator; its own thumb replaces
			// the native bar at the right edge.
			scroll.ScrollbarAxes(true, false)
		}
		// Bounds are the last frame's: none yet in the first frame of a new
		// document, where the window's height stands in, or painting would
		// cull every row as out of view and nothing would draw until
		// another frame came.
		// The box as laid out, before transforms: a scaled thumbnail shows all
		// its rows.
		prevViewport := e.viewport
		e.viewport = scroll.LayoutBounds().H
		if e.viewport <= 0 {
			_, e.viewport = c.Size()
		}
		if e.viewport != prevViewport && e.viewport > 0 {
			if e.touchMode && e.touchEditing && prevViewport > 0 && prevViewport-e.viewport > 80 {
				e.reveal = true
			}
			height := e.scrollContentHeight(o.Footer != nil)
			e.outlineState.scrollMax = max(0, max(height, e.viewport)-e.viewport)
			if e.shouldVirtualize() {
				c.After(0)
			}
		}
		e.scrollBounds = scroll.Bounds()
		e.surfaceReserve = leftReserve
		e.stepSelectionDrag(c, scroll, leftReserve)
		scroll.TrackScroll(&e.Scroll)
		e.syncViewportImages(c, o)
		scroll.Children(func() {
			height := e.scrollContentHeight(o.Footer != nil)
			// The surface and what is placed over it scroll together in one
			// box: placed elements stay where the scroll's content was laid
			// out, not where it scrolled to.
			e.outlineState.scrollMax = max(0, max(height, e.viewport)-e.viewport)
			e.revealPending(c)
			content := ui.Box(c.Key("page-content")).Width(o.Width).Height(max(height, e.viewport)).Shrink(0).MarginStart(leftReserve)
			content.Children(func() {
				surface = ui.Box(c.Key("writing-surface")).Width(o.Width).Height(max(height, e.viewport)).Shrink(0).
					Label(i18n.T("文档")).FocusRing(false)
				if e.touchMode {
					if surface.Clicked() {
						e.commitTouchTap(c, o.OpenLink)
					} else if e.touchTapReleased {
						e.resetTouchTap()
					}
					if e.touchMode && surface.LongPressed() {
						e.resetTouchTap()
						if e.pointer.Y <= e.contentEnd+40 {
							if at, ok := e.IndexForPoint(e.pointer); ok {
								e.selectTouchWord(at)
							}
						}
					}
				}
				if e.acceptsTextInput() {
					surface.HandleTextInput(e).Role(ui.RoleTextField)
				} else {
					surface.Role(ui.RoleGroup)
				}
				accessTextValue(surface.Access, e.accessText)
				if e.RequestFocus {
					e.blurStage = blurIdle
					if e.boardModalID != "" {
						e.boardModalFocusPending = true
					} else if e.boardEditing != "" {
						e.boardFocusPending = true
					} else if e.pdfModalID != "" {
						e.pdfModalFocusPending = true
					} else if e.pdfBrowsing != "" {
						e.pdfFocusPending = true
					} else if e.bookModalID != "" {
						e.bookModalFocusPending = true
					} else if e.bookBrowsing != "" {
						e.bookFocusPending = true
					} else if e.acceptsTextInput() {
						surface.Focus(ui.FocusOptions{PreventScroll: true})
						e.lastInput = c.Now()
					}
					e.RequestFocus = false
				}
				switch e.blurStage {
				case blurHold:
					if surface.Focused() {
						// Hold focus on a 0x0 non-text sink for one frame so any
						// dismissed overlay (selection bar, slash menu, etc.) prunes
						// without restoreFocus snapping focus back to the surface.
						ui.Box(c.Key("blur-sink")).Absolute().Size(0, 0).Opacity(0).PassThrough().
							FocusRing(false).AccessHidden(true).Focus(ui.FocusOptions{PreventScroll: true})
						e.blurStage = blurClear
						c.After(0)
					} else {
						e.blurStage = blurIdle
					}
				case blurClear:
					ui.Box(c.Key("blur-sink")).Hidden(true)
					e.blurStage = blurIdle
				}
				wasFocused := e.focused
				if e.blocks.marqueeArm && !e.blocks.marquee {
					e.focused = e.focused && surface.Focused()
				} else {
					e.focused = surface.Focused()
				}
				if e.touchEditing && wasFocused && !e.focused && !e.selMenuOpen() && !e.slashOpen && !e.menuOpen && !e.linkOpen && !e.ctxMenuOpen && !e.annotatePanel && e.inlineEditing == "" && !e.find.open {
					e.touchEditing = false
				}
				// Layout used the old focus. Rebuild if a source panel should change.
				if wasFocused != e.focused && (e.activeDisplayMath() != e.mathEditing || e.activeMermaid() != e.mermaidEditing) {
					c.After(0)
				}
				var px, py float32
				var geomInside, inside bool
				if !e.touchMode {
					px, py, geomInside = surface.PointerPosition()
					inside = geomInside && content.Hovered()
					e.pointer, e.pointerInside = ui.Point{X: px, Y: py}, inside
				} else {
					e.pointerInside = false
				}
				e.fileOver = -1
				e.fileDragInside = false
				if o.DropFiles != nil {
					// A file drag keeps the pointer's position up to date, so
					// the frame after the drop still has where it landed.
					at, line := e.fileDropAt(py)
					if surface.FileDragOver() {
						e.fileOver = line
						e.fileDragInside = geomInside
					}
					if files := surface.DroppedFiles(); len(files) > 0 {
						o.DropFiles(files, at)
					}
				}
				hoveredDirectLink := false
				if inside {
					if e.ReadOnly && e.directLinks {
						if span, ok := e.linkAtPoint(px, py, false); ok && safeLinkURL(span.url) {
							hoveredDirectLink = true
						}
					} else if obj, _, ok := e.inlineImageAtPoint(px, py); ok && safeLinkURL(obj.imageLink) {
						hoveredDirectLink = true
					}
				}
				_, hoveredEndParagraph := e.hoveredEndParagraph()
				_, hoveredFold := e.foldControlAt(px, py)
				hoveredToggle := hoveredFold || e.hoveredToggleSummary(px, py)
				switch {
				case e.dragging:
					// Keep the text cursor while dragging a text selection across margins.
				case e.resizing != nil || e.hoveredResizer() != nil:
					surface.Cursor(ui.CursorResizeEW)
				case e.dragID != "" || e.tableDrag.holding || e.tableColDrag.holding || e.blocks.marquee || e.codeBarDrag != "" || e.codeVBarDrag != "":
					surface.Cursor(ui.CursorDefault)
				case hoveredDirectLink || hoveredToggle:
					surface.Cursor(ui.CursorPointer)
				case !e.ReadOnly && e.hoveredNumberedMarker() != nil:
					surface.Cursor(ui.CursorPointer)
				case hoveredEndParagraph:
					surface.Cursor(ui.CursorPointer)
				case inside && !e.inInlineMathPopover(px, py):
					if cur, ok := e.codeCardCursor(px, py); ok {
						surface.Cursor(cur)
					} else if e.inSideMargin(px, py) {
						surface.Cursor(ui.CursorDefault)
					}
				}
				e.hoverID = ""
				e.boardHoverID = ""
				if inside {
					if i := sort.Search(len(e.handles), func(i int) bool { return e.indexedHandle(i).top > py+4 }) - 1; i >= 0 {
						e.hoverID = e.indexedHandle(i).id
					}
				}
				services := c.Services()
				surface.HandleInput(func(ev ui.InputEvent) bool {
					return e.input(ev, services.ReadClipboard, services.WriteClipboard, o.OpenLink)
				})
				e.bodyContextMenu(c, surface, o, services.ReadClipboard, services.WriteClipboard)
				caret := !e.ReadOnly && e.focused && (c.Now().Sub(e.lastInput) < time.Second || c.Now().UnixMilli()/530%2 == 0)
				if e.focused {
					c.After(530 * time.Millisecond)
				}
				e.reduceMotion = c.Preferences().ReduceMotion
				surface.Draw(func(p *ui.Painter, r ui.Rect) { e.paint(p, r, o.Theme, caret) })
				// Beside the surface, not in it: the surface takes the
				// pointer's presses before anything inside it.
				if !e.ReadOnly {
					e.starter(c)
					e.headerControls(c)
				}
				e.frontmatterControls(c)
				e.imageControls(c, o)
				inlineBoard = e.boardControls(c, o)
				inlinePDF = e.pdfControls(c, o)
				inlineBook = e.bookControls(c, o)
				e.noteSectionControls(c, o)
				e.databaseControls(c, o)
				e.bookmarkMarks(c)
				e.touchSelectionHandles(c)
				if o.Footer != nil {
					footer := ui.Column(c.Key("page-footer")).Absolute().Left(e.padding).Top(e.footerTop()).Width(e.bodyWidth())
					footer.Children(func() { o.Footer(c) })
					if h := footer.LayoutBounds().H; h != e.footerH {
						e.footerH = h
						c.After(0)
					}
				}
			})
		})
		e.minimapView(c, pane, o.Theme, rightReserve)
		e.outlineView(c, pane, reserve, paneWidth)
		if !e.disableFind {
			e.findBox(c)
		}
		if o.ShowWordBadge {
			e.wordCornerBadge(c, rightReserve+minimapRoom)
		}
	})
	if !e.ReadOnly {
		e.popups(c, surface)
		e.wikiMenu(c, surface)
		e.completeMenu(c, surface)
		e.headerPopups(c, surface)
		e.databasePickerControl(c, surface, o)
	} else if e.touchMode {
		e.selectionBar(c, surface)
	}
	e.imagePreview(c)
	e.mermaidPreview(c)
	e.cropView(c)
	e.wikiPreview(c, surface, o.PreviewWiki)
	// Never mount a fullscreen modal in the same build pass where the inline
	// viewer for the same block already rendered (and bound shared ScrollState
	// handles); clicking "全屏阅读" / "放大画布" consumes the click so MyGo runs
	// the next pass immediately with the inline viewer unmounted.
	if e.boardModalID != "" && e.boardModalID == inlineBoard {
		c.After(0)
	} else {
		e.boardModalView(c, o)
	}
	if e.pdfModalID != "" && e.pdfModalID == inlinePDF {
		c.After(0)
	} else {
		e.pdfModalView(c, o)
	}
	if e.bookModalID != "" && e.bookModalID == inlineBook {
		c.After(0)
	} else {
		e.bookModalView(c, o)
	}
	return pane
}

// footerTop is where the host's footer goes: below the last block, and
// the starter when it shows.
func (e *Editor) footerTop() float32 {
	top := e.contentEnd + 40
	if e.laidBlank {
		top += starterRoom
	}
	return top
}

// surfaceBounds returns the writing surface's window-space bounds adjusted for
// the current frame's Scroll.Y and outline reserve, avoiding a one-frame lag
// when popovers open or reposition on the same frame the editor scrolls.
func (e *Editor) surfaceBounds(surface ui.Element) ui.Rect {
	b := surface.Bounds()
	if e.scrollBounds.H > 0 {
		sy := min(max(0, e.Scroll.Y), e.outlineState.scrollMax)
		b.X = e.scrollBounds.X + e.surfaceReserve
		b.Y = e.scrollBounds.Y - sy
		if b.W == 0 {
			b.W = e.width
		}
	}
	return b
}

func clampPageZoom(z float32) float32 {
	if math.IsNaN(float64(z)) || math.IsInf(float64(z), 0) || z <= 0 {
		return 1
	}
	if z < 0.5 {
		return 0.5
	}
	if z > 2.0 {
		return 2.0
	}
	return float32(math.Round(float64(z)*100)) / 100
}

func (e *Editor) zoomFactor() float32 {
	if e.printing && !e.noteSectionChild || e.mapTablePreview || e.pageZoom <= 0 {
		return 1
	}
	return clampPageZoom(e.pageZoom)
}

// HasZoomModal reports whether an overlay or active embedded surface with its
// own zoom controls (image lightbox, Mermaid viewer, or interactive embedded
// PDF/book/whiteboard) is open.
func (e *Editor) HasZoomModal() bool {
	return e.imageViewer.open || e.mermaidViewer.open ||
		e.boardModalID != "" || e.pdfModalID != "" || e.bookModalID != "" ||
		e.boardEditing != "" || e.pdfBrowsing != ""
}

// HasFullscreenModal reports whether an editor-owned full-window modal or
// lightbox (image viewer, image cropper, Mermaid preview, or fullscreen
// embedded whiteboard/PDF/book modal) covers the window chrome.
func (e *Editor) HasFullscreenModal() bool {
	return e.imageViewer.open || e.mermaidViewer.open ||
		(e.cropper.open && e.cropper.bitmap != nil) ||
		e.boardModalID != "" || e.pdfModalID != "" || e.bookModalID != ""
}

func (e *Editor) layout(o Options) {
	if o.Theme != nil {
		e.page = pageOf(o.Page, o.Theme)
	}
	e.collectNotes()
	if o.LoadImage != nil {
		e.loadImage = o.LoadImage
	}
	e.probeImage = o.ProbeImage
	e.loadRawImage = o.LoadRawImage
	e.readingSize, e.readingLine, e.fontFamily = o.FontSize, o.LineHeight, o.FontFamily
	e.pageZoom = clampPageZoom(o.Zoom)
	z := e.zoomFactor()
	defer func() { e.laidInline = e.inlineEditing }()
	pageKey := layoutPageKey{
		has:            true,
		page:           e.page,
		fontSize:       o.FontSize,
		lineHeight:     o.LineHeight,
		fontFamily:     o.FontFamily,
		column:         o.Column,
		zoom:           z,
		fullWidth:      o.FullWidth,
		noteKey:        e.noteKey(),
		codeNoWrap:     e.codeNoWrap,
		codeMaxHeight:  o.CodeMaxHeight,
		imageMaxHeight: o.ImageMaxHeight,
		compactMargins: o.CompactMargins,
	}
	finishResize := e.resizePending && (!o.Resizing || e.resizeBatch)
	refreshResize := e.resizePending && e.resizeScroll != e.Scroll.Y
	zoomChanged := e.laidPage.has && e.laidPage.zoom != pageKey.zoom
	anchor := resizeAnchor{}
	if e.resizePending || o.Resizing || zoomChanged {
		anchor = e.resizeAnchor()
	}
	pageSame := sameLayoutPageKey(e.laidPage, pageKey)
	findKey := ""
	if e.find.open {
		findKey = e.find.query
	}
	embedStale := e.noteSectionsStale()
	if e.loadWhiteboard != nil && len(e.embedBoards) > 0 {
		for url, cached := range e.embedBoards {
			if _, rev, err := e.loadWhiteboard(url); err == nil && rev != cached.rev {
				embedStale = true
				break
			}
		}
	}
	if !embedStale && e.loadPDF != nil && len(e.embedPDFs) > 0 {
		for url, cached := range e.embedPDFs {
			if _, rev, err := e.loadPDF(url); err == nil && rev != cached.rev {
				embedStale = true
				break
			}
		}
	}
	if !embedStale && e.loadBook != nil && len(e.embedBooks) > 0 {
		for url, cached := range e.embedBooks {
			if _, rev, err := e.loadBook(url); err == nil && rev != cached.rev {
				embedStale = true
				break
			}
		}
	}
	fmKey := e.frontmatterLayoutState(o)
	same := !finishResize && !refreshResize && !embedStale && e.ready && e.width == o.Width && e.cacheTheme == *o.Theme && pageSame && e.laidFM == fmKey && e.laidMath == e.mathEditing && e.laidMermaid == e.mermaidEditing && e.laidBoard == e.boardEditing && e.laidModalBoard == e.boardModalID && e.laidPDF == e.pdfBrowsing && e.laidModalPDF == e.pdfModalID && e.laidBook == e.bookBrowsing && e.laidModalBook == e.bookModalID && e.laidFindKey == findKey && e.laidInline == e.inlineEditing
	if same && e.cacheRevision == e.Revision() {
		return
	}
	if same && e.relayoutText(o) {
		e.cacheRevision = e.Revision()
		return
	}
	if e.cacheTheme != *o.Theme || !pageSame {
		clear(e.cache)
		clear(e.heightHints)
		clear(e.mathGlyphs)
		clear(e.maths)
		clear(e.tableWidths)
		clear(e.mermaidLayouts)
		clear(e.mermaids)
		clear(e.boardScenes)
		clear(e.codeLex)
		clear(e.spaceWidths)
		pageKey.page = clonePage(e.page)
	} else {
		pageKey.page = e.laidPage.page
	}
	wasReady := e.ready
	if !e.ready {
		e.Engine.InvalidateIndex()
	}
	inputs := &e.layoutInputs
	inputs.refresh(e.Doc, e.Revision(), e.ready)
	e.resizePending = false
	e.resizeScroll = e.Scroll.Y
	e.ready, e.width, e.cacheRevision, e.cacheTheme, e.laidPage = true, o.Width, e.Revision(), *o.Theme, pageKey
	e.laidFM = fmKey
	e.laidMath = e.mathEditing
	e.laidMermaid = e.mermaidEditing
	e.laidBoard = e.boardEditing
	e.laidModalBoard = e.boardModalID
	e.laidPDF = e.pdfBrowsing
	e.laidModalPDF = e.pdfModalID
	e.laidBook = e.bookBrowsing
	e.laidModalBook = e.bookModalID
	e.laidFindKey = findKey
	// The text column is 820 wide unless the reader picked another,
	// or FullWidth spans the viewport keeping only the side gutters.
	// Zooming in grows the column proportionally up to the viewport width
	// so enlarged headings, tables and code remain spacious without overflowing.
	e.column = columnWidth(o.Column)
	if !o.FullWidth && z > 1 {
		e.column *= z
	}
	var centerPad float32
	if o.FullWidth {
		e.column = max(80, o.Width)
		centerPad = 0
	} else {
		centerPad = (o.Width - e.column) / 2
	}
	if e.noteSectionChild {
		e.padding = 16
		e.rightPadding = 16
	} else if e.printing {
		e.padding = max(46, centerPad)
		e.rightPadding = e.padding
	} else if o.CompactMargins {
		e.padding = max(24, centerPad)
		e.rightPadding = max(24, centerPad)
	} else {
		e.padding = max(80, centerPad)
		minRight := min(float32(46), max(24, o.Width*0.12))
		e.rightPadding = max(minRight, centerPad)
	}
	width := e.bodyWidth()
	clear(e.rows)
	clear(e.decorations)
	clear(e.handles)
	clear(e.resizers)
	e.rows = e.rows[:0]
	e.decorations = e.decorations[:0]
	e.handles = e.handles[:0]
	e.resizers = e.resizers[:0]
	hidden, foldable := inputs.hidden, inputs.foldable
	wantLazyY := e.shouldVirtualize()
	if cap(e.rows) == 0 && wantLazyY && len(hidden) == 0 {
		// Lazy shaping still records geometry for offscreen leaves. Allocate
		// that space once instead of copying increasingly large row slices.
		e.rows = make([]row, 0, e.Engine.LeafCount())
	}
	reindexed := !wasReady
	leafOf := func(id string) document.Leaf {
		if l, ok := e.Engine.LeafByID(id); ok {
			return l
		}
		if !reindexed {
			reindexed = true
			e.Engine.InvalidateIndex()
			if l, ok := e.Engine.LeafByID(id); ok {
				return l
			}
		}
		return document.Leaf{}
	}
	blockLayout := e.blockLayouter(o, leafOf, hidden, false)
	y := e.layoutHeader(o)
	anchorPlaced := false
	e.outline = e.outline[:0]
	e.foldButtons = e.foldButtons[:0]
	e.handleEnds = e.handleEnds[:0]
	for i, b := range e.Doc.Blocks {
		if hidden[b.ID] != "" {
			continue
		}
		if e.printing && b.Kind == "raw" && isHTMLCommentBlock(b.Text()) {
			continue
		}
		start := len(e.rows)
		if b.ID == anchor.id && len(b.Children) == 0 {
			// Place a top-level reading anchor before shaping the viewport.
			// Otherwise a large width change first shapes around the old
			// absolute offset and needs another whole layout after restoring it.
			e.Scroll.Y = max(0, y+anchor.offset)
			anchorPlaced = true
		}
		bx, bw := e.padding, width
		if b.Kind == "table" {
			bx, bw = e.tableSpan(b, o.Width, width)
		}
		h := blockLayout(b, bx, y, bw)
		if b.ID == anchor.id && anchorPlaced {
			e.Scroll.Y = max(0, y+min(anchor.offset, max(0, h-1)))
		}
		// The handle sits beside the block's first line.
		hy := y + 2
		if start < len(e.rows) {
			hy = e.blockHandleY(y, e.rows[start])
		}
		hx := e.padding - 30
		if b.Kind == "table" {
			// A table's handle sits left of its column bar, clear of the
			// row bar.
			hx, hy = bx-48, y+22-21
		}
		if foldable[b.ID] && b.Kind != "code" {
			// The fold triangle sits just left of the block, 20
			// left of the text; the handle further out.
			fx := e.padding - 22
			tri := float32(16)
			if isList(b.Kind) {
				fx += float32(b.Indent) * 24 * z
			}
			if b.Kind == "toggle" {
				// A toggle's triangle is its marker, always shown.
				fx = e.padding + float32(b.Indent)*20*z - z
				tri = 16 * z
			}
			e.foldButtons = append(e.foldButtons, foldButton{id: b.ID, rect: ui.Rect{X: fx, Y: hy + 12 - tri/2, W: tri, H: tri}, folded: b.Folded, always: b.Kind == "toggle"})
			if fx-hx < 26 {
				hx = fx - 28
			}
		}
		if b.Kind == "heading" && b.VisibleText() != "" {
			e.outline = append(e.outline, outlineItem{b.ID, b.VisibleText(), b.Level, y, 0})
		}
		e.handles = append(e.handles, blockHandle{
			id:    b.ID,
			index: i,
			rect:  ui.Rect{X: hx, Y: hy, W: 24, H: 24},
			top:   y,
		})
		if wantLazyY {
			e.handleEnds = append(e.handleEnds, blockSliceEnd{
				rowEnd:  len(e.rows),
				decEnd:  len(e.decorations),
				resEnd:  len(e.resizers),
				foldEnd: len(e.foldButtons),
				outEnd:  len(e.outline),
			})
		}
		y += h
	}
	if e.handleIDs == nil {
		e.handleIDs = make(map[string]int, len(e.handles))
	}
	clear(e.handleIDs)
	for i, h := range e.handles {
		e.handleIDs[h.id] = i
	}
	if e.decorationIDs == nil {
		e.decorationIDs = make(map[string]int, len(e.decorations))
	}
	clear(e.decorationIDs)
	for i, d := range e.decorations {
		e.decorationIDs[d.id] = i
	}
	if e.rowIDs == nil {
		e.rowIDs = make(map[string]int, len(e.rows))
	}
	clear(e.rowIDs)
	// Text-only relayout preserves row order and cannot add or remove embeds.
	e.noteSectionRows = e.noteSectionRows[:0]
	for i := range e.rows {
		r := &e.rows[i]
		if r.leaf.Block != nil {
			e.rowIDs[r.leaf.Block.ID] = i
		}
		if r.noteSection != nil {
			e.noteSectionRows = append(e.noteSectionRows, i)
		}
	}
	for id := range e.cache {
		if _, ok := e.rowIDs[id]; !ok {
			delete(e.cache, id)
		}
	}
	e.pruneNoteSections()
	if len(e.heightHints) > len(e.rows)+cacheTrimHysteresis {
		for id := range e.heightHints {
			if _, hasDec := e.decorationIDs[id]; !hasDec && !e.Engine.HasLeaf(id) {
				delete(e.heightHints, id)
			}
		}
	}
	e.hasLazyY = wantLazyY
	if e.hasLazyY {
		e.rowYOff.reset(len(e.rows))
		e.decYOff.reset(len(e.decorations))
		e.handleYOff.reset(len(e.handles))
		e.foldYOff.reset(len(e.foldButtons))
		e.resizerYOff.reset(len(e.resizers))
		e.outlineYOff.reset(len(e.outline))
	} else {
		e.rowYOff.reset(0)
		e.decYOff.reset(0)
		e.handleYOff.reset(0)
		e.foldYOff.reset(0)
		e.resizerYOff.reset(0)
		e.outlineYOff.reset(0)
	}
	e.rowSpace.reset(len(e.rows), func(i int) ui.Rect { return e.indexedRow(i).rect })
	e.decorationSpace.reset(len(e.decorations), func(i int) ui.Rect { return e.indexedDecoration(i).rect })
	e.restoreResizeAnchor(anchor)
	if anchorPlaced {
		e.resizeScroll = e.Scroll.Y
	}
	e.contentEnd = y
	e.height = y + pageBottom
	e.laidBlank = e.Blank()
	if e.laidBlank {
		e.height += starterRoom
	}
}

// blockHandleY returns the vertical position of a top-level block's 24x24
// margin handle, aligning with the picture top for images (or vertically
// centered when shorter than 24 DIP) and with the first line otherwise.
func (e *Editor) blockHandleY(y float32, r row) float32 {
	if r.codeFolded {
		return y + codeHeaderHeight(e.zoomFactor())/2 - 12
	}
	if r.picture != nil {
		if r.picture.bounds.H < 24 {
			return r.picture.bounds.Y + r.picture.bounds.H/2 - 12
		}
		return r.picture.bounds.Y
	}
	if r.layout != nil {
		c := r.layout.Caret(0)
		return r.y + c.Y + max(c.H, 20)/2 - 12
	}
	return y + 2
}

func (e *Editor) layoutOptions() Options {
	return Options{
		Theme:           &e.cacheTheme,
		Page:            e.page,
		Width:           e.width,
		FontSize:        e.readingSize,
		LineHeight:      e.readingLine,
		Zoom:            e.pageZoom,
		FontFamily:      e.fontFamily,
		Column:          e.laidPage.column,
		FullWidth:       e.laidPage.fullWidth,
		CodeNoWrap:      e.codeNoWrap,
		CodeMaxHeight:   e.codeMaxHeight,
		ImageMaxHeight:  e.imageMaxHeight,
		LoadImage:       e.loadImage,
		ProbeImage:      e.probeImage,
		LoadRawImage:    e.loadRawImage,
		LoadWhiteboard:  e.loadWhiteboard,
		LoadNoteSection: e.loadNoteSection,
	}
}

func (e *Editor) blockLayouter(o Options, leafOf func(string) document.Leaf, hidden map[string]string, forceShape bool) func(*document.Block, float32, float32, float32) float32 {
	// counters numbers the items of numbered lists by indent; any other
	// block ends the list.
	var counters []int
	header := false
	// cellTop is where the table row being laid out starts. Cells are laid
	// out at y 0 and moved afterwards, so resize deferral needs the real
	// position to tell whether a cell is on screen.
	cellTop := float32(0)
	virtualize := !forceShape && e.shouldVirtualize()
	inColumns := false
	var winTop, winBottom float32
	var caretID, anchorID, revealID, caretOwner, anchorOwner, revealOwner string
	if virtualize {
		winTop, winBottom = e.virtualWindow()
		caretID, anchorID, revealID, caretOwner, anchorOwner, revealOwner = e.activeBlockOwners()
	}
	var blockLayout func(*document.Block, float32, float32, float32) float32
	blockLayout = func(b *document.Block, x, y, w float32) float32 {
		if e.printing && b.Kind == "raw" && isHTMLCommentBlock(b.Text()) {
			return 0
		}
		if b.Kind == "columns" {
			prev := inColumns
			inColumns = true
			h := e.layoutColumns(b, x, y, w, hidden, blockLayout)
			inColumns = prev
			return h
		}
		if b.Kind == "table" {
			tableActive := virtualize && (b.ID == e.dragID || b.ID == caretOwner || b.ID == anchorOwner || b.ID == revealOwner)
			counters = nil
			return e.layoutTable(b, x, y, w, virtualize && !tableActive && !inColumns, winTop, winBottom, leafOf, &cellTop, &header, blockLayout)
		}
		if b.Kind != "bullet" && b.Kind != "numbered" && b.Kind != "task" && b.Kind != "toggle" && b.Indent > 0 {
			indent := min(float32(b.Indent)*20, max(0, w-80))
			x += indent
			w -= indent
		}
		m := e.blockMetrics(b, w, header)
		font := m.font
		left, top, bottom, gap, shapeWidth := m.left, m.top, m.bottom, m.gap, m.shapeWidth
		var number int
		counters, number = document.AdvanceListCounters(b, counters)
		if b.Kind == "numbered" && e.mapListNumber > 0 {
			number = e.mapListNumber
		}
		leaf := leafOf(b.ID)
		if leaf.Block == nil {
			return 0
		}
		key := e.blockShapeKey(b, font, header)
		cached, ok := e.cache[b.ID]
		sameShape := ok && cached.key == key && slices.Equal(cached.runs, b.Runs)
		active := virtualize && (b.ID == caretID || b.ID == anchorID || b.ID == revealID || b.ID == e.dragID || b.ID == e.mathEditing || b.ID == e.mermaidEditing || strings.HasPrefix(e.inlineEditing, b.ID+":"))
		deferShape := virtualize && !active && leaf.Owner == b.ID && canDeferKind(b.Kind) && !(b.Kind == "code" && e.codeMaxHeight > 0) && !isDatabaseBlock(b)

		var laid *textLayout
		var h float32
		if sameShape {
			if cached.width == shapeWidth {
				cached.lastUsed = e.nextCacheClock()
				e.cache[b.ID] = cached
				laid = cached.layout
			} else if deferShape {
				_, oldHeight := cached.layout.Size()
				offscreen := y+top+oldHeight+bottom < winTop || y > winBottom
				if offscreen {
					if o.Resizing {
						e.resizePending = true
						laid = cached.layout
					} else {
						delete(e.cache, b.ID)
					}
				}
			} else {
				_, oldHeight := cached.layout.Size()
				if e.deferResizeShape(o, cellTop+y, oldHeight+top+bottom) {
					e.resizePending = true
					laid = cached.layout
				}
			}
		}
		if laid == nil && deferShape {
			estH := e.estimateBlockHeight(b, font, e.hintWidthFor(b, shapeWidth))
			total := top + max(estH, font.Size*font.LineHeight) + bottom
			if b.Kind == "math" || isMermaidBlock(b) || isWhiteboardBlock(b) || e.isCodeFolded(b) {
				total = estH
			}
			if y+total < winTop || y > winBottom {
				if ok {
					delete(e.cache, b.ID)
				}
				row := row{leafRevision: e.Revision(), leaf: leaf, rect: ui.Rect{X: x, Y: y, W: w, H: total}, x: x + left, y: y + top, number: number, size: font.Size, tableHeader: header}
				if b.Kind == "math" {
					row.mathHidden = true
				} else if isMermaidBlock(b) {
					row.mermaidHidden = true
				} else if e.isCodeFolded(b) {
					row.codeFolded = true
				}
				e.rows = append(e.rows, row)
				if b.Kind == "code" || b.Kind == "raw" || b.Kind == "math" || b.Kind == "quote" || b.Kind == "callout" || isWhiteboardEmbed(b) || isPDFEmbed(b) || isBookEmbed(b) {
					d := decoration{kind: b.Kind, id: b.ID, ownerID: leaf.Owner, rect: ui.Rect{X: x, Y: y, W: w, H: total - gap}}
					if isWhiteboardEmbed(b) {
						d.kind, d.id, d.boardEmbed, d.boardURL, d.boardEditing = "whiteboard-embed", b.ID, true, b.URL, row.boardEditing
					} else if isPDFEmbed(b) {
						d.kind, d.id, d.pdfEmbed, d.pdfURL, d.pdfBrowsing = "pdf-embed", b.ID, true, b.URL, row.pdfBrowsing
					} else if isBookEmbed(b) {
						d.kind, d.id, d.bookEmbed, d.bookURL, d.bookBrowsing = "book-embed", b.ID, true, b.URL, row.bookBrowsing
					} else if isWhiteboardBlock(b) {
						d.kind, d.label, d.id = "whiteboard", b.Language, b.ID
					} else if isMermaidBlock(b) {
						d.kind, d.label, d.id, d.mermaidHidden = "mermaid", b.Language, b.ID, true
					} else if b.Kind == "code" {
						e.populateCodeDecoration(&d, b, row)
					} else if isDatabaseBlock(b) {
						d.kind, d.id, d.dbEmbed = "database", b.ID, true
					} else if b.Kind == "raw" && isHTMLCommentBlock(b.Text()) {
						d.label = i18n.T("HTML 注释")
					}
					if b.Kind == "callout" {
						d.tone, d.id, d.label = b.Color, b.ID, b.Emoji
					}
					if b.Kind == "quote" && b.Background != "" {
						d.bg, d.inColumn = b.Background, leaf.Owner != "" && leaf.Owner != b.ID
					}
					e.decorations = append(e.decorations, d)
				} else if b.Background != "" && document.AllowsBlockBackground(b.Kind) {
					e.decorations = append(e.decorations, decoration{
						kind:     "block-bg",
						id:       b.ID,
						ownerID:  leaf.Owner,
						rect:     blockBackgroundRect(b, x, y, w, top, bottom, total, gap, e.zoomFactor()),
						bg:       b.Background,
						inColumn: leaf.Owner != "" && leaf.Owner != b.ID,
					})
				}
				return total
			}
		}
		if laid == nil {
			cached = e.shapeBlock(b, key, shapeWidth, o.Theme)
			e.cache[b.ID] = cached
			laid = cached.layout
		}
		_, h = laid.Size()
		h = max(h, font.Size*font.LineHeight)
		row := row{leafRevision: e.Revision(), leaf: leaf, layout: laid, rect: ui.Rect{X: x, Y: y, W: w}, x: x + left, y: y + top, number: number, size: font.Size, tableHeader: header}
		total := e.applyCodeCompact(&row, top, bottom, gap, h)
		if isNoteSectionEmbed(b) {
			total = e.layoutNoteSection(&row, o, gap)
		} else if isWhiteboardEmbed(b) {
			total = e.layoutWhiteboardEmbed(&row, o, gap)
		} else if isPDFEmbed(b) {
			total = e.layoutPDFEmbed(&row, o, gap)
		} else if isBookEmbed(b) {
			total = e.layoutBookEmbed(&row, o, gap)
		} else if isDatabaseBlock(b) {
			total = e.layoutDatabaseBlock(&row, o, gap)
		} else if b.Kind == "image" {
			total = e.layoutImage(&row, o)
		}
		if b.Kind == "rule" {
			total = 25 + gap
			row.rect.H = total
		}
		if b.Kind == "math" {
			total = e.mathRow(&row, h)
			row.rect.H = total
		}
		var mermaidWellOff float32
		if isMermaidBlock(b) {
			total, mermaidWellOff = e.mermaidRow(&row, h, gap)
			row.rect.H = total
		}
		if isWhiteboardBlock(b) {
			total = e.whiteboardRow(&row, o, gap)
		}
		if virtualize && leaf.Owner == b.ID && canDeferKind(b.Kind) {
			hintH := h
			if b.Kind == "math" || isMermaidBlock(b) || isWhiteboardBlock(b) {
				hintH = total
			}
			e.recordExactHeight(b.ID, e.hintWidthFor(b, shapeWidth), hintH, font, b.Runs)
		}
		e.rows = append(e.rows, row)
		if b.Kind == "code" || b.Kind == "raw" || b.Kind == "math" || b.Kind == "quote" || b.Kind == "callout" || b.Kind == "rule" || isWhiteboardEmbed(b) || isPDFEmbed(b) || isBookEmbed(b) {
			d := decoration{kind: b.Kind, id: b.ID, ownerID: leaf.Owner, rect: ui.Rect{X: x, Y: y, W: w, H: total - gap}}
			if isWhiteboardEmbed(b) {
				d.kind, d.id, d.boardEmbed, d.boardURL, d.boardEditing = "whiteboard-embed", b.ID, true, b.URL, row.boardEditing
				d.rect = row.boardRect
			} else if isPDFEmbed(b) {
				d.kind, d.id, d.pdfEmbed, d.pdfURL, d.pdfBrowsing = "pdf-embed", b.ID, true, b.URL, row.pdfBrowsing
				d.rect = row.pdfRect
			} else if isBookEmbed(b) {
				d.kind, d.id, d.bookEmbed, d.bookURL, d.bookBrowsing = "book-embed", b.ID, true, b.URL, row.bookBrowsing
				d.rect = row.bookRect
			} else if isWhiteboardBlock(b) {
				d.kind, d.label, d.id = "whiteboard", b.Language, b.ID
				d.boardEditing = row.boardEditing
				d.rect = row.boardRect
			} else if isMermaidBlock(b) {
				d.kind, d.label, d.id = "mermaid", b.Language, b.ID
				d.mermaidHidden, d.mermaidWellOff = row.mermaidHidden, mermaidWellOff
			} else if b.Kind == "code" {
				e.populateCodeDecoration(&d, b, row)
			} else if isDatabaseBlock(b) {
				d.kind, d.id, d.dbEmbed = "database", b.ID, true
				d.rect = row.dbRect
			} else if b.Kind == "raw" && isHTMLCommentBlock(b.Text()) {
				d.label = i18n.T("HTML 注释")
			}
			if b.Kind == "callout" {
				d.tone, d.id, d.label = b.Color, b.ID, b.Emoji
			}
			if b.Kind == "quote" && b.Background != "" {
				d.bg, d.inColumn = b.Background, leaf.Owner != "" && leaf.Owner != b.ID
			}
			e.decorations = append(e.decorations, d)
		} else if b.Background != "" && document.AllowsBlockBackground(b.Kind) {
			e.decorations = append(e.decorations, decoration{
				kind:     "block-bg",
				id:       b.ID,
				ownerID:  leaf.Owner,
				rect:     blockBackgroundRect(b, x, y, w, top, bottom, total, gap, e.zoomFactor()),
				bg:       b.Background,
				inColumn: leaf.Owner != "" && leaf.Owner != b.ID,
			})
		}
		return total
	}
	return blockLayout
}

// indexedRow resolves absolute text offsets only when a row is used. Geometry
// and shaping stay cached, so text edits need not rewrite every later row.
func (e *Editor) indexedRow(i int) *row {
	r := &e.rows[i]
	if e.hasLazyY {
		if off := e.rowYOff.query64(i); off != r.yApplied {
			dy := float32(off - r.yApplied)
			r.rect.Y += dy
			r.y += dy
			if f := r.picture; f != nil {
				f.bounds.Y += dy
				for k := range f.actions {
					f.actions[k].bounds.Y += dy
				}
			}
			if r.boardRect.W > 0 {
				r.boardRect.Y += dy
			}
			if r.pdfRect.W > 0 {
				r.pdfRect.Y += dy
			}
			if r.dbRect.W > 0 {
				r.dbRect.Y += dy
			}
			r.yApplied = off
		}
	}
	if r.leafRevision != e.Revision() {
		if r.leaf.Block != nil {
			if leaf, ok := e.Engine.LeafByID(r.leaf.Block.ID); ok {
				r.leaf = leaf
			}
		}
		r.leafRevision = e.Revision()
	}
	return r
}
func (e *Editor) rowIndexAt(at int) int {
	if len(e.rows) == 0 {
		return -1
	}
	leaf := e.Engine.LeafAt(at)
	if i, ok := e.rowIDs[leaf.Block.ID]; ok {
		return i
	}
	// A folded leaf has no row: retain the previous next-visible-row behavior.
	i := sort.Search(len(e.rows), func(i int) bool { return at <= e.indexedRow(i).leaf.End })
	return min(i, len(e.rows)-1)
}

func (e *Editor) rowAt(at int) *row {
	i := e.rowIndexAt(at)
	if i < 0 {
		return nil
	}
	return e.indexedRow(i)
}

func (e *Editor) BoundsForRange(r ui.TextInputRange) (ui.Rect, ui.TextInputRange, bool) {
	idx := e.rowIndexAt(r.Start)
	if idx < 0 {
		return ui.Rect{}, r, false
	}
	row := e.ensureRow(idx)
	local := max(0, min(r.Start-row.leaf.Start, row.leaf.End-row.leaf.Start))
	if row.picture != nil && !e.captionVisible(row.leaf.Block) {
		rect := row.picture.bounds
		rect.H = min(26, rect.H)
		return rect, ui.TextInputRange{Start: row.leaf.Start, End: row.leaf.Start}, true
	}
	if row.mermaidHidden && row.mermaid != nil {
		mw := row.mermaid.W * row.mermaidScale
		rect := ui.Rect{X: row.rect.X + (row.rect.W-mw)/2, Y: row.rect.Y + row.mermaidTop, W: 2, H: 20}
		return rect, ui.TextInputRange{Start: row.leaf.Start, End: row.leaf.Start}, true
	}
	if isWhiteboardBlock(row.leaf.Block) || row.boardEmbed {
		rect := ui.Rect{X: row.boardRect.X, Y: row.boardRect.Y, W: 2, H: 20}
		return rect, ui.TextInputRange{Start: row.leaf.Start, End: row.leaf.Start}, true
	}
	if row.dbEmbed {
		rect := ui.Rect{X: row.dbRect.X, Y: row.dbRect.Y, W: 2, H: 20}
		return rect, ui.TextInputRange{Start: row.leaf.Start, End: row.leaf.Start}, true
	}
	if row.codeFolded {
		z := e.zoomFactor()
		rect := ui.Rect{X: row.rect.X + 16*z, Y: row.rect.Y + codeHeaderHeight(z) + 6*z, W: 2, H: 20 * z}
		return rect, ui.TextInputRange{Start: row.leaf.Start + local, End: row.leaf.Start + local}, true
	}
	rect := row.layout.Caret(local)
	rect.X += row.x
	rect.Y += row.y
	rect.H = max(20, rect.H)
	if _, _, availW, _, scrollX, noWrap := e.codeScrollFor(*row); noWrap {
		rect.X = min(max(row.x, rect.X-scrollX), row.x+availW)
	}
	if _, _, viewH, _, scrollY, compact := e.codeVScrollFor(*row); compact {
		rect.Y = min(max(row.y, rect.Y-scrollY), row.y+max(0, viewH-rect.H))
	}
	return rect, ui.TextInputRange{Start: row.leaf.Start + local, End: row.leaf.Start + local}, true
}
func (e *Editor) IndexForPoint(point ui.Point) (int, bool) {
	if len(e.rows) == 0 {
		return 0, false
	}
	best := e.ensureRow(e.rowSpace.nearest(point))
	if (best.picture != nil && !e.captionVisible(best.leaf.Block)) || best.mermaidHidden || isWhiteboardBlock(best.leaf.Block) || best.boardEmbed || best.dbEmbed || best.codeFolded {
		return best.leaf.Start, true
	}
	px := point.X - best.x
	if _, _, _, _, scrollX, noWrap := e.codeScrollFor(*best); noWrap {
		px += scrollX
	}
	py := point.Y - best.y
	if _, _, _, _, scrollY, compact := e.codeVScrollFor(*best); compact {
		py += scrollY
	}
	return best.leaf.Start + best.layout.IndexAt(ui.Point{X: px, Y: py}), true
}

func (e *Editor) decorationOffset(d decoration) (dx, dy float32) {
	if e.printing || e.reduceMotion {
		return 0, 0
	}
	dy = e.ownerVisualDY(d.ownerID)
	if d.id != "" {
		if ind, ok := e.motion.indents[d.id]; ok {
			dx += ind.dx
		}
	}
	if d.kind == "cell" && d.ownerID != "" {
		dy += e.tableRowVisualDY(d.ownerID, d.rowIdx)
		if e.tableDrag.active && e.tableDrag.id == d.ownerID && e.tableDrag.from == d.rowIdx {
			dy += e.tableDrag.y - e.tableDrag.startY
		}
		dx += e.tableColVisualDX(d.ownerID, d.colIdx)
		if e.tableColDrag.active && e.tableColDrag.id == d.ownerID && e.tableColDrag.from == d.colIdx {
			dx += e.tableColDrag.x - e.tableColDrag.startX
		}
	}
	return dx, dy
}

func (e *Editor) scrollContentHeight(hasFooter bool) float32 {
	height := e.height
	if hasFooter {
		height = max(height, e.footerTop()+e.footerH+pageBottom)
	}
	if e.typewriter {
		// Room for the last line to come to the middle.
		height += e.viewport / 2
	}
	// The trailing space has no ink. Whole-DIP bounds keep full and
	// incremental layouts from clamping scroll at different float tails.
	return float32(math.Round(float64(height)))
}

func (e *Editor) paint(p *ui.Painter, bounds ui.Rect, t *ui.Theme, caret bool) {
	if !e.printing {
		e.stepMotion(p.Now())
	}
	offset := func(r ui.Rect) ui.Rect { r.X += bounds.X; r.Y += bounds.Y; return r }
	e.paintHeader(p, bounds)
	plan := e.currentDragPlan()
	if !e.printing {
		rowSlack := float32(40)
		if e.motion.moving || plan.active || e.tableDrag.active || e.tableColDrag.active {
			rowSlack = 200
		}
		e.ensureVisibleShaped(rowSlack, t)
	}
	if plan.active && !e.printing {
		slot := ui.Rect{
			X: bounds.X + e.padding,
			Y: bounds.Y + plan.slotY,
			W: max(48, e.bodyWidth()),
			H: max(24, plan.slotH-8),
		}
		p.Fill(slot, t.Accent.Alpha(0.055), 8)
		p.StrokeDashed(slot, t.Accent.Alpha(0.65), 8, 1.25)
	}
	decSlack := max(float32(8), 4*e.zoomFactor())
	if e.motion.moving || plan.active || e.tableDrag.active || e.tableColDrag.active {
		decSlack = 160
	}
	cellSelTable, cellSelRange, hasCellSel := e.cellRange()
	paintDecorationPass := func(draggedOnly bool) {
		for i := range e.visibleDecorations(decSlack) {
			d := *e.indexedDecoration(i)
			if d.rect.Y+d.rect.H < e.Scroll.Y-decSlack || d.rect.Y > e.Scroll.Y+e.viewport+decSlack {
				continue
			}
			if plan.active && e.isDraggedOwner(d.ownerID, plan) != draggedOnly {
				continue
			}
			ddx, ddy := e.decorationOffset(d)
			r := d.rect
			r.X += bounds.X + ddx
			r.Y += bounds.Y + ddy
			switch d.kind {
			case "column":
				if !e.printing {
					e.paintColumn(p, r, d)
				}
			case "code":
				e.paintCodeCardDecoration(p, bounds, d, ddx, ddy)
			case "raw":
				pg := e.page
				p.Fill(r, pg.CodeFill, 8)
				p.Stroke(r, pg.CodeBorder, 8, 1)
				if d.label != "" {
					lw, _ := p.MeasureText(0, ui.Span{Text: d.label, Font: "system-ui", Size: 11})
					p.Text(r.X+r.W-lw-14, r.Y+10, d.label, 11, pg.Caption)
				}
			case "mermaid":
				e.paintMermaidDecoration(p, bounds, d, ddx, ddy, t)
			case "math":
				if e.hasTexBlockFill() {
					if ri, ok := e.rowIDs[d.id]; ok {
						mr := e.indexedRow(ri)
						if mr.mathHidden && mr.math != nil {
							fill := e.page.TexBlockFill
							border := e.page.MathBorder
							if !e.reduceMotion && e.motion.foldFade != nil {
								if op, ok := e.motion.foldFade[d.ownerID]; ok && op < 1 {
									fill = fill.Alpha(float32(fill.A) / 255 * op)
									border = border.Alpha(float32(border.A) / 255 * op)
								}
							}
							frame := ui.Rect{X: r.X, Y: r.Y + mathMargin/2, W: r.W, H: max(0, mr.rect.H-mathMargin)}
							p.Fill(frame, fill, 8)
							p.Stroke(frame, border, 8, 1)
						}
					}
				}
			case "callout":
				look := e.page.Callouts[d.tone]
				if !e.printing && !e.reduceMotion && e.motion.callouts != nil {
					if cm, ok := e.motion.callouts[d.id]; ok {
						look = Callout{Fill: cm.fill, Border: cm.border, Icon: cm.icon}
					}
				}
				p.Fill(r, look.Fill, 8)
				p.Stroke(r, look.Border, 8, 1)
				icon := e.calloutIconBox(d)
				icon.X += bounds.X + ddx
				icon.Y += bounds.Y + ddy
				if d.id == e.colorID && e.colorOpen || e.hovered(e.calloutIconBox(d), 0) {
					p.Fill(icon, e.page.Hover, 4)
				}
				cz := e.zoomFactor()
				if d.label != "" {
					span := ui.Span{Text: d.label, Size: 18 * cz}
					w, h := p.MeasureText(0, span)
					p.RichText(icon.X+(icon.W-w)/2, icon.Y+(icon.H-h)/2, 0, span)
				} else {
					p.Icon(calloutIcon(d.tone), ui.Rect{X: icon.X + 3*cz, Y: icon.Y + 3*cz, W: 18 * cz, H: 18 * cz}, look.Icon)
				}
			case "block-bg":
				if fill, ok := e.page.CellFills[d.bg]; ok && fill.A > 0 {
					bgRect, rad := blockBackgroundPaintRect(r, e.zoomFactor(), d.inColumn)
					p.Fill(bgRect, fill, rad)
				}
			case "quote":
				if d.bg != "" {
					if fill, ok := e.page.CellFills[d.bg]; ok && fill.A > 0 {
						bgRect, rad := blockBackgroundPaintRect(r, e.zoomFactor(), d.inColumn)
						p.Fill(bgRect, fill, rad)
					}
				}
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, e.page.QuoteBar, 1)
			case "rule":
				p.Line(r.X, r.Y+12.5, r.X+r.W, r.Y+12.5, 1, e.page.Rule)
			case "cell":
				tb := d.table
				tb.X += bounds.X
				tb.Y += bounds.Y + e.ownerVisualDY(d.ownerID)
				if d.header {
					p.Clip(tb, 8, func() { p.Fill(r, e.page.TableHeader, 0) })
				} else if d.rowIdx >= 1 && d.rowIdx%2 == 1 && d.tone == "" && e.page.TableStripe != (ui.Color{}) && !e.isTableCellSelected(d, hasCellSel, cellSelTable, cellSelRange) {
					p.Clip(tb, 8, func() { p.Fill(r, e.page.TableStripe, 0) })
				}
				if fill, ok := e.page.CellFills[d.tone]; ok {
					p.Clip(tb, 8, func() { p.Fill(r, fill, 0) })
				}
			case "table":
				p.Stroke(r, e.page.TableLine, 8, 1)
			}
		}
		for i := range e.visibleDecorations(decSlack) {
			d := *e.indexedDecoration(i)
			if d.kind != "cell" || d.rect.Y+d.rect.H < e.Scroll.Y-decSlack || d.rect.Y > e.Scroll.Y+e.viewport+decSlack {
				continue
			}
			if plan.active && e.isDraggedOwner(d.ownerID, plan) != draggedOnly {
				continue
			}
			ddx, ddy := e.decorationOffset(d)
			r := d.rect
			r.X += bounds.X + ddx
			r.Y += bounds.Y + ddy
			if d.right {
				p.Line(r.X+r.W, r.Y, r.X+r.W, r.Y+r.H, 1, e.page.TableLine)
			}
			if d.below {
				p.Line(r.X, r.Y+r.H, r.X+r.W, r.Y+r.H, 1, e.page.TableLine)
			}
		}
	}
	paintDecorationPass(false)
	if !e.printing && e.page.InlineTexFill.A != 0 {
		rowSlack := float32(40)
		if e.motion.moving || plan.active || e.tableDrag.active || e.tableColDrag.active {
			rowSlack = 200
		}
		for i := range e.visibleRows(rowSlack) {
			r := *e.indexedRow(i)
			if r.layout == nil || r.rect.Y+r.rect.H < e.Scroll.Y-rowSlack || r.rect.Y > e.Scroll.Y+e.viewport+rowSlack {
				continue
			}
			if plan.active && e.isDraggedOwner(r.leaf.Owner, plan) {
				continue
			}
			dx, dy := e.visualOffset(r)
			e.paintInlineTexBackgrounds(p, ui.Rect{X: bounds.X + dx, Y: bounds.Y + dy, W: bounds.W, H: bounds.H}, r)
		}
	}
	e.paintBlockSelection(p, bounds, t)
	if !e.printing {
		e.paintHoverControls(p, bounds, t)
		e.paintEndParagraph(p, bounds)
		e.paintTables(p, bounds)
		e.paintColumnsResizers(p, bounds)
		e.paintMatches(p, bounds)
		e.paintFlash(p, bounds)
	}
	e.openReveal.order = nil
	selection := e.Selection().Range
	rowSlack := float32(40)
	if e.motion.moving || plan.active || e.tableDrag.active || e.tableColDrag.active {
		rowSlack = 200
	}
	paintRowPass := func(draggedOnly bool) {
		for i := range e.visibleRows(rowSlack) {
			r := *e.indexedRow(i)
			if r.rect.Y+r.rect.H < e.Scroll.Y-rowSlack || r.rect.Y > e.Scroll.Y+e.viewport+rowSlack {
				continue
			}
			if plan.active && e.isDraggedOwner(r.leaf.Owner, plan) != draggedOnly {
				continue
			}
			if r.layout == nil {
				if !e.printing {
					p.AnimationFrame()
				}
				continue
			}
			dx, dy := e.visualOffset(r)
			if r.picture != nil {
				e.paintImage(p, bounds, r, t)
				if !e.captionVisible(r.leaf.Block) {
					continue
				}
			}
			e.paintMarker(p, bounds, r, t)
			paintRowBody := func(scrollX, scrollY float32) {
				shiftedBounds := ui.Rect{X: bounds.X + dx - scrollX, Y: bounds.Y + dy - scrollY, W: bounds.W, H: bounds.H}
				if draggedOnly {
					e.paintInlineTexBackgrounds(p, shiftedBounds, r)
				}
				e.paintKeycaps(p, shiftedBounds, r)
				if r.leaf.Block.Kind == "math" && !r.mathHidden {
					// The source well is a background, below the selection and TeX.
					e.paintMath(p, bounds, r, t)
				}
				previewSelected := e.sourcePreview.selected && r.leaf.Block.ID == e.sourcePreview.id && (r.mathHidden && r.math != nil || r.mermaidHidden && r.mermaid != nil) && (e.focused || e.ctxMenuOpen) && !e.ReadOnly && !e.printing
				textSelected := (e.focused || e.ctxMenuOpen || e.selMenuOpen() || e.touchMode) && selection.End > r.leaf.Start && selection.Start < r.leaf.End && e.inlineMath.blockID != r.leaf.Block.ID
				if len(e.blocks.ids) == 0 && (previewSelected || textSelected) {
					if r.mathHidden && r.math != nil {
						w, h := r.math.W*r.mathScale, (r.math.Ascent+r.math.Descent)*r.mathScale
						p.Fill(ui.Rect{X: bounds.X + r.rect.X + dx + (r.rect.W-w)/2 - 3, Y: bounds.Y + r.rect.Y + dy + r.mathTop - 2, W: w + 6, H: h + 4}, t.Selection, 3)
					} else if r.mermaidHidden && r.mermaid != nil {
						mw, mh := r.mermaid.W*r.mermaidScale, r.mermaid.H*r.mermaidScale
						p.Fill(ui.Rect{X: bounds.X + r.rect.X + dx + (r.rect.W-mw)/2 - 3, Y: bounds.Y + r.rect.Y + dy + r.mermaidTop - 2, W: mw + 6, H: mh + 4}, t.Selection, 4)
					} else if !isWhiteboardBlock(r.leaf.Block) && !r.boardEmbed && !r.pdfEmbed && !r.bookEmbed && !r.dbEmbed && r.noteSection == nil {
						local := ui.TextInputRange{Start: max(0, selection.Start-r.leaf.Start), End: min(r.leaf.End, selection.End) - r.leaf.Start}
						for _, rect := range r.layout.SelectionRects(local) {
							rect.X += bounds.X + r.x + dx - scrollX - 1.5
							rect.Y += bounds.Y + r.y + dy - scrollY
							rect.W += 3
							p.Fill(rect, t.Selection, 3.5)
						}
					}
				}
				if r.mathHidden {
					e.paintMath(p, bounds, r, t)
					return
				}
				if e.paintMermaid(p, bounds, r, t) {
					return
				}
				if e.paintWhiteboardRow(p, bounds, r, t) {
					return
				}
				if e.paintPDFRow(p, bounds, r, t) {
					return
				}
				if e.paintBookRow(p, bounds, r, t) {
					return
				}
				if e.paintNoteSection(p, bounds, r, t) {
					return
				}
				if e.paintDatabaseRow(p, bounds, r, t) {
					return
				}
				e.paintAnnotations(p, shiftedBounds, r, true)
				textColor := t.Text
				if r.leaf.Block.Kind == "image" && e.imageCaptionID != r.leaf.Block.ID {
					textColor = e.page.Caption
				} else if r.leaf.Block.Kind == "raw" && isHTMLCommentBlock(r.leaf.Block.Text()) {
					textColor = e.page.Caption
				}
				if !e.printing && !e.reduceMotion && e.motion.foldFade != nil {
					if op, ok := e.motion.foldFade[r.leaf.Owner]; ok && op < 1 {
						textColor = textColor.Alpha(float32(textColor.A) / 255 * op)
					}
				}
				p.TextLayout(r.layout.TextLayout, bounds.X+r.x+dx-scrollX, bounds.Y+r.y+dy-scrollY, textColor)
				e.paintInline(p, bounds, r, t)
				e.paintAnnotations(p, shiftedBounds, r, false)
				if !e.printing {
					e.paintHint(p, bounds, r, t)
				}
				if e.mark != nil && e.mark.End >= r.leaf.Start && e.mark.Start <= r.leaf.End {
					for _, rect := range r.layout.SelectionRects(ui.TextInputRange{Start: max(0, e.mark.Start-r.leaf.Start), End: min(r.leaf.End, e.mark.End) - r.leaf.Start}) {
						p.Line(bounds.X+r.x+dx-scrollX+rect.X, bounds.Y+r.y+dy-scrollY+rect.Y+rect.H-2, bounds.X+r.x+dx-scrollX+rect.X+rect.W, bounds.Y+r.y+dy-scrollY+rect.Y+rect.H-2, 1, t.Accent)
					}
				}
			}
			_, hClipBox, _, _, scrollX, noWrap := e.codeScrollFor(r)
			_, vClipBox, _, _, scrollY, compact := e.codeVScrollFor(r)
			var cardClip ui.Rect
			hasCardClip := false
			if isNormalCodeBlock(r.leaf.Block) {
				if di, ok := e.decorationIDs[r.leaf.Block.ID]; ok {
					dc := *e.indexedDecoration(di)
					cardH, openT, _ := e.codeVisualMetrics(dc)
					if openT <= 0.01 {
						continue
					}
					if openT < 0.999 || math.Abs(float64(cardH-dc.rect.H)) > 0.5 {
						hh := codeHeaderHeight(codeDecZoom(dc))
						cardClip = ui.Rect{
							X: dc.rect.X + 1,
							Y: dc.rect.Y + hh,
							W: max(0, dc.rect.W-2),
							H: max(0, cardH-hh-1),
						}
						hasCardClip = true
					}
				}
			}
			if noWrap || compact || hasCardClip {
				var clip ui.Rect
				switch {
				case noWrap && compact:
					clip = intersectRect(hClipBox, vClipBox)
				case noWrap:
					clip = hClipBox
				case compact:
					clip = vClipBox
				default:
					clip = cardClip
				}
				if hasCardClip && (noWrap || compact) {
					clip = intersectRect(clip, cardClip)
				}
				if clip.W <= 0 || clip.H <= 0 {
					continue
				}
				clip.X += bounds.X + dx
				clip.Y += bounds.Y + dy
				p.Clip(clip, 0, func() {
					paintRowBody(scrollX, scrollY)
				})
			} else {
				paintRowBody(0, 0)
			}
		}
	}
	paintRowPass(false)
	if !e.printing {
		e.paintCodeCardOverlays(p, bounds, t, plan, false)
	}
	if plan.active && !e.printing {
		card := ui.Rect{
			X: bounds.X + e.padding - 8,
			Y: bounds.Y + e.indexedHandle(plan.first).top - 4 + plan.floatDY,
			W: max(64, e.bodyWidth()+16),
			H: max(28, plan.slotH-4),
		}
		p.Shadow(card, 10, 0, 8, 24, 0, e.page.MathShadow)
		p.Fill(card, e.page.Popover.Alpha(0.94), 10)
		p.Stroke(card, t.Accent.Alpha(0.45), 10, 1.25)
		paintDecorationPass(true)
		paintRowPass(true)
		e.paintCodeCardOverlays(p, bounds, t, plan, true)
	}
	e.paintDim(p, bounds, t)
	if e.printing {
		return
	}
	e.paintActivePair(p, bounds, t)
	e.paintReadOnlyNotice(p, bounds, t)
	for i := sort.Search(len(e.foldButtons), func(i int) bool { return e.indexedFold(i).rect.Y+16 >= e.Scroll.Y }); i < len(e.foldButtons) && e.indexedFold(i).rect.Y <= e.Scroll.Y+e.viewport; i++ {
		f := *e.indexedFold(i)
		if !f.folded && !f.always && f.id != e.hoverID {
			continue
		}
		color := e.page.Caption
		if e.hovered(f.rect, 2) {
			color = t.Text
		}
		angle := float32(0)
		if f.folded {
			angle = -90
		}
		if !e.reduceMotion && e.motion.foldAngles != nil {
			if a, ok := e.motion.foldAngles[f.id]; ok {
				angle = a
			}
		}
		fr := offset(f.rect)
		fr.Y += e.ownerVisualDY(f.id)
		switch angle {
		case 0:
			p.Icon(iconTriangleDown, fr, color)
		case -90:
			p.Icon(iconTriangleRight, fr, color)
		default:
			p.Transform(ui.Rotation(angle), fr.X+fr.W/2, fr.Y+fr.H/2, func() {
				p.Icon(iconTriangleDown, fr, color)
			})
		}
	}
	for i := max(0, sort.Search(len(e.handles), func(i int) bool { return e.indexedHandle(i).top > e.Scroll.Y })-1); i < len(e.handles) && e.indexedHandle(i).top <= e.Scroll.Y+e.viewport; i++ {
		h := *e.indexedHandle(i)
		if e.ReadOnly {
			break
		}
		if h.id != e.hoverID && h.id != e.dragID && !(e.menuOpen && e.menuID == h.id) && !(len(e.blocks.ids) > 0 && e.blocks.ids[0] == h.id) {
			continue
		}
		if h.rect.Y < e.Scroll.Y || h.rect.Y > e.Scroll.Y+e.viewport {
			continue
		}
		hdy := e.ownerVisualDY(h.id)
		hr := offset(h.rect)
		hr.Y += hdy
		if h.id == e.dragID || (e.menuOpen && e.menuID == h.id) {
			p.Fill(hr, t.Text.Alpha(.06), 6)
		}
		p.Icon(iconGrip, ui.Rect{X: hr.X + 4, Y: hr.Y + 4, W: 16, H: 16}, t.TextMuted.Alpha(.7))
		if e.dragID == "" {
			pr := offset(h.plus())
			pr.Y += hdy
			p.Icon(iconPlus, ui.Rect{X: pr.X + 4, Y: pr.Y + 4, W: 16, H: 16}, t.TextMuted.Alpha(.7))
		}
	}
	if e.dragID != "" && !plan.active && e.dropIndex >= 0 && e.dropIndex < len(e.handles) {
		y := bounds.Y + e.indexedHandle(e.dropIndex).top - 4
		p.Fill(ui.Rect{X: bounds.X + e.padding, Y: y - 1, W: e.bodyWidth(), H: 2}, t.Accent, 1)
	}
	if e.fileOver >= 0 {
		e.paintFileDropPreview(p, bounds, t)
	}
	if len(e.Doc.Blocks) == 1 && e.Doc.Blocks[0].Kind == "paragraph" && e.Len() == 0 && !e.focused {
		// The starter below says the rest.
		p.Text(bounds.X+e.padding, bounds.Y+e.header.titleTop+4, i18n.T("开始写作"), 16*e.zoomFactor(), t.TextMuted.Alpha(.8))
	}
	inlineCaretDoc, hasInlineCaret := e.paintInlineMathPopover(p, bounds, t)
	caretMoving := false
	caretBlock := e.Engine.LeafAt(e.Caret).Block
	if !e.ReadOnly && e.focused && !e.blocks.marqueeArm && len(e.blocks.ids) == 0 && selection.Start == selection.End && (caretBlock.Kind != "image" || e.captionVisible(caretBlock)) && !isAtomicVisualBlock(caretBlock) && !e.isCodeFolded(caretBlock) && e.sourcePreview.id != caretBlock.ID {
		var targetDoc ui.Rect
		hasTarget := false
		if hasInlineCaret {
			targetDoc, hasTarget = inlineCaretDoc, true
		} else if r, _, ok := e.BoundsForRange(selection); ok {
			if cr := e.rowAt(selection.Start); cr != nil {
				cdx, cdy := e.visualOffset(*cr)
				r.X += cdx
				r.Y += cdy
			}
			r.W = 1.75
			targetDoc, hasTarget = r, true
		}
		if hasTarget {
			cur, moving := e.stepCaretGlide(p.Now(), targetDoc)
			caretMoving = moving
			if caret || moving {
				cur = offset(cur)
				if hasInlineCaret {
					p.Clip(offset(e.inlinePopSource), 0, func() { p.Fill(cur, t.Text, 0.85) })
				} else {
					p.Fill(cur, t.Text, 0.85)
				}
			}
		}
	}
	if e.motion.moving || caretMoving {
		p.AnimationFrame()
	}
}

// paintHoverControls draws the controls a block shows under the pointer:
// code card overlays and controls. Tables draw their bars in paintTables.
func (e *Editor) paintHoverControls(p *ui.Painter, bounds ui.Rect, t *ui.Theme) {
	// The copied indicator expires even if its code block was scrolled away.
	if i, ok := e.decorationIDs[e.copiedID]; ok {
		if dc := e.indexedDecoration(i); (dc.kind == "code" || dc.kind == "mermaid") && p.Now().Sub(e.copiedAt) < 1500*time.Millisecond {
			p.After(1500*time.Millisecond - p.Now().Sub(e.copiedAt))
		}
	}
	for i := range e.visibleDecorations(1) {
		d := *e.indexedDecoration(i)
		switch {
		case d.kind == "mermaid" && d.id != "":
			e.paintMermaidHover(p, bounds, d, t)
		case (d.kind == "whiteboard" || d.kind == "whiteboard-embed") && d.id != "":
			e.paintWhiteboardHover(p, bounds, d, t)
		case d.kind == "pdf-embed" && d.id != "":
			e.paintPDFHover(p, bounds, d, t)
		case d.kind == "book-embed" && d.id != "":
			e.paintBookHover(p, bounds, d, t)
		}
	}
}

func (e *Editor) paintCodeCardOverlays(p *ui.Painter, bounds ui.Rect, t *ui.Theme, plan dragPlan, draggedOnly bool) {
	decSlack := max(float32(8), 4*e.zoomFactor())
	if e.motion.moving || plan.active || e.tableDrag.active || e.tableColDrag.active {
		decSlack = 160
	}
	for i := range e.visibleDecorations(decSlack) {
		d := *e.indexedDecoration(i)
		if d.kind != "code" || d.id == "" {
			continue
		}
		if d.rect.Y+d.rect.H < e.Scroll.Y-decSlack || d.rect.Y > e.Scroll.Y+e.viewport+decSlack {
			continue
		}
		if plan.active && e.isDraggedOwner(d.ownerID, plan) != draggedOnly {
			continue
		}
		e.paintCodeCardOverlay(p, bounds, d, t)
	}
}

func (e *Editor) foldControlAt(x, y float32) (foldButton, bool) {
	fs, fe := e.visibleFoldRange(y-24, y+24)
	for i := fs; i < fe; i++ {
		f := *e.indexedFold(i)
		if (f.folded || f.always || f.id == e.hoverID) &&
			x >= f.rect.X-3 && x <= f.rect.X+f.rect.W+3 &&
			y >= f.rect.Y-3 && y <= f.rect.Y+f.rect.H+3 {
			return f, true
		}
	}
	return foldButton{}, false
}

func (e *Editor) clickFoldControl(x, y float32) bool {
	if f, ok := e.foldControlAt(x, y); ok {
		e.toggleFold(f.id)
		return true
	}
	return false
}

func (e *Editor) hoveredToggleSummary(x, y float32) bool {
	if !e.ReadOnly {
		return false
	}
	left, right := e.contentSpanAt(y)
	if x < left || x > right {
		return false
	}
	at, ok := e.IndexForPoint(ui.Point{X: x, Y: y})
	if !ok {
		return false
	}
	r := e.rowAt(at)
	return r != nil && r.leaf.Block != nil && r.leaf.Block.Kind == "toggle" && e.Doc.CanFold(r.leaf.Block.ID)
}

// hoverControl runs the hover control under a press, if any.
func (e *Editor) hoverControl(x, y float32, clicks int) bool {
	in := func(r ui.Rect) bool { return x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H }
	if e.clickFoldControl(x, y) {
		return true
	}
	for i := range e.decorationSpace.between(y-28, y+28) {
		d := *e.indexedDecoration(i)
		switch {
		case d.kind == "callout" && d.id != "" && in(e.calloutIconBox(d)):
			e.colorOpen = !(e.colorOpen && e.colorID == d.id)
			e.colorID, e.colorAt = d.id, e.calloutIconBox(d)
			return true
		case d.kind == "code" && d.id != "" && e.handleCodeCardPointer(d, x, y, clicks):
			return true
		case d.kind == "mermaid" && d.id != "" && !d.mermaidHidden && in(mermaidLanguageButton(d)):
			e.langOpen = !(e.langOpen && e.langID == d.id)
			e.langID, e.langAt = d.id, mermaidLanguageButton(d)
			return true
		case d.kind == "mermaid" && d.id != "" && d.mermaidHidden && in(mermaidZoomButton(d, e.ReadOnly)) && e.hovered(d.rect, 0):
			return e.openMermaidPreview(d.id)
		case d.kind == "mermaid" && d.id != "" && d.mermaidHidden && in(mermaidEditButton(d)) && e.hovered(d.rect, 0):
			return e.focusBlockStart(d.id)
		case d.kind == "mermaid" && d.id != "" && in(mermaidCopyButton(d)) && e.hovered(d.rect, 0):
			e.copyBlock(d.id)
			return true
		case (d.kind == "whiteboard" || d.kind == "whiteboard-embed") && d.id != "" && e.whiteboardControl(d, x, y):
			return true
		case d.kind == "pdf-embed" && d.id != "" && e.pdfControl(d, x, y):
			return true
		case d.kind == "table" && e.tableControl(d, x, y):
			return true
		}
	}
	return false
}

// copyBlock copies the text of a code block, as its copy button does.
func (e *Editor) copyBlock(id string) {
	for _, leaf := range e.Doc.Leaves() {
		if leaf.Block.ID == id {
			if e.services != (ui.Services{}) {
				e.services.WriteClipboard(leaf.Block.Text())
			}
			e.copiedID, e.copiedAt = id, e.lastInput
			return
		}
	}
}

func (e *Editor) isPageTitle(b *document.Block) bool {
	return b != nil && len(e.Doc.Blocks) > 0 && e.Doc.Blocks[0].ID == b.ID && b.Kind == "heading" && b.Level <= 1
}

func (e *Editor) isTableCellSelected(d decoration, hasCellSel bool, rangeTableID string, cr document.CellRange) bool {
	if e.printing {
		return false
	}
	if e.blockSelected(d.ownerID) {
		return true
	}
	rSpan, cSpan := max(1, d.rowSpan), max(1, d.colSpan)
	if e.tableSel.ok && e.tableSel.id == d.ownerID {
		if e.tableSel.rows && e.tableSel.index >= d.rowIdx && e.tableSel.index < d.rowIdx+rSpan {
			return true
		}
		if !e.tableSel.rows && e.tableSel.index >= d.colIdx && e.tableSel.index < d.colIdx+cSpan {
			return true
		}
	}
	if hasCellSel && rangeTableID == d.ownerID {
		if d.rowIdx <= cr.Row1 && d.rowIdx+rSpan > cr.Row0 && d.colIdx <= cr.Col1 && d.colIdx+cSpan > cr.Col0 {
			return true
		}
	}
	return false
}

// paintHint shows what an empty block is for, as Notion does: the type
// of an empty heading, and on the empty line being written, the slash menu.
func (e *Editor) paintHint(p *ui.Painter, bounds ui.Rect, r row, t *ui.Theme) {
	if e.ReadOnly {
		return
	}
	b := r.leaf.Block
	if r.leaf.Start != r.leaf.End || e.mark != nil || r.emptyColumn {
		return
	}
	hint := ""
	size := float32(16)
	switch {
	case b.Kind == "heading":
		size = []float32{26, 22, 20, 18, 16, 16}[max(1, min(6, b.Level))-1]
		if e.isPageTitle(b) {
			size, hint = 34, i18n.T("请输入标题")
		} else {
			hint = blockLabel(b)
		}
	case b.Kind == "toggle":
		hint = i18n.T("折叠块")
	case e.focused && e.Caret == r.leaf.Start && (b.Kind == "paragraph" || b.Kind == "bullet" || b.Kind == "numbered" || b.Kind == "task"):
		hint = i18n.T("输入「/」插入内容")
	}
	if hint == "" {
		return
	}
	line := r.layout.Caret(0)
	span := ui.Span{Text: hint, Size: size * e.zoomFactor(), Color: e.page.Placeholder}
	if b.Kind == "heading" {
		span.Weight = e.page.HeadingFontWeight()
	}
	_, h := p.MeasureText(0, span)
	dx, dy := e.visualOffset(r)
	p.RichText(bounds.X+r.x+dx, bounds.Y+r.y+dy+line.Y+(max(line.H, h)-h)/2, 0, span)
}

// paintMarker draws the marker of a list item before its first line: a
// dot, its number, or a task's check box.
func (e *Editor) paintMarker(p *ui.Painter, bounds ui.Rect, r row, t *ui.Theme) {
	kind := r.leaf.Block.Kind
	if kind != "bullet" && kind != "numbered" && kind != "task" {
		return
	}
	z := e.zoomFactor()
	dx, dy := e.visualOffset(r)
	line := r.layout.Caret(0)
	cy := bounds.Y + r.y + dy + line.Y + max(line.H, 26*z)/2
	x := bounds.X + r.x + dx
	pg := e.page
	switch kind {
	case "bullet":
		// Nested lists cycle disc, circle and square.
		dotSize := 5.5 * z
		dot := ui.Rect{X: x - 20*z, Y: cy - dotSize/2, W: dotSize, H: dotSize}
		switch r.leaf.Block.Indent % 3 {
		case 0:
			p.Fill(dot, pg.Marker, dotSize/2)
		case 1:
			p.Stroke(dot, pg.Marker, dotSize/2, max(1, z))
		default:
			sq := 5 * z
			p.Fill(ui.Rect{X: x - 19.75*z, Y: cy - sq/2, W: sq, H: sq}, pg.Marker, 0)
		}
	case "numbered":
		label := e.numberedMarkerLabel(r)
		fg := pg.Marker
		if !e.printing && !e.ReadOnly {
			marker := numberedMarkerLine(r, line, z)
			open := e.listNumOpen && e.listNumID == r.leaf.Block.ID
			py := marker.Y + dy
			if open || (e.pointerInside && !e.dragging && e.dragID == "" && e.pointer.X <= marker.X+dx && e.pointer.Y >= py && e.pointer.Y <= py+marker.H) {
				mr := numberedMarkerBox(marker, label, z)
				mr.X += dx
				mr.Y = py
				if open || e.hovered(mr, 0) {
					p.Fill(ui.Rect{X: mr.X + bounds.X, Y: mr.Y + bounds.Y, W: mr.W, H: mr.H}, e.page.Hover, 4)
					fg = t.Accent
				}
			}
		}
		span := ui.Span{Text: label, Size: 16 * z, Color: fg, Features: "tnum"}
		w, h := p.MeasureText(0, span)
		p.RichText(x-6*z-w, cy-h/2, 0, span)
	case "task":
		boxSize := 16 * z
		box := ui.Rect{X: x - 24*z, Y: cy - boxSize/2, W: boxSize, H: boxSize}
		if r.leaf.Block.Checked {
			scale := float32(1)
			iconSize := 12 * z
			revealW := iconSize
			if !e.printing && !e.reduceMotion && e.taskAnim != nil {
				if at, ok := e.taskAnim[r.leaf.Block.ID]; ok {
					if at.IsZero() {
						at = p.Now()
						e.taskAnim[r.leaf.Block.ID] = at
					}
					elapsed := p.Now().Sub(at)
					if elapsed >= 0 && elapsed < 200*time.Millisecond {
						u := float64(elapsed) / float64(200*time.Millisecond)
						scale = 1 + 0.14*float32(math.Sin(math.Pi*u)*math.Exp(-1.6*u))
						checkP := min(1, float32(u*1.45))
						revealW = iconSize * checkP
						p.AnimationFrame()
					} else {
						delete(e.taskAnim, r.leaf.Block.ID)
					}
				}
			}
			drawChecked := func() {
				p.Fill(box, pg.Marker.Alpha(0.10), 4*z)
				p.Stroke(box, pg.Marker, 4*z, max(1, 1.2*z))
				iconRect := ui.Rect{X: box.X + 2*z, Y: box.Y + 2*z, W: iconSize, H: iconSize}
				if revealW < iconSize-0.1 {
					p.Clip(ui.Rect{X: iconRect.X, Y: iconRect.Y, W: max(0.5, revealW), H: iconRect.H}, 0, func() {
						p.Icon(iconCheck, iconRect, pg.Marker)
					})
				} else {
					p.Icon(iconCheck, iconRect, pg.Marker)
				}
			}
			if scale != 1 {
				p.Transform(ui.Scaling(scale, scale), box.X+box.W/2, box.Y+box.H/2, drawChecked)
			} else {
				drawChecked()
			}
		} else {
			p.Fill(box, t.Background, 4*z)
			p.Stroke(box, pg.TaskBorder, 4*z, max(1, z))
		}
	}
}

// paintLineNumbers numbers a Mermaid source well's lines in its left 36; a
// wrapped line keeps one number.
func (e *Editor) paintLineNumbers(p *ui.Painter, bounds ui.Rect, d decoration) {
	e.paintGutterLineNumbers(p, bounds, d, 14, 36, e.page.Caption)
}

func (e *Editor) paintCodeLineNumbers(p *ui.Painter, bounds ui.Rect, d decoration, alpha float32) {
	e.paintGutterLineNumbers(p, bounds, d, 12, 38, scaleColorAlpha(e.page.CodeCard.LineNumber, alpha))
}

func (e *Editor) paintGutterLineNumbers(p *ui.Painter, bounds ui.Rect, d decoration, baseFontSize, baseGutterX float32, numColor ui.Color) {
	idx, ok := e.rowIDs[d.id]
	if !ok {
		return
	}
	r := e.ensureRow(idx)
	if r.layout == nil {
		return
	}
	text := r.leaf.Block.Text()
	clip := !e.printing && e.viewport > 0
	visTop := e.Scroll.Y - 40
	visBot := e.Scroll.Y + e.viewport + 40
	z := e.zoomFactor()
	lineSize := baseFontSize * z
	lineH := 22 * z
	gutterX := max(float32(28), baseGutterX*z)
	clipW := max(float32(40), 54*z)
	_, vClipBox, viewH, _, scrollY, compact := e.codeVScrollFor(*r)
	drawNums := func() {
		pos := 0
		at := 0
		for i := 0; ; i++ {
			nl := strings.IndexByte(text[pos:], '\n')
			var line string
			if nl < 0 {
				line = text[pos:]
			} else {
				line = text[pos : pos+nl]
			}
			caret := r.layout.Caret(at)
			lineY := r.y + caret.Y - scrollY
			if compact {
				if caret.Y > scrollY+viewH+24 {
					break
				}
				if caret.Y+max(caret.H, lineH) >= scrollY-24 {
					span := ui.Span{Text: strconv.Itoa(i + 1), Font: "monospace", Size: lineSize, Color: numColor, Features: "tnum"}
					w, h := p.MeasureText(0, span)
					p.RichText(bounds.X+d.rect.X+gutterX-w, bounds.Y+lineY+(lineH-h)/2, 0, span)
				}
			} else {
				if clip && lineY > visBot {
					break
				}
				if !clip || lineY+max(caret.H, lineH) >= visTop {
					span := ui.Span{Text: strconv.Itoa(i + 1), Font: "monospace", Size: lineSize, Color: numColor, Features: "tnum"}
					w, h := p.MeasureText(0, span)
					p.RichText(bounds.X+d.rect.X+gutterX-w, bounds.Y+lineY+(lineH-h)/2, 0, span)
				}
			}
			if nl < 0 {
				break
			}
			pos += nl + 1
			at += document.Len(line) + 1
		}
	}
	if compact {
		p.Clip(ui.Rect{X: bounds.X + d.rect.X, Y: bounds.Y + vClipBox.Y, W: clipW, H: vClipBox.H}, 0, drawNums)
		return
	}
	drawNums()
}

// insertAfter opens the block menu's insertion picker in a paragraph below id.
func (e *Editor) insertAfter(id string) {
	end := -1
	for _, leaf := range e.Doc.Leaves() {
		if leaf.Block.ID == id || leaf.Owner == id {
			end = leaf.End
		}
	}
	if end < 0 {
		return
	}
	e.UnmarkText()
	e.SetSelection(end, end)
	e.Engine.Insert(document.NewBlock("paragraph", "/"))
	_, caret := e.Engine.Positions()
	e.SetSelection(caret+1, caret+1)
	e.slashDismissed = [2]string{}
	e.RequestFocus, e.reveal = true, true
	e.sync()
}

func (e *Editor) linkAt(at int) string {
	if span, ok := e.linkSpanAt(at); ok {
		return span.url
	}
	return ""
}
func (e *Editor) toggleTask(at int, x float32) bool {
	r := e.rowAt(at)
	if r == nil || r.leaf.Block.Kind != "task" || x > r.x || x < r.x-max(float32(28), 28*e.zoomFactor()) {
		return false
	}
	wasChecked := r.leaf.Block.Checked
	id := r.leaf.Block.ID
	e.Engine.ToggleTask(id)
	if !wasChecked && !e.reduceMotion {
		if e.taskAnim == nil {
			e.taskAnim = make(map[string]time.Time)
		}
		e.taskAnim[id] = time.Time{}
	} else if e.taskAnim != nil {
		delete(e.taskAnim, id)
	}
	return true
}

func (e *Editor) structuralPointer(ev ui.InputEvent) bool {
	if e.ReadOnly {
		if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
			if e.clickFoldControl(ev.X, ev.Y) {
				return true
			}
			in := func(r ui.Rect) bool { return ev.X >= r.X && ev.X <= r.X+r.W && ev.Y >= r.Y && ev.Y <= r.Y+r.H }
			for i := range e.decorationSpace.between(ev.Y-28, ev.Y+28) {
				d := *e.indexedDecoration(i)
				if d.id == "" {
					continue
				}
				if d.kind == "mermaid" {
					if d.mermaidHidden && in(mermaidZoomButton(d, true)) && e.hovered(d.rect, 0) {
						return e.openMermaidPreview(d.id)
					}
					if in(mermaidCopyButton(d)) && e.hovered(d.rect, 0) {
						e.copyBlock(d.id)
						return true
					}
					if d.mermaidHidden && ev.Clicks >= 2 && in(d.rect) {
						return e.openMermaidPreview(d.id)
					}
					continue
				}
				if d.kind == "code" && e.handleCodeCardPointer(d, ev.X, ev.Y, ev.Clicks) {
					return true
				}
			}
		}
		return false
	}
	if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
		e.commitFrontmatterEdit()
		e.closeHeader()
		if e.hoverControl(ev.X, ev.Y, ev.Clicks) {
			return true
		}
		if ev.Mods == 0 && e.endParagraphHit(ev.X, ev.Y) {
			e.insertEmptyParagraphAt(len(e.Doc.Blocks))
			return true
		}
		e.colorOpen, e.langOpen = false, false
		e.tableSel = tableSelection{}
		for ri := range e.resizers {
			resize := *e.indexedResizer(ri)
			if math.Abs(float64(ev.X-resize.x)) < 5 && ev.Y >= resize.y && ev.Y <= resize.y+resize.h {
				if ev.Clicks >= 2 && resize.col >= 0 && resize.col+1 < len(resize.widths) {
					widths := append([]float32(nil), resize.widths...)
					half := (widths[resize.col] + widths[resize.col+1]) * 0.5
					widths[resize.col], widths[resize.col+1] = half, half
					e.Engine.SetWidths(resize.id, widths)
					e.resizing = nil
					e.resizeMoved = false
					return true
				}
				value := resize
				e.resizing = &value
				e.resizeX = ev.X
				e.resizeMoved = false
				return true
			}
		}
		if !e.touchMode {
			hs, he := e.visibleHandleRange(ev.Y-64, ev.Y+64)
			for hi := hs; hi < he; hi++ {
				h := *e.indexedHandle(hi)
				if p := h.plus(); p.Contains(ev.X, ev.Y) {
					if h.index >= 0 && h.index < len(e.Doc.Blocks) && e.Doc.Blocks[h.index].ID == h.id {
						e.insertEmptyParagraphAt(h.index + 1)
					}
					return true
				}
				if ev.X >= h.rect.X && ev.X <= h.rect.X+h.rect.W && ev.Y >= h.rect.Y && ev.Y <= h.rect.Y+h.rect.H {
					if !e.blockSelected(h.id) {
						e.clearBlocks()
					}
					e.dragID, e.dropIndex = h.id, h.index
					e.dragStartY, e.dragY, e.dragActive = ev.Y, ev.Y, false
					return true
				}
			}
		}
	}
	if e.tableDragPointer(ev) {
		return true
	}
	if e.resizing != nil {
		if ev.Kind == ui.InputPointerMove {
			e.resizeX = ev.X
			if abs32(ev.X-e.resizing.x) > 8 {
				e.resizeMoved = true
			}
			return true
		}
		if ev.Kind == ui.InputPointerUp {
			r := e.resizing
			widths := append([]float32(nil), r.widths...)
			delta, _ := clampedResizeDelta(r, e.resizeX, e.resizeMoved)
			widths[r.col] += delta
			widths[r.col+1] -= delta
			e.Engine.SetWidths(r.id, widths)
			e.resizing = nil
			e.resizeMoved = false
			return true
		}
	}
	if e.dragID != "" {
		if ev.Kind == ui.InputPointerMove {
			e.dragY = ev.Y
			if !e.dragActive && abs32(ev.Y-e.dragStartY) > 4 {
				e.dragActive = true
			}
			if idx := sort.Search(len(e.handles), func(i int) bool { return e.indexedHandle(i).top-6 > ev.Y }) - 1; idx >= 0 {
				e.dropIndex = e.handles[idx].index
			} else if len(e.handles) > 0 {
				e.dropIndex = e.handles[0].index
			}
			return true
		}
		if ev.Kind == ui.InputPointerUp {
			old := 0
			for _, h := range e.handles {
				if h.id == e.dragID {
					old = h.index
				}
			}
			switch {
			case !e.dragActive && old == e.dropIndex:
				e.menuOpen, e.menuID, e.menuSub = true, e.dragID, ""
				e.menuScroll = ui.ScrollState{}
			case old == e.dropIndex:
				e.commitBlockDragMotion()
			case len(e.blocks.ids) > 1 && e.blockSelected(e.dragID):
				// The selected blocks go together, before the block the line
				// shows.
				e.commitBlockDragMotion()
				e.Engine.MoveBlocks(e.BlockSelection(), e.dropIndex)
			default:
				e.commitBlockDragMotion()
				e.Engine.MoveBlock(e.dragID, e.dropIndex)
			}
			e.dragID, e.dragActive = "", false
			e.RequestFocus = true
			return true
		}
	}
	return false
}

// fileDropAt is where files dropped at y on the page go: before the
// top-level block whose upper half y is in, or after the last, and the y
// of the line showing it.
func (e *Editor) fileDropAt(y float32) (int, float32) {
	end := e.contentEnd
	for j := range e.handles {
		h := *e.indexedHandle(j)
		bottom := end
		if j+1 < len(e.handles) {
			bottom = e.indexedHandle(j + 1).top
		}
		if y < (h.top+bottom)/2 {
			return h.index, h.top
		}
	}
	return len(e.Doc.Blocks), end + 4
}

func blockLabel(b *document.Block) string {
	switch b.Kind {
	case "heading":
		return fmt.Sprintf(i18n.T("标题 %d"), b.Level)
	case "code":
		return i18n.T("代码块")
	case "cell":
		return i18n.T("表格")
	case "quote":
		return i18n.T("引用")
	case "task":
		return i18n.T("任务")
	case "bullet":
		return i18n.T("无序列表")
	case "numbered":
		return i18n.T("有序列表")
	case "callout":
		return i18n.T("高亮块")
	case "toggle":
		return i18n.T("折叠块")
	}
	return i18n.T("正文")
}

func (e *Editor) Focused() bool { return e.focused }

// contentSpanAt returns the horizontal bounds of editable content at y in
// surface coordinates: the standard prose column, widened for any wide table
// spanning past the column margins at that vertical position.
func (e *Editor) contentSpanAt(y float32) (left, right float32) {
	left = e.padding
	right = e.padding + e.bodyWidth()
	for i := range e.decorationSpace.between(y-2, y+2) {
		d := *e.indexedDecoration(i)
		if d.kind == "table" && y >= d.rect.Y && y <= d.rect.Y+d.rect.H {
			left = min(left, d.rect.X)
			right = max(right, d.rect.X+d.rect.W)
		}
	}
	return left, right
}

// inSideMargin reports whether (x, y) lies in the left or right page margin
// outside the editable content column at y.
func (e *Editor) inSideMargin(x, y float32) bool {
	left, right := e.contentSpanAt(y)
	return x < left || x > right
}

// inInlineMathPopover reports whether (x, y) lies inside the active inline
// math editor popover.
func (e *Editor) inInlineMathPopover(x, y float32) bool {
	pop := e.inlinePopRect
	return e.inlinePopLayout != nil && pop.W > 0 &&
		x >= pop.X && x <= pop.X+pop.W && y >= pop.Y && y <= pop.Y+pop.H
}

// TouchEditing reports whether a TouchMode editor is currently accepting text input.
func (e *Editor) TouchEditing() bool { return e.touchEditing }

// EnterTouchEdit switches a TouchMode editor into active text editing and requests focus.
func (e *Editor) EnterTouchEdit() {
	if e.ReadOnly {
		return
	}
	e.touchEditing = true
	e.RequestFocus = true
}

// ExitTouchEdit returns a TouchMode editor to browse mode and blurs the writing surface.
func (e *Editor) ExitTouchEdit() {
	if !e.touchEditing {
		return
	}
	e.touchEditing = false
	e.RequestFocus = false
	e.blur()
}

func (e *Editor) touchBrowseActive() bool { return e.touchMode && !e.touchEditing }

func (e *Editor) acceptsTextInput() bool { return !e.touchMode || (!e.ReadOnly && e.touchEditing) }

// blur exits active editing on the writing surface, hiding the caret and
// dismissing transient block, formula, and menu states.
func (e *Editor) blur() {
	e.UnmarkText()
	if p, ok := e.pendingImagePair(); ok {
		e.compileTypedImage(p.end + 1)
	}
	e.FlushNoteSection()
	if e.Anchor != e.Caret {
		e.SetSelection(e.Caret, e.Caret)
	}
	e.clearBlocks()
	e.touchHandleDrag = touchHandleDragState{}
	e.blocks.marquee, e.blocks.marqueeArm = false, false
	e.dragging = false
	e.pressedCodeID = ""
	e.pendingLink = linkSpan{}
	e.pendingToggleID = ""
	e.inlineEditing = ""
	e.inlineMath = inlineMathEdit{}
	e.inlinePopRect = ui.Rect{}
	e.inlinePopLayout = nil
	e.inlineScroll = inlineSourceScroll{}
	e.sourcePreview = sourcePreview{}
	e.mathEditing, e.mermaidEditing = "", ""
	e.slashOpen = false
	e.resetSlashSub()
	e.wiki.open = false
	e.complete.open = false
	e.menuOpen, e.menuID, e.menuSub = false, "", ""
	e.ctxMenuOpen = false
	e.selTurnOpen, e.selAlignOpen = false, false
	e.colorOpen, e.langOpen, e.listNumOpen = false, false, false
	e.linkOpen = false
	e.markPop = markPopover{}
	e.annotatePanel = false
	e.tableSel = tableSelection{}
	e.cellFillOpen = false
	e.closeHeader()
	e.commitFrontmatterEdit()
	if e.imageCaptionID != "" {
		e.imageCaptionID = ""
		e.ready = false
	}
	e.focused = false
	e.RequestFocus = false
	e.blurStage = blurHold
}

// listNumber writes n as nested ordered lists count: 1, a, i by depth.
func listNumber(n, indent int) string {
	switch indent % 3 {
	case 1:
		out := ""
		for n > 0 {
			n--
			out = string(rune('a'+n%26)) + out
			n /= 26
		}
		return out
	case 2:
		var out strings.Builder
		for _, v := range []struct {
			value int
			digit string
		}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
			for n >= v.value {
				out.WriteString(v.digit)
				n -= v.value
			}
		}
		return out.String()
	}
	return fmt.Sprint(n)
}

// toggleFold folds or unfolds block id; a caret folded away moves to the
// end of the block that hides it.
func (e *Editor) toggleFold(id string) {
	if b := e.blockByID(id); b != nil && b.Folded {
		e.unfoldPending = true
	}
	e.Engine.ToggleFold(id)
	e.sync()
	leaf := e.Engine.LeafAt(e.Caret)
	hidden := e.Doc.HiddenBlocks()
	if hidden[leaf.Owner] == id || hidden[leaf.Block.ID] == id {
		for _, l := range e.Doc.Leaves() {
			if l.Block.ID == id {
				e.SetSelection(l.End, l.End)
			}
		}
	}
}

// revealCaret unfolds a section the caret has moved into, as by arrow keys,
// undo or a search, so the caret is never inside folded text.
func (e *Editor) revealCaret() {
	key := [2]uint64{e.Revision(), uint64(e.Caret)}
	if key == e.revealKey {
		return
	}
	e.revealKey = key
	leaf := e.Engine.LeafAt(e.Caret)
	if e.Engine.Reveal(leaf.Owner) || e.Engine.Reveal(leaf.Block.ID) {
		e.unfoldPending = true
		e.sync()
		e.ready = false
		e.revealKey = [2]uint64{e.Revision(), uint64(e.Caret)}
	}
}

// ToggleFoldAtCaret folds or unfolds the heading, list item, toggle or code
// block holding the caret.
func (e *Editor) ToggleFoldAtCaret() {
	leaf := e.Engine.LeafAt(e.Caret)
	if isNormalCodeBlock(leaf.Block) {
		e.ToggleCodeFold(leaf.Block.ID)
		return
	}
	e.toggleFold(leaf.Block.ID)
}

// UnfoldAll opens every folded heading, list item, toggle and code block.
func (e *Editor) UnfoldAll() {
	changed := false
	var walk func([]*document.Block)
	walk = func(blocks []*document.Block) {
		for _, b := range blocks {
			if b.Folded {
				e.unfoldPending = true
				e.Engine.ToggleFold(b.ID)
				changed = true
			}
			walk(b.Children)
		}
	}
	walk(e.Doc.Blocks)
	if changed {
		e.ready = false
	}
	e.sync()
}

// columnWidth is the text column's width: the reader's, kept between 560
// and 1200, or 820.
func columnWidth(w float32) float32 {
	if w <= 0 {
		return 820
	}
	return max(560, min(1200, w))
}

// bodyFamily is the family list body text is set in.
func bodyFamily(family string) string {
	if family == "" {
		return "system-ui"
	}
	return family
}

// Padding is the left margin of the page's text column, as last laid out.
func (e *Editor) Padding() float32 { return e.padding }

// BodyWidth is the width of the prose column between the page margins, as last laid out.
func (e *Editor) BodyWidth() float32 { return e.bodyWidth() }

// bodyWidth returns the prose column width between the left and right page margins.
func (e *Editor) bodyWidth() float32 {
	return max(80, e.width-e.padding-e.rightPadding)
}

// paintKeycaps draws 3-layer rounded 3D keycap surfaces behind Style.Kbd stretches.
func (e *Editor) paintKeycaps(p *ui.Painter, bounds ui.Rect, r row) {
	if r.layout == nil || r.mathHidden || r.mermaidHidden || r.leaf.Block == nil || r.leaf.Block.Kind == "code" || r.leaf.Block.Kind == "math" || r.leaf.Block.Kind == "raw" {
		return
	}
	runs := kbdRuns(r.leaf.Block.Runs)
	if len(runs) == 0 {
		return
	}
	size := r.size
	if size <= 0 {
		size = 16
	}
	for _, kr := range runs {
		rects := r.layout.SelectionRects(ui.TextInputRange{Start: kr.start, End: kr.end})
		if k := len(rects) - 1; k >= 0 && kr.trimLast {
			rects[k].W -= trailingPadAt(r.leaf.Block.Runs, kr.end, size)
		}
		for _, rect := range rects {
			if rect.W < 1 || rect.H <= 0 {
				continue
			}
			faceX := bounds.X + r.x + rect.X - 3.5
			faceW := rect.W + 7
			faceH := min(rect.H-1, max(15, size*0.84*1.55))
			faceY := bounds.Y + r.y + rect.Y + (rect.H-faceH)/2 - 0.5
			const rad = float32(4.5)
			p.Fill(ui.Rect{X: faceX, Y: faceY + 1.5, W: faceW, H: faceH}, e.page.CodeBorder, rad)
			p.Fill(ui.Rect{X: faceX, Y: faceY, W: faceW, H: faceH}, e.page.Popover, rad)
			p.Stroke(ui.Rect{X: faceX, Y: faceY, W: faceW, H: faceH}, e.page.CodeBorder, rad, 1)
		}
	}
}
