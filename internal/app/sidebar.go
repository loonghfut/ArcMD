package app

import (
	"fmt"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// dragged is a file or folder of the sidebar being dragged: the ID of its
// space, which it may leave for another (crossspace.go), and its path.
type dragged struct{ space, rel string }

// Sidebar list geometry: row height follows the user's density preference
// (28 compact, 32 standard, 40 comfortable), with matching corner radius,
// icon size and font size.
const (
	rowIndent = 16
	rowGap    = 1
	rowInset  = 8 // the rows' margin from the sidebar's edges

	sidebarVirtualThreshold = 160
	sidebarVirtualOverscan  = 480
)

type sidebarVirtual struct {
	winTop     float32
	winBottom  float32
	curY       float32
	inColumn   bool
	skipH      float32
	skipCount  int
	spacerSeq  int
	sectionKey string
}

func (v *sidebarVirtual) beginSection(key string) {
	if v == nil {
		return
	}
	v.sectionKey = key
	v.inColumn = false
	v.skipH = 0
	v.skipCount = 0
	v.spacerSeq = 0
}

func (v *sidebarVirtual) flush(c *ui.Context) {
	if v == nil || v.skipCount == 0 {
		return
	}
	h := v.skipH + float32(v.skipCount-1)*rowGap
	ui.Box(c.Key(fmt.Sprintf("%s-spacer-%d", v.sectionKey, v.spacerSeq))).Height(h)
	v.spacerSeq++
	v.skipH = 0
	v.skipCount = 0
	v.inColumn = true
}

func (v *sidebarVirtual) step(c *ui.Context, h float32, mustKeep bool) bool {
	if v == nil {
		return true
	}
	if v.inColumn || v.skipCount > 0 {
		v.curY += rowGap
	}
	y0 := v.curY
	v.curY += h
	if mustKeep || (y0+h >= v.winTop && y0 <= v.winBottom) {
		v.flush(c)
		v.inColumn = true
		return true
	}
	v.skipH += h
	v.skipCount++
	return false
}

func (v *sidebarVirtual) noteZeroHeightEmit(c *ui.Context) {
	if v == nil {
		return
	}
	// Do not flush into the column or add rowGap: a zero-sized absolute drag
	// source takes no flow space in the column.
	_ = c
}

func (a *App) countVisibleSidebarRows(sp *space.Space, pins, nodes []*vault.Node, limit int) int {
	count := 0
	var walk func(items []*vault.Node, rootPins bool)
	walk = func(items []*vault.Node, rootPins bool) {
		for _, n := range items {
			if count > limit {
				return
			}
			if rootPins {
				if sp.PinsCollapsed && !a.holdsOpen(sp, n.Path) {
					continue
				}
			} else if a.hidden(sp, n) {
				continue
			}
			count++
			if n.Dir {
				if sp.IsExpanded(n.Path) {
					if len(n.Children) == 0 {
						count++
					} else {
						walk(n.Children, false)
					}
				} else if a.holdsOpen(sp, n.Path) && (a.doc != nil && a.doc.rel != n.Path) {
					count++
				}
			} else if vault.IsDatabase(n.Path) {
				if mdir := a.managedFolderFor(sp, n); mdir != nil && !sp.IsPinned(mdir.Path) && sp.IsExpanded(mdir.Path) {
					count += 1 + len(mdir.Children)
				}
			}
		}
	}
	walk(pins, true)
	if count <= limit {
		walk(nodes, false)
	}
	return count
}

func (a *App) isDraggedSidebarSource(sp *space.Space, rel string, live bool) bool {
	if a.carried != nil && *a.carried == (dragged{sp.ID, rel}) {
		return true
	}
	if a.carrying != nil && *a.carrying == (dragged{sp.ID, rel}) {
		return true
	}
	return live && a.dragGrab.active && a.dragGrab.space == sp.ID && a.dragGrab.rel == rel
}

func (a *App) mustKeepSidebarRow(sp *space.Space, n *vault.Node, live bool) bool {
	if vault.IsDatabase(n.Path) {
		return true
	}
	if a.isDraggedSidebarSource(sp, n.Path, live) {
		return true
	}
	if live && a.dragSettle.active && a.dragSettle.space == sp.ID && a.dragSettle.rel == n.Path {
		return true
	}
	if live && a.renameSpace == sp.ID && a.renaming == n.Path {
		return true
	}
	return false
}

func (a *App) sidebarDensity() string {
	if a.prefs == nil {
		return ""
	}
	return a.prefs.SidebarDensity
}

func (a *App) sidebarRowHeight() float32 {
	h := float32(32)
	if a.prefs != nil {
		h = a.prefs.SidebarRowHeight()
	}
	if isMobileOS(runtime.GOOS) || a.isMobileDrawerMode() {
		return max(h, 40)
	}
	return h
}

func (a *App) sidebarRowFontSize() float32 {
	switch a.sidebarDensity() {
	case "compact":
		return 13
	case "comfortable":
		return 14
	default:
		return 13.5
	}
}

func (a *App) sidebarRowRadius() float32 {
	switch a.sidebarDensity() {
	case "compact":
		return 7
	case "comfortable":
		return 10
	default:
		return 8
	}
}

func (a *App) sidebarRowInsetY() float32 {
	if a.sidebarDensity() == "compact" {
		return 1.5
	}
	return 2
}

func (a *App) sidebarRowIconSize() float32 {
	if a.sidebarDensity() == "compact" {
		return 15
	}
	return 16
}

// sidebar is Arc's sidebar: room for the window's buttons, the favorites,
// the strip of spaces with the active one's header and folders, and the
// spaces at the foot. floating draws it over the content, while it is
// folded away.
func (a *App) sidebar(c *ui.Context, floating bool) {
	sp := a.state.ActiveSpace()
	bar := c.TitleBar()
	// The strip of spaces runs edge to edge, so the sidebar's margins are
	// its parts' own.
	col := ui.Column(c.Key("sidebar")).Grow(1).MinHeight(0).Padding(0, 0, 10, 0)
	// A sideways swipe over the sidebar pages through the spaces.
	col.HandleInput(a.pagerScroll)
	col.Children(func() {
		top := ui.Row(c).Height(max(bar.Height, 46)).PaddingX(10).AlignItems(ui.Center)
		if !floating {
			top.PaddingStart(bar.Left).DragWindow()
		}
		topFavOver := false
		if sp != nil && !a.favoritesVisible() {
			if d, ok := ui.Drop[dragged](top); ok && a.acceptsFavoriteDrop(d) {
				a.dragGrab.consumed = true
				a.pinAt(d, 0)
				a.listDrop = nil
				a.favStripOver = false
			}
			if d, ok := ui.DragOver[dragged](top); ok && a.acceptsFavoriteDrop(d) {
				topFavOver = true
			}
		}
		top.Children(func() {
			ui.Spacer(c)
			label := i18n.T("收起侧边栏")
			if floating && !a.isMobileDrawerMode() {
				label = i18n.T("固定侧边栏")
			}
			if iconButton(c, "toggle-sidebar", iconSidebar, label, label+" (⌘\\)", false).Clicked() {
				if a.library.open && a.isMobileDrawerMode() {
					a.closeLibrary()
				} else {
					a.toggleSidebar()
				}
			}
		})
		if sp == nil {
			return
		}
		padded := func(key string, fn func()) { ui.Column(c.Key(key)).PaddingX(10).Children(fn) }
		if f := &a.spaceForm; f.open && f.id == "" {
			ui.Column(c.Key("space-form-pad")).Grow(1).MinHeight(0).Margin(6, 0, 6, 0).PaddingX(10).Children(func() { a.spaceDraft(c, f) })
			padded("foot", func() { a.spaceBar(c) })
			return
		}
		favShown := a.favoritesVisible() || topFavOver || a.favStripOver
		body := ui.Column(c.Key("sidebar-body")).Grow(1).MinHeight(0).Gap(6)
		if favShown {
			body.Margin(6, 0, 0, 0)
		}
		body.Children(func() {
			if favShown {
				a.favorites(c, topFavOver)
			} else {
				a.favStripOver = false
			}
			a.pagerView(c, favShown)
			a.updateBanner(c)
			padded("foot", func() { a.spaceBar(c) })
		})
	})
}

// pagerView is the strip of spaces, each a page as wide as the sidebar, at
// the place the pager shows; only the pages in view are built.
func (a *App) pagerView(c *ui.Context, favShown bool) {
	box := ui.Column(c.Key("pager")).Grow(1).MinHeight(0).Clip()
	a.tourMark("swipe", box)
	b := box.LayoutBounds()
	if b.W > 0 {
		a.pager.width = b.W
	}
	offset := float32(a.pagerOffset())
	moving := a.pager.moving()
	active := a.activeIndex()
	box.Children(func() {
		for i, s := range a.state.Spaces {
			left := float32(i-active)*b.W + offset
			// The page of a row dragged off to another space stays built,
			// out of sight: the drag lives only while its row does.
			carrying := a.carried != nil && a.carried.space == s.ID
			if i != active && !carrying && (b.W <= 0 || left >= b.W || left+b.W <= 0) {
				continue
			}
			page := ui.Column(c.Key("page-" + s.ID))
			if b.W > 0 {
				page.Absolute().Left(left).Top(0).Size(b.W, b.H)
			} else {
				page.Grow(1).MinHeight(0) // the first frame, before the strip's size is known
			}
			live := i == active && !moving
			page.Children(func() { a.spaceColumn(c, s, live, true, favShown) })
		}
	})
}

// spaceColumn is a space's page: its header, its pinned documents and
// folders, Cra's line, and the rest of its folders, in its own look. live
// is the active space at rest, whose rows act; the others show only.
func (a *App) spaceColumn(c *ui.Context, sp *space.Space, live, header, favShown bool) {
	build := func() {
		t := c.Theme()
		// Cra's column: the header 8 DIPs under the favorites when shown, or
		// aligned flush with the main card's top edge when favorites are hidden.
		ui.Column(c.Key("column")).Grow(1).MinHeight(0).PaddingX(rowInset).Children(func() {
			if header {
				pad := ui.Column(c.Key("header-pad"))
				if favShown {
					pad.Margin(8, 0, 0, 0)
				}
				pad.Children(func() { a.spaceHeader(c, sp, live) })
			}
			nodes, err := a.treeOf(sp)
			if sp.IsExternal() {
				if missing := countMissingNodes(nodes); missing > 0 {
					a.externalMissingBar(c, sp, missing, live)
				}
			}
			pins := pinnedNodes(sp, nodes)
			sess := a.session(sp.ID)
			rowCount := a.countVisibleSidebarRows(sp, pins, nodes, sidebarVirtualThreshold)
			sticky := err == nil && (rowCount > sidebarVirtualThreshold || sess.tree.MaxY > 2 || (sess.stickyNewDoc && (sess.tree.MaxY > 0.5 || a.listDragging)))
			sess.stickyNewDoc = sticky
			ui.Column(c.Key("tree-wrap")).Grow(1).MinHeight(0).Children(func() {
				tree := ui.Scroll(c.Key("tree")).Grow(1).MinHeight(0).TrackScroll(&sess.tree)
				var prev []rowFrame
				restingPins := len(pins)
				highlight := 0
				if live {
					if !a.modalBlocksSidebarKeys() {
						if tree.FileDragOver() {
							a.setFileDropOver(fileDropSidebar, "", sp.Name)
							tree.DrawOver(func(p *ui.Painter, r ui.Rect) {
								p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(0, r.W-2), H: max(0, r.H-2)}, t.Accent.Alpha(0.65), 10, 1.5)
							})
						}
						if files := tree.DroppedFiles(); len(files) > 0 {
							a.importDroppedFiles(sp, "", files)
						}
					}
					prev = append([]rowFrame(nil), a.rows...)
					a.rows = a.rows[:0]
					over := a.listDrag(c, tree, prev)
					a.slot, restingPins = a.computeSlot(sp, pins, over)
					highlight = a.dropSection(a.listDrop)
					a.contextMenu(c, tree, func(m *ui.Menu) { a.listMenu(m, sp) })
					if tree.FocusWithin() && a.renaming == "" && !c.FocusTakesText() && !a.modalBlocksSidebarKeys() {
						if tree.Shortcut(ui.Cmd, ui.KeyBackspace) {
							if group := a.activePickedGroup(); len(group) > 0 {
								a.trashGroup(group)
							}
						}
						if tree.Shortcut(ui.Cmd, ui.KeyC) {
							if group := a.activePickedGroup(); len(group) > 0 {
								a.copyEntries(sp, group)
							}
						}
						if tree.Shortcut(ui.Cmd, ui.KeyV) {
							if a.canPasteInto(sp, "") {
								a.pasteInto(sp, "", "")
							}
						}
					}
				}
				var virt *sidebarVirtual
				if rowCount > sidebarVirtualThreshold {
					scrollY := sess.tree.Y
					viewH := tree.LayoutBounds().H
					if viewH <= 0 {
						_, viewH = c.Size()
					}
					if viewH <= 0 {
						viewH = 900
					}
					virt = &sidebarVirtual{
						winTop:    scrollY - sidebarVirtualOverscan,
						winBottom: scrollY + viewH + sidebarVirtualOverscan,
					}
				}
				if live && err == nil {
					tree.Draw(func(p *ui.Painter, _ ui.Rect) {
						postSticky := virt != nil || sess.tree.MaxY > 2 || (sess.stickyNewDoc && (sess.tree.MaxY > 0.5 || a.listDragging))
						if postSticky != sess.stickyNewDoc {
							p.After(time.Millisecond)
						}
					})
				}
				rh := a.sidebarRowHeight()
				tree.Children(func() {
					if err != nil {
						card := ui.Column(c.Key("tree-offline")).Margin(4, 2).Padding(10, 10).Gap(6).Radius(10).
							Background(t.Danger.Alpha(0.1)).Border(1, t.Danger.Alpha(0.28))
						card.Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, iconAlert).FontSize(13).TextColor(t.Danger).Shrink(0)
								ui.Text(c, i18n.T("无法访问空间文件夹")).FontSize(12).FontWeight(600).TextColor(t.Danger).SingleLine().MinWidth(0)
							})
							ui.Text(c, shortPath(sp.Root)).FontSize(11).TextColor(t.TextMuted).SingleLine().Tooltip(sp.Root)
							ui.Row(c).Gap(6).PaddingTop(2).Children(func() {
								if a.button(c, "tree-retry", i18n.T("重试"), sbtnSecondary, false).Clicked() {
									a.refreshSpaceFolder(sp, true)
								}
								if a.button(c, "tree-relocate", i18n.T("重新定位…"), sbtnPrimary, false).Clicked() {
									a.relocateSpaceFolder(sp)
								}
							})
						})
						if virt != nil {
							virt.curY += 108
						}
					}
					// Cra's sections: 3 DIPs on top, the pinned rows (with the
					// placeholder taking a drag while there are none), the line,
					// then the rest. The section a drop pins or unpins into lights up.
					ui.Box(c).Height(3)
					if virt != nil {
						virt.curY += 3
					}
					// The sections, the line and the rows all move as Cra's list
					// moves its views: rows coming fade in, rows going fade out
					// where they were, the rest slide, over 0.22 s.
					pinned := ui.Column(c.Key("pinned")).Gap(rowGap).Radius(10).Transition(sectionMove)
					if highlight == sectionPinned && restingPins > 0 {
						pinned.Background(hoverFill(t))
					}
					if live {
						a.tourMark("pinned", pinned)
					}
					pinned.Children(func() {
						virt.beginSection("pinned")
						slotHere := live && a.slot.active && a.slot.parent == pinRoot
						for i, n := range pins {
							// Folded, the section keeps only the pin holding the
							// open document in sight.
							if sp.PinsCollapsed && !a.holdsOpen(sp, n.Path) {
								continue
							}
							if slotHere && !a.slot.emitted && a.slot.index <= i {
								virt.step(c, rh, true)
								a.dragSlot(c, 0, pinRoot, a.slot.index, a.slot.self)
								a.slot.emitted = true
							}
							if a.isDraggedSidebarSource(sp, n.Path, live) {
								virt.noteZeroHeightEmit(c)
								a.nodeRowWith(c, sp, n, 0, pinRoot, i, live, prev, virt != nil)
							} else if virt.step(c, rh, a.mustKeepSidebarRow(sp, n, live)) {
								a.nodeRowWith(c, sp, n, 0, pinRoot, i, live, prev, virt != nil)
							}
							if n.Dir {
								a.folderContent(c, sp, n, 1, live, prev, virt)
							} else if vault.IsDatabase(n.Path) {
								a.databaseViewTree(c, sp, n, 1, live)
								if mdir := a.managedFolderFor(sp, n); mdir != nil && !sp.IsPinned(mdir.Path) {
									a.databaseManagedFolderContent(c, sp, mdir, 1, live, prev, virt)
								}
							}
						}
						if slotHere && !a.slot.emitted {
							virt.step(c, rh, true)
							a.dragSlot(c, 0, pinRoot, a.slot.index, a.slot.self)
							a.slot.emitted = true
						}
						if live && a.listDragging && restingPins == 0 && !(a.slot.active && a.slot.parent == pinRoot) {
							virt.step(c, rh, true)
							a.pinPlaceholder(c, highlight == sectionPinned)
						}
						virt.flush(c)
					})
					today := a.showsAny(sp, nodes) || live && a.slot.active && a.slot.parent != pinRoot
					a.divider(c, live, today)
					if virt != nil && today {
						virt.curY += 18
					}
					rest := ui.Column(c.Key("today")).Gap(rowGap).Radius(10).Transition(sectionMove)
					if highlight == sectionToday {
						rest.Background(hoverFill(t))
					}
					rest.Children(func() {
						virt.beginSection("today")
						if live {
							a.splitSidebarRow(c, sp)
							if virt != nil {
								if s := sess.split; s != nil && len(s.panes) >= 2 {
									virt.curY += rh + 6
									virt.inColumn = true
								}
							}
						}
						a.nodes(c, sp, nodes, 0, "", live, prev, virt)
						virt.flush(c)
					})
					if err == nil && !sticky {
						ui.Box(c.Key("new-doc-inline")).PaddingTop(6).Children(func() {
							a.newDocRow(c, sp, live)
						})
					}
					ui.Box(c).Height(6)
				})
				if err == nil && sticky {
					footer := ui.Box(c.Key("new-doc-sticky")).PaddingTop(6).Shrink(0)
					if sess.tree.Y < sess.tree.MaxY-1 {
						footer.Draw(func(p *ui.Painter, r ui.Rect) {
							p.Fill(ui.Rect{X: r.X + 4, Y: r.Y, W: max(0, r.W-8), H: 1}, separator(t), 0)
						})
					}
					footer.Children(func() {
						a.newDocRow(c, sp, live)
					})
				}
			})
		})
	}
	// Every page sits in a Themed, the active one at rest in the window's
	// theme, so a row keeps its identity as its page stops being active:
	// a drag carried to another space goes on from it.
	th := c.Theme()
	if sp != a.state.ActiveSpace() || a.pager.moving() {
		th = spaceTheme(a.docTheme, lookOf(space.ThemeOf(sp), a.docTheme.Dark))
	}
	ui.Themed(c.Key("theme"), th).Grow(1).MinHeight(0).Background(ui.Transparent).Children(build)
}

