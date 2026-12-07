package editor

// The slash menu, the block menu and the bar over a selection: a 248 wide
// Liquid Glass popover matching bodyContextMenu (a single-row quick-insert
// strip, 30 tall rows, cascading side submenus and a sliding highlight pill),
// a block handle menu, and a 40 tall selection bar of 24 buttons.

import (
	"fmt"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
)

const (
	menuWidth         = 248
	slashSubMenuWidth = 196
	slashMaxH         = 351
	gridCols          = 6
)

type slashCategorySpec struct {
	id     string
	title  string
	search string
	icon   *ui.SVG
}

// Slash menu submenu categories shown in the default "/" state.
var slashCategories = []slashCategorySpec{
	{id: "media", title: "媒体与文档", search: "媒体 文件 文档 嵌入 media file document embed meiti wenjian wendang qianru", icon: iconImage},
	{id: "diagrams", title: "图表与白板", search: "图表 图形 白板 画布 diagram chart whiteboard canvas tubiao baiban huabu", icon: iconShapes},
	{id: "database", title: "数据库", search: "数据库 多维表格 database table shujuku sjk", icon: iconDatabase},
}

// insertion is an item of the slash menu and the block type menus.
type insertion struct {
	name, kind, search string
	level              int
	icon               *ui.SVG
	// tint names the icon's color in the slash menu's rows.
	tint string
	// md is the Markdown shortcut, shown in tooltips.
	md string
	// hint is the short right-aligned Markdown symbol shown in slash rows.
	hint string
	// category names the default slash menu submenu ("blocks", "media",
	// "diagrams", "database"), "" for top-level or search-only items.
	category string
}

var insertions = []insertion{
	{name: "正文", kind: "paragraph", search: "text paragraph zhengwen zw wenben", icon: iconParagraph, tint: "blue"},
	{name: "一级标题", kind: "heading", level: 1, search: "h1 heading title yijibiaoti yjbt", icon: iconHeading1, tint: "blue", md: "# 空格", hint: "#"},
	{name: "二级标题", kind: "heading", level: 2, search: "h2 heading erjibiaoti ejbt", icon: iconHeading2, tint: "blue", md: "## 空格", hint: "##"},
	{name: "三级标题", kind: "heading", level: 3, search: "h3 heading sanjibiaoti sjbt", icon: iconHeading3, tint: "blue", md: "### 空格", hint: "###"},
	{name: "四级标题", kind: "heading", level: 4, search: "h4 heading sijibiaoti sjbt", icon: iconHeading4, tint: "blue", md: "#### 空格", hint: "####"},
	{name: "五级标题", kind: "heading", level: 5, search: "h5 heading wujibiaoti wjbt", icon: iconHeading5, tint: "blue", md: "##### 空格", hint: "#####"},
	{name: "有序列表", kind: "numbered", search: "ordered numbered list youxuliebiao yxlb", icon: iconOrdered, tint: "indigo", md: "1. 空格", hint: "1."},
	{name: "无序列表", kind: "bullet", search: "bullet unordered list wuxuliebiao wxlb", icon: iconList, tint: "indigo", md: "- 空格", hint: "-"},
	{name: "任务", kind: "task", search: "todo task renwu rw", icon: iconTodo, tint: "indigo", md: "[] 空格", hint: "[]"},
	{name: "代码块", kind: "code", search: "code daimakuai dmk", icon: iconCodeBlock, tint: "green", md: "``` 空格", hint: "```"},
	{name: "引用", kind: "quote", search: "quote yinyong yy cite", icon: iconQuote, tint: "blue", md: "> 空格", hint: ">"},
	{name: "高亮块", kind: "callout", search: "callout gaoliangkuai glk highlight", icon: iconBulb, tint: "orange"},
	{name: "分隔线", kind: "rule", search: "divider rule fengexian fgx line", icon: iconRule, tint: "orange", md: "---", hint: "---"},
	{name: "图片", kind: "image", search: "image picture tupian tp", icon: iconImage, tint: "yellow", category: "media"},
	{name: "PDF 文档", kind: "pdf", search: "pdf document paper slide wendang wd", icon: iconFileDoc, tint: "orange", category: "media"},
	{name: "EPUB 电子书", kind: "epub", search: "epub book ebook dianzishu dzs yuedu", icon: iconBookOpen, tint: "teal", category: "media"},
	{name: "HTML 文档", kind: "html", search: "html htm web page wangye wy", icon: iconFileCode, tint: "blue", category: "media"},
	{name: "表格", kind: "table", search: "table biaoge bg", icon: iconTable, tint: "teal"},
	{name: "折叠块", kind: "toggle", search: "toggle details fold collapse zhediekuai zdk zhedie", icon: iconToggle, tint: "indigo"},
	{name: "分栏", kind: "columns", search: "columns grid fenlan fl shuanglan", icon: iconColumns, tint: "indigo"},
	{name: "公式", kind: "math", search: "math formula equation latex tex gongshi gs", icon: iconSigma, tint: "teal", md: "$$", hint: "$$"},
	{name: "流程图", kind: "mermaid-flow", search: "mermaid flowchart graph diagram liuchengtu lct", icon: iconWorkflow, tint: "teal", md: "```mermaid", category: "diagrams"},
	{name: "时序图", kind: "mermaid-seq", search: "mermaid sequence diagram shixutu sxt", icon: iconSequence, tint: "teal", category: "diagrams"},
	{name: "状态图", kind: "mermaid-state", search: "mermaid state statediagram diagram zhuangtaitu ztt", icon: iconState, tint: "teal", category: "diagrams"},
	{name: "手绘白板", kind: "whiteboard", search: "whiteboard excalidraw sketch canvas draw baiban bb shouhui sh", icon: iconWhiteboard, tint: "indigo", md: "```excalidraw", category: "diagrams"},
	{name: "关联数据库视图", kind: "db-link", search: "database linked view db guanlianshitu glst shujuku sjk", icon: iconDatabase, tint: "blue", md: "<!-- arcmd-db:view -->", category: "database"},
	{name: "内嵌数据库", kind: "db-new", search: "database embed inline db neiqianshujuku nqsjk", icon: iconDatabase, tint: "teal", category: "database"},
	{name: "链接到文档", kind: "wiki", search: "wiki link backlink shuanglian sl lianjie wendang", icon: iconLink, tint: "blue", md: "[[", hint: "[["},
}

type insertionRef struct {
	kind  string
	level int
}

var (
	slashQuickRefs = []insertionRef{
		{kind: "heading", level: 1},
		{kind: "heading", level: 2},
		{kind: "heading", level: 3},
		{kind: "heading", level: 4},
		{kind: "heading", level: 5},
		{kind: "numbered"},
		{kind: "bullet"},
		{kind: "task"},
		{kind: "code"},
		{kind: "quote"},
		{kind: "callout"},
		{kind: "rule"},
	}
	slashDirectRefs = []insertionRef{
		{kind: "table"},
		{kind: "toggle"},
		{kind: "columns"},
		{kind: "math"},
		{kind: "wiki"},
	}
	slashSubmenuRefs = map[string][]insertionRef{
		"media": {
			{kind: "image"},
			{kind: "pdf"},
			{kind: "epub"},
			{kind: "html"},
		},
		"diagrams": {
			{kind: "mermaid-flow"},
			{kind: "mermaid-seq"},
			{kind: "mermaid-state"},
			{kind: "whiteboard"},
		},
		"database": {
			{kind: "db-link"},
			{kind: "db-new"},
		},
	}
)

func insertionByRef(ref insertionRef) (insertion, bool) {
	for _, it := range insertions {
		if it.kind == ref.kind && (ref.kind != "heading" || it.level == ref.level) {
			return it, true
		}
	}
	return insertion{}, false
}

// label is the item's name in the language shown.
func (it insertion) label() string { return i18n.T(it.name) }

// tooltip returns the hover tooltip for icon-only buttons, appending the
// Markdown shortcut when any.
func (it insertion) tooltip() string {
	if it.md == "" {
		return it.label()
	}
	return it.label() + "\n" + i18n.T("Markdown：") + i18n.T(it.md)
}

// rowTooltip returns a tooltip for text menu rows only when there is a
// Markdown shortcut to reveal, matching bodyContextMenu's Insert submenu.
func (it insertion) rowTooltip() string {
	if it.md == "" {
		return ""
	}
	return it.tooltip()
}

// slashSubmenu holds a cascading category in the default "/" menu.
type slashSubmenu struct {
	id    string
	title string
	icon  *ui.SVG
	items []insertion
}

func (s *slashSubmenu) label() string { return i18n.T(s.title) }

// slashEntry is a quick-strip icon, direct row, submenu trigger, or filtered
// result row of the slash menu.
type slashEntry struct {
	item    insertion
	grid    bool
	submenu *slashSubmenu
}

func (e *Editor) slashItemAvailable(it insertion) bool {
	switch it.kind {
	case "image":
		return e.attach != nil
	case "pdf":
		return e.attachPDF != nil
	case "epub":
		return e.attachEPUB != nil
	case "html":
		return e.attachHTML != nil
	case "db-link":
		return e.listDatabases != nil
	case "db-new":
		return e.createDatabase != nil
	default:
		return true
	}
}

