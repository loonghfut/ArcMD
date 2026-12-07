package app

import (
	_ "embed"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/egoist/mygo"
	uiglass "github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

//go:embed assets/logo-horizontal.png
var logoHorizontalBytes []byte

//go:embed assets/logo-horizontal-dark.png
var logoHorizontalDarkBytes []byte

var logoHorizontalBitmap = sync.OnceValue(func() *ui.Bitmap {
	bm, err := ui.DecodeBitmap(logoHorizontalBytes)
	if err != nil {
		panic(err)
	}
	return bm
})

var logoHorizontalDarkBitmap = sync.OnceValue(func() *ui.Bitmap {
	bm, err := ui.DecodeBitmap(logoHorizontalDarkBytes)
	if err != nil {
		panic(err)
	}
	return bm
})

// aboutSerifFont mirrors ArcMD's serif stack so the About editorial headline
// and tribute quote match the official website's literary typography.
const aboutSerifFont = "Georgia, Songti SC, STSong, Noto Serif CJK SC, Source Han Serif SC, SimSun, serif"

// Settings tabs.
const (
	tabGeneral    = "general"
	tabAppearance = "appearance"
	tabSpaces     = "spaces"
	tabShortcuts  = "shortcuts"
	tabAI         = "ai"
	tabAbout      = "about"
)

const (
	sbtnSecondary = iota
	sbtnPrimary
	sbtnGhost
	sbtnDanger
)

const (
	statusOK = iota
	statusWarn
	statusErr
)

// openSettings shows the settings on a tab.
func (a *App) openSettings(tab string) {
	a.exitMobileTouchEdit()
	a.settingsOpen = true
	a.settingsTab = tab
	a.shortcutQuery = ""
	a.refreshAgentSkillsCache()
	a.refreshClipperTargets()
	a.refreshSettingsSpacesCache()
}

func settingsTabTitle(tab string) string {
	switch tab {
	case tabAppearance:
		return i18n.T("外观")
	case tabSpaces:
		return i18n.T("空间")
	case tabShortcuts:
		return i18n.T("快捷键")
	case tabAI:
		return i18n.T("AI 问答")
	case tabAbout:
		return i18n.T("关于")
	default:
		return i18n.T("通用")
	}
}

// settingsView renders a clean neutral studio Settings modal inspired by
// Skylight's inset white content sheet and Brainwave 2.0's hairline rows:
// a soft neutral shell with categorized left navigation and a crisp inset
// sheet featuring a fixed header bar and borderless open rows.
func (a *App) settingsView(c *ui.Context) {
	if !a.settingsOpen {
		return
	}
	t := c.Theme()
	top, right, bottom, left, availW, availH := safeWindowBox(c)
	modalW := min(float32(800), max(min(float32(540), max(280, availW-24)), availW-36))
	if availW < 520 {
		modalW = max(280, availW-20)
	}
	modalH := min(float32(588), max(min(float32(400), max(260, availH-24)), availH-40))
	narrow := modalW < 640
	topTabs := modalW < 520
	navW := float32(204)
	if narrow {
		navW = 162
	}
	const modalRadius float32 = 16

	pal := settingsColors(t, a.look)
	contentTheme := settingsContentTheme(t, pal)

	type navItem struct {
		id, label, icon string
	}
	navGroups := []struct {
		heading string
		items   []navItem
	}{
		{
			heading: i18n.T("偏好设置"),
			items: []navItem{
				{tabGeneral, i18n.T("通用"), "settings"},
				{tabAppearance, i18n.T("外观"), "type"},
				{tabShortcuts, i18n.T("快捷键"), "keyboard"},
			},
		},
		{
			heading: i18n.T("工作区"),
			items: []navItem{
				{tabSpaces, i18n.T("空间"), "layers"},
				{tabAI, i18n.T("AI 问答"), "ask"},
			},
		},
		{
			heading: i18n.T("应用"),
			items: []navItem{
				{tabAbout, i18n.T("关于"), "info"},
			},
		},
	}

	ui.DialogBase(c.Key("settings"), &a.settingsOpen, func(backdrop, panel ui.Element) {
		styleModalBackdrop(backdrop, t, a.look)
		backdrop.Padding(top, right, bottom, left)

		panel.Size(modalW, modalH).Radius(modalRadius).Background(pal.shellBg).
			Shadow(0, 24, 64, -12, pal.shadow).
			Clip().
			Draw(func(pt *ui.Painter, r ui.Rect) {
				if len(a.look.stops) >= 2 {
					a.look.paint(pt, r, modalRadius, false)
				} else {
					pt.Fill(r, pal.shellBg, modalRadius)
				}
				pt.Stroke(r, pal.shellBorder, modalRadius, 1)
			}).
			Transition(modalTransition)

		panel.Children(func() {
			var body ui.Element
			if topTabs {
				body = ui.Column(c.Key("settings-body")).Fill().Gap(0).AlignItems(ui.Stretch)
			} else {
				body = ui.Row(c.Key("settings-body")).Fill().Gap(0).AlignItems(ui.Stretch)
			}
			body.Children(func() {
				if topTabs {
					ui.Column(c.Key("settings-rail")).AlignItems(ui.Stretch).Padding(10, 12, 4, 12).Gap(8).Children(func() {
						ui.Text(c, i18n.T("设置")).FontSize(15).FontWeight(600).TextColor(pal.navActiveText).PaddingX(4).SingleLine()
						ui.ScrollHorizontal(c.Key("settings-tabs")).Children(func() {
							ui.Row(c.Key("settings-tabs-row")).Gap(6).AlignItems(ui.Center).
								Role(ui.RoleTabList).Label(i18n.T("设置")).FocusGroup(ui.Horizontal).Children(func() {
								for _, grp := range navGroups {
									for _, tab := range grp.items {
										on := a.settingsTab == tab.id
										pill := ui.Row(c.Key("settings-tab-"+tab.id)).Height(32).Padding(0, 10, 0, 8).Gap(6).Radius(9).
											AlignItems(ui.Center).Cursor(ui.CursorPointer).Focusable().
											Role(ui.RoleTab).Label(tab.label).Selected(on).Shrink(0)
										switch {
										case on:
											pill.Background(pal.navActiveBg)
											if !pal.dark {
												pill.Shadow(0, 1, 3, 0, pal.navIconTileShad)
											}
										case pill.Hovered():
											pill.Background(pal.navHoverBg)
										}
										pill.Children(func() {
											icCol := pal.navIcon
											txtCol := pal.navText
											if on {
												icCol = pal.navActiveIcon
												txtCol = pal.navActiveText
											}
											ui.Icon(c, settingsIcons[tab.icon]).FontSize(14).TextColor(icCol)
											lbl := ui.Text(c, tab.label).FontSize(13).SingleLine().TextColor(txtCol)
											if on {
												lbl.FontWeight(600)
											} else {
												lbl.FontWeight(500)
											}
										})
										if pill.Clicked() {
											a.settingsTab = tab.id
										}
									}
								}
							})
						})
					})
				} else {
					// Left neutral navigation rail. Top header matches right sticky header
					// height (8px inset + 54px bar = 62px) so RoleTabList aligns cleanly
					// with the right-hand scrollable viewport.
					ui.Column(c.Key("settings-rail")).Width(navW).AlignItems(ui.Stretch).Children(func() {
						ui.Row(c.Key("settings-rail-head")).Height(62).Padding(8, 14, 0, 20).AlignItems(ui.Center).Children(func() {
							ui.Text(c, i18n.T("设置")).FontSize(15).FontWeight(600).TextColor(pal.navActiveText).SingleLine()
						})

						ui.Column(c.Key("settings-tabs")).Grow(1).Padding(4, 10, 14, 10).Gap(2).
							Role(ui.RoleTabList).Label(i18n.T("设置")).FocusGroup(ui.Vertical).Children(func() {
							for gi, grp := range navGroups {
								topPad := float32(14)
								if gi == 0 {
									topPad = 2
								}
								ui.Text(c, grp.heading).FontSize(11).FontWeight(500).TextColor(pal.navGroupInk).
									Padding(topPad, 10, 4, 10).SingleLine()

								for _, tab := range grp.items {
									on := a.settingsTab == tab.id
									row := ui.Row(c.Key("settings-tab-"+tab.id)).Height(36).Padding(0, 10, 0, 6).Gap(9).Radius(10).
										AlignItems(ui.Center).Cursor(ui.CursorPointer).Focusable().
										Role(ui.RoleTab).Label(tab.label).Selected(on)
									switch {
									case on:
										row.Background(pal.navActiveBg)
										if !pal.dark {
											row.Shadow(0, 1, 3, 0, pal.navIconTileShad)
										}
									case row.Hovered():
										row.Background(pal.navHoverBg)
									}
									row.Children(func() {
										tile := ui.Box(c).Size(26, 26).Radius(7).Center().Shrink(0)
										icCol := pal.navIcon
										if on {
											tile.Background(pal.navIconTileBg).Border(1, pal.navIconTileRim).
												Shadow(0, 1, 2, 0, pal.navIconTileShad)
											icCol = pal.navActiveIcon
										}
										tile.Children(func() {
											ui.Icon(c, settingsIcons[tab.icon]).FontSize(14.5).TextColor(icCol)
										})
										txtCol := pal.navText
										lbl := ui.Text(c, tab.label).FontSize(13.5).SingleLine()
										if on {
											txtCol = pal.navActiveText
											lbl.FontWeight(600)
										} else {
											lbl.FontWeight(500)
										}
										lbl.TextColor(txtCol)
									})
									if row.Clicked() {
										a.settingsTab = tab.id
									}
								}
							}
						})
					})
				}

				// Right inset pure white / deep obsidian sheet (warm ivory paper on About).
				sheetBg := pal.sheetBg
				if a.settingsTab == tabAbout {
					sheetBg = pal.aboutPaperBg
				}
				insetLeft := float32(0)
				if topTabs {
					insetLeft = 8
				}
				ui.Box(c.Key("settings-inset")).Grow(1).MinWidth(0).MinHeight(0).Padding(8, 8, 8, insetLeft).Children(func() {
					ui.Themed(c.Key("settings-canvas"), contentTheme).Fill().Radius(12).
						Background(sheetBg).Border(1, pal.sheetBorder).
						Shadow(0, 1, 3, 0, pal.sheetShadow).Clip().Children(func() {
						padH := float32(28)
						if topTabs {
							padH = 14
						} else if narrow {
							padH = 18
						}
						sheet := ui.Column(c.Key("settings-sheet")).Fill().Gap(0)
						if a.settingsTab == tabAbout {
							sheet.Draw(func(pt *ui.Painter, r ui.Rect) {
								// Silky ambient warm glow spanning seamlessly behind header & body.
								pt.FillRadialGradient(r, ui.RadialGradient{
									Center: ui.Point{X: 0.5, Y: 0.18},
									Radius: max(r.W*0.74, 340),
									Oklab:  true,
									Stops: []ui.GradientStop{
										{Color: pal.aboutAuraRose, At: 0},
										{Color: pal.aboutAuraBlue, At: 0.42},
										{Color: pal.aboutAuraWarm, At: 0.72},
										{Color: ui.Transparent, At: 1},
									},
								}, 0)
							})
						}
						sheet.Children(func() {
							// Fixed sheet top header bar: title + tab actions + clean close button.
							ui.Row(c.Key("settings-header")).Height(54).Padding(0, 14, 0, padH).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
								ui.Text(c, settingsTabTitle(a.settingsTab)).FontSize(16.5).FontWeight(600).
									TextColor(pal.text).Grow(1).MinWidth(0).SingleLine()

								switch a.settingsTab {
								case tabSpaces:
									if settingsBtn(c, pal, "settings-open-folder", i18n.T("打开文件夹…"), sbtnSecondary, false).
										Tooltip(i18n.T("就地使用本地或共享文件夹作为空间，不拷贝文件")).Clicked() {
										a.settingsOpen = false
										a.openFolderAsSpace()
									}
									if settingsBtn(c, pal, "settings-new-space", i18n.T("新建空间…"), sbtnPrimary, false).Clicked() {
										a.settingsOpen = false
										a.newSpaceForm()
									}
								case tabShortcuts:
									if settingsBtn(c, pal, "keys-typora-headings", i18n.T("Typora 标题键"), sbtnSecondary, a.prefs == nil).
										Tooltip(i18n.T("将标题 1–6 设为 ⌘1–⌘6（切换空间仍可用 ⌃1–⌃9）")).Clicked() {
										a.applyTyporaHeadings()
									}
									if settingsBtn(c, pal, "keys-reset-all", i18n.T("全部恢复默认"), sbtnSecondary, a.prefs == nil || len(a.prefs.Keys) == 0).Clicked() {
										a.resetKeys("")
										a.recording = ""
									}
								case tabAI:
									status := i18n.T("可以提问了。")
									kind := statusOK
									if err := a.qaReady(); err != nil {
										status, kind = err.Error(), statusErr
									}
									settingsStatusPill(c, pal, "ai-status", kind, status)
								}

								closeBtn := ui.ButtonBase(c.Key("settings-close")).Size(28, 28).Radius(7).Center().
									Cursor(ui.CursorPointer).Label(i18n.T("关闭")).Tooltip(i18n.T("关闭") + " (Esc)")
								if closeBtn.Hovered() {
									closeBtn.Background(pal.closeHoverBg)
								}
								closeBtn.Children(func() {
									ic := pal.muted
									if closeBtn.Hovered() {
										ic = pal.text
									}
									ui.Icon(c, iconX).FontSize(15).TextColor(ic)
								})
								if closeBtn.Clicked() {
									a.settingsOpen = false
								}
							})

							headerLine := pal.headerLine
							if a.settingsTab == tabAbout {
								headerLine = pal.aboutRule
							}
							ui.Box(c).Height(1).Background(headerLine).Shrink(0)

							// Scrollable body with subtle bottom scroll fade.
							ui.Box(c.Key("settings-stage")).Grow(1).MinHeight(0).Children(func() {
								scrollPadTop := float32(6)
								scrollPadBot := float32(26)
								if a.settingsTab == tabAbout {
									scrollPadTop, scrollPadBot = 4, 20
								}
								ui.Scroll(c.Key("settings-page-"+a.settingsTab)).Fill().Padding(scrollPadTop, padH, scrollPadBot, padH).Gap(0).Children(func() {
									switch a.settingsTab {
									case tabAppearance:
										a.settingsAppearance(c, pal)
									case tabSpaces:
										a.settingsSpaces(c, pal)
									case tabShortcuts:
										a.settingsShortcuts(c, pal)
									case tabAI:
										a.settingsAI(c, pal)
									case tabAbout:
										a.settingsAbout(c, pal, narrow)
									default:
										a.settingsGeneral(c, pal)
									}
								})

								ui.Box(c.Key("settings-edge-bot")).Absolute().Bottom(0).Left(0).Right(0).Height(22).PassThrough().
									Material(uiglass.ScrollEdge{Bottom: true, Background: sheetBg})
							})
						})
					})
				})
			})
		})
	})
}