// sectionMove slides the list's sections and line to new places with
// their rows.
var sectionMove = ui.ElementTransition{Animation: &listAnim, Position: true, Colors: true}

// externalMissingBar appears directly under the External Space header only
// when one or more registered external files no longer exist on disk.
func (a *App) externalMissingBar(c *ui.Context, sp *space.Space, missing int, live bool) {
	t := c.Theme()
	bar := ui.Row(c.Key("external-missing-bar")).Height(30).Margin(4, 0, 2, 0).Padding(0, 5, 0, 10).Gap(6).
		Radius(8).AlignItems(ui.Center).Background(hoverFill(t))
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Stroke(r, separator(t), 8, 1)
	})
	bar.Children(func() {
		ui.Icon(c, iconAlert).FontSize(13).TextColor(t.TextMuted).Shrink(0)
		label := fmt.Sprintf(i18n.T("%d 个文件已不存在"), missing)
		if missing == 1 {
			label = i18n.T("1 个文件已不存在")
		}
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
		btn := ui.Box(c.Key("external-clean-btn")).Height(22).PaddingX(8).Radius(6).Shrink(0).Center()
		if live {
			btn.Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).
				Label(i18n.T("清理不存在的文件")).Tooltip(i18n.T("仅从外部空间移除，不删除磁盘文件"))
		}
		fill := glass(t)
		if live && btn.Hovered() {
			fill = glassHover(t)
		}
		btn.Background(fill).Draw(func(p *ui.Painter, r ui.Rect) {
			if !t.Dark {
				p.Shadow(r, 6, 0, 1, 2, 0, black.Alpha(0.06))
			}
			p.Stroke(r, separator(t), 6, 1)
		})
		btn.Children(func() {
			ui.Text(c, i18n.T("清理")).FontSize(11.5).FontWeight(500).TextColor(t.Text).SingleLine()
		})
		if live && btn.Clicked() {
			a.cleanMissingExternal(sp)
		}
	})
}

