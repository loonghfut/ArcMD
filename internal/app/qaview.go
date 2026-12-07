package app

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacefs"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// Assistant panel width bounds and default, in DIPs.
const (
	qaWidth       = prefs.DefaultAssistantWidth
	qaMinWidth    = prefs.MinAssistantWidth
	qaMaxWidth    = prefs.MaxAssistantWidth
	qaMinDocWidth = float32(280)
)

func (a *App) qaPreferredWidth() float32 {
	if a.qa.width > 0 {
		return prefs.NormalizeAssistantWidth(a.qa.width)
	}
	if a.prefs != nil {
		return a.prefs.EffectiveAssistantWidth()
	}
	return qaWidth
}

func (a *App) qaWidthBounds(winW, docked float32) (minW, maxW float32) {
	avail := max(0, winW-docked)
	maxW = min(qaMaxWidth, max(qaWidth, avail-qaMinDocWidth))
	if maxW > avail {
		maxW = avail
	}
	minW = min(qaMinWidth, maxW)
	return minW, maxW
}

func (a *App) qaTargetWidth(winW, docked float32) float32 {
	minW, maxW := a.qaWidthBounds(winW, docked)
	return min(maxW, max(minW, a.qaPreferredWidth()))
}

func (a *App) setQAPrefsWidth(width float32) {
	w := prefs.NormalizeAssistantWidth(width)
	a.qa.width = w
	if a.prefs == nil {
		return
	}
	stored := w
	if stored == prefs.DefaultAssistantWidth {
		stored = 0
	}
	if a.prefs.AssistantWidth == stored {
		return
	}
	a.prefs.AssistantWidth = stored
	a.savePrefs()
}

// qaResizeHandle places an ergonomic left-edge resize splitter between the
// document card and the Assistant panel, supporting drag, double-click reset,
// and Left/Right keyboard nudges.
func (a *App) qaResizeHandle(c *ui.Context, winW, docked, panel float32) {
	bar := c.TitleBar()
	top := max(bar.Height, 46)
	handle := ui.Box(c.Key("qa-resize-handle")).Absolute().
		Right(max(0, panel-8)).Top(top).Bottom(8).Width(10).
		Focusable().Role(ui.RoleSplitter).
		Label(i18n.T("调整助手宽度")).
		Tooltip(i18n.T("拖动调整助手宽度；双击恢复默认")).
		Cursor(ui.CursorResizeEW)

	minW, maxW := a.qaWidthBounds(winW, docked)
	dx, _, held := handle.Dragged()
	if held {
		if !a.qa.dragging {
			a.qa.dragging = true
			a.qa.dragStartW = panel
			a.qa.dragDist = 0
		}
		if dx != 0 {
			a.qa.dragDist += dx
			next := min(maxW, max(minW, a.qa.dragStartW-a.qa.dragDist))
			a.qa.width = float32(math.Round(float64(next)))
			c.After(0)
		}
	} else if a.qa.dragging {
		a.qa.dragging = false
		a.qa.dragDist = 0
		a.setQAPrefsWidth(a.qa.width)
		c.After(0)
	}
	if handle.DoubleClicked() {
		a.qa.dragging = false
		a.qa.dragDist = 0
		a.setQAPrefsWidth(qaWidth)
		c.After(0)
	}
	if handle.Shortcut(0, ui.KeyLeft) {
		next := min(maxW, max(minW, a.qaTargetWidth(winW, docked)+16))
		a.setQAPrefsWidth(next)
		c.After(0)
	}
	if handle.Shortcut(0, ui.KeyRight) {
		next := min(maxW, max(minW, a.qaTargetWidth(winW, docked)-16))
		a.setQAPrefsWidth(next)
		c.After(0)
	}

	active := a.qa.dragging || handle.Hovered() || (handle.Focused() && handle.FocusVisible())
	acc := accentFill(a.look)
	handle.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if !active {
			return
		}
		lineAlpha := float32(0.18)
		pillAlpha := float32(0.55)
		if a.qa.dragging {
			lineAlpha = 0.30
			pillAlpha = 0.85
		}
		cx := r.X + r.W/2
		p.Fill(ui.Rect{X: cx - 0.5, Y: r.Y + 8, W: 1, H: max(0, r.H-16)}, acc.Alpha(lineAlpha), 0.5)
		pillH := min(float32(36), max(0, r.H-24))
		if pillH > 0 {
			p.Fill(ui.Rect{X: cx - 1.5, Y: r.Y + (r.H-pillH)/2, W: 3, H: pillH}, acc.Alpha(pillAlpha), 1.5)
		}
	})
}

var (
	iconAsk          = lucide(`<path d="M14 9a2 2 0 0 1-2 2H6l-4 4V4a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2z"/><path d="M18 9h2a2 2 0 0 1 2 2v11l-4-4h-6a2 2 0 0 1-2-2v-1"/>`)
	iconArrowUp      = lucide(`<path d="m5 12 7-7 7 7"/><path d="M12 19V5"/>`)
	iconArrowDown    = lucide(`<path d="M12 5v14"/><path d="m19 12-7 7-7-7"/>`)
	iconArrowUpRight = lucide(`<path d="M7 7h10v10"/><path d="M7 17 17 7"/>`)
	iconStop         = lucide(`<rect width="14" height="14" x="5" y="5" rx="2"/>`)
	iconList         = lucide(`<path d="M3 12h.01"/><path d="M3 18h.01"/><path d="M3 6h.01"/><path d="M8 12h13"/><path d="M8 18h13"/><path d="M8 6h13"/>`)
	iconListTree     = lucide(`<path d="M21 12h-8"/><path d="M21 6H8"/><path d="M21 18h-8"/><path d="M3 6v4c0 1.1.9 2 2 2h3"/><path d="M3 10v6c0 1.1.9 2 2 2h3"/>`)
	iconNewChat      = lucide(`<path d="M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z"/>`)
)

type qaExampleItem struct {
	icon *ui.SVG
	text string
}

// qaAssistantExamples are action-oriented starters shown in Assistant mode.
var qaAssistantExamples = []qaExampleItem{
	{icon: iconFilePlus, text: "根据最近修改的笔记起草一篇周报文档"},
	{icon: iconListTodo, text: "整理这个空间里所有未完成的待办任务"},
	{icon: iconWhiteboard, text: "把当前项目架构画成一张 Mermaid 白板图"},
	{icon: iconLink, text: "找出空间里的孤立笔记和未解析的双链"},
}

// qaAskExamples are concise read-only questions shown in Ask-only mode.
var qaAskExamples = []qaExampleItem{
	{icon: iconSearch, text: "这个空间里有哪些还没完成的任务？"},
	{icon: iconFile, text: "总结一下最近修改的几篇笔记"},
	{icon: iconAlert, text: "有没有前后矛盾的记录？"},
}

type qaQuickAction struct {
	kind  string
	label string
	icon  *ui.SVG
}

var qaSelectionQuickActions = []qaQuickAction{
	{kind: "polish", label: "润色", icon: iconSparkles},
	{kind: "rewrite", label: "改写", icon: iconPencil},
	{kind: "translate", label: "翻译", icon: iconArrowLeftRight},
	{kind: "summarize", label: "总结", icon: iconAlignJustify},
}