// settingsLead renders a calm introductory subtitle directly under the sheet header.
func settingsLead(c *ui.Context, pal settingsLook, note string) {
	if note == "" {
		return
	}
	ui.Text(c, note).FontSize(12.5).LineHeight(1.5).TextColor(pal.muted).Padding(10, 0, 10, 0)
	settingsDivider(c, pal)
}

// settingsSection renders a quiet subsection label with generous top breathing room.
func settingsSection(c *ui.Context, pal settingsLook, title, note string) {
	ui.Column(c).Gap(3).Padding(22, 0, 8, 0).Children(func() {
		ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(pal.sectionInk)
		if note != "" {
			ui.Text(c, note).FontSize(12).LineHeight(1.45).TextColor(pal.muted)
		}
	})
	settingsDivider(c, pal)
}

// settingsHeading is kept for callers outside the main settings sheet.
func settingsHeading(c *ui.Context, title, note string) {
	t := c.Theme()
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, title).FontSize(18).FontWeight(600)
		if note != "" {
			ui.Text(c, note).FontSize(12).TextColor(t.TextMuted)
		}
	})
}

func settingsDivider(c *ui.Context, pal settingsLook) {
	ui.Box(c).Height(1).Background(pal.rowLine)
}

// settingsGroup is a rounded group of rows, shared with plugin settings dialogs.
func settingsGroup(c *ui.Context, key string, rows func()) {
	t := c.Theme()
	ui.Column(c.Key(key)).Radius(10).Background(t.Text.Alpha(0.04)).Border(1, t.Text.Alpha(0.06)).Children(rows)
}