// divider is Cra's line between the pinned and the rest: 18 DIPs with a
// hairline 18 in from the sidebar's edges, while there is a rest to part.
func (a *App) divider(c *ui.Context, live, shown bool) {
	t := c.Theme()
	h := float32(0)
	if shown {
		h = 18
	}
	line := ui.Box(c.Key("divider")).Height(h).Transition(sectionMove)
	if live {
		b := line.Bounds()
		a.dividerY = b.Y + b.H/2
	}
	if shown {
		line.Draw(func(p *ui.Painter, r ui.Rect) {
			inset := float32(18 - rowInset)
			p.Fill(ui.Rect{X: r.X + inset, Y: r.Y + (r.H-1)/2, W: r.W - 2*inset, H: 1}, separator(t), 0)
		})
	}
}

// newDocRow is the dashed creation slot below the document list (pinned at
// the bottom of the scroll region when the list overflows).
func (a *App) newDocRow(c *ui.Context, sp *space.Space, live bool) {
	t := c.Theme()
	label, tip := i18n.T("新建"), i18n.T("新建文档、数据库或白板")
	ext := sp.IsExternal()
	if ext {
		label, tip = i18n.T("打开文件…"), i18n.T("只添加选中的文件，保留原位置")
	}
	pulsing := false
	if live && !a.newDocPulse.IsZero() {
		const pulseDur = 260 * time.Millisecond
		if rem := pulseDur - c.Now().Sub(a.newDocPulse); rem > 0 {
			pulsing = true
			c.After(rem)
		} else {
			a.newDocPulse = time.Time{}
		}
	}
	rh, rad, insetY := a.sidebarRowHeight(), a.sidebarRowRadius(), a.sidebarRowInsetY()
	row := ui.Row(c.Key("new-doc-row")).Height(rh).PaddingX(10).Gap(6).Radius(rad).Center().Background(ui.Transparent)
	if live {
		row.Cursor(ui.CursorPointer).Focusable().Role(ui.RoleButton).Label(label).Tooltip(tip)
	}
	if live && (pulsing || a.listDragging) {
		row.Transition(ui.ElementTransition{Animation: &listAnim, Position: true})
	}
	lit := float32(0)
	if live {
		lit = row.Animate("lit", b2f(row.Hovered() || pulsing || (!ext && a.newModal.open)), 180*time.Millisecond)
	}
	fill, border := dashedSlotColors(t, lit)
	row.Draw(func(p *ui.Painter, r ui.Rect) {
		fr := ui.Rect{X: r.X + 0.5, Y: r.Y + insetY + 0.5, W: max(0, r.W-1), H: max(0, r.H-2*insetY-1)}
		if fill.A > 0 {
			p.Fill(fr, fill, rad)
		}
		p.StrokeDashed(fr, border, rad, 1)
	})
	alpha := 0.48 + 0.34*lit
	row.Children(func() {
		ui.Icon(c, iconPlus).FontSize(14).TextColor(t.Text.Alpha(alpha))
		ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(t.Text.Alpha(alpha)).NoWrap()
	})
	if live && row.Clicked() {
		if ext {
			a.chooseExternalFiles()
		} else {
			a.openNewModal("")
		}
	}
}

// pinPlaceholder is the empty pinned section while something is dragged:
// a dashed row saying "拖到此处置顶", lit while the drop would land there.
func (a *App) pinPlaceholder(c *ui.Context, active bool) {
	t := c.Theme()
	rh, rad, insetY := a.sidebarRowHeight(), a.sidebarRowRadius(), a.sidebarRowInsetY()
	row := ui.Row(c.Key("pin-placeholder")).Height(rh).Radius(rad).Gap(6).Center().
		Transition(ui.ElementTransition{Animation: &listAnim, Position: true, Enter: &ui.Motion{Scale: 0.98}})
	a.rows = append(a.rows, rowFrame{placeholder: true, parent: pinRoot, r: row.Bounds()})
	border := t.TextMuted.Alpha(0.3)
	if active {
		border = t.TextMuted.Alpha(0.6)
		row.Background(hoverFill(t))
	}
	row.Draw(func(p *ui.Painter, r ui.Rect) {
		p.StrokeDashed(ui.Rect{X: r.X + 0.5, Y: r.Y + insetY + 0.5, W: r.W - 1, H: max(0, r.H-2*insetY-1)}, border, rad, 1)
	})
	row.Children(func() {
		ui.Icon(c, iconPin).FontSize(11).TextColor(t.TextMuted)
		ui.Text(c, i18n.T("拖到此处置顶")).FontSize(12).FontWeight(500).TextColor(t.TextMuted).NoWrap()
	})
}

// dragSlot is the dashed placeholder holding the target insertion spot in
// the list while a row is lifted onto the floating drag card.
func (a *App) dragSlot(c *ui.Context, depth int, parent string, index int, self bool) {
	t := c.Theme()
	rh, rad, insetY := a.sidebarRowHeight(), a.sidebarRowRadius(), a.sidebarRowInsetY()
	row := ui.Box(c.Key("drag-slot")).Height(rh).Background(ui.Transparent)
	var enter *ui.Motion
	if !a.slot.fromList {
		enter = &ui.Motion{Scale: 0.97}
	}
	row.Transition(ui.ElementTransition{
		Animation: &listAnim,
		Position:  true,
		Match:     "sidebar-drag-slot",
		Enter:     enter,
	})
	a.rows = append(a.rows, rowFrame{
		slot:     true,
		slotSelf: self,
		parent:   parent,
		index:    index,
		depth:    depth,
		r:        row.Bounds(),
		target:   row.LayoutBounds(),
	})
	inset := float32(depth * rowIndent)
	fill, border := dashedSlotColors(t, 1)
	row.Draw(func(p *ui.Painter, r ui.Rect) {
		fr := ui.Rect{X: r.X + inset + 0.5, Y: r.Y + insetY + 0.5, W: max(0, r.W-inset-1), H: max(0, r.H-2*insetY-1)}
		if fill.A > 0 {
			p.Fill(fr, fill, rad)
		}
		p.StrokeDashed(fr, border, rad, 1)
	})
}

// monogram is a document's mark on its tile: the first letter or emoji of
// its title.
func monogram(title string) string {
	for _, r := range title {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			continue
		}
		return string(unicode.ToUpper(r))
	}
	if r, _ := utf8.DecodeRuneInString(title); r != utf8.RuneError {
		return string(r)
	}
	return "·"
}