// qaPanel is the assistant panel right of the document on wide screens, or a
// SafeArea-aware overlay sheet on compact phones.
func (a *App) qaPanel(c *ui.Context, targetW float32) {
	t := c.Theme()
	sp := a.state.ActiveSpace()
	if a.isCompactMobile(a.winW) {
		a.qaMobileOverlay(c, t, sp)
		return
	}
	col := ui.Column(c.Key("qa-dock")).Shrink(0).Clip()
	w := a.qa.shown
	col.Width(w).Hidden(w < 0.5).Children(func() {
		if w < 0.5 || sp == nil {
			return
		}
		bar := c.TitleBar()
		caption := a.captionWidth()
		width := targetW
		if width <= 0 {
			width = qaWidth
		}
		if caption > 0 || a.qa.dragging {
			width = w
		}
		ui.Column(c.Key("qa")).Width(width).Grow(1).MinHeight(0).Padding(0, 8, 8, 6).Children(func() {
			s := a.qaSession(sp.ID)
			header := ui.Row(c.Key("qa-head")).Height(max(bar.Height, 46)).Padding(0, bar.Right+min(w, caption), 0, 6).Gap(6).AlignItems(ui.Center).DragWindow()
			if caption > 0 {
				header.Clip()
			}
			header.Children(func() {
				headIcon := iconSparkles
				if a.qaMode() == agent.ModeAsk {
					headIcon = iconAsk
				}
				ui.Icon(c, headIcon).FontSize(15).TextColor(t.Text.Alpha(0.72)).IgnoreInput(true)
				ui.Text(c, i18n.T("助手")).FontWeight(600).NoWrap().IgnoreInput(true)
				ui.Text(c, sp.Name).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0).IgnoreInput(true)
				ui.Spacer(c)
				histBtn := iconButton(c, "qa-history", iconHistory, i18n.T("历史对话"), i18n.T("历史对话"), false)
				if a.qa.historyOpen {
					histBtn.Background(hoverFill(t)).AccessSelected(true)
				}
				if histBtn.Clicked() {
					a.toggleQAHistory(sp.ID)
				}
				if iconButton(c, "qa-new", iconNewChat, i18n.T("新对话"), i18n.T("新对话"), len(s.turns) == 0).Clicked() {
					a.clearQA()
				}
				if iconButton(c, "qa-close", iconX, i18n.T("关闭助手"), a.withKey(i18n.T("关闭助手"), "ask"), false).Clicked() {
					a.qa.open = false
				}
			})
			ui.Column(c.Key("qa-card")).Grow(1).MinHeight(0).Radius(10).Background(glass(t)).
				Border(1, t.Border.Alpha(0.35)).Clip().Children(func() {
				a.qaBody(c, sp.ID, sp.Name, s)
				a.qaHistoryDrawer(c, sp.ID, s)
			})
		})
	})
}

func (a *App) qaMobileOverlay(c *ui.Context, t *ui.Theme, sp *space.Space) {
	open := a.qa.open && sp != nil && (!a.spaceForm.open || a.spaceForm.id != "")
	ui.Overlay(c, func() {
		root := ui.Box(c.Key("qa-mobile")).Fill().PassThrough()
		v := root.Animate("in", b2f(open), 200*time.Millisecond)
		if !open && v < 0.01 || sp == nil {
			root.Hidden(true)
			return
		}
		top, right, bottom, left, availW, availH := safeWindowBox(c)
		scrim := ui.Box(c.Key("qa-mobile-scrim")).Fill().
			Background(modalScrim(t.Dark).Alpha(v))
		if !open {
			scrim.PassThrough()
		} else if scrim.Clicked() {
			a.qa.open = false
		}
		panelW := min(float32(440), max(260, availW-12))
		panelH := max(260, availH-12)
		look := a.look
		panel := ui.Column(c.Key("qa")).Absolute().
			Right(right+6).Top(top+6).Width(panelW).Height(panelH).
			Radius(14).Background(look.opaqueTop()).
			Border(1, t.Border.Alpha(0.5)).
			Draw(func(p *ui.Painter, r ui.Rect) { look.paint(p, r, 14, false) }).
			Shadow(0, 12, 36, 0, black.Alpha(0.32*v)).
			Translate((panelW+right+18)*(1-v), 0).Clip()
		_ = left
		_ = bottom
		panel.Children(func() {
			s := a.qaSession(sp.ID)
			header := ui.Row(c.Key("qa-head")).Height(48).Padding(0, 8, 0, 12).Gap(6).AlignItems(ui.Center)
			header.Children(func() {
				headIcon := iconSparkles
				if a.qaMode() == agent.ModeAsk {
					headIcon = iconAsk
				}
				ui.Icon(c, headIcon).FontSize(15).TextColor(t.Text.Alpha(0.72)).IgnoreInput(true)
				ui.Text(c, i18n.T("助手")).FontWeight(600).NoWrap().IgnoreInput(true)
				ui.Text(c, sp.Name).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0).IgnoreInput(true)
				ui.Spacer(c)
				histBtn := iconButton(c, "qa-history", iconHistory, i18n.T("历史对话"), i18n.T("历史对话"), false)
				if a.qa.historyOpen {
					histBtn.Background(hoverFill(t)).AccessSelected(true)
				}
				if histBtn.Clicked() {
					a.toggleQAHistory(sp.ID)
				}
				if iconButton(c, "qa-new", iconNewChat, i18n.T("新对话"), i18n.T("新对话"), len(s.turns) == 0).Clicked() {
					a.clearQA()
				}
				if iconButton(c, "qa-close", iconX, i18n.T("关闭助手"), a.withKey(i18n.T("关闭助手"), "ask"), false).Clicked() {
					a.qa.open = false
				}
			})
			ui.Column(c.Key("qa-card")).Grow(1).MinHeight(0).Margin(0, 6, 6, 6).Radius(10).Background(glass(t)).
				Border(1, t.Border.Alpha(0.35)).Clip().Children(func() {
				a.qaBody(c, sp.ID, sp.Name, s)
				a.qaHistoryDrawer(c, sp.ID, s)
			})
		})
	})
}

func (a *App) qaBody(c *ui.Context, spaceID, name string, s *qaSession) {
	t := c.Theme()
	s.beginCitationFrame(c)
	for _, turn := range s.turns {
		turn.prepareStream(c)
	}
	rows := s.visibleRowsWith(func() *spacefs.FS {
		if fs := a.qa.spaces[spaceID]; fs != nil {
			return fs
		}
		return a.qaSpace(spaceID)
	})
	for _, turn := range s.turns {
		turn.view.animate(c.Now(), turn.animateAnswer(c))
	}
	follow := true
	if n := len(s.turns); n > 0 {
		last := s.turns[n-1]
		if !last.running && !last.revealing && last.stepsOpen() {
			follow = false
		}
	}
	s.list.FollowEnd = follow
	wrap := ui.Column(c.Key("qa-list-wrap")).Grow(1).MinHeight(0)
	wrap.Draw(func(_ *ui.Painter, r ui.Rect) {
		s.preview.panelRect = r
	})
	wrap.Children(func() {
		list := ui.List(c.Key("qa-scroll-"+spaceID), &s.list, len(rows)).Grow(1).MinHeight(0).Padding(14).
			Scrollbars(false).
			Label(i18n.T("助手对话")).ItemKey(func(i int) any { return rows[i] })
		list.Rows(func(row ui.ListRow) {
			c := row.Context
			r := rows[row.Index]
			gap := r.gap()
			if row.Index+1 < len(rows) && rows[row.Index+1].turn != r.turn {
				gap = 18
			}
			ui.Column(c.Key("content")).Padding(0, 0, gap, 0).Children(func() {
				switch r.kind {
				case qaEmptyRow:
					a.qaEmpty(c, name)
				case qaQuestionRow:
					a.qaQuestion(c, r.turn)
				case qaNarrativeRow:
					a.qaNarrativeRow(c, r.turn, r.index)
				case qaStepsRow:
					a.qaSteps(c, spaceID, r.turn)
				case qaApprovalRow:
					a.qaApproval(c, r.turn)
				case qaAnswerRow:
					a.qaAnswerBlock(c, spaceID, s, r.turn, &r.turn.view.blocks[r.index])
				case qaActionsRow:
					a.qaActions(c, r.turn)
				case qaSourcesRow:
					a.qaSources(c, spaceID, r.turn)
				case qaStatusRow:
					a.qaStatus(c, spaceID, r.turn)
				}
			})
		})
		_, lastVis := s.list.Visible()
		if len(s.turns) > 0 && lastVis >= 0 && !s.list.AtEnd() {
			col := previewColors(t, a.look)
			ui.Row(c.Key("qa-jump-pos")).Absolute().Left(0).Right(0).Bottom(10).Justify(ui.Center).PassThrough().
				Transition(ui.ElementTransition{
					Duration: 150 * time.Millisecond,
					Enter:    &ui.Motion{Y: 6, Opacity: 0},
					Exit:     &ui.Motion{Y: 6, Opacity: 0},
				}).Children(func() {
				pill := ui.Row(c.Key("qa-jump-latest")).Height(28).Padding(0, 11).Gap(5).Radius(14).AlignItems(ui.Center).
					Background(col.fill).Border(1, t.Accent.Alpha(0.42)).Shadow(0, 4, 14, 0, col.shadow).
					Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("回到最新"))
				if pill.Hovered() {
					pill.Background(col.fill.Mix(t.Accent, 0.08)).Border(1, t.Accent.Alpha(0.72))
				}
				pill.Children(func() {
					if s.running() {
						pulse := float32(0.55 + 0.45*math.Sin(float64(c.Now().UnixMilli())/260.0))
						ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(t.Accent.Alpha(pulse)).Shrink(0)
						if !c.Preferences().ReduceMotion {
							c.After(33 * time.Millisecond)
						}
					}
					ui.Icon(c, iconArrowDown).FontSize(12).TextColor(t.Accent)
					ui.Text(c, i18n.T("回到最新")).FontSize(11.5).FontWeight(600).TextColor(col.title).NoWrap()
				})
				if pill.Clicked() {
					s.list.ScrollToEnd()
				}
			})
		}
		a.qaThreadTOC(c, spaceID, s, rows)
	})
	s.finishCitationFrame(c)
	a.qaCitationPreview(c, s)

	ui.Box(c).Height(1).Background(separator(t))
	ui.Column(c.Key("qa-composer")).Children(func() {
		if sel := a.qaSelection(); sel != "" {
			a.qaSelectionBar(c, sel, s.running())
		}
		placeholder := fmt.Sprintf(i18n.T("让助手处理「%s」…"), name)
		if a.qaMode() == agent.ModeAsk {
			placeholder = fmt.Sprintf(i18n.T("询问「%s」…"), name)
		}
		ui.Row(c.Key("qa-input")).Padding(10, 10, 6, 10).Gap(8).AlignItems(ui.Center).Children(func() {
			in := a.textInput(c.Key("qa-question"), &a.qa.input).Grow(1).MinWidth(0).Height(36).Radius(10).PaddingX(12).
				Background(field(t)).Placeholder(placeholder).Label(i18n.T("问题"))
			if a.qa.focusInput {
				a.qa.focusInput = false
				in.Focus()
			}
			if in.Submitted() {
				a.askQA()
			}
			if s.running() {
				if a.qaRoundButton(c, "qa-stop", iconStop, i18n.T("停止"), false).Clicked() {
					a.stopQA()
				}
				return
			}
			if a.qaRoundButton(c, "qa-send", iconArrowUp, i18n.T("发送 (Enter)"), strings.TrimSpace(a.qa.input) == "").Clicked() {
				a.askQA()
			}
		})
		a.qaModeBar(c)
	})
}

