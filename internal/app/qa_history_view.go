package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
)

// Historical conversations drawer and delete confirmation modal for the
// Assistant panel, modeled on Petrichor's AssistantHistory sidebar:
// frosted left-side drawer overlaying qa-card with a dimmed right-edge scrim,
// inline search, pinned + recency buckets, single-line session rows, and
// hover-revealed pin / delete actions.

const (
	qaHistoryDrawerWidth    = float32(236)
	qaHistoryDrawerMinWidth = float32(188)
)

func (a *App) clearQAHistoryDeletePrompt() {
	a.qa.historyDeleteSpace = ""
	a.qa.historyDeleteID = ""
	a.qa.historyDeleteTitle = ""
}

func qaHistoryIconButton(c *ui.Context, key string, icon *ui.SVG, label, tip string) ui.Element {
	t := c.Theme()
	b := ui.Box(c.Key(key)).Size(26, 26).Radius(6).Center().
		Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).
		Label(label).Tooltip(tip)
	ink := t.Text.Alpha(0.68)
	if b.Hovered() {
		b.Background(hoverFill(t))
		ink = t.Text
	}
	b.Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(ink)
	})
	return b
}

// qaHistoryDrawer renders the in-card historical conversations drawer and its
// click-outside scrim inside qa-card.
func (a *App) qaHistoryDrawer(c *ui.Context, spaceID string, s *qaSession) {
	if !a.qa.historyOpen || strings.TrimSpace(spaceID) == "" {
		return
	}
	t := c.Theme()
	col := previewColors(t, a.look)

	drawerW := qaHistoryDrawerWidth
	if cardW := s.preview.panelRect.W; cardW > 0 {
		drawerW = min(qaHistoryDrawerWidth, max(qaHistoryDrawerMinWidth, cardW-36))
		if cardW > 140 && drawerW > cardW-24 {
			drawerW = cardW - 24
		}
	}

	scrim := ui.Box(c.Key("qa-history-scrim")).Absolute().Left(0).Right(0).Top(0).Bottom(0).ZIndex(10).
		Background(modalScrim(a.look.Dark || t.Dark)).
		Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(i18n.T("关闭历史对话"))
	if !c.Preferences().ReduceMotion {
		scrim.Transition(ui.ElementTransition{
			Duration:     200 * time.Millisecond,
			Ease:         ui.EaseOut,
			ExitDuration: 170 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Enter:        &ui.Motion{Opacity: 0},
			Exit:         &ui.Motion{Opacity: 0},
		})
	}
	if scrim.Clicked() {
		a.closeQAHistory()
	}

	drawer := ui.Column(c.Key("qa-history-drawer")).Absolute().Left(0).Top(0).Bottom(0).Width(drawerW).ZIndex(11).
		Background(col.fill.Alpha(0.96)).
		BorderWidth(0, 1, 0, 0).BorderColor(separator(t)).
		Shadow(6, 0, 24, 0, col.shadow).Clip().
		Role(ui.RoleGroup).Label(i18n.T("历史对话"))
	if !c.Preferences().ReduceMotion {
		drawerSpring := ui.Animation{Spring: ui.SpringOptions{Duration: 240 * time.Millisecond, Bounce: 0.02}}
		drawer.Transition(ui.ElementTransition{
			Animation:    &drawerSpring,
			ExitDuration: 180 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Enter:        &ui.Motion{XPercent: -100, Opacity: 0.85},
			Exit:         &ui.Motion{XPercent: -100, Opacity: 0.6},
		})
	}

	drawer.Children(func() {
		ui.Column(c.Key("qa-history-inner")).Grow(1).MinHeight(0).Padding(10, 8, 8, 8).Gap(6).Children(func() {
			// Top header bar (32 DIP): switches cleanly between title+actions and inline search.
			if a.qa.historySearchOpen {
				bar := ui.Row(c.Key("qa-history-search-bar")).Height(32).Padding(0, 2, 0, 8).Gap(4).Radius(8).
					AlignItems(ui.Center).Background(field(t)).Border(1, t.Border.Alpha(0.45))
				bar.Children(func() {
					ui.Icon(c, iconSearch).FontSize(13).TextColor(t.TextMuted).Shrink(0)
					in := a.textInput(c.Key("qa-history-query"), &a.qa.historyQuery).
						Grow(1).MinWidth(0).Height(28).Background(ui.Transparent).
						Border(0, ui.Transparent).FocusRing(false).
						Placeholder(i18n.T("搜索对话")).Label(i18n.T("搜索对话")).AutoFocus()
					if in.Focused() {
						bar.Border(1, t.Accent.Alpha(0.55))
					}
					if in.Shortcut(0, ui.KeyEscape) {
						a.qa.historySearchOpen = false
						a.qa.historyQuery = ""
					}
					if qaHistoryIconButton(c, "qa-history-search-close", iconX, i18n.T("关闭搜索"), i18n.T("关闭搜索")).Clicked() {
						a.qa.historySearchOpen = false
						a.qa.historyQuery = ""
					}
				})
			} else {
				ui.Row(c.Key("qa-history-head")).Height(32).Padding(0, 2, 0, 6).Gap(2).AlignItems(ui.Center).Children(func() {
					ui.Text(c, i18n.T("历史对话")).FontSize(12.5).FontWeight(600).TextColor(col.title).SingleLine().Shrink(1).MinWidth(0)
					ui.Spacer(c)
					if qaHistoryIconButton(c, "qa-history-new", iconNewChat, i18n.T("新对话"), i18n.T("新对话")).Clicked() {
						a.newQASession(spaceID)
					}
					if qaHistoryIconButton(c, "qa-history-search", iconSearch, i18n.T("搜索对话"), i18n.T("搜索对话")).Clicked() {
						a.qa.historySearchOpen = true
					}
					if qaHistoryIconButton(c, "qa-history-close", iconX, i18n.T("关闭"), i18n.T("关闭")).Clicked() {
						a.closeQAHistory()
					}
				})
			}

			ui.Box(c).Height(1).Background(separator(t))

			list := a.qaSessionList(spaceID)
			buckets := qaHistoryBuckets(list, c.Now(), a.qa.historyQuery)
			ui.Scroll(c.Key("qa-history-scroll-"+spaceID)).Grow(1).MinHeight(0).Padding(2, 0, 6, 0).Gap(2).Children(func() {
				if len(buckets) == 0 {
					msg := i18n.T("还没有历史对话，从新对话开始吧")
					if strings.TrimSpace(a.qa.historyQuery) != "" {
						msg = i18n.T("没有匹配的对话")
					}
					ui.Column(c.Key("qa-history-empty")).Padding(24, 10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, msg).FontSize(12).LineHeight(1.5).TextColor(t.TextMuted).TextAlign(ui.Center)
					})
					return
				}

				for bi, bucket := range buckets {
					topPad := float32(2)
					if bi > 0 {
						topPad = 8
					}
					ui.Column(c.Key("bucket-"+bucket.Key)).Padding(topPad, 0, 0, 0).Gap(2).Children(func() {
						ui.Text(c, bucket.Label).FontSize(11).FontWeight(500).
							TextColor(t.TextMuted).Padding(2, 8, 2, 8).NoWrap()
						for _, item := range bucket.Sessions {
							a.qaHistoryRow(c, spaceID, s, item, col)
						}
					})
				}
			})
		})
	})
}