func slashCategorySearch(it insertion) string {
	if it.category != "" {
		for _, cat := range slashCategories {
			if cat.id == it.category {
				return i18n.T(cat.title) + " " + cat.search + " 常用 common changyong cy"
			}
		}
	}
	switch it.kind {
	case "table", "toggle", "columns", "math", "wiki":
		return "常用 布局 common layout changyong cy buju"
	default:
		return "基础 basic jichu jc"
	}
}

// slashEntries are the slash menu's items in order: with nothing typed,
// the single-row quick strip, direct high-frequency rows, and categorized
// submenus; else flattened matches across all items, best first —
// name before category, prefix before substring.
func (e *Editor) slashEntries() []slashEntry {
	var out []slashEntry
	q := strings.ToLower(strings.TrimSpace(e.slashQuery))
	if q == "" {
		for _, ref := range slashQuickRefs {
			if it, ok := insertionByRef(ref); ok && e.slashItemAvailable(it) {
				out = append(out, slashEntry{item: it, grid: true})
			}
		}
		for _, ref := range slashDirectRefs {
			if it, ok := insertionByRef(ref); ok && e.slashItemAvailable(it) {
				out = append(out, slashEntry{item: it})
			}
		}
		for _, cat := range slashCategories {
			var items []insertion
			for _, ref := range slashSubmenuRefs[cat.id] {
				if it, ok := insertionByRef(ref); ok && e.slashItemAvailable(it) {
					items = append(items, it)
				}
			}
			if len(items) == 0 {
				continue
			}
			out = append(out, slashEntry{
				submenu: &slashSubmenu{
					id:    cat.id,
					title: cat.title,
					icon:  cat.icon,
					items: items,
				},
			})
		}
		return out
	}
	ranked := [4][]slashEntry{}
	for _, it := range insertions {
		if !e.slashItemAvailable(it) {
			continue
		}
		words := strings.Fields(strings.ToLower(it.label() + " " + it.search))
		group := strings.Fields(strings.ToLower(slashCategorySearch(it)))
		prefix := func(ws []string) bool {
			for _, w := range ws {
				if strings.HasPrefix(w, q) {
					return true
				}
			}
			return false
		}
		contains := func(ws []string) bool { return strings.Contains(strings.Join(ws, " "), q) }
		switch {
		case prefix(words):
			ranked[0] = append(ranked[0], slashEntry{item: it})
		case prefix(group):
			ranked[1] = append(ranked[1], slashEntry{item: it})
		case contains(words):
			ranked[2] = append(ranked[2], slashEntry{item: it})
		case contains(group):
			ranked[3] = append(ranked[3], slashEntry{item: it})
		}
	}
	for _, r := range ranked {
		out = append(out, r...)
	}
	return out
}

// tint is the color of a slash row's icon.
func (e *Editor) tint(name string) ui.Color {
	if c, ok := e.page.Tints[name]; ok {
		return c
	}
	return e.page.Marker
}

var popoverTransition = ui.ElementTransition{
	Duration: 110 * time.Millisecond,
	Position: true,
	Size:     true,
	Colors:   true,
	Enter:    &ui.Motion{Opacity: 0.9, Scale: 0.96, Y: 3},
}

func slidingPill(c *ui.Context, match any, fill ui.Color, radius float32) {
	ui.Box(c.Key("active-pill")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
		Radius(radius).Background(fill).PassThrough().
		Transition(ui.ElementTransition{Duration: 95 * time.Millisecond, Match: match})
}

// popover styles a floating panel : a hairline, radius 6, a
// soft drop, and smooth position/size/enter transitions.
func (e *Editor) popover(c *ui.Context, el ui.Element) ui.Element {
	t := c.Theme()
	return el.Background(e.page.Popover).Border(1, t.Border).Radius(6).Shadow(0, 4, 16, 0, t.Text.Alpha(.12)).Transition(popoverTransition).KeepFocus()
}

// menuRow is a 32 tall row: an 18 icon, the label, an optional hint.
func (e *Editor) menuRow(c *ui.Context, key string, icon *ui.SVG, iconColor ui.Color, label, hint string, on bool) ui.Element {
	t := c.Theme()
	row := ui.ButtonBase(c.Key(key)).Height(32).PaddingX(8).Radius(4).KeepFocus().Label(label).Cursor(ui.CursorPointer)
	if on || row.Hovered() {
		row.Background(e.page.Hover)
	}
	row.Children(func() {
		ui.Row(c).Grow(1).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).FontSize(18).TextColor(iconColor)
			ui.Text(c, label).FontSize(14).TextColor(t.Text).Grow(1).NoWrap()
			switch hint {
			case "":
			case "›":
				ui.Icon(c, iconChevronRight).FontSize(14).TextColor(e.page.Caption)
			default:
				ui.Text(c, hint).FontSize(12).TextColor(e.page.Caption).NoWrap()
			}
		})
	})
	return row
}

// menuSeparator is a hairline between groups of rows.
func menuSeparator(c *ui.Context) {
	ui.Box(c).Height(1).Margin(4, 0).Background(c.Theme().Border)
}

type glassRowOpts struct {
	subOpen bool
	checked bool
	danger  bool
}

// glassMenuRow is a 32 tall Liquid Glass menu row matching bodyContextMenu:
// 15px Lucide icon, 13px label, optional shortcut/chevron or trailing check,
// accent capsule highlight on hover/active submenu, and red danger capsule.
func (e *Editor) glassMenuRow(c *ui.Context, key string, icon *ui.SVG, iconTint ui.Color, label, hint string, opts glassRowOpts, pal glassMenuPalette) ui.Element {
	row := ui.ButtonBase(c.Key(key)).Height(32).Padding(0, 10).Radius(contextRowRadius).KeepFocus().Label(label).Cursor(ui.CursorPointer)
	hi := opts.subOpen || row.Hovered()
	fg, ic, mut := pal.text, iconTint, pal.muted
	if ic.A == 0 {
		ic = pal.icon
	}
	checkCol := pal.accent
	switch {
	case opts.danger && hi:
		row.Background(pal.dangerFill)
		fg, ic, mut = pal.onDanger, pal.onDanger, pal.onDanger.Alpha(0.84)
	case opts.danger:
		fg, ic = pal.dangerInk, pal.dangerInk
	case hi:
		row.Background(pal.accent)
		fg, ic, mut, checkCol = pal.onAccent, pal.onAccent, pal.onAccentMuted, pal.onAccent
	case opts.checked && iconTint.A == 0:
		ic = pal.accent
	}
	row.Children(func() {
		ui.Row(c).Grow(1).Gap(10).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Icon(c, icon).FontSize(15).TextColor(ic).Shrink(0)
			ui.Text(c, label).FontSize(13).TextColor(fg).Grow(1).MinWidth(0).SingleLine()
			if opts.checked {
				ui.Icon(c, iconCheck).FontSize(13.5).TextColor(checkCol).Shrink(0)
			}
			switch hint {
			case "":
			case "›":
				ui.Icon(c, iconChevronRight).FontSize(13).TextColor(mut).Shrink(0)
			default:
				ui.Text(c, hint).FontSize(11.5).TextColor(mut).NoWrap().Shrink(0)
			}
		})
	})
	return row
}

// gridCell is a 30×28 icon button of the block menus' grids,
// matching bodyContextMenu's quick-format strip geometry and capsule states.
func (e *Editor) gridCell(c *ui.Context, key string, it insertion, selected, active, pointerAccent bool, pal glassMenuPalette) ui.Element {
	cell := ui.ButtonBase(c.Key(key)).Size(30, 28).Radius(contextRowRadius).Center().Label(it.label()).Tooltip(it.tooltip()).KeepFocus().Cursor(ui.CursorPointer)
	color := pal.icon
	switch {
	case selected:
		cell.Background(pal.accent)
		color = pal.onAccent
	case pointerAccent && cell.Hovered():
		cell.Background(pal.accent)
		color = pal.onAccent
	case active:
		cell.Background(pal.quickActiveBg)
		color = pal.quickActiveInk
	case cell.Hovered():
		cell.Background(pal.hoverBg)
		color = pal.text
	}
	cell.Children(func() {
		ui.Icon(c, it.icon).FontSize(16).TextColor(color)
	})
	return cell
}

// iconGrid lays cells out six to a row, spread across the menu.
func iconGrid[T any](c *ui.Context, items []T, cell func(i int, item T)) {
	ui.Column(c).Gap(4).PaddingX(2).Margin(0, 0, 4, 0).Children(func() {
		for start := 0; start < len(items); start += gridCols {
			ui.Row(c.Key(start)).Justify(ui.SpaceBetween).Children(func() {
				for i := start; i < min(start+gridCols, len(items)); i++ {
					cell(i, items[i])
				}
				for i := len(items); i < start+gridCols; i++ {
					ui.Box(c.Key(i)).Size(30, 28)
				}
			})
		}
	})
}