// qaModeBar renders the compact segmented Assistant / Q&A-only pill in the composer footer.
func (a *App) qaModeBar(c *ui.Context) {
	t := c.Theme()
	mode := a.qaMode()
	acc := accentFill(a.look)
	ui.Row(c.Key("qa-mode-bar")).Padding(0, 10, 9, 10).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("qa-mode-seg")).Padding(2).Radius(8).Gap(2).AlignItems(ui.Center).
			Background(t.Text.Alpha(0.055)).Border(1, t.Border.Alpha(0.22)).Shrink(0).Children(func() {
			seg := func(key string, m agent.Mode, icon *ui.SVG, label string) {
				active := mode == m
				lbl := i18n.T(label)
				btn := ui.Row(c.Key(key)).Height(22).Padding(0, 9).Radius(6).Gap(4).AlignItems(ui.Center).
					Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(lbl).Shrink(0)
				fg := t.TextMuted
				weight := 500
				if active {
					btn.Background(acc)
					fg = white
					weight = 600
				} else if btn.Hovered() {
					btn.Background(hoverFill(t))
					fg = t.Text.Alpha(0.86)
				}
				btn.Children(func() {
					ui.Icon(c, icon).FontSize(11).TextColor(fg)
					ui.Text(c, lbl).FontSize(11.5).FontWeight(weight).TextColor(fg).NoWrap()
				})
				if btn.Clicked() {
					a.setQAMode(m)
				}
			}
			seg("mode-assistant", agent.ModeAssistant, iconSparkles, "助手")
			seg("mode-ask", agent.ModeAsk, iconAsk, "仅问答")
		})
		ui.Spacer(c)
		hint := i18n.T("修改前会先确认")
		switch {
		case mode == agent.ModeAsk:
			hint = i18n.T("只读检索回答")
		case a.qaWritePolicy() == prefs.AIWriteAuto:
			hint = i18n.T("可读写空间文档")
		case a.state.ActiveSpace() != nil && a.qaSessionAllowsWrites(a.state.ActiveSpace().ID):
			hint = i18n.T("本次会话已允许写入")
		}
		ui.Text(c, hint).FontSize(11).TextColor(t.TextMuted.Alpha(0.85)).SingleLine().Shrink(1).MinWidth(0)
	})
}

// qaSelectionBar renders the active editor selection chip and quick rewrite pills above the input.
func (a *App) qaSelectionBar(c *ui.Context, sel string, running bool) {
	t := c.Theme()
	preview, chars := qaSelectionPreview(sel)
	chipText := fmt.Sprintf(i18n.T("已选中 · “%s” · %d 字"), preview, chars)

	ui.Column(c.Key("qa-sel-wrap")).Padding(8, 10, 0, 10).Gap(6).Children(func() {
		ui.Row(c.Key("qa-sel-chip")).Padding(5, 6, 5, 9).Radius(8).Gap(6).AlignItems(ui.Center).
			Background(t.Accent.Alpha(0.085)).Border(1, t.Accent.Alpha(0.22)).Children(func() {
			ui.Icon(c, iconTextQuote).FontSize(12).TextColor(t.Accent).Shrink(0)
			ui.Text(c, chipText).FontSize(11.5).FontWeight(500).TextColor(t.Text.Alpha(0.88)).
				SingleLine().Grow(1).Shrink(1).MinWidth(0).Tooltip(sel)
			dismiss := ui.Box(c.Key("qa-sel-dismiss")).Size(20, 20).Radius(6).Center().
				Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).
				Label(i18n.T("清除选中上下文")).Tooltip(i18n.T("清除选中上下文")).Shrink(0)
			if dismiss.Hovered() {
				dismiss.Background(hoverFill(t))
			}
			dismiss.Children(func() {
				ui.Icon(c, iconX).FontSize(11).TextColor(t.TextMuted)
			})
			if dismiss.Clicked() {
				a.dismissQASelection()
			}
		})

		ui.Row(c.Key("qa-sel-actions")).Gap(6).AlignItems(ui.Center).Children(func() {
			for _, act := range qaSelectionQuickActions {
				lbl := i18n.T(act.label)
				pill := ui.Row(c.Key("qa-sel-"+act.kind)).Height(24).Padding(0, 9).Radius(7).Gap(4).
					AlignItems(ui.Center).Background(t.Text.Alpha(0.045)).Border(1, t.Border.Alpha(0.24)).
					Focusable().Role(ui.RoleButton).Label(lbl).Disabled(running).Shrink(0)
				if !running {
					pill.Cursor(ui.CursorPointer)
					if pill.Hovered() {
						pill.Background(hoverFill(t)).Border(1, t.Accent.Alpha(0.38))
					}
				}
				pill.Children(func() {
					ui.Icon(c, act.icon).FontSize(11).TextColor(t.Accent)
					ui.Text(c, lbl).FontSize(11.5).FontWeight(500).TextColor(t.Text.Alpha(0.86)).NoWrap()
				})
				if pill.Clicked() {
					a.qaApplySelectionQuickAction(act.kind)
				}
			}
		})
	})
}

func qaSelectionPreview(sel string) (preview string, chars int) {
	clean := strings.Join(strings.Fields(sel), " ")
	rs := []rune(clean)
	chars = utf8.RuneCountInString(strings.TrimSpace(sel))
	const maxPreview = 24
	if len(rs) > maxPreview {
		return string(rs[:maxPreview]) + "…", chars
	}
	return string(rs), chars
}

// qaRoundButton is the round send or stop button beside the field.
func (a *App) qaRoundButton(c *ui.Context, key string, icon *ui.SVG, label string, disabled bool) ui.Element {
	t := c.Theme()
	b := ui.Box(c.Key(key)).Size(32, 32).Radius(16).Center().Focusable().Role(ui.RoleButton).Label(label).Tooltip(label).Disabled(disabled)
	fill, ink := accentFill(a.look), white
	if disabled {
		fill, ink = t.Text.Alpha(0.08), t.Text.Alpha(0.3)
	} else {
		b.Cursor(ui.CursorPointer)
		if b.Hovered() {
			fill = fill.Mix(white, 0.12)
		}
	}
	b.Background(fill).Children(func() { ui.Icon(c, icon).FontSize(16).TextColor(ink) })
	return b
}