// settingsBtn renders a sculpted tactile button (elevated warm-white/satin secondary,
// luminous satin-blue primary, soft rose danger, or quiet ghost).
func settingsBtn(c *ui.Context, pal settingsLook, key, label string, variant int, disabled bool) ui.Element {
	const r float32 = 8.5
	padX := float32(12.5)
	if variant == sbtnPrimary {
		padX = 14
	}
	b := ui.ButtonBase(c.Key(key)).Height(30).PaddingX(padX).Radius(r).Center().
		Focusable().Role(ui.RoleButton).Label(label).Disabled(disabled).Shrink(0)
	if !disabled {
		b.Cursor(ui.CursorPointer)
	}
	hovered := b.Hovered() && !disabled
	pressed := b.Pressed() && !disabled
	fg := pal.btnText

	switch variant {
	case sbtnPrimary:
		fg = pal.primaryText
		if !pressed && !disabled {
			b.Shadow(0, 2, 6, -1, pal.primaryShadow)
		}
		top, bot := pal.primaryTop, pal.primaryBot
		if hovered {
			top, bot = pal.primaryHoverTop, pal.primaryHoverBot
		}
		b.Draw(func(pt *ui.Painter, rect ui.Rect) {
			if pressed {
				pt.Fill(rect, pal.primaryHoverBot, r)
			} else {
				pt.FillGradient(rect, ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: top, At: 0},
						{Color: bot, At: 1},
					},
				}, r)
			}
			pt.Stroke(rect, pal.primaryRim, r, 1)
		})
	case sbtnGhost:
		fg = pal.muted
		if hovered {
			b.Background(pal.segHoverBg)
			fg = pal.text
		}
	case sbtnDanger:
		if disabled {
			fg = pal.muted
			b.Background(pal.btnTop).Border(1, pal.btnBorder)
		} else {
			fg = pal.dangerInk
			bg, border := pal.dangerBg, pal.dangerBorder
			if hovered {
				bg, border = pal.dangerHoverBg, pal.dangerHoverBorder
			}
			b.Background(bg).Border(1, border)
			if !pressed {
				b.Shadow(0, 1, 2, 0, pal.btnShadow)
			}
		}
	default: // sbtnSecondary
		border := pal.btnBorder
		if hovered {
			border = pal.btnHoverBorder
		}
		if !pressed && !disabled {
			b.Shadow(0, 1, 2.5, 0, pal.btnShadow)
		}
		b.Draw(func(pt *ui.Painter, rect ui.Rect) {
			switch {
			case pressed:
				pt.Fill(rect, pal.btnPressed, r)
			case hovered:
				pt.Fill(rect, pal.btnHover, r)
			default:
				pt.FillGradient(rect, ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: pal.btnTop, At: 0},
						{Color: pal.btnBot, At: 1},
					},
				}, r)
			}
			pt.Stroke(rect, border, r, 1)
		})
	}
	if disabled {
		b.Opacity(0.45)
	}
	if label != "" {
		b.Children(func() {
			ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(fg).NoWrap()
		})
	}
	return b
}

// settingsMenuBtn renders a sculpted tactile dropdown trigger matching sbtnSecondary.
func (a *App) settingsMenuBtn(c *ui.Context, pal settingsLook, key, label string, build func(m *ui.Menu)) ui.Element {
	const r float32 = 8.5
	b := ui.ButtonBase(c.Key(key)).Height(32).Padding(0, 10, 0, 12).Radius(r).Center().
		Focusable().Role(ui.RoleButton).Label(label).Cursor(ui.CursorPointer).Shrink(0)
	border := pal.btnBorder
	if b.Hovered() {
		border = pal.btnHoverBorder
	}
	if !b.Pressed() {
		b.Shadow(0, 1, 2.5, 0, pal.btnShadow)
	}
	b.Draw(func(pt *ui.Painter, rect ui.Rect) {
		switch {
		case b.Pressed():
			pt.Fill(rect, pal.btnPressed, r)
		case b.Hovered():
			pt.Fill(rect, pal.btnHover, r)
		default:
			pt.FillGradient(rect, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: pal.btnTop, At: 0},
					{Color: pal.btnBot, At: 1},
				},
			}, r)
		}
		pt.Stroke(rect, border, r, 1)
	})
	b.Children(func() {
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(pal.btnText).NoWrap()
			ui.Icon(c, iconChevronDown).FontSize(13).TextColor(pal.muted)
		})
	})
	return a.menuButton(c, b, build)
}

// settingsInputStyle gives Settings text inputs a crisp white/recessed surface
// and unified 32px height so they separate cleanly from adjacent buttons.
func settingsInputStyle(el ui.Element, pal settingsLook) ui.Element {
	el.Height(32).Radius(8.5).Padding(0, 10).FontSize(13).Background(pal.inputBg)
	if !el.Focused() {
		el.Shadow(0, 1, 2, 0, pal.inputShadow)
	}
	return el
}

// settingsSwitch renders a refined tactile capsule toggle using SwitchBase.
func settingsSwitch(c *ui.Context, pal settingsLook, key, label string, on *bool) ui.Element {
	sw := ui.SwitchBase(c.Key(key), on).Size(40, 22).Radius(11).
		Label(label).Cursor(ui.CursorPointer).Shrink(0)
	target := float32(0)
	if *on {
		target = 1
	}
	pos := sw.Animate("knob", target, 150*time.Millisecond)
	sw.Draw(func(pt *ui.Painter, r ui.Rect) {
		rad := r.H / 2
		track := pal.switchOffBg.Mix(pal.switchAccent, pos)
		pt.Fill(r, track, rad)
		if pos > 0.01 {
			pt.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: white.Alpha(0.15 * pos), At: 0},
					{Color: ui.Transparent, At: 0.6},
				},
			}, rad)
		}
		pt.Stroke(r, pal.switchOffRim.Mix(black.Alpha(0.10), pos), rad, 1)
		const in float32 = 2
		d := r.H - 2*in
		knob := ui.Rect{X: r.X + in + pos*(r.W-r.H), Y: r.Y + in, W: d, H: d}
		pt.Shadow(knob, d/2, 0, 1.5, 3.5, 0, pal.switchKnobShad)
		pt.Fill(knob, white, d/2)
	})
	return sw
}

// settingsSegmented renders a recessed warm track with a floating tactile active pill.
func settingsSegmented(c *ui.Context, pal settingsLook, key, label string, selected *int, labels ...string) ui.Element {
	parts := ui.SegmentedBase(c.Key(key), selected, len(labels))
	track := parts.Track.Height(32).Padding(3).Gap(2).Radius(9.5).
		Background(pal.segTrackBg).Border(1, pal.segTrackRim).
		AlignItems(ui.Stretch).Label(label).Shrink(0)
	track.Children(func() {
		for i, lbl := range labels {
			seg := parts.Segment(i)
			active := i == *selected
			seg.Padding(0, 11).Radius(6.5).Center().Cursor(ui.CursorPointer)
			ink := pal.muted
			switch {
			case active:
				seg.Background(pal.segThumbBg).Border(1, pal.segThumbRim).
					Shadow(0, 1, 3, 0, pal.segThumbShadow)
				ink = pal.text
			case seg.Hovered():
				seg.Background(pal.segHoverBg)
				ink = pal.text
			}
			seg.Children(func() {
				txt := ui.Text(c, lbl).FontSize(12.5).TextColor(ink).SingleLine()
				if active {
					txt.FontWeight(600)
				} else {
					txt.FontWeight(500)
				}
			})
		}
	})
	return track
}