// placeMenu positions a floating menu of size w×h near anchor within the
// window: below by default, flipping above when it would clip the bottom edge,
// keeping strictly to the larger side when neither side fits full height (above
// minSideH) so the anchor stays uncovered, and clamping with maxH so tall menus
// remain reachable via inner scrolling.
func placeMenu(anchor ui.Rect, w, h, gap, windowW, windowH float32) (x, y, maxH float32) {
	const margin = 8
	const minSideH = 180
	windowLimit := max(48, windowH-2*margin)
	x = max(margin, min(anchor.X, windowW-w-12))
	below := anchor.Y + anchor.H + gap
	roomBelow := windowH - margin - below
	roomAbove := anchor.Y - gap - margin
	switch {
	case min(h, windowLimit) <= roomBelow:
		maxH = min(windowLimit, roomBelow)
		y = below
	case min(h, windowLimit) <= roomAbove:
		maxH = min(windowLimit, roomAbove)
		shownH := min(h, maxH)
		y = anchor.Y - shownH - gap
	case max(roomAbove, roomBelow) >= minSideH:
		if roomAbove > roomBelow {
			maxH = min(windowLimit, roomAbove)
			shownH := min(h, maxH)
			y = max(margin, anchor.Y-shownH-gap)
		} else {
			maxH = min(windowLimit, roomBelow)
			y = below
		}
	default:
		maxH = windowLimit
		shownH := min(h, maxH)
		if roomAbove > roomBelow {
			y = max(margin, anchor.Y-shownH-gap)
		} else {
			y = min(below, windowH-margin-shownH)
		}
		y = max(margin, min(y, windowH-margin-shownH))
	}
	return x, y, maxH
}

type slashMenuLocalKey struct{}

type slashMenuLocal struct {
	initialized bool
	lastWinPtr  ui.Point
	hoveredMain int
	hoveredSub  int
}

func slashDefaultMenuHeight(entries []slashEntry) float32 {
	// Outer border (2) + inner vertical padding (12).
	h := float32(14)
	gridCount, directCount, subCount := 0, 0, 0
	for _, en := range entries {
		switch {
		case en.grid:
			gridCount++
		case en.submenu != nil:
			subCount++
		default:
			directCount++
		}
	}
	sections := 0
	if gridCount > 0 {
		rows := (gridCount + gridCols - 1) / gridCols
		h += float32(rows)*28 + float32(rows-1)*2 + 2 // 28 icon cell + 2 row gap + 2 vertical strip padding
		sections++
	}
	if directCount > 0 {
		h += float32(directCount)*contextRowHeight + float32(directCount-1)*2
		sections++
	}
	if subCount > 0 {
		h += float32(subCount)*contextRowHeight + float32(subCount-1)*2
		sections++
	}
	if sections > 1 {
		// Gap(2) + glassMenuSeparator(1+3+3=7) + Gap(2) per section break.
		h += float32(sections-1) * 11
	}
	return h
}

func slashSubmenuHeight(sub *slashSubmenu) float32 {
	if sub == nil || len(sub.items) == 0 {
		return 44
	}
	n := len(sub.items)
	return float32(14) + float32(n)*contextRowHeight + float32(n-1)*2
}

func findSlashSubmenu(entries []slashEntry, id string) (*slashSubmenu, int) {
	if id == "" {
		return nil, -1
	}
	for i, en := range entries {
		if en.submenu != nil && en.submenu.id == id {
			return en.submenu, i
		}
	}
	return nil, -1
}

// slashQuickButton is a 34×28 quick-insert icon button in the slash menu's top
// 2×6 quick strip. The highlight pill is painted behind the strip by
// paintGlassMenuPill.
func (e *Editor) slashQuickButton(c *ui.Context, key string, it insertion, selected bool, pal glassMenuPalette) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).Size(34, 28).Radius(contextRowRadius).Center().
		Label(it.label()).Tooltip(it.tooltip()).KeepFocus().Cursor(ui.CursorPointer)
	ic := pal.icon
	if selected {
		ic = pal.onAccent
	}
	btn.Children(func() {
		ui.Icon(c, it.icon).FontSize(16).TextColor(ic)
	})
	return btn
}

// slashMenuRow is a 30 tall Liquid Glass row matching bodyContextMenu: 15px
// Lucide icon, 13px label, optional muted shortcut hint or submenu chevron.
// Highlight fills are painted behind the row by paintGlassMenuPill.
func (e *Editor) slashMenuRow(c *ui.Context, key string, icon *ui.SVG, iconTint ui.Color, label, hint, tip string, selected, dimmed, submenu bool, pal glassMenuPalette) ui.Element {
	row := ui.ButtonBase(c.Key(key)).Height(contextRowHeight).Padding(0, 10).Radius(contextRowRadius).
		KeepFocus().Label(label).Cursor(ui.CursorPointer)
	if tip != "" {
		row.Tooltip(tip)
	}
	fg, ic, mut := pal.text, iconTint, pal.muted
	if ic.A == 0 {
		ic = pal.icon
	}
	if selected && !dimmed {
		fg, ic, mut = pal.onAccent, pal.onAccent, pal.onAccentMuted
	}
	row.Children(func() {
		ui.Row(c).Grow(1).Gap(10).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Icon(c, icon).FontSize(15).TextColor(ic).Shrink(0)
			ui.Text(c, label).FontSize(13).TextColor(fg).Grow(1).MinWidth(0).SingleLine()
			if hint != "" {
				ui.Text(c, hint).FontSize(11.5).TextColor(mut).NoWrap().Shrink(0).MarginStart(12)
			}
			if submenu {
				ui.Icon(c, iconChevronRight).FontSize(13).TextColor(mut).Shrink(0)
			}
		})
	})
	return row
}