func (a *App) qaEmpty(c *ui.Context, name string) {
	t := c.Theme()
	isAsk := a.qaMode() == agent.ModeAsk
	leadIcon := iconSparkles
	desc := i18n.T("搜索阅读空间文档并标出出处，也能直接帮你起草笔记、整理待办、绘制白板与管理数据库。")
	examples := qaAssistantExamples
	if isAsk {
		leadIcon = iconAsk
		desc = i18n.T("ArcMD 会像翻资料一样搜索、阅读这个空间里的文档来回答，并标出每句话的出处。")
		examples = qaAskExamples
	}
	ui.Column(c.Key("qa-empty")).Gap(10).Padding(24, 6, 6, 6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, leadIcon).FontSize(28).TextColor(t.Accent)
		ui.Text(c, fmt.Sprintf(i18n.T("向「%s」提问"), name)).FontSize(15).FontWeight(600).TextAlign(ui.Center)
		ui.Text(c, desc).FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center).MaxWidth(290)
		if err := a.qaReady(); err != nil {
			ui.Text(c, err.Error()).FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center)
			if a.button(c, "qa-setup", i18n.T("设置模型…"), sbtnPrimary, false).Clicked() {
				a.openSettings(tabAI)
			}
			return
		}
		ui.Column(c).Gap(6).Padding(8, 0, 0, 0).AlignItems(ui.Stretch).WidthPercent(100).MaxWidth(360).Children(func() {
			for i, item := range examples {
				ex := i18n.T(item.text)
				row := ui.Row(c.Key(fmt.Sprintf("qa-example-%d", i))).Padding(8, 12).Radius(9).Gap(8).AlignItems(ui.Center).
					Background(t.Text.Alpha(0.04)).Border(1, t.Border.Alpha(0.22)).Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(ex)
				if row.Hovered() {
					row.Background(hoverFill(t).Mix(t.Text.Alpha(0.04), 0.5)).Border(1, t.Border.Alpha(0.42))
				}
				row.Children(func() {
					ui.Icon(c, item.icon).FontSize(13).TextColor(t.TextMuted).Shrink(0)
					ui.Text(c, ex).FontSize(13).Shrink(1).MinWidth(0)
				})
				if row.Clicked() {
					a.qa.input = ex
					a.askQA()
				}
			}
		})
		ui.Text(c, i18n.T("提问时，读到的文档片段会发送给你设置的模型服务。")).FontSize(11).TextColor(t.TextMuted.Alpha(0.8)).
			TextAlign(ui.Center).MaxWidth(290).Padding(6, 0, 0, 0)
	})
}

func (a *App) qaQuestion(c *ui.Context, turn *qaTurn) {
	t := c.Theme()
	ui.Row(c.Key("q")).Transition(ui.ElementTransition{
		Duration: 180 * time.Millisecond,
		Enter:    &ui.Motion{Y: 5, Opacity: 0},
	}).Children(func() {
		ui.Spacer(c)
		ui.Box(c.Key("bubble")).Padding(9, 13).Radius(13).
			Background(t.Accent.Alpha(0.13)).Border(1, t.Accent.Alpha(0.20)).MaxWidthPercent(84).Children(func() {
			ui.Text(c, turn.question).FontSize(13.5).LineHeight(1.5).Selectable()
		})
	})
}

// qaApproval renders the in-chat confirmation card for destructive or sensitive actions,
// collapsing into a quiet single-line badge once resolved.
func (a *App) qaApproval(c *ui.Context, turn *qaTurn) {
	ap := turn.pendingApproval
	if ap == nil {
		return
	}
	t := c.Theme()
	title := strings.TrimSpace(ap.Title)
	if title == "" {
		title = i18n.T("确认执行操作")
	}

	if ap.resolved {
		statusText := fmt.Sprintf(i18n.T("已拒绝 · %s"), title)
		badgeIcon := iconX
		badgeInk := t.TextMuted
		if ap.allowed {
			statusText = fmt.Sprintf(i18n.T("已允许 · %s"), title)
			badgeIcon = iconCheck
			badgeInk = t.Success
		}
		displayPath := strings.TrimSpace(ap.Path)
		if displayPath == "" {
			displayPath = strings.TrimSpace(ap.Target)
		}
		if displayPath != "" {
			statusText += " · " + displayPath
		}
		ui.Row(c.Key("approval-done")).Gap(7).Padding(6, 10).Radius(9).AlignItems(ui.Center).
			Background(t.Text.Alpha(0.035)).Border(1, t.Border.Alpha(0.28)).Children(func() {
			ui.Icon(c, badgeIcon).FontSize(12.5).TextColor(badgeInk).Shrink(0)
			ui.Text(c, statusText).FontSize(12).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0).Tooltip(statusText)
		})
		return
	}

	tint := t.Accent
	badgeLabel := i18n.T("写入确认")
	if ap.Destructive {
		tint = t.Danger
		badgeLabel = i18n.T("需确认")
	}
	displayPath := strings.TrimSpace(ap.Path)
	if displayPath == "" {
		displayPath = strings.TrimSpace(ap.Target)
	}
	ui.Column(c.Key("approval-card")).Gap(9).Padding(11, 12).Radius(11).
		Background(tint.Alpha(0.075)).Border(1, tint.Alpha(0.32)).
		Transition(ui.ElementTransition{
			Duration: 160 * time.Millisecond,
			Enter:    &ui.Motion{Y: 4, Opacity: 0},
		}).Children(func() {
		ui.Row(c.Key("head")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("badge")).Size(22, 22).Radius(6).Background(tint.Alpha(0.14)).Center().Shrink(0).Children(func() {
				ui.Icon(c, iconAlert).FontSize(13).TextColor(tint)
			})
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(t.Text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
			ui.Box(c.Key("risk")).Padding(2, 6).Radius(5).Background(tint.Alpha(0.14)).Shrink(0).Children(func() {
				ui.Text(c, badgeLabel).FontSize(10.5).FontWeight(600).TextColor(tint).NoWrap()
			})
		})
		if displayPath != "" {
			ui.Row(c.Key("path")).Gap(6).Padding(5, 8).Radius(7).AlignItems(ui.Center).
				Background(t.Text.Alpha(0.04)).Border(1, t.Border.Alpha(0.22)).Children(func() {
				fileIcon(c, displayPath, vault.Title(displayPath), 13)
				ui.Text(c, displayPath).FontSize(12).FontWeight(500).TextColor(t.Text.Alpha(0.86)).
					SingleLine().Grow(1).Shrink(1).MinWidth(0).Tooltip(displayPath)
			})
		}
		if detail := strings.TrimSpace(ap.Detail); detail != "" {
			ui.Text(c, detail).FontSize(12).LineHeight(1.45).TextColor(t.TextMuted)
		}
		ui.Row(c.Key("btns")).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			if ap.Destructive {
				if a.button(c, "approval-allow", i18n.T("允许"), sbtnDanger, false).Clicked() {
					a.resolveQAApproval(turn, true)
				}
				if a.button(c, "approval-deny", i18n.T("拒绝"), sbtnSecondary, false).Clicked() {
					a.resolveQAApproval(turn, false)
				}
				return
			}
			if a.button(c, "approval-allow", i18n.T("允许"), sbtnPrimary, false).Clicked() {
				a.resolveQAApproval(turn, true)
			}
			if a.button(c, "approval-session", i18n.T("本次会话允许"), sbtnSecondary, false).Clicked() {
				a.resolveQAApprovalWithSession(turn, true, true)
			}
			if a.button(c, "approval-deny", i18n.T("拒绝"), sbtnGhost, false).Clicked() {
				a.resolveQAApproval(turn, false)
			}
		})
	})
}

