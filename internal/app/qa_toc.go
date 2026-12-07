package app

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
)

// Floating conversation outline (TOC) for the active Assistant thread,
// modeled on Petrichor's FloatingToc / QaThreadToc: quiet right-edge tick
// lines at rest that expand into a translucent card on hover or keyboard
// focus, highlighting the current message and jumping on click.

const (
	qaTOCClickLockDuration = 900 * time.Millisecond
	qaTOCExpandedWidth     = float32(196)
	qaTOCMaxHeight         = float32(340)
	qaTOCCollapsedRowH     = float32(10)
	qaTOCExpandedRowEstH   = float32(26)
	qaTOCQuestionBarW      = float32(10)
	qaTOCQuestionActiveW   = float32(14)
	qaTOCAnswerBarW        = float32(7)
	qaTOCAnswerActiveW     = float32(11)
)

var (
	qaTOCImgRe     = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	qaTOCLinkRe    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	qaTOCHeadingRe = regexp.MustCompile(`^#{1,6}[ \t]+(.+)$`)
)

// qaTOCItem is one entry in the active conversation outline.
type qaTOCItem struct {
	id       string
	label    string
	isAnswer bool
	turnIdx  int
	rowIdx   int
}

type qaTOCState struct {
	activeID   string
	lastReveal string
	lockUntil  time.Time
	hovered    bool
	keyFocused bool
	scroll     ui.ScrollState
}

var (
	qaTOCMu     sync.Mutex
	qaTOCStates = map[*qaSession]*qaTOCState{}
)

func qaTOCStateFor(s *qaSession) *qaTOCState {
	if s == nil {
		return &qaTOCState{}
	}
	qaTOCMu.Lock()
	defer qaTOCMu.Unlock()
	if st, ok := qaTOCStates[s]; ok {
		return st
	}
	st := &qaTOCState{}
	qaTOCStates[s] = st
	return st
}

// clearQATOCState drops the cached outline state for a retired session.
func clearQATOCState(s *qaSession) {
	if s == nil {
		return
	}
	qaTOCMu.Lock()
	delete(qaTOCStates, s)
	qaTOCMu.Unlock()
}

// buildQATOCItems derives outline entries from the session's turns and
// flattens their target indices into rows for s.list.ScrollTo.
func buildQATOCItems(s *qaSession, rows []qaRow) []qaTOCItem {
	if s == nil || len(s.turns) == 0 {
		return nil
	}
	qRows := make(map[*qaTurn]int, len(s.turns))
	aRows := make(map[*qaTurn]int, len(s.turns))
	for i, r := range rows {
		if r.turn == nil {
			continue
		}
		switch r.kind {
		case qaQuestionRow:
			if _, ok := qRows[r.turn]; !ok {
				qRows[r.turn] = i
			}
		case qaAnswerRow:
			if _, ok := aRows[r.turn]; !ok {
				aRows[r.turn] = i
			}
		}
	}

	items := make([]qaTOCItem, 0, len(s.turns)*2)
	for ti, turn := range s.turns {
		if turn == nil {
			continue
		}
		qIdx, ok := qRows[turn]
		if !ok {
			qIdx = -1
		}
		items = append(items, qaTOCItem{
			id:       fmt.Sprintf("q-%d", ti),
			label:    deriveQATOCLabel(false, turn.question),
			isAnswer: false,
			turnIdx:  ti,
			rowIdx:   qIdx,
		})

		display := turn.displayAnswer()
		hasAnswer := strings.TrimSpace(display) != "" ||
			len(turn.view.blocks) > 0 ||
			(!turn.running && strings.TrimSpace(turn.answer) != "")
		if !hasAnswer {
			continue
		}
		rawAns := display
		if strings.TrimSpace(rawAns) == "" && !turn.running {
			rawAns = turn.answer
		}
		aIdx, hasARow := aRows[turn]
		if !hasARow {
			aIdx = qIdx
		}
		items = append(items, qaTOCItem{
			id:       fmt.Sprintf("a-%d", ti),
			label:    deriveQATOCLabel(true, rawAns),
			isAnswer: true,
			turnIdx:  ti,
			rowIdx:   aIdx,
		})
	}
	return items
}