// slashMenu is the "/" menu at the caret: a compact Liquid Glass panel matching
// bodyContextMenu with a single-row quick-insert strip, direct frequent items,
// cascading side submenus, a sliding highlight pill, and flattened live search.
func (e *Editor) slashMenu(c *ui.Context, surface ui.Element) {
	if !e.slashOpen || !e.focused {
		return
	}
	t := c.Theme()
	bounds := e.surfaceBounds(surface)
	caret, _, _ := e.BoundsForRange(e.Selection().Range)
	entries := e.slashEntries()
	filtered := strings.TrimSpace(e.slashQuery) != ""
	if len(entries) == 0 {
		e.slashIndex = 0
		e.resetSlashSub()
	} else {
		e.slashIndex = max(0, min(e.slashIndex, len(entries)-1))
	}

	activeSub, _ := findSlashSubmenu(entries, e.slashSub)
	if filtered || activeSub == nil {
		e.resetSlashSub()
		activeSub = nil
	} else if e.slashSubIndex >= len(activeSub.items) {
		e.slashSubIndex = len(activeSub.items) - 1
	}

	windowW, windowH := c.Size()
	var naturalH float32
	if filtered {
		naturalH = min(float32(slashMaxH), float32(max(1, len(entries)))*(contextRowHeight+2)+12)
	} else {
		naturalH = slashDefaultMenuHeight(entries)
	}
	anchor := ui.Rect{X: bounds.X + caret.X, Y: bounds.Y + caret.Y, W: caret.W, H: caret.H}
	x, y, maxH := placeMenu(anchor, menuWidth, naturalH, 4, windowW, windowH)

	ui.Overlay(c, func() {
		menu := ui.Column(c.Key("slash-menu")).Absolute().Left(x).Top(y).Width(menuWidth)
		mainFrame := &glassMenuPanelFrame{level: 0}
		mainPill := ui.Local(menu, glassMenuPillKey{}, func() glassMenuPillState { return glassMenuPillState{} })
		ptr := ui.Local(menu, slashMenuLocalKey{}, func() slashMenuLocal {
			return slashMenuLocal{hoveredMain: -1, hoveredSub: -1}
		})
		subHasHi := activeSub != nil && e.slashSubIndex >= 0

		var pal glassMenuPalette
		panel, pal := e.glassPopover(c, menu, func(pt *ui.Painter, r ui.Rect) {
			tgt := mainFrame.resolveTarget(r, subHasHi, pal.accent, pal.dangerFill, t.SurfaceHover)
			paintGlassMenuPill(pt, r, contextMenuRadius, mainPill, tgt)
		})

		curHoverMain := -1
		curHoverSub := -1
		var subTriggerEl ui.Element
		var subTriggerOffset float32

		panel.Children(func() {
			ui.Scroll(c.Key("slash-scroll")).MaxHeight(min(float32(slashMaxH), maxH) - 2).TrackScroll(&e.slashScroll).Children(func() {
				topAnchor := ui.Box(c.Key("slash-top")).Height(0)
				var selectedEl ui.Element
				var hasSelected bool
				ui.Column(c).Padding(6).Gap(2).Children(func() {
					if len(entries) == 0 {
						ui.Row(c).Height(contextRowHeight).Padding(0, 10).AlignItems(ui.Center).Children(func() {
							ui.Text(c, i18n.T("未能找到相关结果")).FontSize(13).TextColor(pal.muted)
						})
						return
					}
					run := func(it insertion) { e.insertItem(it) }
					var grid []int
					for i, en := range entries {
						if en.grid {
							grid = append(grid, i)
						}
					}
					yOff := float32(7) // 1px border + 6px top padding
					if len(grid) > 0 {
						rows := (len(grid) + gridCols - 1) / gridCols
						ui.Column(c.Key("slash-quick")).Gap(2).Padding(1, 2).Children(func() {
							for start := 0; start < len(grid); start += gridCols {
								ui.Row(c.Key(start)).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
									for _, i := range grid[start:min(start+gridCols, len(grid))] {
										it := entries[i].item
										selected := i == e.slashIndex
										btn := e.slashQuickButton(c, "slash:"+it.label(), it, selected, pal)
										if selected {
											mainFrame.hasHi = true
											mainFrame.hiItem = btn
											mainFrame.hiRow = i
											selectedEl, hasSelected = btn, true
										}
										if btn.Hovered() {
											curHoverMain = i
										}
										if btn.Clicked() {
											run(it)
										}
									}
									for pad := len(grid); pad < start+gridCols; pad++ {
										ui.Box(c.Key(pad)).Size(34, 28)
									}
								})
							}
						})
						yOff += float32(rows)*28 + float32(rows-1)*2 + 2
						if len(grid) < len(entries) {
							glassMenuSeparator(c, pal)
							yOff += 11
						}
					}

					prevSub := false
					seenDirect := false
					for i, en := range entries {
						if en.grid {
							continue
						}
						if en.submenu != nil && !prevSub && seenDirect {
							glassMenuSeparator(c, pal)
							yOff += 11
						}
						selected := i == e.slashIndex
						var row ui.Element
						if en.submenu != nil {
							prevSub = true
							sub := en.submenu
							dimmed := selected && subHasHi && activeSub != nil && sub.id == activeSub.id
							row = e.slashMenuRow(c, "slash-sub:"+sub.id, sub.icon, ui.Color{}, sub.label(), "", "", selected, dimmed, true, pal)
							if activeSub != nil && sub.id == activeSub.id {
								subTriggerEl = row
								subTriggerOffset = yOff
							}
							if row.Clicked() {
								e.slashIndex = i
								e.slashSub = sub.id
								e.slashSubIndex = 0
								e.slashSubKey = true
								c.AnimationFrame()
							}
						} else {
							seenDirect = true
							it := en.item
							row = e.slashMenuRow(c, "slash-row:"+it.label(), it.icon, e.tint(it.tint), it.label(), it.hint, it.rowTooltip(), selected, false, false, pal)
							if row.Clicked() {
								run(it)
							}
						}
						if selected {
							mainFrame.hasHi = true
							mainFrame.hiItem = row
							mainFrame.hiRow = i
							selectedEl, hasSelected = row, true
						}
						if row.Hovered() {
							curHoverMain = i
						}
						yOff += contextRowHeight + 2
					}
				})
				bottomAnchor := ui.Box(c.Key("slash-bottom")).Height(0)
				if e.slashReveal {
					e.slashReveal = false
					if len(entries) > 0 {
						if e.slashIndex == 0 || entries[e.slashIndex].grid {
							topAnchor.ScrollIntoView()
						} else if e.slashIndex == len(entries)-1 {
							bottomAnchor.ScrollIntoView()
						}
						if hasSelected {
							selectedEl.ScrollIntoView()
						}
					}
				}
			})
		})

		var subMenu ui.Element
		if activeSub != nil {
			triggerY := y + subTriggerOffset - e.slashScroll.Y
			if b := subTriggerEl.LayoutBounds(); b.H > 0 {
				triggerY = b.Y
			}
			sideX := x + menuWidth + 4
			if sideX+slashSubMenuWidth > windowW-8 {
				if x-slashSubMenuWidth-4 >= 8 {
					sideX = x - slashSubMenuWidth - 4
				} else {
					sideX = max(8, windowW-slashSubMenuWidth-8)
				}
			}
			sideMaxH := max(48, windowH-16)
			sideH := min(slashSubmenuHeight(activeSub), sideMaxH)
			alignedY := triggerY - 7
			sideY := max(8, min(alignedY, windowH-8-sideH))

			subMenu = ui.Column(c.Key("slash-submenu-" + activeSub.id)).Absolute().Left(sideX).Top(sideY).Width(slashSubMenuWidth)
			subFrame := &glassMenuPanelFrame{level: 1}
			subPill := ui.Local(subMenu, glassMenuPillKey{}, func() glassMenuPillState { return glassMenuPillState{} })
			subPanel, _ := e.glassPopover(c, subMenu, func(pt *ui.Painter, r ui.Rect) {
				tgt := subFrame.resolveTarget(r, false, pal.accent, pal.dangerFill, t.SurfaceHover)
				paintGlassMenuPill(pt, r, contextMenuRadius, subPill, tgt)
			})
			subPanel.Children(func() {
				ui.Scroll(c.Key("slash-sub-scroll")).MaxHeight(sideMaxH - 2).Children(func() {
					ui.Column(c).Padding(6).Gap(2).Children(func() {
						for si, it := range activeSub.items {
							selected := si == e.slashSubIndex
							row := e.slashMenuRow(c, "slash-sub-row:"+it.label(), it.icon, e.tint(it.tint), it.label(), it.hint, it.rowTooltip(), selected, false, false, pal)
							if selected {
								subFrame.hasHi = true
								subFrame.hiItem = row
								subFrame.hiRow = si
							}
							if row.Hovered() {
								curHoverSub = si
							}
							if row.Clicked() {
								e.insertItem(it)
							}
						}
					})
				})
			})
		}

		// Sync pointer hover only when the pointer actually moves, so a
		// stationary cursor parked under a freshly opened menu or submenu
		// never hijacks keyboard selection.
		needRedraw := false
		if !e.touchMode {
			sb := surface.LayoutBounds()
			sx, sy, _ := surface.PointerPosition()
			ptrWin := ui.Point{X: sb.X + sx, Y: sb.Y + sy}
			if !ptr.initialized {
				ptr.initialized = true
				ptr.lastWinPtr = ptrWin
				ptr.hoveredMain = curHoverMain
				ptr.hoveredSub = curHoverSub
			} else {
				ptrMoved := ptrWin != ptr.lastWinPtr
				ptr.lastWinPtr = ptrWin
				if ptrMoved {
					if curHoverMain >= 0 && curHoverMain < len(entries) {
						en := entries[curHoverMain]
						if e.slashIndex != curHoverMain {
							e.slashIndex = curHoverMain
							needRedraw = true
						}
						if en.submenu != nil {
							if e.slashSub != en.submenu.id || e.slashSubIndex != -1 || e.slashSubKey {
								e.slashSub = en.submenu.id
								e.slashSubIndex = -1
								e.slashSubKey = false
								needRedraw = true
							}
						} else if e.slashSub != "" || e.slashSubIndex != -1 || e.slashSubKey {
							e.resetSlashSub()
							needRedraw = true
						}
					}
					if activeSub != nil {
						if curHoverSub >= 0 && curHoverSub < len(activeSub.items) {
							if e.slashSubIndex != curHoverSub || e.slashSubKey {
								e.slashSubIndex = curHoverSub
								e.slashSubKey = false
								needRedraw = true
							}
						} else if ptr.hoveredSub >= 0 && !e.slashSubKey && e.slashSubIndex != -1 {
							e.slashSubIndex = -1
							needRedraw = true
						}
					}
				}
				ptr.hoveredMain = curHoverMain
				if activeSub != nil {
					ptr.hoveredSub = curHoverSub
				} else {
					ptr.hoveredSub = -1
				}
			}
		}

		if activeSub != nil && menu.PressedOutside() && subMenu.PressedOutside() {
			e.resetSlashSub()
			needRedraw = true
		}
		if needRedraw {
			c.AnimationFrame()
		}
	})
}

// slashKeys moves through the slash menu: Left/Right step across the top quick
// strip or open/close cascading submenus (while letting the caret move inside
// a filtered query), Up/Down step across rows, Enter runs or opens, Escape
// closes the active submenu first and then dismisses the menu.
func (e *Editor) slashKeys(ev ui.InputEvent) bool {
	if !e.slashOpen || e.mark != nil || ev.Mods != 0 {
		return false
	}
	entries := e.slashEntries()
	filtered := strings.TrimSpace(e.slashQuery) != ""
	activeSub, _ := findSlashSubmenu(entries, e.slashSub)
	if filtered || activeSub == nil {
		activeSub = nil
	}

	// Keyboard navigation inside an active submenu.
	if activeSub != nil && e.slashSubIndex >= 0 {
		switch ev.Key {
		case ui.KeyEscape, ui.KeyLeft:
			e.resetSlashSub()
		case ui.KeyDown:
			e.slashSubIndex = min(len(activeSub.items)-1, e.slashSubIndex+1)
			e.slashSubKey = true
		case ui.KeyUp:
			e.slashSubIndex = max(0, e.slashSubIndex-1)
			e.slashSubKey = true
		case ui.KeyRight:
			return true
		case ui.KeyEnter:
			idx := max(0, min(e.slashSubIndex, len(activeSub.items)-1))
			e.insertItem(activeSub.items[idx])
		default:
			return false
		}
		return true
	}

	gridCount := 0
	for _, en := range entries {
		if !en.grid {
			break
		}
		gridCount++
	}

	switch ev.Key {
	case ui.KeyEscape:
		e.dismissSlash(e.Engine.LeafAt(e.Caret).Block.ID)
	case ui.KeyDown:
		if len(entries) == 0 {
			return false
		}
		e.resetSlashSub()
		if entries[e.slashIndex].grid {
			if e.slashIndex+gridCols < gridCount {
				e.slashIndex += gridCols
			} else if gridCount < len(entries) {
				e.slashIndex = gridCount
			}
		} else {
			e.slashIndex = min(len(entries)-1, e.slashIndex+1)
		}
		e.slashReveal = true
	case ui.KeyUp:
		if len(entries) == 0 {
			return false
		}
		e.resetSlashSub()
		if entries[e.slashIndex].grid {
			if e.slashIndex >= gridCols {
				e.slashIndex -= gridCols
			} else {
				e.slashIndex = 0
			}
		} else if gridCount > 0 && e.slashIndex == gridCount {
			lastRowStart := ((gridCount - 1) / gridCols) * gridCols
			e.slashIndex = lastRowStart
		} else {
			e.slashIndex = max(0, e.slashIndex-1)
		}
		e.slashReveal = true
	case ui.KeyRight:
		if len(entries) == 0 {
			return false
		}
		if entries[e.slashIndex].grid {
			e.resetSlashSub()
			if e.slashIndex+1 < gridCount {
				e.slashIndex++
			}
			e.slashReveal = true
		} else if entries[e.slashIndex].submenu != nil {
			e.slashSub = entries[e.slashIndex].submenu.id
			e.slashSubIndex = 0
			e.slashSubKey = true
		} else if filtered {
			return false
		}
	case ui.KeyLeft:
		if len(entries) == 0 {
			return false
		}
		if entries[e.slashIndex].grid {
			e.resetSlashSub()
			e.slashIndex = max(0, e.slashIndex-1)
			e.slashReveal = true
		} else if filtered {
			return false
		} else if e.slashSub != "" {
			e.resetSlashSub()
		}
	case ui.KeyEnter:
		if len(entries) == 0 {
			return false
		}
		idx := max(0, min(e.slashIndex, len(entries)-1))
		if entries[idx].submenu != nil {
			e.slashSub = entries[idx].submenu.id
			e.slashSubIndex = 0
			e.slashSubKey = true
			return true
		}
		e.insertItem(entries[idx].item)
	default:
		return false
	}
	return true
}