// qaActions renders compact clickable action result cards with Open and Undo controls.
func (a *App) qaActions(c *ui.Context, turn *qaTurn) {
	if len(turn.actions) == 0 {
		return
	}
	t := c.Theme()
	ui.Column(c.Key("actions")).Gap(6).Padding(2, 0, 0, 0).Children(func() {
		for i, card := range turn.actions {
			if card == nil {
				continue
			}
			key := fmt.Sprintf("act-%d", i)
			if card.ID != "" {
				key = "act-" + card.ID
			}
			iconBg := t.Accent.Alpha(0.11)
			iconInk := t.Accent
			titleInk := t.Text.Alpha(0.92)
			if card.Undone {
				iconBg = t.Text.Alpha(0.06)
				iconInk = t.TextMuted
				titleInk = t.TextMuted
			}

			title := strings.TrimSpace(card.Title)
			if title == "" {
				title = qaActionCardFallbackTitle(card)
			}
			sub := qaActionCardSubtitle(card)
			canOpen := (card.Path != "" || card.OutPath != "") && card.Action != "doc.delete" && !(card.Undone && card.CreatedNew)

			ui.Row(c.Key(key)).Padding(8, 10).Radius(10).Gap(9).AlignItems(ui.Center).
				Background(t.Text.Alpha(0.036)).Border(1, t.Border.Alpha(0.28)).
				Transition(ui.ElementTransition{
					Duration: 160 * time.Millisecond,
					Enter:    &ui.Motion{Y: 4, Opacity: 0},
				}).Children(func() {
				ui.Box(c.Key("ic")).Size(28, 28).Radius(8).Background(iconBg).Center().Shrink(0).Children(func() {
					ui.Icon(c, qaActionCardIcon(card)).FontSize(14).TextColor(iconInk)
				})
				ui.Column(c.Key("info")).Gap(1).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, title).FontSize(12.5).FontWeight(550).TextColor(titleInk).SingleLine().Shrink(1).MinWidth(0).Tooltip(title)
					if sub != "" {
						ui.Text(c, sub).FontSize(11).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0).Tooltip(sub)
					}
				})
				ui.Row(c.Key("btns")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
					if canOpen {
						if a.button(c, "open", i18n.T("打开"), sbtnSecondary, false).Clicked() {
							a.openQAActionCard(card)
						}
					}
					switch {
					case card.Undone:
						ui.Box(c.Key("undone")).Padding(3, 7).Radius(6).Background(t.Text.Alpha(0.055)).Shrink(0).Children(func() {
							ui.Text(c, i18n.T("已撤销")).FontSize(11).FontWeight(500).TextColor(t.TextMuted).NoWrap()
						})
					case card.Undoable:
						if a.button(c, "undo", i18n.T("撤销"), sbtnGhost, false).Clicked() {
							a.undoQAActionCard(card)
						}
					}
				})
			})
		}
	})
}

func qaActionCardIcon(card *qaActionCard) *ui.SVG {
	if card == nil {
		return iconSparkles
	}
	switch card.Tool {
	case agent.ToolWriteWhiteboard:
		return iconWhiteboard
	case agent.ToolManageDatabase:
		return iconDatabase
	case agent.ToolManageTasks:
		return iconListTodo
	case agent.ToolDocProperties:
		return iconHash
	case agent.ToolDailyNote:
		return iconCalendar
	case agent.ToolCreateDoc:
		return iconFilePlus
	case agent.ToolEditDoc:
		return iconPencil
	case agent.ToolOrganizeDoc:
		switch card.Op {
		case "delete":
			return iconTrash
		case "pin", "unpin":
			return iconPin
		case "favorite", "unfavorite":
			return iconStar
		case "mkdir":
			return iconFolderPlus
		default:
			return iconFolder
		}
	case agent.ToolHistoryExport:
		if card.Action == "export.doc" || card.OutPath != "" {
			low := strings.ToLower(card.OutPath)
			switch {
			case strings.HasSuffix(low, ".pdf"):
				return iconFilePDF
			case strings.HasSuffix(low, ".mdz"):
				return iconFileArchive
			default:
				return iconDownload
			}
		}
		return iconHistory
	}
	if card.Path != "" {
		return fileIconGlyph(card.Path)
	}
	return iconSparkles
}

func qaActionCardFallbackTitle(card *qaActionCard) string {
	if card == nil {
		return i18n.T("已完成操作")
	}
	if card.Path != "" {
		return vault.Title(card.Path)
	}
	if card.OutPath != "" {
		return card.OutPath
	}
	return i18n.T("已完成操作")
}

func qaActionCardSubtitle(card *qaActionCard) string {
	if card == nil {
		return ""
	}
	target := strings.TrimSpace(card.Path)
	if target == "" {
		target = strings.TrimSpace(card.OutPath)
	}
	detail := strings.TrimSpace(card.Detail)
	switch {
	case target != "" && detail != "" && detail != target:
		return target + " · " + detail
	case detail != "":
		return detail
	default:
		return target
	}
}

func (a *App) qaStatus(c *ui.Context, spaceID string, turn *qaTurn) {
	t := c.Theme()
	if (turn.running || turn.revealing) && turn.displayAnswer() == "" && len(turn.steps) == 0 && turn.pendingApproval == nil {
		label := i18n.T("正在查找…")
		switch {
		case turn.retrying:
			label = i18n.T("正在重试")
		case turn.thinking:
			label = i18n.T("思考中…")
		}
		ui.Row(c.Key("working")).Gap(9).Padding(8, 11).Radius(11).AlignItems(ui.Center).
			Background(t.Text.Alpha(0.032)).Border(1, t.Border.Alpha(0.32)).
			Transition(ui.ElementTransition{
				Duration: 160 * time.Millisecond,
				Enter:    &ui.Motion{Y: 4, Opacity: 0},
				Exit:     &ui.Motion{Collapse: true, Opacity: 0},
			}).Children(func() {
			qaGhostAvatar(c, &turn.avatar)
			ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(t.Text.Alpha(0.82)).Role(ui.RoleStatus)
			ui.Spacer(c)
			qaPulseDots(c, t.Accent)
		})
	}
	if turn.stopped {
		ui.Row(c.Key("stopped")).Gap(6).AlignItems(ui.Center).Padding(2, 0).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(t.TextMuted.Alpha(0.55))
			ui.Text(c, i18n.T("已停止")).FontSize(12).TextColor(t.TextMuted)
		})
	}
	if turn.err != nil {
		ui.Column(c.Key("error")).Gap(8).Padding(10, 12).Radius(10).
			Background(t.Danger.Alpha(0.08)).Border(1, t.Danger.Alpha(0.22)).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Icon(c, iconAlert).FontSize(14).TextColor(t.Danger).Padding(2, 0, 0, 0)
				ui.Text(c, qaErrorText(turn.err)).FontSize(13).LineHeight(1.45).TextColor(t.Danger).Selectable().Shrink(1).MinWidth(0)
			})
			ui.Row(c).Gap(8).Children(func() {
				if a.button(c, "retry", i18n.T("重试"), sbtnSecondary, false).Clicked() {
					a.retryQA(spaceID, turn)
				}
				if a.qaReady() != nil && a.button(c, "setup", i18n.T("设置模型…"), sbtnSecondary, false).Clicked() {
					a.openSettings(tabAI)
				}
			})
		})
	}
}

// qaPulseDots renders three softly breathing dots during live agent work,
// falling back to a static ellipsis when ReduceMotion is enabled.
func qaPulseDots(c *ui.Context, color ui.Color) {
	if c.Preferences().ReduceMotion {
		return
	}
	c.After(45 * time.Millisecond)
	sec := float64(c.Now().UnixNano()) / 1e9
	ui.Row(c.Key("dots")).Gap(3).AlignItems(ui.Center).Children(func() {
		for i := range 3 {
			phase := sec*4.6 - float64(i)*0.65
			wave := float32(0.5 + 0.5*math.Sin(phase))
			alpha := 0.25 + 0.65*wave
			lift := -1.4 * wave
			ui.Box(c.Key(i)).Size(3.5, 3.5).Radius(2).Background(color.Alpha(alpha)).
				Translate(0, lift)
		}
	})
}

// liveStepHeadline describes what the agent is actively doing in the header.
func (t *qaTurn) liveStepHeadline() string {
	if t.retrying {
		return i18n.T("正在重试")
	}
	if t.pendingApproval != nil && !t.pendingApproval.resolved {
		return i18n.T("等待确认…")
	}
	for i := len(t.steps) - 1; i >= 0; i-- {
		st := t.steps[i]
		if !st.done {
			m := assistantStepMeta(st.call)
			if m.subject != "" {
				return m.active + " " + m.subject
			}
			return m.active
		}
	}
	if t.thinking {
		return i18n.T("思考中…")
	}
	return i18n.T("正在查找…")
}