// settingsCallout renders a quiet warm editorial notice strip.
func settingsCallout(c *ui.Context, pal settingsLook, key string, icon *ui.SVG, text string) {
	ui.Row(c.Key(key)).Margin(12, 0, 4, 0).Padding(10, 12).Gap(9).Radius(9.5).AlignItems(ui.Center).
		Background(pal.infoBg).Border(1, pal.infoRim).Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(pal.infoIcon).Shrink(0)
		ui.Text(c, text).FontSize(12).LineHeight(1.45).TextColor(pal.infoInk).Grow(1).MinWidth(0)
	})
}

// settingsStatusPill renders a compact semantic status capsule with a colored dot.
func settingsStatusPill(c *ui.Context, pal settingsLook, key string, kind int, text string) {
	dot, bg, ink := pal.okDot, pal.okBg, pal.okInk
	switch kind {
	case statusWarn:
		dot, bg, ink = pal.warnDot, pal.warnBg, pal.warnInk
	case statusErr:
		dot, bg, ink = pal.errDot, pal.errBg, pal.errInk
	}
	ui.Row(c.Key(key)).Padding(4, 10).Gap(6).Radius(99).AlignItems(ui.Center).
		Background(bg).Shrink(0).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
		ui.Text(c, text).FontSize(11.5).FontWeight(500).TextColor(ink).SingleLine()
	})
}

// settingsKbd renders a compact sculptural keyboard keycap badge.
func settingsKbd(c *ui.Context, pal settingsLook, text string) {
	const r float32 = 7
	ui.Box(c).Height(25).MinWidth(32).Padding(0, 8.5).Radius(r).Center().
		Shadow(0, 1.5, 0, 0, pal.kbdShadow).Shrink(0).
		Draw(func(pt *ui.Painter, rect ui.Rect) {
			pt.FillGradient(rect, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: pal.kbdTop, At: 0},
					{Color: pal.kbdBot, At: 1},
				},
			}, r)
			pt.Stroke(rect, pal.kbdBorder, r, 1)
		}).Children(func() {
		ui.Text(c, text).FontSize(11.5).FontWeight(500).TextColor(pal.kbdInk).NoWrap()
	})
}

// settingsToggleRow is an open hairline switch row directly on the white/dark sheet.
func settingsToggleRow(c *ui.Context, pal settingsLook, key, label, note string, on *bool, changed func()) {
	before := *on
	ui.Row(c.Key(key)).Padding(14, 0).Gap(16).AlignItems(ui.Center).Children(func() {
		col := ui.Column(c.Key("label")).Grow(1).MinWidth(0).Gap(2.5).Cursor(ui.CursorPointer)
		col.Children(func() {
			ui.Text(c, label).FontSize(13.5).FontWeight(500).TextColor(pal.text)
			if note != "" {
				ui.Text(c, note).FontSize(12).LineHeight(1.45).TextColor(pal.muted)
			}
		})
		if col.Clicked() {
			*on = !*on
		}
		settingsSwitch(c, pal, "switch", label, on)
	})
	if *on != before && changed != nil {
		changed()
	}
}

// folderRow is a labeled folder row with a subtle button that opens it.
func folderRow(c *ui.Context, pal settingsLook, key, label, dir string) {
	ui.Row(c.Key(key)).Padding(14, 0).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Clip().Gap(2.5).Children(func() {
			ui.Text(c, label).FontSize(13.5).FontWeight(500).TextColor(pal.text)
			ui.Text(c, shortPath(dir)).FontSize(12).TextColor(pal.muted).SingleLine().Tooltip(dir)
		})
		if settingsBtn(c, pal, "open", i18n.RevealInFileManager(), sbtnSecondary, false).Clicked() {
			os.MkdirAll(dir, 0o755)
			revealDir(dir)
		}
	})
}

func (a *App) defaultSpacesRow(c *ui.Context, pal settingsLook) {
	dir := a.defaultSpacesDir()
	custom := a.prefs != nil && strings.TrimSpace(a.prefs.SpacesDir) != ""
	ui.Row(c.Key("documents")).Padding(14, 0).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Clip().Gap(2.5).Children(func() {
			ui.Text(c, i18n.T("新空间的默认位置")).FontSize(13.5).FontWeight(500).TextColor(pal.text)
			ui.Text(c, shortPath(dir)).FontSize(12).TextColor(pal.muted).SingleLine().Tooltip(dir)
		})
		if custom {
			if settingsBtn(c, pal, "reset", i18n.T("恢复默认"), sbtnGhost, false).Clicked() {
				a.setDefaultSpacesDir("")
			}
		}
		if settingsBtn(c, pal, "change", i18n.T("更改…"), sbtnSecondary, false).Clicked() {
			a.chooseDefaultSpacesDir()
		}
		if settingsBtn(c, pal, "open", i18n.RevealInFileManager(), sbtnSecondary, false).Clicked() {
			os.MkdirAll(dir, 0o755)
			revealDir(dir)
		}
	})
}

func (a *App) setDefaultSpacesDir(dir string) {
	if a.prefs == nil {
		return
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		if a.prefs.SpacesDir == "" {
			return
		}
		a.prefs.SpacesDir = ""
		a.savePrefs()
		return
	}
	clean, err := filepath.Abs(dir)
	if err != nil {
		a.notify("无法使用该文件夹。%v", err)
		return
	}
	if fi, err := os.Stat(clean); err != nil || !fi.IsDir() {
		a.notify("所选路径不是有效文件夹。")
		return
	}
	if defClean, err := filepath.Abs(a.cfg.DocumentsDir); err == nil && clean == defClean {
		if a.prefs.SpacesDir != "" {
			a.prefs.SpacesDir = ""
			a.savePrefs()
		}
		return
	}
	a.prefs.SpacesDir = clean
	a.savePrefs()
}

func (a *App) chooseDefaultSpacesDir() {
	if a.win == nil {
		return
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:    win,
			Title:     i18n.T("选择新空间的默认位置"),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		chosen := paths[0]
		win.Update(func() { a.setDefaultSpacesDir(chosen) })
	}()
}