// deriveQATOCLabel produces a concise single-line title for a question or reply.
// Assistant replies prefer the first Markdown heading outside fenced code
// blocks, falling back to the first non-empty non-fence line.
func deriveQATOCLabel(isAnswer bool, raw string) string {
	fallback := i18n.T("（空消息）")
	if isAnswer {
		fallback = i18n.T("AI 回答")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	if !isAnswer {
		if cleaned := stripQATOCInlineMarkdown(trimmed); cleaned != "" {
			return cleaned
		}
		return fallback
	}

	lines := strings.Split(trimmed, "\n")
	inFence := false
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if m := qaTOCHeadingRe.FindStringSubmatch(line); len(m) == 2 {
			if cleaned := stripQATOCInlineMarkdown(m[1]); cleaned != "" {
				return cleaned
			}
		}
	}
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			continue
		}
		if cleaned := stripQATOCInlineMarkdown(line); cleaned != "" {
			return cleaned
		}
	}
	return fallback
}

func stripQATOCInlineMarkdown(s string) string {
	s = qaTOCImgRe.ReplaceAllString(s, "$1")
	s = qaTOCLinkRe.ReplaceAllString(s, "$1")
	var b strings.Builder
	b.Grow(len(s))
	inSpace := true
	for _, r := range s {
		switch r {
		case '*', '_', '~', '`', '#', '>':
			continue
		}
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		b.WriteRune(r)
		inSpace = false
	}
	return strings.TrimSpace(b.String())
}

func qaTOCHasID(items []qaTOCItem, id string) bool {
	for _, item := range items {
		if item.id == id {
			return true
		}
	}
	return false
}

// resolveQATOCActiveID determines which outline entry should be highlighted:
//   - within the click debounce window, keeps the clicked entry if still present;
//   - at the end of the conversation list, highlights the final entry;
//   - otherwise highlights the last entry whose rowIdx <= firstVisible.
func resolveQATOCActiveID(items []qaTOCItem, st *qaTOCState, now time.Time, atEnd bool, firstVisible int) string {
	if len(items) == 0 {
		return ""
	}
	if st != nil && st.activeID != "" && now.Before(st.lockUntil) && qaTOCHasID(items, st.activeID) {
		return st.activeID
	}
	if atEnd {
		return items[len(items)-1].id
	}
	if firstVisible < 0 {
		if st != nil && st.activeID != "" && qaTOCHasID(items, st.activeID) {
			return st.activeID
		}
		return items[0].id
	}
	active := items[0].id
	for _, item := range items {
		if item.rowIdx >= 0 && item.rowIdx <= firstVisible {
			active = item.id
		}
	}
	return active
}