// consultedTitles returns up to 3 distinct document titles inspected or modified in steps.
func (t *qaTurn) consultedTitles() []string {
	var out []string
	seen := map[string]bool{}
	for _, st := range t.steps {
		m := assistantStepMeta(st.call)
		if m.docPath == "" || m.subject == "" {
			continue
		}
		key := strings.ToLower(m.docPath)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, m.subject)
		if len(out) == 3 {
			break
		}
	}
	return out
}

func isAssistantMutatingTool(name string) bool {
	switch name {
	case agent.ToolCreateDoc,
		agent.ToolEditDoc,
		agent.ToolOrganizeDoc,
		agent.ToolDailyNote,
		agent.ToolManageTasks,
		agent.ToolDocProperties,
		agent.ToolWriteWhiteboard,
		agent.ToolManageDatabase,
		agent.ToolHistoryExport:
		return true
	}
	return false
}

// qaSteps renders the unified Agent Exploration Card: live Ghost + active
// headline while exploring, compact docIcon-badged summary once answering,
// and a smoothly collapsible vertical timeline of interactive steps.
func (a *App) qaSteps(c *ui.Context, spaceID string, turn *qaTurn) {
	t := c.Theme()
	waiting := (turn.running || turn.revealing) && turn.displayAnswer() == ""
	open := turn.stepsOpen()

	reads := 0
	actions := 0
	for _, st := range turn.steps {
		switch {
		case st.call.Name == agent.ToolRead || st.call.Name == agent.ToolReadImage:
			reads++
		case isAssistantMutatingTool(st.call.Name):
			actions++
		}
	}

	borderCol := t.Border.Alpha(0.34)
	if waiting {
		borderCol = t.Accent.Alpha(0.24)
	}

	card := ui.Column(c.Key("steps")).Radius(11).
		Background(t.Text.Alpha(0.032)).Border(1, borderCol).Clip().
		Transition(ui.ElementTransition{
			Duration: 180 * time.Millisecond,
			Colors:   true,
			Size:     true,
			Enter:    &ui.Motion{Y: 4, Opacity: 0},
		})

	card.Children(func() {
		if waiting {
			ui.Column(c.Key("live-banner")).
				Transition(ui.ElementTransition{
					Duration: 160 * time.Millisecond,
					Enter:    &ui.Motion{Collapse: true, Opacity: 0},
					Exit:     &ui.Motion{Collapse: true, Opacity: 0},
				}).Children(func() {
				ui.Row(c.Key("live-row")).Gap(8).Padding(7, 10).AlignItems(ui.Center).
					Background(t.Accent.Alpha(0.05)).Children(func() {
					qaGhostAvatar(c, &turn.avatar)
					ui.Text(c, turn.liveStepHeadline()).FontSize(12.5).FontWeight(550).
						TextColor(t.Text.Alpha(0.88)).SingleLine().Shrink(1).MinWidth(0).Role(ui.RoleStatus)
					ui.Spacer(c)
					qaPulseDots(c, t.Accent)
				})
				ui.Box(c).Height(1).Background(separator(t))
			})
		}

		head := ui.Row(c.Key("steps-head")).Gap(8).Padding(7, 10).MinHeight(32).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(i18n.T("查找过程"))
		if head.Hovered() {
			head.Background(hoverFill(t).Alpha(0.65))
		}
		head.Children(func() {
			titles := turn.consultedTitles()
			if len(titles) > 0 {
				ui.Row(c.Key("doc-stack")).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
					for idx, title := range titles {
						ui.Box(c.Key(idx)).Children(func() { docIcon(c, title, 15) })
					}
				})
			} else {
				ui.Box(c.Key("search-badge")).Size(17, 17).Radius(5).Background(t.Accent.Alpha(0.12)).Center().Shrink(0).Children(func() {
					ui.Icon(c, iconSparkles).FontSize(10.5).TextColor(t.Accent)
				})
			}
			summary := fmt.Sprintf(i18n.T("查找了 %d 步 · 阅读 %d 处"), len(turn.steps), reads)
			if actions > 0 {
				summary = fmt.Sprintf(i18n.T("执行了 %d 步 · 操作 %d 处"), len(turn.steps), actions)
			}
			ui.Text(c, summary).FontSize(12).FontWeight(500).TextColor(t.Text.Alpha(0.82)).SingleLine().Shrink(1).MinWidth(0)
			ui.Spacer(c)
			rot := float32(0)
			if open {
				rot = 90
			}
			ui.Box(c.Key("chev")).Size(16, 16).Center().Shrink(0).
				AnimatePose(ui.Pose{Rotate: rot}, ui.Snappy).Children(func() {
				ui.Icon(c, iconChevronRight).FontSize(12).TextColor(t.TextMuted)
			})
		})
		if head.Clicked() {
			turn.expanded = !open
			turn.userToggled = true
		}

		if !open {
			return
		}

		ui.Column(c.Key("steps-body")).
			Transition(ui.ElementTransition{
				Duration: 180 * time.Millisecond,
				Enter:    &ui.Motion{Collapse: true, Y: -4},
				Exit:     &ui.Motion{Collapse: true, Y: -4},
			}).Children(func() {
			ui.Box(c).Height(1).Background(separator(t))
			ui.Column(c.Key("timeline")).Padding(6, 8, 7, 10).Children(func() {
				for i, st := range turn.steps {
					a.qaStepItem(c, spaceID, st, i, len(turn.steps))
				}
			})
		})
	})
}

func (a *App) qaStepItem(c *ui.Context, spaceID string, st *qaStep, index, total int) {
	t := c.Theme()
	meta := assistantStepMeta(st.call)
	hits := st.ensureHits()
	canJump := meta.docPath != "" && !st.failed
	canExpand := meta.docPath == "" && len(hits) > 0
	interactive := canJump || canExpand

	ui.Row(c.Key(fmt.Sprintf("step-%d", index))).Gap(8).AlignItems(ui.Stretch).
		Transition(ui.ElementTransition{
			Duration: 160 * time.Millisecond,
			Enter:    &ui.Motion{Collapse: true, Y: -3, Opacity: 0},
		}).Children(func() {
		// Left timeline rail + circular step node.
		ui.Column(c.Key("rail")).Width(18).AlignItems(ui.Center).Shrink(0).Children(func() {
			topAlpha := float32(0.55)
			if index == 0 {
				topAlpha = 0
			}
			ui.Box(c).Width(1.5).Height(5).Background(t.Border.Alpha(topAlpha))
			qaStepNode(c, st, meta)
			botAlpha := float32(0.55)
			if index == total-1 {
				botAlpha = 0
			}
			ui.Box(c).Width(1.5).Grow(1).MinHeight(5).Background(t.Border.Alpha(botAlpha))
		})

		// Right step body + optional inline hit preview drawer.
		ui.Column(c.Key("main")).Grow(1).MinWidth(0).Padding(1, 0, 2, 0).Children(func() {
			row := ui.Row(c.Key("bar")).Gap(5).Padding(4, 6).Radius(7).MinHeight(24).AlignItems(ui.Center)
			if interactive {
				row.Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).
					Label(strings.TrimSpace(meta.verb + " " + meta.subject))
				if row.Hovered() {
					row.Background(hoverFill(t))
				}
			}
			hovered := row.Hovered()
			row.Children(func() {
				verbInk := t.TextMuted
				subjInk := t.Text.Alpha(0.86)
				if st.failed {
					verbInk, subjInk = t.Danger, t.Danger
				}
				ui.Text(c, meta.verb).FontSize(11.5).TextColor(verbInk).NoWrap().Shrink(0)
				if meta.subject != "" {
					ui.Text(c, docName(meta.subject)).FontSize(12).FontWeight(550).TextColor(subjInk).
						SingleLine().Shrink(1).MinWidth(0).Tooltip(meta.subject)
				}
				if meta.scope != "" {
					ui.Box(c.Key("scope")).Padding(1, 5).Radius(4).Background(t.Text.Alpha(0.055)).
						Shrink(2).MinWidth(0).MaxWidth(96).Clip().Children(func() {
						ui.Text(c, meta.scope).FontSize(10.5).TextColor(t.TextMuted).SingleLine().Tooltip(meta.scope)
					})
				}
				ui.Spacer(c)
				if r := assistantStepResult(st); r != "" {
					resInk := t.TextMuted
					resBg := ui.Color{}
					if st.failed {
						resInk = t.Danger
						resBg = t.Danger.Alpha(0.10)
					} else if !strings.HasPrefix(st.result, "No ") && (st.call.Name == agent.ToolSearch || st.call.Name == agent.ToolGrep) {
						resInk = t.Accent
						resBg = t.Accent.Alpha(0.10)
					}
					ui.Box(c.Key("res")).Padding(1, 6).Radius(5).Background(resBg).Shrink(0).Children(func() {
						ui.Text(c, r).FontSize(10.5).FontWeight(500).TextColor(resInk).NoWrap()
					})
				}
				if canExpand {
					rot := float32(0)
					if st.open {
						rot = 90
					}
					ui.Box(c.Key("hit-chev")).Size(13, 13).Center().Shrink(0).
						AnimatePose(ui.Pose{Rotate: rot}, ui.Snappy).Children(func() {
						ui.Icon(c, iconChevronRight).FontSize(11).TextColor(t.TextMuted)
					})
				} else if canJump && hovered {
					ui.Icon(c, iconArrowUpRight).FontSize(11).TextColor(t.Accent).Shrink(0)
				}
			})

			if row.Clicked() {
				switch {
				case canJump:
					a.openCitation(spaceID, agent.Citation{Path: meta.docPath, From: meta.from, To: meta.to})
				case canExpand:
					st.open = !st.open
				}
			}

			if canExpand && st.open {
				ui.Column(c.Key("hits")).Gap(2).Padding(3, 2, 4, 4).
					Transition(ui.ElementTransition{
						Duration: 150 * time.Millisecond,
						Enter:    &ui.Motion{Collapse: true, Y: -3, Opacity: 0},
						Exit:     &ui.Motion{Collapse: true, Y: -3, Opacity: 0},
					}).Children(func() {
					for hi, h := range hits {
						hRow := ui.Column(c.Key(hi)).Gap(2).Padding(4, 7).Radius(6).
							Background(t.Text.Alpha(0.028)).Cursor(ui.CursorPointer).Focusable().Role(ui.RoleLink).Label(h.head)
						if hRow.Hovered() {
							hRow.Background(hoverFill(t))
						}
						hRow.Children(func() {
							iconTitle := h.head
							if h.path != "" {
								iconTitle = vault.Title(h.path)
							}
							ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
								fileIcon(c, h.path, iconTitle, 13)
								ui.Text(c, docName(h.head)).FontSize(11.5).FontWeight(500).TextColor(t.Text.Alpha(0.84)).
									SingleLine().Shrink(1).MinWidth(0)
								ui.Spacer(c)
								if h.loc != "" {
									ui.Text(c, h.loc).FontSize(10.5).TextColor(t.TextMuted).NoWrap().Shrink(0)
								}
							})
							if h.text != "" {
								ui.Text(c, h.text).FontSize(11).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0).Padding(0, 0, 0, 18)
							}
						})
						if hRow.Clicked() && h.path != "" {
							a.openCitation(spaceID, agent.Citation{Path: h.path, From: max(h.line, 1), To: max(h.line, 1)})
						}
					}
				})
			}
		})
	})
}