// spaceHeader is the space's header as Cra measures Arc's: 36 DIPs with
// 12 DIP corners, the icon in a 26 DIP box 5 in, the name 36 in at 13
// semibold in the secondary ink. Under the pointer it fills, a chevron
// takes the icon's place (down, or right while the pinned section is
// folded, turning a quarter over 0.12 s) and ••• opens the space's menu. A
// click on the icon folds the pins; renaming is an explicit menu action.
// Files dropped on the header move to the root.
func (a *App) spaceHeader(c *ui.Context, sp *space.Space, live bool) {
	t := c.Theme()
	h := ui.Row(c.Key("space-header")).Height(36).PaddingEnd(5).Radius(12).AlignItems(ui.Center).
		Label(i18n.T("空间标题"))
	if live {
		a.tourMark("theme", h)
	}
	over := live && a.dropZone(h, "")
	lit := live && h.Hovered()
	switch {
	case over:
		h.Background(t.Accent.Alpha(0.16))
	case lit && t.Dark:
		h.Background(white.Alpha(0.1))
	case lit:
		h.Background(hoverFill(t))
	}
	ink := t.TextMuted
	if t.Dark {
		ink = white.Alpha(0.45)
	}
	collapsed := sp.PinsCollapsed
	h.Children(func() {
		icon := ui.Box(c.Key("header-icon")).Size(26, 26).Margin(0, 0, 0, 5).Center()
		if live {
			icon.Focusable().Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(i18n.T("折叠或展开置顶")).Expanded(!collapsed).Tooltip(i18n.T("折叠或展开置顶"))
		}
		icon.Children(func() {
			hasIcon := sp.Icon != "" || sp.Symbol != ""
			chevron := lit || collapsed && !hasIcon
			if chevron {
				turn := float32(0)
				if collapsed {
					turn = -90
				}
				ui.Icon(c.Key("chevron"), iconChevronDown).FontSize(13).TextColor(t.TextMuted).
					AnimatePose(ui.Pose{Rotate: turn}, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseInOut})
			} else {
				spaceGlyph(c, sp.Icon, sp.Symbol, sp.Name, 14.5, t.Accent)
			}
		})
		if live && icon.Clicked() {
			sp.PinsCollapsed = !sp.PinsCollapsed
			a.saveState()
		}
		f := &a.spaceForm
		if live && f.open && f.id == sp.ID && f.edit == "name" {
			a.spaceNameField(c, f)
		} else {
			name := ui.Box(c.Key("space-title")).Grow(1).MinWidth(0).Height(30).Justify(ui.Center).Margin(0, 0, 0, 5)
			if live {
				name.Label(sp.Name)
			}
			name.Children(func() {
				ui.Text(c, sp.Name).FontSize(13).FontWeight(600).TextColor(ink).SingleLine().MinWidth(0)
			})
		}
		more := iconButton(c, "space-more", iconEllipsis, i18n.T("空间菜单"), i18n.T("空间菜单"), false).Size(24, 24).Shrink(0)
		if !lit && !isMobileOS(runtime.GOOS) && !a.isMobileDrawerMode() {
			more.Opacity(0)
		}
		if live {
			a.menuButton(c, more, func(m *ui.Menu) { a.listMenu(m, sp) })
		}
	})
	if !live {
		return
	}
	a.contextMenu(c, h, func(m *ui.Menu) { a.listMenu(m, sp) })
	if f := &a.spaceForm; f.open && f.id == sp.ID && f.edit == "theme" {
		a.themeCard(c, f, h)
	}
}

// dropZone makes e take files and folders dragged onto it, moving them into
// the folder dir, and reports whether one is over it.
func (a *App) dropZone(e ui.Element, dir string) bool {
	if d, ok := ui.Drop[dragged](e); ok {
		if a.foreign(d) {
			a.moveGroupAcross(d.space, a.dragGroup(d.space, d.rel), a.state.ActiveSpace().ID, dir)
		} else {
			a.moveIntoGroup(d.rel, dir)
		}
	}
	d, over := ui.DragOver[dragged](e)
	if !over {
		return false
	}
	if a.foreign(d) {
		return true
	}
	group := a.dragGroup(d.space, d.rel)
	for _, m := range group {
		if under(dir, m) {
			return false
		}
	}
	for _, m := range group {
		if m != dir && parentDir(m) != dir {
			return true
		}
	}
	return false
}

// nodes builds the rows of folders and documents of the folder parent, the
// open folders' children under them. What is pinned or a favorite shows
// there alone: it has no row here.
func (a *App) nodes(c *ui.Context, sp *space.Space, nodes []*vault.Node, depth int, parent string, live bool, prev []rowFrame, virt *sidebarVirtual) {
	rh := a.sidebarRowHeight()
	slotHere := live && a.slot.active && a.slot.parent == parent
	for i, n := range nodes {
		if a.hidden(sp, n) {
			continue
		}
		if slotHere && !a.slot.emitted && a.slot.index <= i {
			virt.step(c, rh, true)
			a.dragSlot(c, depth, parent, a.slot.index, a.slot.self)
			a.slot.emitted = true
		}
		if a.isDraggedSidebarSource(sp, n.Path, live) {
			virt.noteZeroHeightEmit(c)
			a.nodeRowWith(c, sp, n, depth, parent, i, live, prev, virt != nil)
		} else if virt.step(c, rh, a.mustKeepSidebarRow(sp, n, live)) {
			a.nodeRowWith(c, sp, n, depth, parent, i, live, prev, virt != nil)
		}
		if n.Dir {
			a.folderContent(c, sp, n, depth+1, live, prev, virt)
		} else if vault.IsDatabase(n.Path) {
			a.databaseViewTree(c, sp, n, depth+1, live)
			if mdir := a.managedFolderFor(sp, n); mdir != nil && !sp.IsPinned(mdir.Path) {
				a.databaseManagedFolderContent(c, sp, mdir, depth+1, live, prev, virt)
			}
		}
	}
	if slotHere && !a.slot.emitted {
		virt.step(c, rh, true)
		a.dragSlot(c, depth, parent, a.slot.index, a.slot.self)
		a.slot.emitted = true
	}
}

// holdsOpen reports whether the open document is rel of the space sp or
// inside it (including a database's folded managed folder).
func (a *App) holdsOpen(sp *space.Space, rel string) bool {
	if a.doc == nil || a.doc.space != sp {
		return false
	}
	if under(a.doc.rel, rel) {
		return true
	}
	if vault.IsDatabase(rel) {
		mdir := strings.TrimSuffix(rel, vault.ExtDatabase)
		return mdir != "" && !sp.IsPinned(mdir) && under(a.doc.rel, mdir)
	}
	return false
}

// databaseManagedFolderContent renders a database's folded backing folder:
// when collapsed it peeks only the active open record (Arc FolderPeek); when
// expanded it shows a collapsible header row so the user can fold the raw data
// files away in one click without collapsing the database's views.
func (a *App) databaseManagedFolderContent(c *ui.Context, sp *space.Space, mdir *vault.Node, depth int, live bool, prev []rowFrame, virt *sidebarVirtual) {
	if mdir == nil || sp.IsPinned(mdir.Path) {
		return
	}
	if !sp.IsExpanded(mdir.Path) {
		a.folderContent(c, sp, mdir, depth, live, prev, virt)
		return
	}
	virt.step(c, 30, true)
	t := c.Theme()
	indent := float32(depth * rowIndent)
	count := docCount(mdir)
	hdr := ui.Row(c.Key("db-files-hdr:"+sp.ID+"/"+mdir.Path)).Height(28).
		Margin(2, 0, 0, indent).Padding(0, 8, 0, 10).Radius(8).Gap(6).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Focusable().
		Role(ui.RoleButton).Label(i18n.T("收起数据文件")).Tooltip(i18n.T("收起数据文件")).
		Transition(ui.ElementTransition{Animation: &listAnim, Position: true, Enter: &ui.Motion{Y: -6}, Exit: &ui.Motion{}})
	if live && hdr.Hovered() {
		hdr.Background(hoverFill(t))
	}
	hdr.Children(func() {
		ui.Icon(c, iconChevronDown).FontSize(12).TextColor(t.TextMuted)
		ui.Text(c, i18n.T("数据文件")).FontSize(12).FontWeight(500).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
		if count > 0 {
			ui.Text(c, fmt.Sprint(count)).FontSize(11).FontWeight(500).TextColor(t.TextMuted).NoWrap()
		}
	})
	if live && hdr.Clicked() {
		sp.SetExpanded(mdir.Path, false)
		a.saveState()
	}
	a.folderBody(c, sp, mdir, depth+1, live, prev, virt)
}

// folderContent is what a folder shows under its row: open, its rows; closed,
// the open document when it holds it, one level in, as Arc keeps the open
// tab of a closed folder in sight.
func (a *App) folderContent(c *ui.Context, sp *space.Space, n *vault.Node, depth int, live bool, prev []rowFrame, virt *sidebarVirtual) {
	if sp.IsExpanded(n.Path) {
		a.folderBody(c, sp, n, depth, live, prev, virt)
		return
	}
	if !a.holdsOpen(sp, n.Path) || a.doc.rel == n.Path {
		return
	}
	doc := vault.Find(n.Children, a.doc.rel)
	if doc == nil || a.hidden(sp, doc) {
		return
	}
	parent := parentDir(doc.Path)
	index := 0
	if pn := vault.Find(n.Children, parent); pn != nil || parent == n.Path {
		kids := n.Children
		if pn != nil {
			kids = pn.Children
		}
		for i, k := range kids {
			if k.Path == doc.Path {
				index = i
			}
		}
	}
	if a.isDraggedSidebarSource(sp, doc.Path, live) {
		virt.noteZeroHeightEmit(c)
		a.nodeRowWith(c, sp, doc, depth, parent, index, live, prev, virt != nil)
	} else if virt.step(c, a.sidebarRowHeight(), a.mustKeepSidebarRow(sp, doc, live)) {
		a.nodeRowWith(c, sp, doc, depth, parent, index, live, prev, virt != nil)
	}
}

// columnLook is the look a space's page is drawn in.
func (a *App) columnLook(sp *space.Space) spaceLook {
	if sp == a.state.ActiveSpace() && !a.pager.moving() {
		return a.look
	}
	return lookOf(space.ThemeOf(sp), a.docTheme.Dark)
}

// folderBody is an open folder's rows, or a line saying it is empty.
func (a *App) folderBody(c *ui.Context, sp *space.Space, n *vault.Node, depth int, live bool, prev []rowFrame, virt *sidebarVirtual) {
	if !a.showsAny(sp, n.Children) {
		if live && a.slot.active && a.slot.parent == n.Path && !a.slot.emitted {
			virt.step(c, a.sidebarRowHeight(), true)
			a.dragSlot(c, depth, n.Path, a.slot.index, a.slot.self)
			a.slot.emitted = true
			return
		}
		if virt.step(c, 28, false) {
			txt := ui.Text(c.Key("empty:"+n.Path), i18n.T("空文件夹")).FontSize(12).TextColor(c.Theme().TextMuted).
				PaddingStart(float32(10 + depth*rowIndent + 27)).Height(28)
			if virt == nil {
				txt.Transition(ui.ElementTransition{Animation: &listAnim, Position: true, Enter: &ui.Motion{Y: -6}, Exit: &ui.Motion{}})
			}
		}
		return
	}
	a.nodes(c, sp, n.Children, depth, n.Path, live, prev, virt)
}