// qaThreadTOC renders the right-edge floating conversation outline inside
// qa-list-wrap without pushing or reflowing the conversation list.
func (a *App) qaThreadTOC(c *ui.Context, spaceID string, s *qaSession, rows []qaRow) {
	items := buildQATOCItems(s, rows)
	if len(items) == 0 {
		return
	}

	st := qaTOCStateFor(s)
	now := c.Now()
	firstVis, _ := s.list.Visible()
	atEnd := s.list.AtEnd()
	activeID := resolveQATOCActiveID(items, st, now, atEnd, firstVis)
	st.activeID = activeID
	if now.Before(st.lockUntil) {
		c.After(st.lockUntil.Sub(now))
	}

	panelH := s.preview.panelRect.H
	panelW := s.preview.panelRect.W
	maxH := qaTOCMaxHeight
	topOffset := float32(16)
	if panelH > 0 {
		maxH = min(qaTOCMaxHeight, max(float32(96), panelH*0.55))
		topOffset = max(float32(12), min(panelH*0.18, panelH-maxH-44))
	}
	expW := qaTOCExpandedWidth
	if panelW > 0 {
		expW = min(qaTOCExpandedWidth, max(float32(120), panelW-24))
	}

	// Keep the active entry centered in the TOC scroll container when the
	// active message changes (outside the click debounce lock).
	if activeID != "" && activeID != st.lastReveal && !now.Before(st.lockUntil) {
		st.lastReveal = activeID
		if st.scroll.MaxY > 0 {
			for i, item := range items {
				if item.id == activeID {
					target := float32(i)*qaTOCExpandedRowEstH - maxH/2 + qaTOCExpandedRowEstH/2
					if target < 0 {
						target = 0
					}
					if target > st.scroll.MaxY {
						target = st.scroll.MaxY
					}
					st.scroll.Y = target
					break
				}
			}
		}
	}

	t := c.Theme()
	nav := ui.Column(c.Key("qa-toc-" + spaceID)).Absolute().Right(2).Top(topOffset).
		Role(ui.RoleGroup).Label(i18n.T("对话大纲"))

	hovered := nav.Hovered()
	st.hovered = hovered
	expanded := hovered || st.keyFocused

	if expanded {
		col := previewColors(t, a.look)
		nav.Width(expW).Padding(8, 8).Radius(12).
			Background(col.fill.Alpha(0.95)).Border(1, col.hairline).
			Shadow(0, 8, 24, 0, col.shadow).Clip()
	} else {
		nav.Padding(6, 2).AlignItems(ui.End)
	}

	anyKeyFocus := false
	nav.Children(func() {
		scroll := ui.Scroll(c.Key("qa-toc-scroll-" + spaceID)).
			TrackScroll(&st.scroll).MaxHeight(maxH).MinHeight(0)
		if expanded {
			scroll.Width(expW - 16)
		} else {
			scroll.AlignItems(ui.End)
		}

		scroll.Children(func() {
			var listBox ui.Element
			if expanded {
				listBox = ui.Column(c.Key("qa-toc-open")).Gap(2)
				if !c.Preferences().ReduceMotion {
					listBox.Transition(ui.ElementTransition{
						Duration: 140 * time.Millisecond,
						Enter:    &ui.Motion{X: 6, Opacity: 0},
					})
				}
			} else {
				listBox = ui.Column(c.Key("qa-toc-bars")).Gap(6).AlignItems(ui.End)
			}
			listBox.Children(func() {
				for _, item := range items {
					active := item.id == activeID
					if expanded {
						row := ui.Row(c.Key(item.id)).AlignItems(ui.Center).Radius(6).
							Cursor(ui.CursorPointer).Focusable().
							Role(ui.RoleButton).Label(item.label).AccessSelected(active)
						if item.isAnswer {
							row.Padding(4, 8, 4, 20)
						} else {
							row.Padding(4, 8, 4, 10)
						}
						rowHovered := row.Hovered()
						if row.FocusVisible() {
							anyKeyFocus = true
						}
						if active || rowHovered {
							row.Background(hoverFill(t))
						}
						if active {
							barColor := t.Text.Alpha(0.78)
							row.DrawOver(func(p *ui.Painter, r ui.Rect) {
								h := max(float32(0), r.H-8)
								if h > 0 {
									p.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 4, W: 2, H: h}, barColor, 1)
								}
							})
						}
						ink := t.Text.Alpha(0.74)
						weight := 400
						switch {
						case active:
							ink = t.Text.Alpha(0.92)
							weight = 500
						case item.isAnswer && rowHovered:
							ink = t.Text.Alpha(0.76)
						case item.isAnswer:
							ink = t.Text.Alpha(0.50)
						case rowHovered:
							ink = t.Text.Alpha(0.90)
						}
						row.Children(func() {
							ui.Text(c, item.label).FontSize(12).FontWeight(weight).
								TextColor(ink).SingleLine().Shrink(1).MinWidth(0)
						})
						if row.Clicked() {
							a.selectQATOCItem(c, s, st, item, len(rows))
						}
					} else {
						barW := qaTOCQuestionBarW
						if item.isAnswer {
							barW = qaTOCAnswerBarW
						}
						if active {
							if item.isAnswer {
								barW = qaTOCAnswerActiveW
							} else {
								barW = qaTOCQuestionActiveW
							}
						}
						row := ui.Row(c.Key(item.id)).Width(qaTOCQuestionActiveW).Height(qaTOCCollapsedRowH).
							AlignItems(ui.Center).Justify(ui.End).
							Cursor(ui.CursorPointer).Focusable().
							Role(ui.RoleButton).AccessSelected(active)
						rowHovered := row.Hovered()
						if row.FocusVisible() {
							anyKeyFocus = true
						}
						barColor := t.Text.Alpha(0.20)
						switch {
						case active:
							barColor = t.Text.Alpha(0.80)
						case rowHovered:
							barColor = t.Text.Alpha(0.48)
						}
						row.Children(func() {
							ui.Box(c.Key("bar")).Size(barW, 2).Radius(1).Background(barColor)
						})
						if row.Clicked() {
							a.selectQATOCItem(c, s, st, item, len(rows))
						}
					}
				}
			})
		})
	})

	if anyKeyFocus != st.keyFocused {
		st.keyFocused = anyKeyFocus
		c.After(0)
	}
}

func (a *App) selectQATOCItem(c *ui.Context, s *qaSession, st *qaTOCState, item qaTOCItem, rowCount int) {
	st.activeID = item.id
	st.lastReveal = item.id
	st.lockUntil = c.Now().Add(qaTOCClickLockDuration)
	if item.rowIdx >= 0 && item.rowIdx < rowCount {
		s.list.ScrollTo(item.rowIdx, ui.Start)
	}
	c.After(qaTOCClickLockDuration)
}