func qaStepNode(c *ui.Context, st *qaStep, meta qaStepMeta) {
	t := c.Theme()
	switch {
	case !st.done:
		ui.Box(c.Key("spin")).Size(18, 18).Radius(9).Background(t.Accent.Alpha(0.13)).Center().Shrink(0).Children(func() {
			ui.Spinner(c).Size(11, 11)
		})
	case st.failed:
		ui.Box(c.Key("err")).Size(18, 18).Radius(9).Background(t.Danger.Alpha(0.13)).Center().Shrink(0).Children(func() {
			ui.Icon(c, iconAlert).FontSize(11).TextColor(t.Danger)
		})
	case meta.docPath != "" && st.call.Name == agent.ToolRead:
		ui.Box(c.Key("doc")).Size(18, 18).Center().Shrink(0).Children(func() {
			fileIcon(c, meta.docPath, meta.subject, 16)
		})
	case st.call.Name == agent.ToolSearch:
		ui.Box(c.Key("spark")).Size(18, 18).Radius(9).Background(t.Accent.Alpha(0.12)).Center().Shrink(0).Children(func() {
			ui.Icon(c, iconSparkles).FontSize(11).TextColor(t.Accent)
		})
	default:
		icon := qaStepToolIcon(st.call)
		bg := t.Text.Alpha(0.06)
		ink := t.TextMuted
		if isAssistantMutatingTool(st.call.Name) {
			bg = t.Accent.Alpha(0.11)
			ink = t.Accent
		}
		ui.Box(c.Key("ic")).Size(18, 18).Radius(9).Background(bg).Center().Shrink(0).Children(func() {
			ui.Icon(c, icon).FontSize(10.5).TextColor(ink)
		})
	}
}

func qaStepToolIcon(call agent.ToolCall) *ui.SVG {
	var args struct {
		Op string `json:"op"`
	}
	_ = json.Unmarshal([]byte(call.Args), &args)
	switch call.Name {
	case agent.ToolGlob:
		return iconFolder
	case agent.ToolReadImage:
		return iconImage
	case agent.ToolOutline:
		return iconListTree
	case agent.ToolLinks:
		return iconLink
	case agent.ToolCreateDoc:
		return iconFilePlus
	case agent.ToolEditDoc:
		return iconPencil
	case agent.ToolOrganizeDoc:
		switch args.Op {
		case "delete":
			return iconTrash
		case "pin", "unpin":
			return iconPin
		case "favorite", "unfavorite":
			return iconStar
		case "mkdir":
			return iconFolderPlus
		default:
			return iconFolder
		}
	case agent.ToolDailyNote:
		return iconCalendar
	case agent.ToolManageTasks:
		return iconListTodo
	case agent.ToolSpaceGraph:
		if args.Op == "tags" {
			return iconHash
		}
		return iconLink
	case agent.ToolDocProperties:
		return iconSliders
	case agent.ToolWriteWhiteboard:
		return iconWhiteboard
	case agent.ToolManageDatabase:
		return iconDatabase
	case agent.ToolHistoryExport:
		switch args.Op {
		case "export":
			return iconDownload
		case "template_list", "template_read":
			return iconLayoutTemplate
		default:
			return iconHistory
		}
	default:
		return iconSearch
	}
}