// docCount is how many documents a folder holds, at any depth, as a closed
// folder tells on hover.
func docCount(n *vault.Node) int {
	k := 0
	for _, ch := range n.Children {
		if ch.Dir {
			k += docCount(ch)
		} else {
			k++
		}
	}
	return k
}

// nodeRow is a folder's or a document's row: a click opens it, its context
// menu offers renaming, and dragging lifts it onto a floating card while a
// dashed slot holds where it will land in the list, into a folder, across
// the divider to pin or unpin, or onto the favorites.
func (a *App) nodeRow(c *ui.Context, sp *space.Space, n *vault.Node, depth int, parent string, index int, live bool, prev []rowFrame) {
	a.nodeRowWith(c, sp, n, depth, parent, index, live, prev, false)
}

func (a *App) nodeRowWith(c *ui.Context, sp *space.Space, n *vault.Node, depth int, parent string, index int, live bool, prev []rowFrame, virtualized bool) {
	t := c.Theme()
	rh, rad, insetY := a.sidebarRowHeight(), a.sidebarRowRadius(), a.sidebarRowInsetY()
	fontSize, iconSize := a.sidebarRowFontSize(), a.sidebarRowIconSize()
	chosen := !a.updates.whatsNewOpen && !n.Dir && a.doc != nil && a.doc.space == sp && a.doc.rel == n.Path
	highlighted := a.rowHighlighted(sp, n.Path, chosen)
	open := n.Dir && sp.IsExpanded(n.Path)
	renaming := live && a.renameSpace == sp.ID && a.renaming == n.Path
	pinned := !n.Dir && inPins(sp, n.Path)
	opened := pinned && a.isOpen(sp, n.Path)
	missing := !n.Dir && sp.IsExternal() && n.Missing
	dim := pinned && !opened || missing
	inset := float32(depth * rowIndent)

	row := ui.Row(c.Key("node:" + n.Path))
	// The row dragged to another space keeps dragging from its page,
	// which no longer acts.
	carried := a.carried != nil && *a.carried == dragged{sp.ID, n.Path}
	if live && !renaming || carried {
		row.Drag(dragged{sp.ID, n.Path})
	}
	dragging := (live || carried) && row.Dragging()
	if dragging {
		a.sees(dragged{sp.ID, n.Path})
		px, py, _ := c.Root().PointerPosition()
		if !a.dragGrab.active || a.dragGrab.space != sp.ID || a.dragGrab.rel != n.Path {
			if a.picksSpace == sp.ID && len(a.picks) > 0 && !a.picks[n.Path] {
				a.clearPicks("")
			}
			var rb ui.Rect
			for _, pf := range prev {
				if pf.rel == n.Path {
					rb = pf.r
					break
				}
			}
			if rb.W <= 0 {
				rb = row.Bounds()
			}
			cardX, cardY, cardW := rb.X+inset, rb.Y, rb.W-inset
			if cardW <= 0 {
				cardW = sidebarWidth - 2*rowInset - inset
			}
			gx := min(max(px-cardX, 8), max(8, cardW-8))
			gy := min(max(py-cardY, 4), rh-4)
			a.dragGrab = dragGrab{
				active:     true,
				space:      sp.ID,
				rel:        n.Path,
				count:      len(a.dragGroup(sp.ID, n.Path)),
				dir:        n.Dir,
				openFolder: open,
				holdsOpen:  a.holdsOpen(sp, n.Path),
				dim:        dim,
				title:      n.Title(),
				grabX:      gx,
				grabY:      gy,
				cardW:      cardW,
				x:          px - gx,
				y:          py - gy,
				started:    c.Now(),
			}
		} else {
			a.dragGrab.x = px - a.dragGrab.grabX
			a.dragGrab.y = py - a.dragGrab.grabY
			a.dragGrab.count = len(a.dragGroup(sp.ID, n.Path))
			a.dragGrab.openFolder = open
			a.dragGrab.holdsOpen = a.holdsOpen(sp, n.Path)
			a.dragGrab.dim = dim
		}
		// Keep the source node alive with zero layout footprint so MyGo's
		// drag stays active while the floating card owns all visuals.
		row.Absolute().Size(0, 0).Background(ui.Transparent).Transition(ui.ElementTransition{Colors: true})
		return
	}

	gap := float32(9)
	if n.Dir {
		gap = 10
	}
	row.Height(rh).PaddingStart(float32(10 + depth*rowIndent)).PaddingEnd(8).
		Gap(gap).AlignItems(ui.Center).Cursor(ui.CursorPointer).Focusable().Label(n.Title())
	if n.Dir {
		row.Role(ui.RoleTreeItem).Expanded(open).Selected(highlighted)
	} else {
		row.Role(ui.RoleTreeItem).Selected(highlighted)
	}
	if sp.IsExternal() {
		tip := sp.ExternalFiles[n.Path]
		if n.Missing {
			tip = i18n.T("文件已不存在") + " · " + tip
		}
		row.Tooltip(tip)
	}

	justLanded := live && a.dragGrab.active && !a.dragGrab.consumed && a.dragGrab.space == sp.ID && a.dragGrab.rel == n.Path
	if justLanded {
		if !a.reduceMotion && !renaming {
			a.dragSettle = dragSettle{
				active:     true,
				space:      sp.ID,
				rel:        n.Path,
				count:      max(1, a.dragGrab.count),
				dir:        n.Dir,
				openFolder: open,
				holdsOpen:  a.holdsOpen(sp, n.Path),
				dim:        dim,
				title:      n.Title(),
				fromX:      a.dragGrab.x,
				fromY:      a.dragGrab.y,
				fromW:      a.dragGrab.cardW,
				started:    c.Now(),
			}
		}
		a.dragGrab = dragGrab{}
	}
	settling := live && !renaming && a.dragSettle.active && a.dragSettle.space == sp.ID && a.dragSettle.rel == n.Path
	var settleK float32
	if settling {
		elapsed := c.Now().Sub(a.dragSettle.started)
		if a.reduceMotion || elapsed >= dragSettleDur {
			a.dragSettle = dragSettle{}
			settling = false
		} else {
			settleK = listEase(min(max(float32(elapsed)/float32(dragSettleDur), 0), 1))
		}
	}

	if justLanded {
		row.Transition(ui.ElementTransition{Colors: true})
	} else if virtualized {
		if a.listDragging {
			row.Transition(ui.ElementTransition{Animation: &listAnim, Position: true})
		} else if chosen && !a.newDocPulse.IsZero() {
			row.Transition(ui.ElementTransition{
				Animation: &listAnim,
				Position:  true,
				Enter:     &ui.Motion{Y: -6, Scale: 0.97},
			})
		}
	} else {
		enter := &ui.Motion{}
		if depth > 0 {
			enter.Y = -6
		} else if chosen && !a.newDocPulse.IsZero() {
			enter.Y = -6
			enter.Scale = 0.97
		}
		row.Transition(ui.ElementTransition{
			Animation: &listAnim,
			Position:  true,
			Enter:     enter,
			Exit:      &ui.Motion{},
		})
	}

	if live {
		rb := row.Bounds()
		a.rows = append(a.rows, rowFrame{rel: n.Path, parent: parent, index: index, depth: depth, dir: n.Dir, open: open, r: rb})
		if settling {
			tr := row.LayoutBounds()
			if tr.W <= 0 {
				tr = rb
			}
			if tr.W <= 0 {
				for _, pf := range prev {
					if pf.slot && pf.parent == parent {
						tr = pf.target
						if tr.W <= 0 {
							tr = pf.r
						}
						break
					}
					if pf.rel == n.Path {
						tr = pf.r
					}
				}
			}
			if tr.W <= 0 && len(a.rows) >= 2 {
				above := a.rows[len(a.rows)-2].r
				if above.W > 0 {
					tr = ui.Rect{X: above.X, Y: above.Y + above.H + rowGap, W: above.W, H: rh}
				}
			}
			if tr.W <= 0 {
				tr = ui.Rect{X: rowInset, Y: a.dragSettle.fromY, W: sidebarWidth - 2*rowInset, H: rh}
			}
			a.dragSettle.toRect = ui.Rect{X: tr.X + inset, Y: tr.Y, W: tr.W - inset, H: tr.H}
			a.dragSettle.hasTarget = true
			a.dragSettle.openFolder = open
			a.dragSettle.holdsOpen = a.holdsOpen(sp, n.Path)
			a.dragSettle.dim = dim
		}
	}

	fileOver := false
	if live && n.Dir && !sp.IsExternal() && !a.modalBlocksSidebarKeys() {
		fileOver = row.FileDragOver()
		if fileOver {
			a.setFileDropOver(fileDropFolder, n.Path, n.Name)
		}
		if files := row.DroppedFiles(); len(files) > 0 {
			a.importDroppedFiles(sp, n.Path, files)
		}
	}
	d := a.listDrop
	into := live && (d != nil && d.kind == dropInto && d.parent == n.Path || fileOver)
	hovered := live && !settling && row.Hovered() && a.listDrop == nil && !a.listDragging && !a.fileDrop.over
	minus := opened && hovered && !renaming
	if minus {
		row.PaddingEnd(6)
	}
	a.rowBounce(c, row, place{sp.ID, n.Path})
	if hovered && !renaming {
		a.preview.pointer = place{sp.ID, n.Path}
		// Resting here previews a closed folder's documents, or the
		// document.
		switch {
		case n.Dir && !open:
			a.hoverRow(previewFolder, sp, n.Path, row.Bounds())
		case !n.Dir && !n.Missing && a.overClosed != (place{sp.ID, n.Path}):
			// Not while the pointer is on the row's minus, about to click it.
			a.hoverRow(previewDoc, sp, n.Path, row.Bounds())
		}
	}
	if a.inDraggedGroup(sp.ID, n.Path) {
		row.Opacity(0.45)
	}
	var fill ui.Color
	lifted := false
	switch {
	case settling:
	case highlighted:
		fill, lifted = glass(t), !t.Dark
	case hovered:
		fill = hoverFill(t)
	}
	// The fill starts after the indent, so the gutter by a folder's rows
	// stays empty, as Arc's does; the row's own background and selected
	// text override, which a chosen tree item would take, are cleared so
	// child controls such as the inline rename input inherit readable ink.
	row.Background(ui.Transparent).TextColor(t.Text)
	pulse := float32(0)
	if live && !settling && !dragging {
		pulse = a.applyImportPulse(c, row, place{sp.ID, n.Path})
	}
	slotFade := 1 - settleK
	row.Draw(func(p *ui.Painter, r ui.Rect) {
		if settling {
			sfill, sborder := dashedSlotColors(t, slotFade)
			sfr := ui.Rect{X: r.X + inset + 0.5, Y: r.Y + insetY + 0.5, W: max(0, r.W-inset-1), H: max(0, r.H-2*insetY-1)}
			if sfill.A > 0 {
				p.Fill(sfr, scaleAlpha(sfill, slotFade), rad)
			}
			p.StrokeDashed(sfr, scaleAlpha(sborder, slotFade), rad, 1)
			return
		}
		fr := ui.Rect{X: r.X + inset, Y: r.Y + insetY, W: r.W - inset, H: max(0, r.H-2*insetY)}
		if lifted {
			p.Shadow(fr, rad, 0, 1, 3, 0, black.Alpha(0.06))
		}
		if fill.A > 0 {
			p.Fill(fr, fill, rad)
		}
		if pulse > 0 {
			p.Fill(fr, t.Accent.Alpha(0.18*pulse), rad)
		}
		if into {
			p.Stroke(fr, t.Text.Alpha(0.3), rad, 1.5)
		}
	})
	closed := false
	if !settling {
		row.Children(func() {
			if n.Dir {
				folderGlyph(c, a.columnLook(sp), open, a.holdsOpen(sp, n.Path))
			} else if icon := fileIcon(c, n.Path, n.Title(), iconSize); dim {
				icon.Opacity(closedIconAlpha)
			}
			if renaming {
				a.renameField(c)
				return
			}
			ink := t.Text
			if dim {
				ink = closedInk(t)
			}
			name := ui.Text(c, docName(n.Title())).FontSize(fontSize).TextColor(ink).SingleLine().Grow(1).MinWidth(0)
			if n.Dir {
				name.FontWeight(500)
			}
			if n.Dir && !open && hovered {
				// A closed folder tells how many documents it holds.
				ui.Text(c, fmt.Sprint(docCount(n))).FontSize(11).FontWeight(500).TextColor(t.TextMuted)
			}
			if !n.Dir && vault.IsDatabase(n.Path) {
				viewsOpen := sp.IsExpanded(n.Path)
				mdir := a.managedFolderFor(sp, n)
				if mdir != nil && sp.IsPinned(mdir.Path) {
					mdir = nil
				}
				mdirOpen := mdir != nil && sp.IsExpanded(mdir.Path)
				dbOpen := viewsOpen || mdirOpen
				if hovered || dbOpen || chosen || a.holdsOpen(sp, n.Path) {
					glyph := iconChevronRight
					tip := i18n.T("展开视图")
					if dbOpen {
						glyph = iconChevronDown
						if viewsOpen {
							tip = i18n.T("收起视图")
						} else {
							tip = i18n.T("收起数据文件")
						}
					}
					fb := ui.Box(c.Key("db-views-fold")).Size(20, 20).Radius(5).Shrink(0).Center().Cursor(ui.CursorPointer).
						Focusable().Role(ui.RoleButton).Label(tip).Tooltip(tip)
					if fb.Hovered() {
						fb.Background(hoverFill(t))
					}
					fb.Children(func() { ui.Icon(c, glyph).FontSize(12).TextColor(t.TextMuted) })
					if fb.Clicked() {
						if dbOpen {
							sp.SetExpanded(n.Path, false)
							if mdir != nil {
								sp.SetExpanded(mdir.Path, false)
							}
						} else {
							sp.SetExpanded(n.Path, true)
						}
						a.saveState()
						closed = true
					}
				}
			}
			switch {
			case minus:
				// The button takes the dot's place while hovered, as Arc's.
				closeSize := min(float32(24), rh-6)
				b := ui.Box(c.Key("close-open")).Size(closeSize, closeSize).Radius(6).Shrink(0).Cursor(ui.CursorPointer).
					Focusable().Role(ui.RoleButton).Label(i18n.T("关闭并保持置顶")).Tooltip(i18n.T("关闭并保持置顶"))
				if b.Hovered() {
					b.Background(hoverFill(t))
					a.overClose = place{sp.ID, n.Path}
				}
				ink := closeMarkInk(t)
				b.Draw(func(p *ui.Painter, r ui.Rect) { minusMark(p, r, ink) })
				if b.Clicked() {
					a.closeOpen(sp, n.Path)
					delete(a.picks, n.Path)
					if len(a.picks) == 0 {
						a.picksSpace = ""
					}
					closed = true
				}
			case chosen && a.doc.dirty():
				ui.Box(c).Size(6, 6).Radius(3).Background(t.Accent).Tooltip(i18n.T("已修改"))
			case missing:
				ui.Icon(c, iconAlert).FontSize(12).TextColor(t.TextMuted.Alpha(0.75)).Shrink(0)
			}
			if into {
				intoBadge(c)
			}
		})
	}
	if !live {
		return
	}
	a.contextMenu(c, row, func(m *ui.Menu) {
		if raw := a.rawGroupFor(sp.ID, n.Path); len(raw) > 1 {
			a.pickedMenu(c, m, sp, raw)
			return
		}
		a.nodeMenu(c, m, sp, n)
	})
	if !renaming && a.renaming == "" && !c.FocusTakesText() && !a.modalBlocksSidebarKeys() {
		if row.Shortcut(ui.Cmd, ui.KeyC) {
			a.copyEntries(sp, a.dragGroup(sp.ID, n.Path))
		}
		if row.Shortcut(ui.Cmd, ui.KeyV) {
			if n.Dir {
				if a.canPasteInto(sp, n.Path) {
					a.pasteInto(sp, n.Path, "")
				} else if a.canPasteInto(sp, parentDir(n.Path)) {
					a.pasteInto(sp, parentDir(n.Path), n.Path)
				}
			} else if a.canPasteInto(sp, parentDir(n.Path)) {
				a.pasteInto(sp, parentDir(n.Path), n.Path)
			}
		}
	}
	switch {
	case renaming, closed:
	case row.Clicked():
		a.dismissPreview()
		a.preview.suppress = place{sp.ID, n.Path}
		mods := row.ClickModifiers()
		if mods&(ui.Cmd|ui.Shift) != 0 {
			a.pickRow(sp, n.Path, mods&ui.Shift != 0)
		} else {
			a.clearPicks(n.Path)
			if n.Dir {
				a.toggleFolder(n.Path)
			} else {
				a.open(n.Path)
				a.closeMobileDrawer()
			}
		}
	}
}