func (a *App) settingsGeneral(c *ui.Context, pal settingsLook) {
	settingsLead(c, pal, i18n.T("ArcMD 把文档保存在你的文件夹里，设置与空间列表保存在配置文件夹。"))
	a.defaultSpacesRow(c, pal)
	settingsDivider(c, pal)
	folderRow(c, pal, "config", i18n.T("配置文件夹（spaces.json、插件）"), a.cfg.ConfigDir)
	settingsCallout(c, pal, "space-theme-hint", iconPalette, i18n.T("颜色、外观与图标按空间设置：在侧边栏的空间名称上右键，选择要修改的属性。"))

	settingsSection(c, pal, i18n.T("写作"), "")
	defaultTitle := !a.prefs.NoDefaultTitle
	settingsToggleRow(c, pal, "default-title", i18n.T("新建文档默认使用一级标题"), i18n.T("关闭后新建文档从空正文开始，可直接输入 ## 使用二级或其他级别标题。"), &defaultTitle, nil)
	if defaultTitle == a.prefs.NoDefaultTitle {
		a.prefs.NoDefaultTitle = !defaultTitle
		a.savePrefs()
	}
	settingsDivider(c, pal)
	autosave := !a.prefs.NoAutosave
	settingsToggleRow(c, pal, "autosave", i18n.T("自动保存"), fmt.Sprintf(i18n.T("编辑后自动写入文件；关闭后需按 %s 手动保存。"), a.keyLabel("save")), &autosave, nil)
	if autosave == a.prefs.NoAutosave {
		a.toggleAutosave()
	}
	settingsDivider(c, pal)
	a.lineEndingRow(c, pal)
	settingsDivider(c, pal)
	settingsToggleRow(c, pal, "typewriter", i18n.T("打字机滚动"), i18n.T("正在写的一行始终停在页面中间。"), &a.prefs.Typewriter, a.savePrefs)
	settingsDivider(c, pal)
	settingsToggleRow(c, pal, "draw-annotations", i18n.T("打开文档时画出手绘标注"), i18n.T("页面上的标注依次画出来；减弱动态效果时直接显示。"), &a.prefs.DrawAnnotations, a.savePrefs)
	settingsDivider(c, pal)
	petOn := !a.prefs.PetHidden
	settingsToggleRow(c, pal, "beaver-pet", i18n.T("显示小海狸伙伴"), i18n.T("在窗口角落陪伴写作，随打字、AI 问答与点击做出互动；可自由拖动位置。"), &petOn, nil)
	if petOn == a.prefs.PetHidden {
		a.togglePet()
	}
	settingsDivider(c, pal)
	dim := !a.prefs.NoDim
	settingsToggleRow(c, pal, "dim", i18n.T("专注模式淡化其他段落"), i18n.T("专注模式（")+a.keyLabel("focus")+i18n.T("）下只突出光标所在的段落。"), &dim, nil)
	if dim == a.prefs.NoDim {
		a.toggleDim()
	}
	settingsDivider(c, pal)
	pair := !a.prefs.NoAutoPair
	settingsToggleRow(c, pal, "auto-pair", i18n.T("括号与引号自动配对"), i18n.T("支持中文符号、包裹选区和成对删除。"), &pair, nil)
	if pair == a.prefs.NoAutoPair {
		a.prefs.NoAutoPair = !pair
		a.savePrefs()
	}
	settingsDivider(c, pal)
	settingsToggleRow(c, pal, "auto-space", i18n.T("中英文之间自动加空格"), i18n.T("输入时在汉字与英文字母、数字之间加一个空格；代码与公式不受影响。"), &a.prefs.AutoSpace, a.savePrefs)
	settingsDivider(c, pal)
	settingsToggleRow(c, pal, "copy-plain-text", i18n.T("默认复制去除 Markdown 格式"), i18n.T("常规复制到其他应用时去除列表符号、标题与样式标记；在 ArcMD 内粘贴仍保留格式。"), &a.prefs.CopyPlainText, a.savePrefs)
	settingsDivider(c, pal)
	codeWrap := !a.prefs.CodeNoWrap
	settingsToggleRow(c, pal, "code-wrap", i18n.T("代码块自动换行"), i18n.T("关闭后长代码行横向滚动，也可在单个代码块右上角单独切换。"), &codeWrap, nil)
	if codeWrap == a.prefs.CodeNoWrap {
		a.prefs.CodeNoWrap = !codeWrap
		a.savePrefs()
	}
	settingsDivider(c, pal)
	a.compactHeightRow(c, pal, "code-max-h", i18n.T("代码块最大高度"), i18n.T("超出高度时折叠并支持块内滚动，可随时展开完整代码。"),
		[]float32{0, 300, 480, 640}, &a.prefs.CodeMaxHeight, &a.codeMaxHBuf, &a.codeMaxHSynced)
	settingsDivider(c, pal)
	a.compactHeightRow(c, pal, "image-max-h", i18n.T("图片最大高度"), i18n.T("超出高度时折叠并支持块内滚动，可随时展开完整图片。"),
		[]float32{0, 320, 480, 640}, &a.prefs.ImageMaxHeight, &a.imageMaxHBuf, &a.imageMaxHSynced)

	a.settingsUpdates(c, pal)
}

func (a *App) lineEndingRow(c *ui.Context, pal settingsLook) {
	at := 0
	for i, v := range prefs.LineEndings {
		if v == a.prefs.LineEnding {
			at = i
			break
		}
	}
	ui.Row(c.Key("line-ending")).Padding(14, 0).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
			ui.Text(c, i18n.T("换行符")).FontSize(13.5).FontWeight(500).TextColor(pal.text)
			ui.Text(c, i18n.T("保存 Markdown 时统一全文换行符；自动模式沿用原文件风格，新建文档默认 LF。")).FontSize(12).LineHeight(1.45).TextColor(pal.muted)
		})
		before := at
		settingsSegmented(c, pal, "choice", i18n.T("换行符"), &at, i18n.T("自动"), "LF", "CRLF")
		if at != before {
			a.prefs.LineEnding = prefs.LineEndings[at]
			a.savePrefs()
		}
	})
}

func formatHeightSetting(h float32) string {
	if !(h > 0) {
		return ""
	}
	return strconv.Itoa(int(math.Round(float64(h))))
}

func (a *App) compactHeightRow(c *ui.Context, pal settingsLook, key, label, note string, presets []float32, current *float32, buf *string, synced *float32) {
	formatted := formatHeightSetting(*current)
	if *synced != *current || (*synced == 0 && *current > 0 && *buf == "") {
		*buf = formatted
		*synced = *current
	}

	at := len(presets) // custom
	for i, p := range presets {
		if *current == p {
			at = i
			break
		}
	}
	segLabels := make([]string, 0, len(presets)+1)
	for _, p := range presets {
		if p == 0 {
			segLabels = append(segLabels, i18n.T("完整"))
		} else {
			segLabels = append(segLabels, strconv.Itoa(int(p)))
		}
	}
	segLabels = append(segLabels, i18n.T("自定义"))

	ui.Column(c.Key(key)).Padding(14, 0).Gap(10).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
				ui.Text(c, label).FontSize(13.5).FontWeight(500).TextColor(pal.text)
				ui.Text(c, note).FontSize(12).LineHeight(1.45).TextColor(pal.muted)
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				inp, menuOpen := a.textInputMenu(c.Key("input"), buf)
				settingsInputStyle(inp, pal).Width(68).Placeholder("0").Label(label + " (px)")
				ui.Text(c, "px").FontSize(12).TextColor(pal.muted)
				commit := func() {
					raw := strings.TrimSpace(*buf)
					var next float32
					if raw != "" {
						v, err := strconv.Atoi(raw)
						if err != nil {
							*buf = formatHeightSetting(*current)
							return
						}
						if v <= 0 {
							next = 0
						} else {
							if v < 120 {
								v = 120
							}
							if v > 2000 {
								v = 2000
							}
							next = float32(v)
						}
					}
					*buf = formatHeightSetting(next)
					*synced = next
					if next != *current {
						*current = next
						a.savePrefs()
					}
				}
				if !menuOpen && inp.Submitted() {
					commit()
				} else if !inp.Focused() && !menuOpen && strings.TrimSpace(*buf) != formatted {
					commit()
				}
			})
		})
		before := at
		settingsSegmented(c, pal, "choice", label, &at, segLabels...).AlignSelf(ui.Start)
		if at != before {
			var next float32
			if at < len(presets) {
				next = presets[at]
			} else {
				if *current > 0 {
					next = *current
				} else {
					next = 400
				}
			}
			*current = next
			*buf = formatHeightSetting(next)
			*synced = next
			a.savePrefs()
		}
	})
}