// turnItems are the block types a block can turn into from its menu:
// none for a table or rule; code and callouts lose the kinds that cannot
// hold them.
func turnItems(b *document.Block) []insertion {
	var out []insertion
	switch b.Kind {
	case "paragraph", "heading", "bullet", "numbered", "task", "quote", "code", "callout":
	default:
		return nil
	}
	for _, it := range insertions {
		switch {
		case it.kind == "rule" || it.kind == "table" || it.kind == "columns" || it.kind == "image" || it.kind == "pdf" || it.kind == "mermaid-flow" || it.kind == "mermaid-seq" || it.kind == "mermaid-state" || it.kind == "whiteboard" || it.kind == "db-link" || it.kind == "db-new":
		case b.Kind == "code" && it.kind == "callout":
		case b.Kind == "callout" && (it.kind == "code" || it.kind == "quote"):
		default:
			out = append(out, it)
		}
	}
	return out
}

// sameKind reports whether b already is it.
func sameKind(b *document.Block, it insertion) bool {
	return b.Kind == it.kind && (it.kind != "heading" || b.Level == it.level)
}

// blockMenuHeight returns the natural outer height of the block menu for b.
func (e *Editor) blockMenuHeight(b *document.Block) float32 {
	// Border(1) + inner Padding(6), 8 base rows (32) + 3 separators (7) + 10 inner gaps (2).
	h := float32(311)
	if items := turnItems(b); len(items) > 0 {
		rows := (len(items) + gridCols - 1) / gridCols
		h += float32(rows)*32 + 11
	}
	if b.Kind == "callout" {
		h += 34
	}
	if document.AllowsBlockBackground(b.Kind) {
		h += 34
	}
	if b.Kind == "numbered" {
		h += 34
	}
	if isNormalCodeBlock(b) {
		h += 68
		if idx, ok := e.rowIDs[b.ID]; ok && !b.Folded && e.indexedRow(idx).codeExpandable {
			h += 34
		}
	}
	if e.bookmarks.toggle != nil {
		h += 34
	}
	return h
}

// blockSideMenuHeight returns the natural outer height of a block menu's side
// submenu panel.
func blockSideMenuHeight(b *document.Block, sub string) float32 {
	if sub == "color" {
		return 72
	}
	if sub == "bg" {
		return 108
	}
	if sub == "listnum" {
		return 114
	}
	h := float32(80)
	if b.Kind != "code" && b.Kind != "callout" && b.Kind != "rule" && b.Kind != "table" && b.Kind != "columns" {
		h += 111
	}
	return h
}