func (a *App) qaHistoryRow(c *ui.Context, spaceID string, s *qaSession, item agent.SessionSummary, col previewLook) {
	t := c.Theme()
	title := strings.TrimSpace(item.Title)
	if title == "" {
		title = i18n.T("新对话")
	}
	active := s != nil && s.id != "" && item.SessionID == s.id

	row := ui.Row(c.Key("sess-"+item.SessionID)).Height(32).Radius(8).
		AlignItems(ui.Center).Padding(0, 4, 0, 8).Gap(2)
	// Suppress row hover actions while the delete confirmation modal is open
	// so the modal's "删除对话" button is unambiguous and the background stays calm.
	rowHovered := row.Hovered() && a.qa.historyDeleteID == ""

	ink := t.Text.Alpha(0.80)
	weight := 400
	switch {
	case active:
		row.Background(glassHover(t)).Border(1, col.hairline)
		ink = col.title
		weight = 500
	case rowHovered:
		row.Background(hoverFill(t))
		ink = col.title
	}

	row.Children(func() {
		openBtn := ui.Row(c.Key("open")).Grow(1).MinWidth(0).Height(32).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(title).AccessSelected(active)
		openBtn.Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(weight).TextColor(ink).SingleLine().Shrink(1).MinWidth(0)
		})
		if openBtn.Clicked() {
			a.switchQASession(spaceID, item.SessionID)
		}

		if item.Pinned || rowHovered {
			pinLabel := i18n.T("置顶对话")
			if item.Pinned {
				pinLabel = i18n.T("取消置顶")
			}
			pinBtn := ui.Box(c.Key("pin")).Size(24, 24).Radius(6).Center().Shrink(0).
				Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).
				Label(pinLabel).Tooltip(pinLabel)
			pinInk := t.TextMuted
			if item.Pinned {
				pinInk = t.Accent.Alpha(0.85)
			}
			if pinBtn.Hovered() {
				pinBtn.Background(hoverFill(t))
				if item.Pinned {
					pinInk = t.Accent
				} else {
					pinInk = t.Text
				}
			}
			pinBtn.Children(func() {
				ui.Icon(c, iconPin).FontSize(12.5).TextColor(pinInk)
			})
			if pinBtn.Clicked() {
				a.togglePinQASession(spaceID, item.SessionID)
			}
		}

		if rowHovered {
			delLabel := i18n.T("删除对话")
			delBtn := ui.Box(c.Key("del")).Size(24, 24).Radius(6).Center().Shrink(0).
				Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).
				Label(delLabel).Tooltip(delLabel)
			delInk := t.TextMuted
			if delBtn.Hovered() {
				delBtn.Background(t.Danger.Alpha(0.10))
				delInk = t.Danger
			}
			delBtn.Children(func() {
				ui.Icon(c, iconTrash).FontSize(12.5).TextColor(delInk)
			})
			if delBtn.Clicked() {
				a.qa.historyDeleteSpace = spaceID
				a.qa.historyDeleteID = item.SessionID
				a.qa.historyDeleteTitle = title
			}
		}
	})
}