// assistantStepMeta localizes the 10 assistant action tools cleanly and
// falls back to stepMeta for the 6 read-only space exploration tools.
func assistantStepMeta(call agent.ToolCall) qaStepMeta {
	var args struct {
		Op      string `json:"op"`
		Mode    string `json:"mode"`
		Path    string `json:"path"`
		Title   string `json:"title"`
		Name    string `json:"name"`
		Query   string `json:"query"`
		Tag     string `json:"tag"`
		Heading string `json:"heading"`
		Status  string `json:"status"`
		Format  string `json:"format"`
		Target  string `json:"target"`
		To      string `json:"to"`
		Line    int    `json:"line"`
	}
	_ = json.Unmarshal([]byte(call.Args), &args)

	docSubject := func() string {
		if args.Path != "" {
			return vault.Title(args.Path)
		}
		if args.Title != "" {
			return args.Title
		}
		if args.Name != "" {
			return args.Name
		}
		return ""
	}

	switch call.Name {
	case agent.ToolCreateDoc:
		return qaStepMeta{
			verb:    i18n.T("新建文档"),
			active:  i18n.T("正在新建文档"),
			subject: docSubject(),
			scope:   docFolderBreadcrumb(args.Path),
			docPath: args.Path,
			from:    1,
			to:      1,
		}
	case agent.ToolEditDoc:
		verb, active := i18n.T("编辑文档"), i18n.T("正在编辑文档")
		mode := args.Op
		if mode == "" {
			mode = args.Mode
		}
		switch mode {
		case "append":
			verb, active = i18n.T("追加内容"), i18n.T("正在追加内容")
		case "prepend":
			verb, active = i18n.T("写入开头"), i18n.T("正在写入开头")
		case "patch":
			verb, active = i18n.T("局部修改"), i18n.T("正在修改文档")
		case "frontmatter":
			verb, active = i18n.T("更新属性"), i18n.T("正在更新属性")
		}
		return qaStepMeta{
			verb:    verb,
			active:  active,
			subject: docSubject(),
			scope:   docFolderBreadcrumb(args.Path),
			docPath: args.Path,
			from:    1,
			to:      1,
		}
	case agent.ToolOrganizeDoc:
		verb, active := i18n.T("整理文档"), i18n.T("正在整理文档")
		jumpPath := args.Path
		switch args.Op {
		case "open":
			verb, active = i18n.T("打开文档"), i18n.T("正在打开文档")
		case "mkdir":
			verb, active = i18n.T("新建文件夹"), i18n.T("正在新建文件夹")
			jumpPath = ""
		case "rename":
			verb, active = i18n.T("重命名"), i18n.T("正在重命名")
		case "move":
			verb, active = i18n.T("移动文档"), i18n.T("正在移动文档")
		case "pin":
			verb, active = i18n.T("置顶文档"), i18n.T("正在置顶")
		case "unpin":
			verb, active = i18n.T("取消置顶"), i18n.T("正在取消置顶")
		case "favorite":
			verb, active = i18n.T("收藏文档"), i18n.T("正在收藏")
		case "unfavorite":
			verb, active = i18n.T("取消收藏"), i18n.T("正在取消收藏")
		case "delete":
			verb, active = i18n.T("删除文档"), i18n.T("正在删除文档")
			jumpPath = ""
		}
		sub := docSubject()
		if sub == "" {
			if args.Target != "" {
				sub = args.Target
			} else if args.To != "" {
				sub = args.To
			}
		}
		return qaStepMeta{
			verb:    verb,
			active:  active,
			subject: sub,
			scope:   docFolderBreadcrumb(args.Path),
			docPath: jumpPath,
			from:    1,
			to:      1,
		}
	case agent.ToolDailyNote:
		verb, active := i18n.T("今日笔记"), i18n.T("正在查看今日笔记")
		switch args.Op {
		case "read":
			verb, active = i18n.T("阅读日记"), i18n.T("正在阅读今日笔记")
		case "append":
			verb, active = i18n.T("追加日记"), i18n.T("正在写入今日笔记")
		case "prepend":
			verb, active = i18n.T("写入日记"), i18n.T("正在写入今日笔记")
		}
		sub := args.Heading
		if sub == "" {
			sub = i18n.T("今日")
		}
		return qaStepMeta{verb: verb, active: active, subject: sub}
	case agent.ToolManageTasks:
		verb, active := i18n.T("查看任务"), i18n.T("正在查看待办任务")
		if args.Op == "update" {
			verb, active = i18n.T("更新任务"), i18n.T("正在更新待办任务")
		}
		sub := docSubject()
		if sub == "" && args.Query != "" {
			sub = "“" + args.Query + "”"
		}
		if sub == "" {
			sub = i18n.T("空间待办")
		}
		scope := ""
		switch {
		case args.Line > 0:
			scope = humanLines(args.Line, args.Line)
		case args.Status == "todo":
			scope = i18n.T("未完成")
		case args.Status == "done":
			scope = i18n.T("已完成")
		}
		return qaStepMeta{
			verb:    verb,
			active:  active,
			subject: sub,
			scope:   scope,
			docPath: args.Path,
			from:    max(args.Line, 1),
			to:      max(args.Line, 1),
		}
	case agent.ToolSpaceGraph:
		verb, active := i18n.T("空间图谱"), i18n.T("正在分析空间图谱")
		switch args.Op {
		case "tags":
			verb, active = i18n.T("查看标签"), i18n.T("正在查看空间标签")
		case "backlinks":
			verb, active = i18n.T("反向链接"), i18n.T("正在查找反向链接")
		case "unresolved":
			verb, active = i18n.T("未解析双链"), i18n.T("正在检查未解析双链")
		case "orphans":
			verb, active = i18n.T("孤立笔记"), i18n.T("正在查找孤立笔记")
		case "deadends":
			verb, active = i18n.T("无出链笔记"), i18n.T("正在查找无出链笔记")
		}
		sub := docSubject()
		if sub == "" && args.Tag != "" {
			sub = "#" + strings.TrimPrefix(args.Tag, "#")
		}
		return qaStepMeta{
			verb:    verb,
			active:  active,
			subject: sub,
			docPath: args.Path,
			from:    1,
			to:      1,
		}
	case agent.ToolDocProperties:
		verb, active := i18n.T("文档属性"), i18n.T("正在查看文档属性")
		switch args.Op {
		case "read":
			verb, active = i18n.T("读取属性"), i18n.T("正在读取文档属性")
		case "set":
			verb, active = i18n.T("设置属性"), i18n.T("正在设置文档属性")
		case "remove":
			verb, active = i18n.T("移除属性"), i18n.T("正在移除文档属性")
		case "aliases":
			verb, active = i18n.T("查看别名"), i18n.T("正在查看文档别名")
		}
		sub := vault.Title(args.Path)
		scope := args.Name
		if sub == "" {
			sub = args.Name
			scope = ""
		}
		return qaStepMeta{
			verb:    verb,
			active:  active,
			subject: sub,
			scope:   scope,
			docPath: args.Path,
			from:    1,
			to:      1,
		}
	case agent.ToolWriteWhiteboard:
		return qaStepMeta{
			verb:    i18n.T("绘制白板"),
			active:  i18n.T("正在绘制白板"),
			subject: docSubject(),
			scope:   docFolderBreadcrumb(args.Path),
			docPath: args.Path,
			from:    1,
			to:      1,
		}
	case agent.ToolManageDatabase:
		verb, active := i18n.T("管理数据库"), i18n.T("正在操作数据库")
		switch args.Op {
		case "query", "list":
			verb, active = i18n.T("查询数据库"), i18n.T("正在查询数据库")
		case "add_record", "create_record":
			verb, active = i18n.T("新增记录"), i18n.T("正在新增数据库记录")
		case "update_record":
			verb, active = i18n.T("更新记录"), i18n.T("正在更新数据库记录")
		case "delete_record":
			verb, active = i18n.T("删除记录"), i18n.T("正在删除数据库记录")
		case "add_property", "update_property", "delete_property":
			verb, active = i18n.T("调整字段"), i18n.T("正在调整数据库字段")
		case "add_view", "update_view", "delete_view":
			verb, active = i18n.T("调整视图"), i18n.T("正在调整数据库视图")
		}
		return qaStepMeta{
			verb:    verb,
			active:  active,
			subject: docSubject(),
			scope:   docFolderBreadcrumb(args.Path),
			docPath: args.Path,
			from:    1,
			to:      1,
		}
	case agent.ToolHistoryExport:
		verb, active := i18n.T("历史与导出"), i18n.T("正在处理历史与导出")
		switch args.Op {
		case "history_list":
			verb, active = i18n.T("版本历史"), i18n.T("正在查看版本历史")
		case "history_read":
			verb, active = i18n.T("读取历史"), i18n.T("正在读取历史版本")
		case "history_diff":
			verb, active = i18n.T("对比版本"), i18n.T("正在对比历史版本")
		case "history_restore":
			verb, active = i18n.T("恢复版本"), i18n.T("正在恢复历史版本")
		case "template_list":
			verb, active = i18n.T("查看模板"), i18n.T("正在查看空间模板")
		case "template_read":
			verb, active = i18n.T("读取模板"), i18n.T("正在读取模板")
		case "export":
			verb, active = i18n.T("导出文档"), i18n.T("正在导出文档")
		}
		scope := ""
		if args.Op == "export" && args.Format != "" {
			scope = strings.ToUpper(args.Format)
		} else {
			scope = docFolderBreadcrumb(args.Path)
		}
		return qaStepMeta{
			verb:    verb,
			active:  active,
			subject: docSubject(),
			scope:   scope,
			docPath: args.Path,
			from:    1,
			to:      1,
		}
	}
	return stepMeta(call)
}

func assistantStepResult(st *qaStep) string {
	if r := stepResult(st); r != "" {
		return r
	}
	if !st.done || st.failed {
		return ""
	}
	if strings.HasPrefix(st.result, "User declined") {
		return i18n.T("已拒绝")
	}
	switch st.call.Name {
	case agent.ToolCreateDoc:
		return i18n.T("已创建")
	case agent.ToolEditDoc:
		return i18n.T("已修改")
	case agent.ToolWriteWhiteboard:
		return i18n.T("已绘制")
	case agent.ToolOrganizeDoc, agent.ToolDailyNote, agent.ToolManageTasks,
		agent.ToolDocProperties, agent.ToolManageDatabase, agent.ToolHistoryExport:
		return i18n.T("已完成")
	}
	return ""
}
