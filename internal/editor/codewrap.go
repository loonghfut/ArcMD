package editor

import (
	"math"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
)

func isMermaidBlock(b *document.Block) bool {
	return b != nil && b.Kind == "code" && strings.EqualFold(strings.TrimSpace(b.Language), "mermaid")
}

// isCodeNoWrap reports whether code block b disables soft line wrapping.
// Printing and Mermaid diagrams always wrap normally.
func (e *Editor) isCodeNoWrap(b *document.Block) bool {
	if b == nil || b.Kind != "code" || e.printing || isMermaidBlock(b) || isWhiteboardBlock(b) {
		return false
	}
	if ov, ok := e.codeWrapOverride[b.ID]; ok {
		return ov
	}
	return e.codeNoWrap
}

// ToggleCodeWrap toggles word wrapping for the code block with id in the
// current editing session without modifying the underlying Markdown file.
func (e *Editor) ToggleCodeWrap(id string) {
	b := e.blockByID(id)
	if b == nil || b.Kind != "code" || isMermaidBlock(b) || isWhiteboardBlock(b) {
		return
	}
	if e.codeWrapOverride == nil {
		e.codeWrapOverride = make(map[string]bool)
	}
	next := !e.isCodeNoWrap(b)
	e.codeWrapOverride[id] = next
	if !next && e.codeScrollX != nil {
		delete(e.codeScrollX, id)
	}
	e.ready = false
}

func (e *Editor) hintWidthFor(b *document.Block, shapeWidth float32) float32 {
	if e.isCodeNoWrap(b) {
		return -shapeWidth
	}
	return shapeWidth
}

func wrapButton(d decoration) ui.Rect {
	if d.kind != "code" || d.codeFolded {
		return ui.Rect{}
	}
	z := codeDecZoom(d)
	rightEdge := copyButton(d).X
	if exp := codeHeaderExpandButton(d); exp.W > 0 {
		rightEdge = exp.X
	}
	wWrap := codeLabelWidth(i18n.T("自动换行"), 11.5*z)
	wNoWrap := codeLabelWidth(i18n.T("不换行"), 11.5*z)
	w := max(wWrap, wNoWrap) + 12.5*z + 4*z + 16*z
	x := rightEdge - 6*z - w
	if language := languageButton(d); x <= language.X+language.W+6*z {
		return ui.Rect{}
	}
	h := 24 * z
	return ui.Rect{X: x, Y: d.rect.Y + (codeHeaderHeight(z)-h)/2, W: w, H: h}
}

func (e *Editor) codeScrollFor(r row) (barBox ui.Rect, clipBox ui.Rect, availW, contentW, scrollX float32, noWrap bool) {
	b := r.leaf.Block
	if r.codeFolded || !e.isCodeNoWrap(b) || r.layout == nil {
		return ui.Rect{}, ui.Rect{}, 0, 0, 0, false
	}
	z := e.zoomFactor()
	availW = max(0, min(r.rect.X+r.rect.W-r.x, max(24, r.rect.X+r.rect.W-r.x-18*z)))
	contentW, _ = r.layout.Size()
	maxScroll := max(0, contentW-availW)
	if e.codeScrollX != nil {
		scrollX = min(max(0, e.codeScrollX[b.ID]), maxScroll)
	}
	headerH := codeHeaderHeight(z)
	gap := 8 * z
	barH := max(20, (r.rect.H-gap)-headerH-4*z)
	if r.codeExpandable {
		if r.codeCompact {
			barH = max(20, (r.y-(r.rect.Y+headerH))+r.codeViewH+10*z)
		} else {
			barH = max(20, (r.rect.H-gap-28*z)-headerH)
		}
	}
	barBox = ui.Rect{X: r.x, Y: r.rect.Y + headerH, W: availW, H: barH}
	clipBox = ui.Rect{X: r.x - 2, Y: r.rect.Y + headerH, W: availW + 4, H: max(0, r.rect.H-headerH)}
	return barBox, clipBox, availW, contentW, scrollX, true
}

func (e *Editor) setCodeScrollX(id string, x, maxScroll float32) {
	clamped := min(max(0, x), max(0, maxScroll))
	if e.codeScrollX == nil {
		e.codeScrollX = make(map[string]float32)
	}
	e.codeScrollX[id] = clamped
}