// settingsAppearance leads with a framed live paper preview and Vektora-style
// miniature paper preset cards, followed by clean hairline typography controls.
func (a *App) settingsAppearance(c *ui.Context, pal settingsLook) {
	// Studio preview well wrapping the live miniature document sheet.
	family := a.prefs.BodyFamily()
	if family == "" {
		family = "system-ui"
	}
	sampleTheme := a.documentTheme(a.paperDark)
	samplePage := a.pageStyle(a.paperDark)
	sampleHeading := sampleTheme.Text
	if samplePage.HeadingText.A != 0 {
		sampleHeading = samplePage.HeadingText
	}
	size := a.prefs.ReadingSize()
	line := a.prefs.ReadingLine()

	ui.Box(c.Key("appearance-preview-well")).Margin(12, 0, 8, 0).Padding(10).Radius(12).
		Background(pal.wellBg).Border(1, pal.wellRim).Children(func() {
		ui.Column(c.Key("appearance-sample")).Padding(14, 16).Gap(5).Radius(8.5).
			Background(sampleTheme.Background).Border(1, sampleTheme.Border).
			Shadow(0, 2, 8, -2, pal.sheetShadow).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, i18n.T("预览")).FontSize(11).FontWeight(500).TextColor(sampleTheme.TextMuted).Grow(1)
				ui.Box(c).Padding(2, 7).Radius(5).Background(sampleTheme.Text.Alpha(0.06)).Children(func() {
					ui.Text(c, fmt.Sprintf("%.2g px · %.2g", size, line)).FontSize(10.5).FontWeight(500).TextColor(sampleTheme.TextMuted).NoWrap()
				})
			})
			ui.Text(c, i18n.T("留一点空白")).Font(family).FontSize(size * 1.25).FontWeight(samplePage.HeadingFontWeight()).TextColor(sampleHeading)
			ui.Text(c, i18n.T("写作可以很简单。打开一页，记下此刻的想法，让文字慢慢成为自己的形状。Quiet words, written slowly.")).
				Font(family).FontSize(size).LineHeight(line).TextColor(sampleTheme.Text)
		})
	})

	// Visual miniature paper-preset cards (Vektora-inspired visual selector).
	curPreset := a.paperPreset()
	ui.Column(c.Key("paper-preset")).Padding(10, 0, 14, 0).Gap(9).Children(func() {
		ui.Text(c, i18n.T("纸面配色")).FontSize(13.5).FontWeight(500).TextColor(pal.text).NoWrap()
		ui.Row(c.Key("paper-preset-swatches")).Gap(8).AlignItems(ui.Stretch).Role(ui.RoleRadioGroup).Label(i18n.T("纸面配色")).Children(func() {
			for _, opt := range paperPresetChoices {
				presetID := opt.id
				label := i18n.T(opt.label)
				on := curPreset == presetID
				paperCol, inkCol, borderCol := paperPresetSwatchColors(presetID, a.paperDark)
				card := ui.Column(c.Key("paper-swatch:"+presetID)).Basis(0).Grow(1).MinWidth(0).
					Padding(5, 5, 7, 5).Gap(6).Radius(10).AlignItems(ui.Center).
					Cursor(ui.CursorPointer).Focusable().
					Role(ui.RoleRadio).Label(label).Checked(on)
				if on {
					card.Background(pal.accentSoftBg).Border(1.5, pal.accent).Shadow(0, 2, 6, -2, pal.accent.Alpha(0.20))
				} else {
					card.Background(pal.wellBg).Border(1, pal.wellRim)
					if card.Hovered() {
						card.Background(pal.btnHover).Border(1, pal.btnBorder)
					}
				}
				card.Children(func() {
					// Miniature page card showing paper tone and abstract typographic lines.
					ui.Column(c.Key("swatch")).FillWidth().Height(38).Padding(8, 9).Gap(5).Radius(6).
						Background(paperCol).Border(1, borderCol).Children(func() {
						ui.Box(c).Width(24).Height(3.5).Radius(2).Background(inkCol.Alpha(0.75))
						ui.Box(c).FillWidth().Height(2.5).Radius(1.5).Background(inkCol.Alpha(0.30))
						ui.Box(c).Width(32).Height(2.5).Radius(1.5).Background(inkCol.Alpha(0.22))
					})
					txt := ui.Text(c, label).FontSize(12).TextColor(pal.text).SingleLine()
					if on {
						txt.FontWeight(600).TextColor(pal.accent)
					} else {
						txt.FontWeight(500).TextColor(pal.muted)
					}
				})
				if card.Clicked() {
					a.setPaperPreset(presetID)
				}
			}
		})
		if a.hasCustomPaper() {
			useCustom := !a.prefs.PreferPresetPaper
			settingsToggleRow(c, pal, "custom-paper", i18n.T("使用 style.json 中的纸面底色"), "", &useCustom, func() {
				a.prefs.PreferPresetPaper = !useCustom
				a.styleCfg.mergedValid = false
				a.savePrefs()
			})
		}
	})

	settingsDivider(c, pal)

	// Open hairline rows for typography & interface settings.
	language := func() {
		at := map[string]int{"": 0, "zh-Hans": 1, "en": 2}[a.prefs.Language]
		ui.Row(c.Key("language")).Padding(14, 0).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
				ui.Text(c, i18n.T("界面语言")).FontSize(13.5).FontWeight(500).TextColor(pal.text)
				ui.Text(c, i18n.T("菜单栏在重新启动后切换。")).FontSize(12).TextColor(pal.muted)
			})
			before := at
			settingsSegmented(c, pal, "choice", i18n.T("界面语言"), &at, i18n.T("跟随系统"), "简体中文", "English")
			if at != before {
				a.prefs.Language = []string{"", "zh-Hans", "en"}[at]
				a.savePrefs()
				a.applyLanguage()
			}
		})
	}
	language()
	settingsDivider(c, pal)

	choice := func(key, label string, values []string, names []string, current *string, set func(string)) {
		at := 0
		for i, v := range values {
			if v == *current {
				at = i
			}
		}
		ui.Row(c.Key(key)).Padding(14, 0).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(13.5).FontWeight(500).TextColor(pal.text).Grow(1)
			before := at
			settingsSegmented(c, pal, "choice", label, &at, names...)
			if at != before {
				if set != nil {
					set(values[at])
				} else {
					*current = values[at]
					a.savePrefs()
				}
			}
		})
	}
	choice("font", i18n.T("正文字体"), prefs.Fonts, []string{i18n.T("系统"), i18n.T("衬线"), i18n.T("楷体"), i18n.T("等宽")}, &a.prefs.Font, nil)
	settingsDivider(c, pal)
	choice("page", i18n.T("页面宽度"), prefs.Pages, []string{i18n.T("窄"), i18n.T("标准"), i18n.T("宽"), i18n.T("全宽")}, &a.prefs.Page, a.setPageWidth)
	settingsDivider(c, pal)
	choice("sidebar-density", i18n.T("侧边栏行高"), prefs.SidebarDensities, []string{i18n.T("紧凑"), i18n.T("标准"), i18n.T("舒适")}, &a.prefs.SidebarDensity, nil)
	settingsDivider(c, pal)
	choice("outline-density", i18n.T("目录行高"), prefs.OutlineDensities, []string{i18n.T("紧凑"), i18n.T("标准"), i18n.T("舒适")}, &a.prefs.OutlineDensity, nil)
	settingsDivider(c, pal)
	choice("outline-position", i18n.T("目录位置"), prefs.OutlinePositions, []string{i18n.T("左侧"), i18n.T("右侧")}, &a.prefs.OutlinePosition, nil)
	settingsDivider(c, pal)
	settingsToggleRow(c, pal, "minimap", i18n.T("文档小地图"),
		i18n.T("在编辑器右侧显示整篇文档的缩略图与当前阅读位置；点击或拖动可快速跳转。"),
		&a.prefs.Minimap, a.savePrefs)
	settingsDivider(c, pal)

	for idx, item := range []struct {
		key   string
		label string
		value float32
		step  float32
		lo    float32
		hi    float32
		size  bool
	}{
		{"font-size", i18n.T("正文字号"), a.prefs.ReadingSize(), 1, 12, 28, true},
		{"line-height", i18n.T("行距"), a.prefs.ReadingLine(), .1, 1.2, 2.2, false},
	} {
		if idx > 0 {
			settingsDivider(c, pal)
		}
		ui.Row(c.Key(item.key)).Padding(13, 0).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, item.label).FontSize(13.5).FontWeight(500).TextColor(pal.text).Grow(1)
			change := float32(0)
			ui.Row(c.Key("stepper")).Height(32).Padding(3).Gap(2).Radius(9.5).
				Background(pal.segTrackBg).Border(1, pal.segTrackRim).AlignItems(ui.Center).Children(func() {
				step := func(k, label string, icon *ui.SVG, disabled bool, delta float32) {
					btn := ui.ButtonBase(c.Key(k)).Size(28, 26).Radius(6.5).Center().
						Focusable().Role(ui.RoleButton).Label(label).Disabled(disabled)
					ic := pal.text.Alpha(0.84)
					if disabled {
						ic = pal.muted.Alpha(0.40)
					} else {
						btn.Cursor(ui.CursorPointer).Background(pal.segThumbBg).Border(1, pal.segThumbRim)
						if !btn.Pressed() {
							btn.Shadow(0, 1, 2, 0, pal.segThumbShadow)
						}
						if btn.Hovered() {
							btn.Background(pal.btnHover).Border(1, pal.btnHoverBorder)
							ic = pal.text
						}
					}
					btn.Children(func() {
						ui.Icon(c, icon).FontSize(13).TextColor(ic)
					})
					if btn.Clicked() {
						change = delta
					}
				}
				step("dec", i18n.T("减小")+item.label, iconMinus, item.value <= item.lo+0.001, -item.step)
				ui.Text(c, fmt.Sprintf("%.2g", item.value)).Width(48).FontSize(13).FontWeight(600).TextColor(pal.text).TextAlign(ui.Center).NoWrap()
				step("inc", i18n.T("增大")+item.label, iconPlus, item.value >= item.hi-0.001, item.step)
			})
			if change != 0 {
				if item.size {
					a.prefs.FontSize = max(12, min(28, item.value+change))
				} else {
					a.prefs.LineHeight = max(1.2, min(2.2, item.value+change))
				}
				a.savePrefs()
			}
		})
	}

	settingsSection(c, pal, i18n.T("工具栏与样式"), "")
	ui.Row(c.Key("toolbar-row")).Padding(14, 0).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
			ui.Text(c, i18n.T("文档快捷工具栏")).FontSize(13.5).FontWeight(500).TextColor(pal.text)
			note := i18n.T("在文档右上角放置表格、代码块、链接、公式等常用按钮。")
			if n := len(a.activeToolbarItems()); n > 0 {
				note = fmt.Sprintf(i18n.T("已启用 %d 个快捷按钮"), n)
			}
			ui.Text(c, note).FontSize(12).LineHeight(1.45).TextColor(pal.muted)
		})
		if settingsBtn(c, pal, "customize-toolbar", i18n.T("自定义工具栏…"), sbtnSecondary, false).Clicked() {
			a.openCustomToolbar()
		}
	})
	settingsDivider(c, pal)
	ui.Row(c.Key("style-config-row")).Padding(14, 0).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
			ui.Text(c, i18n.T("自定义样式配置 (style.json)")).FontSize(13.5).FontWeight(500).TextColor(pal.text)
			ui.Text(c, i18n.T("配置浅色与深色纸面配色、标题与粗体字重、表格对齐及高亮颜色，保存后自动生效。")).FontSize(12).LineHeight(1.45).TextColor(pal.muted)
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			if settingsBtn(c, pal, "reload-style", i18n.T("重新载入样式配置"), sbtnSecondary, false).Clicked() {
				a.reloadStyleConfigAction()
			}
			if settingsBtn(c, pal, "open-style", i18n.T("打开样式配置文件"), sbtnSecondary, false).Clicked() {
				a.openStyleConfigFile()
			}
		})
	})
	settingsDivider(c, pal)
	ui.Row(c).Padding(14, 0, 2, 0).AlignItems(ui.Center).Children(func() {
		if settingsBtn(c, pal, "appearance-reset", i18n.T("恢复默认外观"), sbtnSecondary, false).Clicked() {
			a.prefs.FontSize, a.prefs.LineHeight, a.prefs.Font, a.prefs.Page, a.prefs.SidebarDensity, a.prefs.PaperPreset = 0, 0, "", "", "", ""
			a.prefs.PreferPresetPaper = a.hasCustomPaper()
			a.prefs.OutlineDensity, a.prefs.OutlinePosition, a.prefs.OutlineWidth = "", "", 0
			a.prefs.Minimap = false
			a.styleCfg.mergedValid = false
			a.pageWidthBeforeFull = ""
			a.savePrefs()
		}
	})
}