// blockMenu is the menu of the block whose handle was clicked: its type as
// an icon grid, indent and alignment, color, then cut, copy and delete.
func (e *Editor) blockMenu(c *ui.Context, surface ui.Element) {
	if !e.menuOpen {
		return
	}
	b := e.blockByID(e.menuID)
	var handle *blockHandle
	for i := range e.handles {
		if e.handles[i].id == e.menuID {
			handle = &e.handles[i]
		}
	}
	if b == nil || handle == nil {
		e.menuOpen = false
		return
	}
	if len(e.blocks.ids) > 1 && e.blockSelected(e.menuID) {
		e.blocksMenu(c, surface, handle)
		return
	}
	bounds := e.surfaceBounds(surface)
	id := e.menuID
	done := func() { e.menuOpen, e.menuSub = false, ""; e.RequestFocus = true; e.sync() }
	act := func(run func()) func() { return func() { run(); done() } }
	windowW, windowH := c.Size()
	anchor := ui.Rect{
		X: bounds.X + handle.rect.X,
		Y: bounds.Y + handle.rect.Y + e.ownerVisualDY(handle.id),
		W: handle.rect.W,
		H: handle.rect.H,
	}
	x, y, maxH := placeMenu(anchor, menuWidth, e.blockMenuHeight(b), 4, windowW, windowH)
	ui.Overlay(c, func() {
		menu := ui.Column(c.Key("block-menu")).Absolute().Left(x).Top(y).Width(menuWidth)
		panel, pal := e.glassPopover(c, menu)
		panel.Children(func() {
			ui.Scroll(c.Key("block-menu-scroll")).MaxHeight(maxH - 2).TrackScroll(&e.menuScroll).Children(func() {
				ui.Column(c).Padding(6).Gap(2).Children(func() {
					if items := turnItems(b); len(items) > 0 {
						iconGrid(c, items, func(_ int, it insertion) {
							if e.gridCell(c, "turn:"+it.label(), it, false, sameKind(b, it), true, pal).Clicked() {
								e.Engine.FocusBlock(id)
								e.sync()
								e.insertItem(it)
								done()
							}
						})
						glassMenuSeparator(c, pal)
					}
					hover := func(row ui.Element, sub string) ui.Element {
						if row.Hovered() || (sub != "" && row.Clicked()) {
							e.menuSub = sub
						}
						return row
					}
					hover(e.glassMenuRow(c, "bm-indent", iconIndent, ui.Color{}, i18n.T("缩进和对齐"), "›", glassRowOpts{subOpen: e.menuSub == "indent"}, pal), "indent")
					if b.Kind == "callout" {
						hover(e.glassMenuRow(c, "bm-color", iconPalette, ui.Color{}, i18n.T("颜色"), "›", glassRowOpts{subOpen: e.menuSub == "color"}, pal), "color")
					}
					if document.AllowsBlockBackground(b.Kind) {
						hover(e.glassMenuRow(c, "bm-bg", iconPaintBucket, ui.Color{}, i18n.T("背景颜色"), "›", glassRowOpts{subOpen: e.menuSub == "bg"}, pal), "bg")
					}
					if b.Kind == "numbered" {
						hover(e.glassMenuRow(c, "bm-listnum", iconOrdered, ui.Color{}, i18n.T("编号设置"), "›", glassRowOpts{subOpen: e.menuSub == "listnum"}, pal), "listnum")
					}
					if isNormalCodeBlock(b) {
						foldLabel := i18n.T("折叠代码")
						foldIcon := iconChevron
						if b.Folded {
							foldLabel = i18n.T("展开代码")
							foldIcon = iconChevronRight
						}
						if hover(e.glassMenuRow(c, "bm-code-fold", foldIcon, ui.Color{}, foldLabel, "", glassRowOpts{}, pal), "").Clicked() {
							act(func() { e.ToggleCodeFold(id) })()
						}
						if hover(e.glassMenuRow(c, "bm-wrap", iconWrapText, ui.Color{}, i18n.T("自动换行"), "", glassRowOpts{checked: !e.isCodeNoWrap(b)}, pal), "").Clicked() {
							act(func() { e.ToggleCodeWrap(id) })()
						}
						if idx, ok := e.rowIDs[id]; ok && !b.Folded && e.indexedRow(idx).codeExpandable {
							label := i18n.T("收起代码")
							if e.indexedRow(idx).codeCompact {
								label = i18n.T("展开完整代码")
							}
							if hover(e.glassMenuRow(c, "bm-code-expand", iconChevron, ui.Color{}, label, "", glassRowOpts{}, pal), "").Clicked() {
								act(func() { e.ToggleCodeExpand(id) })()
							}
						}
					}
					glassMenuSeparator(c, pal)
					for _, row := range []struct {
						key, label string
						icon       *ui.SVG
						danger     bool
						run        func()
					}{
						{"bm-cut", i18n.T("剪切"), iconScissors, false, func() { e.copyBlockContent(id); e.Engine.DeleteBlock(id) }},
						{"bm-copy", i18n.T("复制"), iconCopy, false, func() { e.copyBlockContent(id) }},
						{"bm-duplicate", i18n.T("创建副本"), iconDuplicate, false, func() { e.Engine.Duplicate(id) }},
						{"bm-delete", i18n.T("删除"), iconTrash, true, func() { e.Engine.DeleteBlock(id) }},
					} {
						if hover(e.glassMenuRow(c, row.key, row.icon, ui.Color{}, row.label, "", glassRowOpts{danger: row.danger}, pal), "").Clicked() {
							act(row.run)()
						}
					}
					glassMenuSeparator(c, pal)
					for _, row := range []struct {
						key, label string
						icon       *ui.SVG
						delta      int
					}{{"bm-up", i18n.T("上移"), iconArrowUp, -1}, {"bm-down", i18n.T("下移"), iconArrowDown, 1}} {
						if hover(e.glassMenuRow(c, row.key, row.icon, ui.Color{}, row.label, "", glassRowOpts{}, pal), "").Clicked() {
							act(func() { e.Engine.MoveBlock(id, handle.index+row.delta) })()
						}
					}
					glassMenuSeparator(c, pal)
					if e.bookmarks.toggle != nil {
						_, marked := e.bookmarks.marks[id]
						bmIcon := iconBookmark
						bmTint := ui.Color{}
						label := i18n.T("添加书签")
						if marked {
							bmIcon = iconBookmarkFilled
							bmTint = pal.accent
							label = i18n.T("移除书签")
						}
						if hover(e.glassMenuRow(c, "bm-bookmark", bmIcon, bmTint, label, e.bookmarks.key, glassRowOpts{}, pal), "").Clicked() {
							toggle := e.bookmarks.toggle
							act(func() { toggle(id) })()
						}
					}
					if hover(e.glassMenuRow(c, "bm-add", iconSquarePlus, ui.Color{}, i18n.T("在下方添加"), "", glassRowOpts{}, pal), "").Clicked() {
						e.menuOpen, e.menuSub = false, ""
						e.insertAfter(id)
					}
				})
			})
		})
		outside := menu.PressedOutside()
		// The side panel of a "›" row opens beside the menu, flipping to the
		// opposite side or clamping inside the window when space is tight.
		if e.menuSub != "" {
			rowOffset := float32(7)
			if n := len(turnItems(b)); n > 0 {
				rowOffset += float32((n+gridCols-1)/gridCols)*32 + 11
			}
			if e.menuSub == "color" || e.menuSub == "bg" {
				rowOffset += 34
			} else if e.menuSub == "listnum" {
				rowOffset += 34
				if document.AllowsBlockBackground(b.Kind) {
					rowOffset += 34
				}
			}
			sideX := x + menuWidth + 4
			if sideX+menuWidth > windowW-8 {
				if x-menuWidth-4 >= 8 {
					sideX = x - menuWidth - 4
				} else {
					sideX = max(8, windowW-menuWidth-8)
				}
			}
			sideMaxH := max(48, windowH-16)
			sideH := min(blockSideMenuHeight(b, e.menuSub), sideMaxH)
			alignedY := max(y, y+rowOffset-7-e.menuScroll.Y)
			sideY := max(8, min(alignedY, windowH-8-sideH))
			side := ui.Column(c.Key("block-menu-side")).Absolute().Left(sideX).Top(sideY).Width(menuWidth)
			sidePanel, _ := e.glassPopover(c, side)
			sidePanel.Children(func() {
				ui.Scroll(c.Key("block-menu-side-scroll")).MaxHeight(sideMaxH - 2).Children(func() {
					ui.Column(c).Padding(6).Gap(2).Children(func() {
						switch e.menuSub {
						case "indent":
							if b.Kind != "code" && b.Kind != "callout" && b.Kind != "rule" && b.Kind != "table" && b.Kind != "columns" {
								for _, a := range []struct{ key, label, value string }{{"al-l", i18n.T("左对齐"), "left"}, {"al-c", i18n.T("居中对齐"), "center"}, {"al-r", i18n.T("右对齐"), "right"}} {
									on := b.Align == a.value || a.value == "left" && b.Align == ""
									icon := map[string]*ui.SVG{"left": iconAlignLeft, "center": iconAlignCenter, "right": iconAlignRight}[a.value]
									if e.glassMenuRow(c, a.key, icon, ui.Color{}, a.label, "", glassRowOpts{checked: on}, pal).Clicked() {
										act(func() { e.Engine.FocusBlock(id); e.Engine.Align(a.value) })()
									}
								}
								glassMenuSeparator(c, pal)
							}
							if e.glassMenuRow(c, "in-inc", iconIndent, ui.Color{}, i18n.T("增加缩进"), "Tab", glassRowOpts{}, pal).Clicked() {
								act(func() { e.Engine.FocusBlock(id); e.Engine.Indent(1) })()
							}
							if e.glassMenuRow(c, "in-dec", iconOutdent, ui.Color{}, i18n.T("减少缩进"), "Shift + Tab", glassRowOpts{}, pal).Clicked() {
								act(func() { e.Engine.FocusBlock(id); e.Engine.Indent(-1) })()
							}
						case "color":
							ui.Text(c, i18n.T("高亮块颜色")).FontSize(12).FontWeight(500).TextColor(pal.muted).Padding(2, 4, 4, 4)
							e.colorSwatches(c, id, done)
						case "bg":
							ui.Text(c, i18n.T("背景颜色")).FontSize(12).FontWeight(500).TextColor(pal.muted).Padding(2, 4, 4, 4)
							e.blockBgSwatches(c, b.Background, func(name string) {
								act(func() { e.Engine.SetBlockBackground(id, name) })()
							})
						case "listnum":
							_, curNum, prevNum, adjacent := e.listNumInfo(id)
							if prevNum > 0 && (!adjacent || b.Start > 0) {
								hint := listNumber(prevNum+1, b.Indent) + "."
								if e.glassMenuRow(c, "ln-side-continue", iconOrdered, ui.Color{}, i18n.T("继续之前的编号"), hint, glassRowOpts{}, pal).Clicked() {
									act(func() { e.Engine.ContinueListNumbering(id) })()
								}
							}
							if curNum > 1 {
								hint := listNumber(1, b.Indent) + "."
								if e.glassMenuRow(c, "ln-side-restart", iconSquarePlus, ui.Color{}, i18n.T("开始新列表"), hint, glassRowOpts{}, pal).Clicked() {
									act(func() { e.Engine.SetListStart(id, 1) })()
								}
							}
							if e.glassMenuRow(c, "ln-side-edit", iconPencil, ui.Color{}, i18n.T("修改编号值…"), "", glassRowOpts{}, pal).Clicked() {
								mr := anchor
								if idx, ok := e.rowIDs[id]; ok {
									r := *e.indexedRow(idx)
									if box := e.numberedMarkerRect(r); box.W > 0 {
										dx, dy := e.visualOffset(r)
										box.X += dx
										box.Y += dy
										mr = box
									}
								}
								e.openListNumPopover(id, curNum, mr, true)
							}
						}
					})
				})
			})
			if !side.PressedOutside() {
				outside = false
			}
		}
		if outside {
			e.menuOpen, e.menuSub = false, ""
		}
	})
}

// copyBlockContent puts block id on the clipboard with ArcMD's structured
// fragment without changing the user's selection.
func (e *Editor) copyBlockContent(id string) {
	start, end := -1, -1
	for _, leaf := range e.Doc.Leaves() {
		if leaf.Block.ID == id || leaf.Owner == id {
			if start < 0 {
				start = leaf.Start
			}
			end = leaf.End
		}
	}
	if start < 0 || e.services == (ui.Services{}) {
		return
	}
	anchor, caret := e.Positions()
	explicit := e.Explicit
	e.SetSelection(start, end)
	e.copySelection(e.services.WriteClipboard)
	e.SetSelection(anchor, caret)
	e.Explicit = explicit
}

func (e *Editor) selMenuOpen() bool { return e.selTurnOpen || e.selAlignOpen }