// renameField edits the name of the row being renamed: Enter or leaving
// it keeps the name, Escape gives up.
func (a *App) renameField(c *ui.Context) {
	h := min(float32(26), a.sidebarRowHeight()-4)
	in, menuOpen := a.textInputMenu(c.Key("rename"), &a.newName)
	in.Grow(1).MinWidth(0).Height(h).Padding(2, 6).
		TextColor(c.Theme().Text).AutoFocus().Label(i18n.T("名称"))
	focused := in.Focused() || menuOpen
	switch {
	case !menuOpen && (in.Shortcut(0, ui.KeyEscape) || c.Shortcut(0, ui.KeyEscape)):
		a.renaming = ""
		a.openAfterRename = ""
		a.flushPendingDupUndo("", "")
	case !menuOpen && in.Submitted():
		a.commitRename()
	case a.renameFocused && !focused:
		a.finishRename(false)
	}
	a.renameFocused = focused
}

// nodeMenu is the context menu of a folder's or document's row, as Cra's
// tab and folder menus.
func (a *App) nodeMenu(c *ui.Context, m *ui.Menu, sp *space.Space, n *vault.Node) {
	pin, pinIcon := i18n.T("置顶"), iconPin
	if sp.IsPinned(n.Path) {
		pin, pinIcon = i18n.T("取消置顶"), iconPinOff
	}
	if n.Dir {
		if menuItem(m, iconPencil, i18n.T("重命名…")).Chosen() {
			a.renameIn(sp, n.Path)
		}
		if menuItem(m, iconCopy, i18n.T("复制")).Shortcut(ui.Cmd, ui.KeyC).Chosen() {
			a.copyEntries(sp, []string{n.Path})
		}
		if !sp.IsExternal() {
			if menuItem(m, iconCopyPlus, i18n.T("创建副本")).Chosen() {
				a.duplicateEntry(sp, n.Path)
			}
			if menuItem(m, iconClipboard, a.pasteMenuLabel()).Shortcut(ui.Cmd, ui.KeyV).Disabled(!a.canPasteInto(sp, n.Path)).Chosen() {
				a.pasteInto(sp, n.Path, "")
			}
		}
		m.Separator()
		if menuItem(m, iconFilePlus, i18n.T("新建文档")).Chosen() {
			a.newDoc(n.Path)
		}
		if a.menuKey(menuItem(m, iconWhiteboard, i18n.T("新建白板")), "new-board").Chosen() {
			a.newWhiteboard(n.Path)
		}
		if a.menuKey(menuItem(m, iconDatabase, i18n.T("新建数据库")), "new-database").Chosen() {
			a.newDatabase(n.Path)
		}
		a.templateMenu(m, n.Path)
		if menuItem(m, iconFolderPlus, i18n.T("在其中新建文件夹")).Chosen() {
			a.newFolder(n.Path)
		}
		if !sp.IsExternal() {
			if menuItem(m, iconLink, i18n.T("从网页链接导入…")).Chosen() {
				a.openWebClipModal(n.Path, "")
			}
		}
		if menuItem(m, pinIcon, pin).Chosen() {
			a.togglePin(sp, n.Path)
		}
		a.sortMenu(m, sp, n.Path)
		folders := collectFolders(a.tree)
		hasTarget := parentDir(n.Path) != ""
		for _, f := range folders {
			if !under(f.Path, n.Path) {
				hasTarget = true
				break
			}
		}
		if hasTarget && !sp.IsExternal() {
			m.Separator()
			submenuItem(m, iconFolderInput, i18n.T("移到文件夹"), func(sub *ui.Menu) {
				if parentDir(n.Path) != "" {
					if menuItem(sub, iconFolder, i18n.T("根目录")).Chosen() {
						a.placeEntry(n.Path, "", len(a.childrenOf("")))
					}
					if len(folders) > 0 {
						sub.Separator()
					}
				}
				for _, f := range folders {
					if menuItem(sub, iconFolder, folderMenuLabel(f.Path)).Disabled(under(f.Path, n.Path) || parentDir(n.Path) == f.Path && !sp.IsPinned(n.Path)).Chosen() {
						if sp.IsPinned(n.Path) {
							sp.Unpin(n.Path)
						}
						a.placeEntry(n.Path, f.Path, len(a.childrenOf(f.Path)))
					}
				}
			})
		}
	} else {
		if menuItem(m, iconColumns2, i18n.T("在分屏中打开")).Disabled(a.doc == nil && a.split == nil).Chosen() {
			a.openSplit(sp, n.Path, false, false)
		}
		if menuItem(m, iconAppWindow, i18n.T("在新窗口中打开")).Chosen() {
			a.openInWindow(sp, n.Path)
		}
		if vault.IsDatabase(n.Path) {
			a.databaseNodeMenu(m, sp, n)
		}
		if inPins(sp, n.Path) && a.isOpen(sp, n.Path) {
			if menuItem(m, iconCircleX, i18n.T("关闭并保持置顶")).Chosen() {
				a.closeOpen(sp, n.Path)
			}
			m.Separator()
		}
		if menuItem(m, pinIcon, pin).Chosen() {
			a.togglePin(sp, n.Path)
		}
		fav, favIcon := i18n.T("添加到收藏"), iconStar
		if a.state.IsFavorite(sp.ID, n.Path) {
			fav, favIcon = i18n.T("从收藏中移除"), iconStarOff
		}
		if menuItem(m, favIcon, fav).Chosen() {
			a.toggleFavorite(sp, n.Path)
		}
		m.Separator()
		if menuItem(m, iconPencil, i18n.T("重命名…")).Chosen() {
			a.renameIn(sp, n.Path)
		}
		if menuItem(m, iconCopy, i18n.T("复制")).Shortcut(ui.Cmd, ui.KeyC).Chosen() {
			a.copyEntries(sp, []string{n.Path})
		}
		if !sp.IsExternal() {
			if menuItem(m, iconCopyPlus, i18n.T("创建副本")).Chosen() {
				a.duplicateEntry(sp, n.Path)
			}
			if menuItem(m, iconClipboard, a.pasteMenuLabel()).Shortcut(ui.Cmd, ui.KeyV).Disabled(!a.canPasteInto(sp, parentDir(n.Path))).Chosen() {
				a.pasteInto(sp, parentDir(n.Path), n.Path)
			}
		}
		m.Separator()
		if sp.IsExternal() {
			a.spacesMenu(m, sp, n.Path)
			m.Separator()
			a.copyPathMenuItems(c, m, sp, []string{n.Path})
			if menuItem(m, iconFolderOpen, i18n.RevealInFileManager()).Chosen() {
				a.revealIn(sp, n.Path)
			}
			if menuDangerItem(m, iconTrash, i18n.T("从外部空间移除")).Chosen() {
				a.forgetExternal(sp, n.Path)
			}
			return
		}
		folders := collectFolders(a.tree)
		if len(folders) > 0 || parentDir(n.Path) != "" {
			submenuItem(m, iconFolderInput, i18n.T("移到文件夹"), func(sub *ui.Menu) {
				if parentDir(n.Path) != "" {
					if menuItem(sub, iconFolder, i18n.T("根目录")).Chosen() {
						if sp.IsPinned(n.Path) {
							sp.Unpin(n.Path)
						}
						a.placeEntry(n.Path, "", len(a.childrenOf("")))
					}
					if len(folders) > 0 {
						sub.Separator()
					}
				}
				for _, f := range folders {
					if menuItem(sub, iconFolder, folderMenuLabel(f.Path)).Disabled(parentDir(n.Path) == f.Path && !sp.IsPinned(n.Path)).Chosen() {
						if sp.IsPinned(n.Path) {
							sp.Unpin(n.Path)
						}
						a.placeEntry(n.Path, f.Path, len(a.childrenOf(f.Path)))
					}
				}
			})
		}
		if menuItem(m, iconFolderPlus, i18n.T("新建包含此文档的文件夹")).Chosen() {
			a.newFolderWith(n.Path)
		}
	}
	a.spacesMenu(m, sp, n.Path)
	m.Separator()
	a.copyPathMenuItems(c, m, sp, []string{n.Path})
	if menuItem(m, iconFolderOpen, i18n.RevealInFileManager()).Chosen() {
		a.revealInFinder(n.Path)
	}
	if menuDangerItem(m, iconTrash, i18n.T("移到废纸篓")).Chosen() {
		a.trash(n.Path)
	}
}