// qaHistoryDeleteModal confirms permanent deletion of a historical session
// using the app's unified spaceModal and button primitives.
func (a *App) qaHistoryDeleteModal(c *ui.Context) {
	if a.qa.historyDeleteID == "" || a.qa.historyDeleteSpace == "" {
		return
	}
	spaceID := a.qa.historyDeleteSpace
	sessionID := a.qa.historyDeleteID
	title := strings.TrimSpace(a.qa.historyDeleteTitle)
	if title == "" {
		title = i18n.T("新对话")
	}
	open := true
	a.spaceModal(c, "qa-history-delete-modal", &open, func(t *ui.Theme) {
		ui.Column(c.Key("qa-history-delete-body")).Width(modalBodyWidth(c, 360)).Gap(14).Children(func() {
			ui.Column(c).Gap(6).Children(func() {
				ui.Text(c, i18n.T("删除对话？")).FontSize(16).FontWeight(600)
				ui.Text(c, fmt.Sprintf(i18n.T("确定要永久删除「%s」吗？此操作无法撤销。"), title)).
					FontSize(13).LineHeight(1.5).TextColor(t.TextMuted)
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				if a.button(c, "qa-del-cancel", i18n.T("取消"), sbtnSecondary, false).Clicked() {
					a.clearQAHistoryDeletePrompt()
				}
				if a.button(c, "qa-del-confirm", i18n.T("删除对话"), sbtnDanger, false).Clicked() {
					a.deleteQASession(spaceID, sessionID)
				}
			})
		})
	})
	if !open {
		a.clearQAHistoryDeletePrompt()
	}
}