// toggleRow is a labeled switch shared with plugin settings dialogs; changed runs when flipped.
func toggleRow(c *ui.Context, key, label, note string, on *bool, changed func()) {
	t := c.Theme()
	before := *on
	ui.Row(c.Key(key)).Padding(10, 12).Gap(12).AlignItems(ui.Center).Children(func() {
		col := ui.Column(c.Key("label")).Grow(1).MinWidth(0).Gap(2).Cursor(ui.CursorPointer)
		col.Children(func() {
			ui.Text(c, label)
			ui.Text(c, note).FontSize(12).TextColor(t.TextMuted)
		})
		if col.Clicked() {
			*on = !*on
		}
		ui.Switch(c.Key("switch"), on).Label(label)
	})
	if *on != before && changed != nil {
		changed()
	}
}

func (a *App) settingsSpaces(c *ui.Context, pal settingsLook) {
	settingsLead(c, pal, i18n.T("从 ArcMD 移除空间只删除记录，不会删除文件夹。"))
	active := a.state.ActiveSpace()
	for i, s := range a.state.Spaces {
		sp := s
		if i > 0 {
			settingsDivider(c, pal)
		}
		spLook := lookOf(space.ThemeOf(sp), a.look.systemDark)
		isActive := active != nil && active.ID == sp.ID
		isExternal := sp.IsExternal()
		linked := !isExternal && !a.isManagedSpaceRoot(sp.Root)
		offline := !isExternal && ((isActive && a.treeErr != nil) || a.settingsSpaceOffline[sp.ID])
		ui.Row(c.Key("space-row-"+sp.ID)).Padding(14, 0).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(38, 38).Radius(10).Center().Shrink(0).
				Border(1, pal.wellRim).
				Draw(func(pt *ui.Painter, r ui.Rect) {
					spLook.paint(pt, r, 10, false)
				}).Children(func() {
				spaceGlyph(c, sp.Icon, sp.Symbol, sp.Name, 17, spLook.text)
			})
			ui.Column(c).Grow(1).MinWidth(0).Clip().Gap(2.5).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, sp.Name).FontSize(14).FontWeight(600).TextColor(pal.text).SingleLine()
					if isActive {
						ui.Box(c).Padding(2, 7.5).Radius(99).Background(pal.accentSoftBg).Border(1, pal.accentSoftRim).Shrink(0).Children(func() {
							ui.Text(c, i18n.T("当前")).FontSize(10.5).FontWeight(600).TextColor(pal.accent).NoWrap()
						})
					}
					if linked {
						ui.Box(c).Padding(2, 7).Radius(99).Background(pal.wellBg).Border(1, pal.wellRim).Shrink(0).Children(func() {
							ui.Text(c, i18n.T("关联文件夹")).FontSize(10.5).FontWeight(500).TextColor(pal.muted).NoWrap()
						})
					}
					if offline {
						ui.Box(c).Padding(2, 7).Radius(99).Background(pal.errBg).Border(1, pal.errDot.Alpha(0.35)).Shrink(0).Children(func() {
							ui.Text(c, i18n.T("不可访问")).FontSize(10.5).FontWeight(600).TextColor(pal.errInk).NoWrap()
						})
					}
				})
				if isExternal {
					ui.Text(c, i18n.T("内置空间 · 文件保留在原位置")).FontSize(12).TextColor(pal.muted).SingleLine()
				} else if sp.ExternalHistory {
					tip := sp.Root + " · " + i18n.T("版本历史保存在 ArcMD 数据目录")
					ui.Row(c).Gap(4).AlignItems(ui.Center).Tooltip(tip).Children(func() {
						ui.Text(c, shortPath(sp.Root)).FontSize(12).TextColor(pal.muted).SingleLine().MinWidth(0).Shrink(1)
						ui.Text(c, "· "+i18n.T("历史外置")).FontSize(12).TextColor(pal.muted).Shrink(0).NoWrap()
					})
				} else {
					ui.Text(c, shortPath(sp.Root)).FontSize(12).TextColor(pal.muted).SingleLine().Tooltip(sp.Root)
				}
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				if settingsBtn(c, pal, "edit", i18n.T("编辑"), sbtnSecondary, false).Label(i18n.T("编辑 ") + sp.Name).Clicked() {
					a.settingsOpen = false
					a.editSpace(sp)
				}
				if !isExternal {
					if settingsBtn(c, pal, "relocate", i18n.T("更换…"), sbtnSecondary, false).
						Label(i18n.T("更换文件夹 ") + sp.Name).
						Tooltip(i18n.T("更改此空间对应的本地或共享文件夹")).Clicked() {
						a.relocateSpaceFolder(sp)
					}
				}
				if settingsBtn(c, pal, "reveal", i18n.T("显示"), sbtnSecondary, isExternal || offline).Label(i18n.RevealInFileManagerPrefix() + sp.Name).Clicked() {
					revealDir(sp.Root)
				}
				if isExternal {
					if settingsBtn(c, pal, "hide-external", i18n.T("清空并隐藏"), sbtnDanger, a.regularSpaceCount() == 0).
						Label(i18n.T("清空并隐藏 ") + sp.Name).
						Tooltip(i18n.T("移除所有外部文件引用并隐藏此空间，文件保留在原位置")).Clicked() {
						a.clearAndHideExternal()
					}
				} else if settingsBtn(c, pal, "remove", i18n.T("移除"), sbtnDanger, a.regularSpaceCount() < 2).
					Label(i18n.T("从 ArcMD 移除 ") + sp.Name).Tooltip(i18n.T("只删除记录，文件夹保留")).Clicked() {
					a.removeSpace(sp.ID)
				}
			})
		})
	}
}