// listMenu is the menu of the list's empty space, as Cra's: the space's
// look first, then what the list can make.
func (a *App) listMenu(m *ui.Menu, sp *space.Space) {
	a.spaceEditMenu(m, sp)
	m.Separator()
	if sp.IsExternal() {
		if menuItem(m, iconFolderOpen, i18n.T("打开文件…")).Chosen() {
			a.chooseExternalFiles()
		}
		if menuItem(m, iconBroom, a.externalCleanMenuLabel(sp)).Disabled(len(sp.ExternalFiles) == 0).Chosen() {
			a.cleanMissingExternal(sp)
		}
		a.sortMenu(m, sp, "")
		m.Separator()
		if menuDangerItem(m, iconTrash, i18n.T("清空并隐藏外部空间")).Disabled(a.regularSpaceCount() == 0).Chosen() {
			a.clearAndHideExternal()
		}
		return
	}
	if menuItem(m, iconFilePlus, i18n.T("新建文档")).Shortcut(ui.Cmd, ui.KeyN).Chosen() {
		a.newDoc("")
	}
	if a.menuKey(menuItem(m, iconWhiteboard, i18n.T("新建白板")), "new-board").Chosen() {
		a.newWhiteboard("")
	}
	if a.menuKey(menuItem(m, iconDatabase, i18n.T("新建数据库")), "new-database").Chosen() {
		a.newDatabase("")
	}
	a.templateMenu(m, "")
	if menuItem(m, iconLink, i18n.T("从网页链接导入…")).Chosen() {
		a.openWebClipModal("", "")
	}
	a.sortMenu(m, sp, "")
	if menuItem(m, iconCalendar, i18n.T("今日笔记")).Shortcut(ui.Cmd|ui.Alt, ui.KeyT).Chosen() {
		a.openDaily()
	}
	if menuItem(m, iconFolderPlus, i18n.T("新建文件夹")).Shortcut(ui.Cmd|ui.Shift, ui.KeyN).Chosen() {
		a.newFolder("")
	}
	if menuItem(m, iconClipboard, a.pasteMenuLabel()).Shortcut(ui.Cmd, ui.KeyV).Disabled(!a.canPasteInto(sp, "")).Chosen() {
		a.pasteInto(sp, "", "")
	}
	m.Separator()
	if menuItem(m, iconRefresh, i18n.T("刷新文件夹")).Chosen() {
		a.refreshSpaceFolder(sp, true)
	}
	if menuItem(m, iconFolderInput, i18n.T("更换文件夹…")).Chosen() {
		a.relocateSpaceFolder(sp)
	}
	if menuItem(m, iconFolderOpen, i18n.RevealInFileManager()).Chosen() {
		revealDir(sp.Root)
	}
	if menuItem(m, iconTrash, i18n.T("最近删除…")).Chosen() {
		a.openTrash()
	}
}