func (e *Editor) revealCodeCaret() {
	leaf := e.Engine.LeafAt(e.Caret)
	if !e.isCodeNoWrap(leaf.Block) {
		return
	}
	idx, ok := e.rowIDs[leaf.Block.ID]
	if !ok {
		return
	}
	r := e.ensureRow(idx)
	_, _, availW, contentW, scrollX, noWrap := e.codeScrollFor(*r)
	if !noWrap || contentW <= availW+1 {
		return
	}
	local := max(0, min(e.Caret-r.leaf.Start, r.leaf.End-r.leaf.Start))
	caret := r.layout.Caret(local)
	next := scrollX
	if caret.X < scrollX+12 {
		next = max(0, caret.X-12)
	} else if caret.X+4 > scrollX+availW-12 {
		next = min(contentW-availW, caret.X-availW+24)
	}
	if next != scrollX {
		e.setCodeScrollX(leaf.Block.ID, next, contentW-availW)
	}
}

func (e *Editor) handleCodeScrollInput(ev ui.InputEvent) bool {
	if e.codeBarDrag != "" {
		idx, ok := e.rowIDs[e.codeBarDrag]
		if !ok {
			e.codeBarDrag = ""
			return false
		}
		r := *e.indexedRow(idx)
		barBox, _, availW, contentW, scrollX, noWrap := e.codeScrollFor(r)
		if !noWrap || contentW <= availW+1 {
			e.codeBarDrag = ""
			return false
		}
		bar := ui.Scrollbar{Box: barBox, Horizontal: true, View: availW, Content: contentW, Offset: scrollX}
		switch ev.Kind {
		case ui.InputPointerMove:
			e.setCodeScrollX(e.codeBarDrag, bar.OffsetAt(ev.X-barBox.X-e.codeBarGrab), contentW-availW)
			return true
		case ui.InputPointerUp:
			e.codeBarDrag = ""
			return true
		}
	}

	if ev.Kind == ui.InputPointerDown && ev.Button == 0 && len(e.codeWrapOverride)+boolToInt(e.codeNoWrap) > 0 {
		for di := range e.visibleDecorations(20) {
			d := *e.indexedDecoration(di)
			if d.kind != "code" || d.id == "" {
				continue
			}
			idx, ok := e.rowIDs[d.id]
			if !ok {
				continue
			}
			r := *e.indexedRow(idx)
			barBox, _, availW, contentW, scrollX, noWrap := e.codeScrollFor(r)
			if !noWrap || contentW <= availW+1 {
				continue
			}
			track := ui.Rect{X: barBox.X, Y: barBox.Y + barBox.H - 14, W: barBox.W, H: 14}
			if ev.X >= track.X && ev.X <= track.X+track.W && ev.Y >= track.Y && ev.Y <= track.Y+track.H {
				bar := ui.Scrollbar{Box: barBox, Horizontal: true, View: availW, Content: contentW, Offset: scrollX}
				start, length := bar.Thumb()
				e.codeBarDrag = d.id
				if ev.X >= barBox.X+start && ev.X <= barBox.X+start+length {
					e.codeBarGrab = ev.X - (barBox.X + start)
				} else {
					e.codeBarGrab = length / 2
					e.setCodeScrollX(d.id, bar.OffsetAt(ev.X-barBox.X-e.codeBarGrab), contentW-availW)
				}
				return true
			}
		}
	}

	if ev.Kind != ui.InputScroll {
		return false
	}
	if ev.Mods&ui.Shift == 0 && abs32(ev.DY) > abs32(ev.DX) {
		return false
	}
	delta := ev.DX
	if delta == 0 && ev.Mods&ui.Shift != 0 {
		delta = ev.DY
	}
	if math.Abs(float64(delta)) < 0.01 {
		return false
	}
	for di := range e.visibleDecorations(20) {
		d := *e.indexedDecoration(di)
		if d.kind != "code" || d.id == "" {
			continue
		}
		if ev.X < d.rect.X || ev.X > d.rect.X+d.rect.W || ev.Y < d.rect.Y || ev.Y > d.rect.Y+d.rect.H {
			continue
		}
		idx, ok := e.rowIDs[d.id]
		if !ok {
			continue
		}
		r := *e.indexedRow(idx)
		_, _, availW, contentW, scrollX, noWrap := e.codeScrollFor(r)
		if !noWrap || contentW <= availW+1 {
			return false
		}
		next := min(max(0, scrollX+delta), contentW-availW)
		if next != scrollX {
			e.setCodeScrollX(d.id, next, contentW-availW)
			return true
		}
		return ev.DX != 0 && abs32(ev.DX) > abs32(ev.DY)
	}
	return false
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