// settingsUpdates is the general tab's updates: whether ArcMD downloads
// new versions by itself, and the check of "检查更新…".
func (a *App) settingsUpdates(c *ui.Context, pal settingsLook) {
	settingsSection(c, pal, i18n.T("更新"), "")
	auto := !a.prefs.NoAutoUpdate
	settingsToggleRow(c, pal, "auto-update", i18n.T("自动更新 ArcMD"), i18n.T("在后台下载新版本，重新启动后安装。关闭后只提示有新版本。"), &auto, nil)
	if auto == a.prefs.NoAutoUpdate {
		a.toggleAutoUpdate()
	}
	settingsDivider(c, pal)
	ui.Row(c.Key("check")).Padding(14, 0).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2.5).Children(func() {
			ui.Text(c, i18n.T("当前版本 ")+Version).FontSize(13.5).FontWeight(500).TextColor(pal.text)
			ui.Text(c, a.updateSummary()).FontSize(12).TextColor(pal.muted)
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			if settingsBtn(c, pal, "whats-new", i18n.T("更新日志"), sbtnSecondary, false).Clicked() {
				a.openWhatsNew(Version)
			}
			if settingsBtn(c, pal, "check-now", i18n.T("检查更新…"), sbtnSecondary, false).Clicked() {
				a.checkForUpdates()
			}
		})
	})
}

func (a *App) settingsAbout(c *ui.Context, pal settingsLook, narrow bool) {
	const repoURL = "https://github.com/Ciao1019/ArcMD"

	logo := logoHorizontalBitmap()
	if pal.dark {
		logo = logoHorizontalDarkBitmap()
	}

	topPad := float32(24)
	logoW, logoH := float32(138), float32(50)
	headlineSize := float32(27)
	quoteSize := float32(13.2)
	signSize := float32(12)
	if narrow {
		topPad = 14
		logoW, logoH = 114, 41
		headlineSize = 21
		quoteSize = 12.5
		signSize = 11.5
	}

	ui.Column(c.Key("about-editorial")).FillWidth().Padding(topPad, 0, 8, 0).AlignItems(ui.Center).Children(func() {
		// Hand-drawn mascot + crayon ArcMD wordmark.
		ui.Image(c, logo).Size(logoW, logoH)

		// Version & craft pill badge.
		ui.Row(c.Key("about-version-pill")).Margin(11, 0, 0, 0).Padding(4, 12).Gap(7).Radius(99).
			AlignItems(ui.Center).Background(pal.aboutPillBg).Border(1, pal.aboutPillRim).Children(func() {
			ui.Box(c).Size(6, 6).Radius(99).Background(pal.aboutDot).Shrink(0)
			ui.Text(c, i18n.T("版本 ")+Version+" · "+i18n.T("纯 Go 原生 Markdown 工作台")).
				FontSize(11.5).FontWeight(500).TextColor(pal.aboutPillInk).SingleLine()
		})

		// Editorial serif headline & calm subtitle.
		ui.Text(c, i18n.T("Arc 风格的本地 Markdown 编辑器")).
			Margin(18, 0, 0, 0).Font(aboutSerifFont).FontSize(headlineSize).FontWeight(600).
			LineHeight(1.22).TextAlign(ui.Center).TextColor(pal.aboutHeading)

		ui.Text(c, i18n.T("ArcMD 是一款开源桌面编辑器。直接打开本地 .md 文件，用空间整理笔记，把文档大纲展开成思维导图。")).
			Margin(10, 0, 0, 0).MaxWidth(422).FontSize(12.5).LineHeight(1.65).
			TextAlign(ui.Center).TextColor(pal.aboutSubtext)

		// Quiet editorial epigraph: Tribute & Origin.
		ui.Column(c.Key("about-tribute")).Margin(26, 0, 0, 0).FillWidth().MaxWidth(506).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Height(1).FillWidth().Background(pal.aboutRule)
			ui.Column(c).FillWidth().Padding(20, 4, 20, 4).Gap(11).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconHeartFill).FontSize(11).TextColor(pal.aboutRose)
					ui.Text(c, i18n.T("致敬与起源")).FontSize(11.5).FontWeight(600).TextColor(pal.aboutRose).SingleLine()
				})
				ui.Text(c, i18n.T("“The Browser Company 宣布 Arc 步入维护模式的那天，无数人都在惋惜一款充满审美、手感与灵魂的软件走向终局。作为一个长期拥趸，我不舍得那些彻底改变了我工作流的竖向侧栏、多彩 Space、全局收藏与安静克制的呼吸感。既然 Arc 停下了脚步，那我们就用纯 Go 与原生 UI，在文档编辑的世界里把它延续下去。”")).
					FillWidth().Font(aboutSerifFont).FontSize(quoteSize).LineHeight(1.85).
					TextAlign(ui.Center).TextColor(pal.aboutQuote)
				ui.Text(c, i18n.T("—— 献给每一个依然相信「软件应该有审美与触感」的创作者")).
					Margin(2, 0, 0, 0).FillWidth().Font(aboutSerifFont).FontSize(signSize).FontWeight(500).
					TextAlign(ui.End).TextColor(pal.aboutSign)
			})
			ui.Box(c).Height(1).FillWidth().Background(pal.aboutRule)
		})

		// Whisper-quiet colophon footer links.
		ui.Row(c.Key("about-footer")).Margin(16, 0, 0, 0).Gap(10).AlignItems(ui.Center).Justify(ui.Center).Wrap().Children(func() {
			repoLink := ui.Link(c.Key("repository"), i18n.T("GitHub 开源仓库"), repoURL).
				FontSize(12).FontWeight(500).TextColor(pal.aboutSign).NoWrap().
				Tooltip(i18n.T("在浏览器中打开 GitHub 开源仓库"))
			if repoLink.Hovered() {
				repoLink.TextColor(pal.aboutHeading)
			}

			ui.Text(c, "·").FontSize(12).TextColor(pal.aboutSign.Alpha(0.45))

			tourBtn := ui.ButtonBase(c.Key("replay-tour")).Padding(2, 4).Radius(4).
				Center().Cursor(ui.CursorPointer).
				Label(i18n.T("重新观看")).Tooltip(i18n.T("重新观看新手教程"))
			tourInk := pal.aboutSign
			if tourBtn.Hovered() {
				tourInk = pal.aboutHeading
			}
			tourBtn.Children(func() {
				txt := ui.Text(c, i18n.T("重新观看新手教程")).FontSize(12).FontWeight(500).TextColor(tourInk).NoWrap()
				if tourBtn.Hovered() {
					txt.Underline()
				}
			})
			if tourBtn.Clicked() {
				a.startTour()
			}

			ui.Text(c, "·").FontSize(12).TextColor(pal.aboutSign.Alpha(0.45))

			coffeeBtn := ui.ButtonBase(c.Key("about-sponsor")).Padding(2, 4).Radius(4).
				Center().Cursor(ui.CursorPointer).
				Label(i18n.T("请作者喝杯咖啡")).Tooltip(i18n.T("微信扫码赞赏作者"))
			coffeeInk := pal.aboutSign
			if coffeeBtn.Hovered() {
				coffeeInk = pal.aboutHeading
			}
			coffeeBtn.Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconCoffee).FontSize(12).TextColor(coffeeInk)
					txt := ui.Text(c, i18n.T("请作者喝杯咖啡")).FontSize(12).FontWeight(500).TextColor(coffeeInk).NoWrap()
					if coffeeBtn.Hovered() {
						txt.Underline()
					}
				})
			})
			if coffeeBtn.Clicked() {
				a.openSponsor()
			}
		})
	})
}