// spaceEditMenu keeps the three independent editors available from both
// the header and the space switcher's context menus, and the folder new
// attachments go in.
func (a *App) spaceEditMenu(m *ui.Menu, sp *space.Space) {
	if menuItem(m, iconSmile, i18n.T("更改空间图标…")).Chosen() {
		a.editSpaceProperty(sp, "icon")
	}
	if menuItem(m, iconPencil, i18n.T("重命名空间…")).Disabled(sp.IsExternal()).Chosen() {
		a.editSpaceProperty(sp, "name")
	}
	if menuItem(m, iconPalette, i18n.T("编辑主题颜色…")).Chosen() {
		a.editSpace(sp)
	}
	folder := attachmentFolder(sp)
	perDoc := perDocAssets(sp)
	aname := attachmentAssetsName(sp)
	docSubdir := docSubdirAssets(sp)
	besideSubdir := besideDocSubdirAssets(sp)
	label := attachmentModeLabel(sp)
	attachments := submenuItem(m, iconPaperclip, i18n.T("附件目录"), func(sub *ui.Menu) {
		defaultLabel := i18n.T("文档旁的 assets（默认）")
		if aname != assetsDir {
			defaultLabel = fmt.Sprintf(i18n.T("文档旁的 %s（默认）"), aname)
		}
		if menuChoiceItem(sub, defaultLabel, folder == "" && !perDoc && !docSubdir).Chosen() {
			a.setAttachmentsFolder(sp, "")
		}
		if menuChoiceItem(sub, fmt.Sprintf(i18n.T("文档旁的 %s/文档名"), aname), besideSubdir).Chosen() {
			a.setBesideDocSubdirAssets(sp)
		}
		if menuChoiceItem(sub, i18n.T("文档同名的 .assets"), perDoc).Chosen() {
			a.setPerDocAssets(sp, true)
		}
		sub.Separator()
		if folder != "" {
			_ = menuChoiceItem(sub, folder, true)
			if menuChoiceItem(sub, i18n.T("按文档名建子目录"), docSubdir).Chosen() {
				a.setDocSubdirAssets(sp, !docSubdir)
			}
		}
		if menuChoiceItem(sub, i18n.T("选择文件夹…"), false).Chosen() {
			a.chooseAttachmentsFolder(sp)
		}
		sub.Separator()
		if menuChoiceItem(sub, i18n.T("自定义默认目录名…"), false).Chosen() {
			a.openAssetsDirNameModal(sp)
		}
	})
	attachments.Subtitle(label)
	attachments.Disabled(sp.IsExternal())
	histSub := i18n.T("内置")
	if sp.ExternalHistory {
		histSub = i18n.T("外置")
	}
	histMenu := submenuItem(m, iconHistory, i18n.T("版本历史位置"), func(sub *ui.Menu) {
		if menuChoiceItem(sub, i18n.T("空间内 .arcmd/history"), !sp.ExternalHistory).Chosen() {
			a.setSpaceExternalHistory(sp, false)
		}
		if menuChoiceItem(sub, i18n.T("ArcMD 数据目录（不污染文件夹）"), sp.ExternalHistory).Chosen() {
			a.setSpaceExternalHistory(sp, true)
		}
	})
	histMenu.Subtitle(histSub)
	histMenu.Disabled(sp.IsExternal())
	if menuItem(m, iconBroom, i18n.T("清理未引用附件…")).Disabled(sp.IsExternal()).Chosen() {
		a.openAttachmentCleanup(sp)
	}
}

// spaceBar is the foot of the sidebar, as Arc's: the library at the left,
// the spaces spread evenly across the middle (scrolling when they do not
// fit), the chosen one bright and the others faint, and + at the right.
func (a *App) spaceBar(c *ui.Context) {
	t := c.Theme()
	barTheme := a.spaceBarTheme(t)
	active := a.state.ActiveSpace()
	changed := active != nil && a.spaceBarFor != active.ID
	if active != nil {
		a.spaceBarFor = active.ID
	}
	draft := a.spaceForm.open && a.spaceForm.id == ""
	foot := ui.Row(c.Key("spaces")).Height(36).Gap(2).AlignItems(ui.Center).Radius(10)
	if !a.modalBlocksSidebarKeys() {
		if foot.FileDragOver() {
			a.setFileDropOver(fileDropSpaceBar, "", "")
			foot.DrawOver(func(p *ui.Painter, r ui.Rect) {
				p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(0, r.W-2), H: max(0, r.H-2)}, barTheme.Accent.Alpha(0.75), 10, 1.5)
			})
		}
		if files := foot.DroppedFiles(); len(files) > 0 {
			a.openDroppedFoldersAsSpaces(files)
		}
	}
	a.tourMark("spaces", foot)
	foot.Children(func() {
		if a.libraryFootButton(c, barTheme).Clicked() {
			a.toggleLibrary()
		}
		list := ui.ScrollHorizontal(c.Key("space-list")).Grow(1).MinWidth(0).Height(34).
			FocusGroup(ui.Horizontal).TrackScroll(&a.spaceScroll).Scrollbars(false)
		width := list.Bounds().W
		list.Children(func() {
			// As wide as the bar at least, so a few spaces spread across it.
			ui.Row(c.Key("space-row")).MinWidth(width).Height(34).Gap(2).Justify(ui.SpaceEvenly).AlignItems(ui.Center).Children(func() {
				for i, s := range a.state.Spaces {
					tip := s.Name
					if i < 9 {
						tip = fmt.Sprintf("%s (⌘%d)", s.Name, i+1)
					}
					b := ui.Box(c.Key("space-"+s.ID)).Size(30, 30).Shrink(0).Radius(8).Center().Cursor(ui.CursorPointer).
						Focusable().Role(ui.RoleButton).Label(i18n.T("切换到 ") + s.Name).Tooltip(tip)
					on := active != nil && s.ID == active.ID && !draft
					b.Checked(on)
					if on {
						b.Tooltip(i18n.T("更改空间图标")).Expanded(a.spaceForm.open && a.spaceForm.id == s.ID && a.spaceForm.edit == "icon")
					}
					if on && changed && list.FocusWithin() {
						b.Focus()
					}
					if on && changed || b.FocusVisible() {
						b.ScrollIntoView()
					}
					targeted := a.spaceIconDrag(c, b, s, on)
					if b.Hovered() && !on || targeted {
						b.Background(hoverFill(barTheme))
					}
					b.Children(func() { a.spaceBarGlyph(c, barTheme, s.Icon, s.Symbol, s.Name, on, b.Hovered()) })
					a.contextMenu(c, b, func(m *ui.Menu) {
						a.spaceEditMenu(m, s)
						m.Separator()
						if s.IsExternal() {
							if menuItem(m, iconBroom, a.externalCleanMenuLabel(s)).Disabled(len(s.ExternalFiles) == 0).Chosen() {
								a.cleanMissingExternal(s)
							}
							m.Separator()
							if menuDangerItem(m, iconTrash, i18n.T("清空并隐藏外部空间")).Disabled(a.regularSpaceCount() == 0).Chosen() {
								a.clearAndHideExternal()
							}
						} else {
							if menuItem(m, iconRefresh, i18n.T("刷新文件夹")).Chosen() {
								a.refreshSpaceFolder(s, true)
							}
							if menuItem(m, iconFolderInput, i18n.T("更换文件夹…")).Chosen() {
								a.relocateSpaceFolder(s)
							}
							if menuItem(m, iconFolderOpen, i18n.RevealInFileManager()).Chosen() {
								revealDir(s.Root)
							}
							m.Separator()
							if menuDangerItem(m, iconTrash, i18n.T("从 ArcMD 移除")).Disabled(a.regularSpaceCount() < 2).Chosen() {
								a.removeSpace(s.ID)
							}
						}
					})
					if b.Clicked() {
						if on {
							if a.spaceForm.open && a.spaceForm.id == s.ID && a.spaceForm.edit == "icon" {
								a.cancelSpaceForm()
							} else {
								a.editSpaceProperty(s, "icon")
							}
						} else {
							a.switchSpace(s.ID)
						}
					}
					if f := &a.spaceForm; f.open && f.id == s.ID && f.edit == "icon" {
						a.iconPicker(c, f, b)
					}
				}
				if f := &a.spaceForm; draft {
					// The draft takes its place at the end, chosen.
					d := ui.Box(c.Key("space-draft")).Size(30, 30).Shrink(0).Center().Label(i18n.T("新空间"))
					if changed || a.spaceBarFor != "draft" {
						d.ScrollIntoView()
					}
					d.Children(func() { a.spaceBarGlyph(c, barTheme, f.icon, f.symbol, f.name, true, false) })
				}
			})
		})
		if draft {
			a.spaceBarFor = "draft"
		}
		addSpace := iconButtonWithTheme(c, barTheme, "add-space", iconPlus, i18n.T("新建空间"), i18n.T("新建空间"), false).Shrink(0)
		a.contextMenu(c, addSpace, func(m *ui.Menu) {
			if menuItem(m, iconPlus, i18n.T("新建空白空间…")).Chosen() {
				a.newSpaceForm()
			}
			if menuItem(m, iconFolderOpen, i18n.T("打开已有文件夹作为空间…")).Chosen() {
				a.openFolderAsSpace()
			}
		})
		if addSpace.Clicked() {
			a.newSpaceForm()
		}
	})
}

// spaceBarGlyph is a space's icon on the bar: in the accent and a little
// larger when chosen, faint otherwise and brighter under the pointer.
func (a *App) spaceBarGlyph(c *ui.Context, t *ui.Theme, emoji, symbol, name string, on, hovered bool) {
	size, color := float32(15), t.Text
	if on {
		size, color = 17, t.Accent
	}
	g := spaceGlyph(c, emoji, symbol, name, size, color)
	switch {
	case on:
	case hovered:
		g.Opacity(0.8)
	default:
		g.Opacity(0.42)
	}
}

// sortNames name the ways a folder sorts, as its menu offers them.
var sortNames = map[string]string{"": "手动排序", "name": "按名称", "modified": "按修改时间（新→旧）"}

// sortMenu adds 排序方式 ▸ to a folder's menu: its own order, which
// dragging leaves, by name, or newest first.
func (a *App) sortMenu(m *ui.Menu, sp *space.Space, dir string) {
	submenuItem(m, iconArrowUpDown, i18n.T("排序方式"), func(sub *ui.Menu) {
		for _, mode := range space.Sorts {
			if menuChoiceItem(sub, i18n.T(sortNames[mode]), sp.SortOf(dir) == mode).Chosen() {
				a.setSort(sp, dir, mode)
			}
		}
	})
}

// setSort sorts the folder dir of sp so and keeps it.
func (a *App) setSort(sp *space.Space, dir, mode string) {
	sp.SetSort(dir, mode)
	a.saveState()
	delete(a.pageTrees, sp.ID)
	a.refreshTree()
}