// selectionBar floats over selected text once the pointer lets go:
// block type and alignment menus, the marks, the
// link, then the block's other actions.
func (e *Editor) selectionBar(c *ui.Context, surface ui.Element) {
	sel := e.Selection().Range
	menuWasOpen := e.selMenuOpen()
	// TeX source has no rich-text marks, and the bar can cover its popover.
	if (!e.focused && !menuWasOpen && !(e.touchMode && sel.Start != sel.End)) || sel.Start == sel.End || e.dragging || e.touchHandleDrag.active != 0 || e.inlineEditing != "" || e.slashOpen || e.mark != nil || e.menuOpen || e.linkOpen || e.ctxMenuOpen || (!e.canInlineFormat() && !e.touchMode) {
		e.selTurnOpen, e.selAlignOpen = false, false
		e.annotatePanel = false
		return
	}
	if _, _, across := e.cellRange(); across {
		// Cells selected across get the cell toolbar instead.
		e.selTurnOpen, e.selAlignOpen = false, false
		e.annotatePanel = false
		return
	}
	first, _, ok := e.BoundsForRange(ui.TextInputRange{Start: sel.Start, End: sel.Start})
	if !ok {
		return
	}
	last, _, _ := e.BoundsForRange(ui.TextInputRange{Start: sel.End, End: sel.End})
	bounds := surface.Bounds()
	formatButtons := !e.ReadOnly && e.canInlineFormat()
	width, height := float32(422), float32(42)
	if e.touchMode {
		switch {
		case formatButtons:
			width = 680
		case e.ReadOnly:
			width = 148
		default:
			width = 276
		}
	}
	windowW, windowH := c.Size()
	_, safeR, _, safeL := c.SafeArea()
	availW := max(200, windowW-safeL-safeR)
	barW := min(width, max(200, availW-16))
	minX := safeL + 8
	maxX := max(minX, windowW-safeR-barW-8)
	x := max(minX, min(bounds.X+first.X-12, maxX))
	if first.Y == last.Y {
		// One line: centered over it, but not left of the text column,
		// which would put it over the sidebar.
		x = max(minX, min(max(bounds.X+(first.X+last.X)/2-barW/2, bounds.X+e.padding-12), maxX))
	}
	// Above the selection's first line while that stays in view, else below
	// its last; a selection taller than the view keeps the bar at the
	// view's top edge rather than off it, over the text it marks.
	top, bottom := bounds.Y+e.Scroll.Y, bounds.Y+e.Scroll.Y+e.viewport
	y := bounds.Y + first.Y - height - 5
	if y < top+4 {
		belowOffset := float32(5)
		if e.touchMode {
			belowOffset = 30
		}
		y = bounds.Y + last.Y + last.H + belowOffset
		if y+height > bottom-4 {
			y = top + 8
		}
	}
	leaf := e.Engine.LeafAt(e.Caret)
	style := e.Engine.CurrentStyle()
	ui.Overlay(c, func() {
		bar := ui.Row(c.Key("selection-bar")).Absolute().Left(x).Top(y).Height(height).PaddingX(8).Gap(8).AlignItems(ui.Center)
		if barW < width {
			bar.Width(barW)
		}
		panelBuilt, outsidePanel := false, false
		e.popover(c, bar).Children(func() {
			buildItems := func() {
				drop := func(key, tip string, icon *ui.SVG, open *bool, build func(m *ui.Menu)) {
					was := *open
					b := ui.ButtonBase(c.Key(key)).Size(44, 24).Radius(4).Label(tip).Tooltip(tip).KeepFocus().Cursor(ui.CursorPointer)
					if b.Hovered() || was {
						b.Background(e.page.Hover)
					}
					opts := GlassPopoverMenuButtonOptions(c.Theme(), e.page, ui.PopoverMenuButtonOptions{Open: open})
					origPanel := opts.Panel
					opts.Panel = func(panel ui.Element) {
						panelBuilt = true
						if panel.PressedOutside() {
							outsidePanel = true
						}
						if origPanel != nil {
							origPanel(panel)
						}
					}
					b.PopoverMenuButton(build, opts)
					if !was && *open {
						DismissNativeIME()
						e.annotatePanel = false
					}
					b.Children(func() {
						ui.Row(c).Grow(1).Gap(6).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icon).FontSize(18).TextColor(e.page.CodeText)
							ui.Icon(c, iconChevron).FontSize(12).TextColor(e.page.Placeholder)
						})
					})
				}
				sep := func() { ui.Box(c).Size(1, 20).Background(c.Theme().Border) }
				if e.touchMode {
					services := c.Services()
					actionBtn := func(key string, icon *ui.SVG, label string) ui.Element {
						b := ui.ButtonBase(c.Key(key)).Height(24).PaddingX(7).Radius(4).Center().
							Label(label).Tooltip(label).KeepFocus().Cursor(ui.CursorPointer)
						if b.Hovered() {
							b.Background(e.page.Hover)
						}
						b.Children(func() {
							ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icon).FontSize(14).TextColor(e.page.CodeText)
								ui.Text(c, label).FontSize(12).TextColor(e.page.CodeText).NoWrap().SingleLine()
							})
						})
						return b
					}
					if actionBtn("float:copy", iconCopy, i18n.T("复制")).Clicked() {
						e.command("copy", services.ReadClipboard, services.WriteClipboard)
						e.SetSelection(sel.End, sel.End)
						if e.touchEditing {
							e.RequestFocus = true
						}
					}
					if !e.ReadOnly {
						if actionBtn("float:cut", iconScissors, i18n.T("剪切")).Clicked() {
							e.command("cut", services.ReadClipboard, services.WriteClipboard)
							if e.touchEditing {
								e.RequestFocus = true
							}
						}
						if actionBtn("float:paste", iconClipboard, i18n.T("粘贴")).Clicked() {
							e.command("paste", services.ReadClipboard, services.WriteClipboard)
							if e.touchEditing {
								e.RequestFocus = true
							}
						}
					}
					if actionBtn("float:selectall", iconSelectAll, i18n.T("全选")).Clicked() {
						e.selectAll()
						if e.touchEditing {
							e.RequestFocus = true
						}
					}
					if !formatButtons {
						return
					}
					sep()
				}
				drop("float:turn", i18n.T("转换为"), kindIcon(leaf.Block), &e.selTurnOpen, func(m *ui.Menu) {
					for _, it := range turnItems(leaf.Block) {
						if m.Item(it.label()).Checked(sameKind(leaf.Block, it)).Chosen() {
							e.insertItem(it)
						}
					}
				})
				sep()
				align := map[string]*ui.SVG{"center": iconAlignCenter, "right": iconAlignRight}[leaf.Block.Align]
				if align == nil {
					align = iconAlignLeft
				}
				drop("float:align", i18n.T("对齐方式"), align, &e.selAlignOpen, func(m *ui.Menu) {
					for _, a := range []struct{ name, value string }{{i18n.T("左对齐"), "left"}, {i18n.T("居中对齐"), "center"}, {i18n.T("右对齐"), "right"}} {
						if m.Item(a.name).Checked(leaf.Block.Align == a.value || a.value == "left" && leaf.Block.Align == "").Chosen() {
							e.Engine.Align(a.value)
							e.RequestFocus = true
						}
					}
				})
				sep()
				mark := func(key string, icon *ui.SVG, tip, marker string, on bool) {
					if markButton(c, e.page, key, icon, tip, on).Clicked() {
						e.Wrap(marker)
						e.RequestFocus = true
					}
				}
				mark("float:**", iconBold, i18n.T("加粗 (⌘B)\nMarkdown：**文本**"), "**", style.Bold)
				mark("float:~~", iconStrike, i18n.T("删除线 (⇧⌘X)\nMarkdown：~~文本~~"), "~~", style.Strike)
				mark("float:*", iconItalic, i18n.T("倾斜 (⌘I)\nMarkdown：*文本*"), "*", style.Italic)
				mark("float:_", iconUnderline, i18n.T("下划线 (⌘U)"), "_", style.Underline)
				if markButton(c, e.page, "float:link", iconLink, i18n.T("添加链接"), style.Link != "").Clicked() {
					e.EditLink()
				}
				mark("float:`", iconCode, i18n.T("行内代码 (⌘E)\nMarkdown：`代码`"), "`", style.Code)
				sep()
				e.annotateSplit(c)
				clearTip := i18n.T("清除样式")
				if combo := e.binding("clear-format"); combo.Valid() {
					clearTip = fmt.Sprintf("%s (%s)", clearTip, combo.Label())
				}
				clearBtn := markButton(c, e.page, "float:clear", iconRemoveFormatting, clearTip, false).Label(i18n.T("清除样式"))
				if clearBtn.Clicked() {
					e.ClearFormatting()
				}
			}
			if barW < width {
				ui.ScrollHorizontal(c.Key("selection-bar-scroll")).Grow(1).MinWidth(0).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(buildItems)
				})
			} else {
				buildItems()
			}
		})
		if menuWasOpen && !e.selMenuOpen() && ((panelBuilt && !outsidePanel) || bar.PressedInside()) {
			surface.Focus(ui.FocusOptions{PreventScroll: true})
			e.focused = true
			c.After(0)
		}
		if e.annotatePanel {
			// Below the bar, or above it when the window ends first.
			py := y + height + 4
			if py+annotationPanelHeight > windowH-8 && y-annotationPanelHeight-4 > 8 {
				py = y - annotationPanelHeight - 4
			}
			px := max(minX, min(x+barW-annotationPanelWidth, windowW-safeR-annotationPanelWidth-8))
			py = max(8, min(py, windowH-annotationPanelHeight-8))
			e.annotationPanel(c, px, py)
		}
	})
}

// colorNames name the text colors and highlights for people.
var colorNames = map[string]string{
	"gray": "灰色", "red": "红色", "orange": "橙色", "yellow": "黄色", "green": "绿色", "blue": "蓝色", "purple": "紫色",
	"light-gray": "浅灰", "light-red": "浅红", "light-orange": "浅橙", "light-yellow": "浅黄", "light-green": "浅绿",
	"light-blue": "浅蓝", "light-purple": "浅紫", "medium-gray": "中灰",
}

// ColorName names a text color or highlight; strong highlights read as
// "深红" and so on.
func ColorName(name string, highlight bool) string {
	if highlight && !strings.HasPrefix(name, "light-") && name != "medium-gray" {
		return i18n.T("深") + strings.TrimSuffix(i18n.T(colorNames[name]), "色")
	}
	return i18n.T(colorNames[name])
}

// markButton is a 24 button of the selection bar; on marks a format the
// selection has.
func markButton(c *ui.Context, pg Page, key string, icon *ui.SVG, tip string, on bool) ui.Element {
	label := strings.SplitN(tip, " ", 2)[0]
	label = strings.SplitN(label, "\n", 2)[0]
	b := ui.ButtonBase(c.Key(key)).Size(24, 24).Radius(4).Center().Label(label).Tooltip(tip).KeepFocus().Cursor(ui.CursorPointer)
	color := pg.CodeText
	switch {
	case on:
		b.Background(pg.TurnActive)
		color = pg.Marker
	case b.Hovered():
		b.Background(pg.Hover)
	}
	b.Children(func() { ui.Icon(c, icon).FontSize(18).TextColor(color) })
	return b
}

// kindIcon is the icon of a block's type.
func kindIcon(b *document.Block) *ui.SVG {
	for _, it := range insertions {
		if sameKind(b, it) {
			return it.icon
		}
	}
	return iconParagraph
}

// blocksBackgroundState reports whether any selected top-level block supports
// a background color, and the shared background color if all supported selected
// blocks have the same value (or "__mixed__" if they differ).
func (e *Editor) blocksBackgroundState(ids []string) (supported bool, common string) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	first := true
	for _, b := range e.Doc.Blocks {
		if !want[b.ID] || !document.AllowsBlockBackground(b.Kind) {
			continue
		}
		supported = true
		if first {
			common = b.Background
			first = false
		} else if b.Background != common {
			common = "__mixed__"
		}
	}
	return supported, common
}

// blocksMenu is the block menu of several selected blocks: the types they
// can all turn into, indent, background color, then cut, copy, duplicate,
// delete and move, each acting on every selected block at once.
func (e *Editor) blocksMenu(c *ui.Context, surface ui.Element, handle *blockHandle) {
	ids := e.BlockSelection()
	bounds := e.surfaceBounds(surface)
	done := func() { e.menuOpen, e.menuSub = false, ""; e.RequestFocus = true; e.sync() }
	// The types every selected text block can take.
	var items []insertion
	for _, it := range insertions {
		switch it.kind {
		case "paragraph", "heading", "bullet", "numbered", "task", "quote", "toggle":
			items = append(items, it)
		}
	}
	canBg, commonBg := e.blocksBackgroundState(ids)
	rows := (len(items) + gridCols - 1) / gridCols
	// Keep compact height so short viewports fit every row without clipping.
	menuH := float32(307 + rows*32)
	if canBg {
		menuH += 34
	}
	windowW, windowH := c.Size()
	anchor := ui.Rect{
		X: bounds.X + handle.rect.X,
		Y: bounds.Y + handle.rect.Y + e.ownerVisualDY(handle.id),
		W: handle.rect.W,
		H: handle.rect.H,
	}
	x, y, maxH := placeMenu(anchor, menuWidth, menuH, 4, windowW, windowH)
	ui.Overlay(c, func() {
		menu := ui.Column(c.Key("blocks-menu")).Absolute().Left(x).Top(y).Width(menuWidth)
		panel, pal := e.glassPopover(c, menu)
		panel.Children(func() {
			ui.Scroll(c.Key("blocks-menu-scroll")).MaxHeight(maxH - 2).TrackScroll(&e.menuScroll).Children(func() {
				ui.Column(c).Padding(6).Gap(2).Children(func() {
					ui.Row(c).Height(26).Padding(0, 10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf(i18n.T("已选 %d 个内容块"), len(ids))).FontSize(12).FontWeight(500).TextColor(pal.muted)
					})
					iconGrid(c, items, func(_ int, it insertion) {
						if e.gridCell(c, "turn-all:"+it.label(), it, false, false, true, pal).Clicked() {
							e.Engine.SetBlocksKind(ids, it.kind, it.level)
							done()
						}
					})
					glassMenuSeparator(c, pal)
					hover := func(row ui.Element, sub string) ui.Element {
						if row.Hovered() || (sub != "" && row.Clicked()) {
							e.menuSub = sub
						}
						return row
					}
					hover(e.glassMenuRow(c, "bms-indent", iconIndent, ui.Color{}, i18n.T("缩进"), "›", glassRowOpts{subOpen: e.menuSub == "indent"}, pal), "indent")
					if canBg {
						hover(e.glassMenuRow(c, "bms-bg", iconPaintBucket, ui.Color{}, i18n.T("背景颜色"), "›", glassRowOpts{subOpen: e.menuSub == "bg"}, pal), "bg")
					}
					glassMenuSeparator(c, pal)
					for _, row := range []struct {
						key, label, hint string
						icon             *ui.SVG
						danger           bool
						run              func()
					}{
						{"bms-cut", i18n.T("剪切"), (Combo{Mods: ui.Cmd, Key: ui.KeyX}).Label(), iconScissors, false, func() {
							e.copyBlocks(ids, e.services.WriteClipboard)
							e.Engine.DeleteBlocks(ids)
							e.clearBlocks()
						}},
						{"bms-copy", i18n.T("复制"), (Combo{Mods: ui.Cmd, Key: ui.KeyC}).Label(), iconCopy, false, func() { e.copyBlocks(ids, e.services.WriteClipboard) }},
						{"bms-duplicate", i18n.T("创建副本"), "", iconDuplicate, false, func() {
							if copies := e.Engine.DuplicateBlocks(ids); len(copies) > 0 {
								// The copies are selected once they are laid out.
								e.blocks.pending = [2]string{copies[0], copies[len(copies)-1]}
							}
						}},
						{"bms-delete", i18n.T("删除"), (Combo{Key: ui.KeyBackspace}).Label(), iconTrash, true, func() { e.Engine.DeleteBlocks(ids); e.clearBlocks() }},
					} {
						if hover(e.glassMenuRow(c, row.key, row.icon, ui.Color{}, row.label, row.hint, glassRowOpts{danger: row.danger}, pal), "").Clicked() {
							row.run()
							done()
						}
					}
					glassMenuSeparator(c, pal)
					for _, row := range []struct {
						key, label, hint string
						icon             *ui.SVG
						delta            int
					}{
						{"bms-up", i18n.T("上移"), (Combo{Mods: ui.Cmd | ui.Shift, Key: ui.KeyUp}).Label(), iconArrowUp, -1},
						{"bms-down", i18n.T("下移"), (Combo{Mods: ui.Cmd | ui.Shift, Key: ui.KeyDown}).Label(), iconArrowDown, 1},
					} {
						if hover(e.glassMenuRow(c, row.key, row.icon, ui.Color{}, row.label, row.hint, glassRowOpts{}, pal), "").Clicked() {
							e.Engine.ShiftBlocks(ids, row.delta)
							done()
						}
					}
				})
			})
		})
		outside := menu.PressedOutside()
		if e.menuSub == "indent" || (canBg && e.menuSub == "bg") {
			rowOffset := float32(46 + rows*32)
			sideNaturalH := float32(80)
			if e.menuSub == "bg" {
				rowOffset += 34
				sideNaturalH = 108
			}
			sideX := x + menuWidth + 4
			if sideX+menuWidth > windowW-8 {
				if x-menuWidth-4 >= 8 {
					sideX = x - menuWidth - 4
				} else {
					sideX = max(8, windowW-menuWidth-8)
				}
			}
			sideMaxH := max(48, windowH-16)
			sideH := min(sideNaturalH, sideMaxH)
			alignedY := max(y, y+rowOffset-7-e.menuScroll.Y)
			sideY := max(8, min(alignedY, windowH-8-sideH))
			side := ui.Column(c.Key("blocks-menu-side")).Absolute().Left(sideX).Top(sideY).Width(menuWidth)
			sidePanel, _ := e.glassPopover(c, side)
			sidePanel.Children(func() {
				ui.Scroll(c.Key("blocks-menu-side-scroll")).MaxHeight(sideMaxH - 2).Children(func() {
					ui.Column(c).Padding(6).Gap(2).Children(func() {
						switch e.menuSub {
						case "indent":
							if e.glassMenuRow(c, "bms-in-inc", iconIndent, ui.Color{}, i18n.T("增加缩进"), "Tab", glassRowOpts{}, pal).Clicked() {
								e.Engine.IndentBlocks(ids, 1)
								done()
							}
							if e.glassMenuRow(c, "bms-in-dec", iconOutdent, ui.Color{}, i18n.T("减少缩进"), "Shift + Tab", glassRowOpts{}, pal).Clicked() {
								e.Engine.IndentBlocks(ids, -1)
								done()
							}
						case "bg":
							ui.Text(c, i18n.T("背景颜色")).FontSize(12).FontWeight(500).TextColor(pal.muted).Padding(2, 4, 4, 4)
							e.blockBgSwatches(c, commonBg, func(name string) {
								e.Engine.SetBlocksBackground(ids, name)
								done()
							})
						}
					})
				})
			})
			if !side.PressedOutside() {
				outside = false
			}
		}
		if outside {
			e.menuOpen, e.menuSub = false, ""
		}
	})
}
