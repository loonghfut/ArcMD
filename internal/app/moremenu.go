package app

import (
	"fmt"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/egoist/mygo/ui"
)

const (
	moreMenuWidth    float32 = 272
	moreSubMenuWidth float32 = 216
	morePanelRadius          = editor.GlassMenuRadius
	moreRowRadius            = editor.GlassMenuRowRadius
	moreRowHeight            = editor.GlassMenuRowHeight
	// Parent padding (6) + border (1) + visible gap (4) = 11 DIP, as the
	// editor's submenus.
	moreSubMenuOffset float32 = 11
)

func moreSubmenuOpenedLeft(at, self ui.Anchor) bool {
	return at == ui.AnchorTopStart || at == ui.AnchorBottomStart || at == ui.AnchorTopLeft || at == ui.AnchorBottomLeft ||
		self == ui.AnchorTopEnd || self == ui.AnchorBottomEnd || self == ui.AnchorTopRight || self == ui.AnchorBottomRight
}

func moreSubmenuOpenedBottom(at ui.Anchor) bool {
	return at == ui.AnchorBottomEnd || at == ui.AnchorBottomStart || at == ui.AnchorBottomLeft || at == ui.AnchorBottomRight
}

// styleMorePanel gives the "⋯" menu and its submenus the surface of every
// glass menu. A width > 0 fixes the panel to it; a width <= 0 leaves the
// panel to size itself to its content, which MyGo computes for an AttachTo
// overlay that has no fixed Width, and only floors it at moreSubMenuWidth.
func styleMorePanel(panel ui.Element, width float32, t *ui.Theme, pg editor.Page, drawExtra func(*ui.Painter, ui.Rect)) {
	if width > 0 {
		panel.Width(width)
	} else {
		panel.MinWidth(moreSubMenuWidth)
	}
	editor.StyleGlassMenuPanel(panel, t, pg, drawExtra)
}

type moreMenuSubKey struct{}

type moreMenuSubState struct {
	openRow int
	subHi   bool
}

func applyMoreSubmenuGap(panel ui.Element) {
	panel.Attach(ui.AnchorTopStart, ui.AnchorTopEnd).AttachEdgeMargin(12)
	at, self := panel.AttachedAnchors()
	openedLeft := moreSubmenuOpenedLeft(at, self)
	openedBottom := moreSubmenuOpenedBottom(at)
	dx := moreSubMenuOffset
	if openedLeft {
		dx = -moreSubMenuOffset
	}
	dy := float32(-7)
	if openedBottom {
		dy = 4
	}
	panel.Left(dx).Top(dy).DrawOver(func(pt *ui.Painter, _ ui.Rect) {
		curAt, curSelf := panel.AttachedAnchors()
		if moreSubmenuOpenedLeft(curAt, curSelf) != openedLeft || moreSubmenuOpenedBottom(curAt) != openedBottom {
			pt.After(0)
		}
	})
}

// moreMenu renders the top-right "⋯" document quick-control popover:
// a 4-tile view switcher, inline page width & zoom controls (keep-open for
// live preview), and compact grouped document & application actions.
func (a *App) moreMenu(c *ui.Context) {
	t := c.Theme()
	m := ui.MenuBase(c.Key("more"), &a.moreMenuOpen)

	trig := m.Trigger
	trig.Size(30, 30).Radius(8).Center().Cursor(ui.CursorPointer).
		Label(i18n.T("更多")).Tooltip(i18n.T("更多"))
	iconCol := t.Text.Alpha(0.72)
	switch {
	case m.Open():
		trig.Background(glass(t))
		iconCol = t.Text
	case trig.Hovered():
		trig.Background(hoverFill(t))
	}
	trig.Children(func() {
		ui.Icon(c, iconEllipsis).FontSize(16).TextColor(iconCol)
	})

	if !m.Open() {
		return
	}

	pg := a.pageStyle(t.Dark)
	pal := moreMenuColors(t, pg)
	winW, _ := c.Size()
	_, safeR, _, safeL := c.SafeArea()
	availW := max(240, winW-safeL-safeR)
	menuW := min(moreMenuWidth, max(220, availW-24))
	mobileMenu := a.isCompactMobile(winW)
	d := a.doc
	if a.updates.whatsNewOpen {
		d = nil
	}
	noDoc := d == nil || d.loadErr != nil
	wb := d != nil && d.isWhiteboard()
	isPDF := d != nil && d.isPDF()
	isBook := d != nil && d.isBook()
	isMDZ := d != nil && d.isMDZ()
	isDB := d != nil && d.isDatabase()
	sp := a.state.ActiveSpace()
	if !noDoc && d.space != nil {
		sp = d.space
	}

	canOutline := !noDoc && !d.source && !wb && !isDB && !(isMDZ && !d.mdz.hasActivePage())
	canSource := !noDoc && !wb && !isPDF && !isBook && !isMDZ && !isDB
	canMindMap := !noDoc && !wb && !isPDF && !isBook && !isMDZ && !isDB && !d.source
	canWidth := a.canAdjustPageWidth(d)
	canZoom := a.canZoomPage(d)
	if a.updates.whatsNewOpen {
		canOutline = true
		canWidth = true
		canZoom = true
	}

	divider := func() {
		ui.Box(c).Height(1).Margin(3, 6).Background(pal.Separator).Shrink(0)
	}

	var (
		curPill  *editor.GlassMenuPanel
		curHover *editor.GlassMenuHover
		curLevel int
		nextID   int
		subState *moreMenuSubState
	)
	curSubOpen := -1
	curSubHi := false

	allocID := func() int {
		id := nextID
		nextID++
		return id
	}

	actionRow := func(item ui.Element, icon *ui.SVG, label, shortcut string, disabled, submenu bool) (ui.Element, int) {
		item.Height(moreRowHeight).Padding(0, 10).Radius(moreRowRadius).
			AlignItems(ui.Center).Gap(9).Label(label).Disabled(disabled).Shrink(0)
		if !disabled {
			item.Cursor(ui.CursorPointer)
		}
		rowID := allocID()
		holdSub := submenu && subState != nil && curLevel == 0 && subState.openRow == rowID
		fg, ic, mut := pal.Text, pal.Icon, pal.Muted
		switch {
		case disabled:
			fg, ic, mut = pal.Disabled, pal.Disabled, pal.Disabled
		case curHover.ItemActive(item, rowID, disabled, holdSub):
			dimmed := holdSub && subState.subHi
			pillCol := pal.Accent
			if dimmed {
				pillCol = pal.Hover
			}
			if curPill != nil {
				curPill.TrackHighlight(item, rowID, pillCol, moreRowRadius)
			} else {
				item.Background(pillCol)
			}
			if !dimmed {
				fg, ic, mut = pal.OnAccent, pal.OnAccent, pal.OnAccentMuted
			}
		}
		item.Children(func() {
			if icon != nil {
				ui.Icon(c, icon).FontSize(14.5).TextColor(ic).Shrink(0)
			}
			ui.Text(c, label).FontSize(13).TextColor(fg).Grow(1).MinWidth(0).SingleLine()
			if shortcut != "" {
				ui.Text(c, shortcut).FontSize(11).TextColor(mut).NoWrap().Shrink(0).MarginStart(10)
			}
			if submenu {
				ui.Icon(c, iconChevronRight).FontSize(13).TextColor(mut).Shrink(0)
			}
		})
		return item, rowID
	}

	m.Popup(func(panel ui.Element) {
		mainPill := editor.NewGlassMenuPanel(panel, morePanelRadius)
		curPill = mainPill
		curHover = editor.LocalGlassMenuHover(panel)
		curLevel = 0
		nextID = 0
		subState = ui.Local(panel, moreMenuSubKey{}, func() moreMenuSubState { return moreMenuSubState{openRow: -1} })
		styleMorePanel(panel, menuW, t, pg, func(pt *ui.Painter, r ui.Rect) {
			mainPill.Paint(pt, r, pal.Accent)
		})
		panel.Attach(ui.AnchorBottomEnd, ui.AnchorTopEnd).AttachEdgeMargin(12).Margin(6, 0, 0, 0)

		// 1. Quick view toggle tiles (single compact 4-column row).
		m.Group(func(row ui.Element) {
			row.Label(i18n.T("视图切换")).Gap(5).Padding(0.5, 0).AlignItems(ui.Stretch)
			quickTile := func(icon *ui.SVG, shortLabel, label, tip string, active, disabled bool, run func()) {
				tileID := allocID()
				tile := m.CheckItem(active).Basis(0).Grow(1).MinWidth(0).Height(46).Radius(9.5).
					Label(label).Tooltip(tip).Disabled(disabled)
				if !disabled {
					tile.Cursor(ui.CursorPointer)
				}
				icCol, txtCol := pal.Icon, pal.Text.Alpha(0.84)
				switch {
				case disabled:
					tile.Background(pal.tileBg).Border(1, pal.tileBorder).Opacity(0.42)
					icCol, txtCol = pal.Disabled, pal.Disabled
				case curHover.ItemActive(tile, tileID, disabled, false):
					if active {
						tile.Background(pal.tileActiveBg).Border(1, pal.Accent)
						icCol, txtCol = pal.tileActiveInk, pal.tileActiveInk
					} else {
						tile.Background(pal.tileHover).Border(1, pal.Accent.Alpha(0.36))
						icCol, txtCol = pal.Text, pal.Text
					}
				case active:
					tile.Background(pal.tileActiveBg).Border(1, pal.tileActiveRim)
					icCol, txtCol = pal.tileActiveInk, pal.tileActiveInk
				default:
					tile.Background(pal.tileBg).Border(1, pal.tileBorder)
				}
				tile.Children(func() {
					if active && !disabled {
						ui.Box(c).Absolute().Top(5).Right(5).Size(4.5, 4.5).Radius(2.5).Background(pal.tileDot).PassThrough()
					}
					ui.Column(c).Fill().Center().Gap(3).Children(func() {
						ui.Icon(c, icon).FontSize(15).TextColor(icCol)
						lbl := ui.Text(c, shortLabel).FontSize(11).TextColor(txtCol).SingleLine()
						if active && !disabled {
							lbl.FontWeight(600)
						} else {
							lbl.FontWeight(500)
						}
					})
				})
				if tile.Clicked() {
					run()
				}
			}

			quickTile(iconMaximize2, i18n.T("专注"), i18n.T("专注模式"), a.withKey(i18n.T("专注模式"), "focus"), a.focus, false, a.toggleFocus)
			quickTile(iconAlignJustify, i18n.T("目录"), i18n.T("目录"), a.withKey(i18n.T("目录"), "outline"), a.outlineOpen(), !canOutline, a.toggleOutline)

			sourceMode := i18n.T("Markdown 源码模式")
			sourceShort := i18n.T("源码")
			sourceOn := d != nil && d.source
			if sourceOn {
				sourceMode = i18n.T("返回富文本编辑")
				sourceShort = i18n.T("富文本")
			}
			quickTile(iconCode, sourceShort, sourceMode, a.withKey(sourceMode, "source"), sourceOn, !canSource, a.toggleSource)
			quickTile(iconMindMap, i18n.T("导图"), i18n.T("思维导图"), a.withKey(i18n.T("思维导图"), "mindmap"), !noDoc && d.mindMap != nil, !canMindMap, func() {
				a.toggleDocumentMap(d)
			})
		})

		divider()

		// 2. Inline Page Width segmented control (KeepOpen for live preview).
		ui.Column(c.Key("more-page-width")).Gap(4).Padding(0.5, 0, 1, 0).Children(func() {
			ui.Row(c).Padding(0, 4).Gap(6).AlignItems(ui.Center).Children(func() {
				lblCol := pal.sectionInk
				if !canWidth {
					lblCol = pal.Disabled
				}
				ui.Icon(c, iconUnfoldHorizontal).FontSize(12).TextColor(lblCol)
				ui.Text(c, i18n.T("页面宽度")).FontSize(11.5).FontWeight(500).TextColor(lblCol).Grow(1)
				if key := a.firstKey("full-width"); key != "" && canWidth {
					ui.Text(c, key).FontSize(10.5).TextColor(pal.Muted.Alpha(0.78)).NoWrap()
				}
			})
			m.Group(func(row ui.Element) {
				row.Label(i18n.T("页面宽度")).Height(28).Padding(2.5).Gap(2).Radius(8.5).
					Background(pal.trackBg).Border(1, pal.trackBorder).AlignItems(ui.Stretch)
				if !canWidth {
					row.Opacity(0.45)
				}
				for _, opt := range pageWidthChoices {
					val := opt.value
					lbl := i18n.T(opt.label)
					selected := a.prefs.Page == val
					segID := allocID()
					seg := m.RadioItem(selected).KeepOpen().Disabled(!canWidth).
						Basis(0).Grow(1).MinWidth(0).Radius(6.5).Center().Label(lbl)
					if canWidth {
						seg.Cursor(ui.CursorPointer)
					}
					if val == "full" {
						seg.Tooltip(a.withKey(i18n.T("全宽"), "full-width"))
					}
					segActive := curHover.ItemActive(seg, segID, !canWidth, false)
					txtCol := pal.Muted
					switch {
					case !canWidth:
						if selected {
							seg.Background(pal.segActiveBg)
							txtCol = pal.Disabled
						} else {
							txtCol = pal.Disabled
						}
					case selected:
						seg.Background(pal.segActiveBg).Border(1, pal.segActiveRim).Shadow(0, 1, 3, 0, pal.segActiveShadow)
						if segActive {
							seg.Border(1, pal.Accent.Alpha(0.65))
						}
						txtCol = pal.segActiveInk
					case segActive:
						seg.Background(pal.segHoverBg)
						txtCol = pal.Text
					}
					seg.Children(func() {
						txt := ui.Text(c, lbl).FontSize(12).TextColor(txtCol).SingleLine()
						if selected {
							txt.FontWeight(600)
						} else {
							txt.FontWeight(500)
						}
					})
					if seg.Clicked() {
						a.setPageWidth(val)
					}
				}
			})
		})

		// 3. Inline Page Zoom stepper control (KeepOpen for repeated taps).
		z := a.pageZoom()
		pct := pageZoomPercent(z)
		m.Group(func(row ui.Element) {
			row.Label(i18n.T("页面缩放")).Height(30).Padding(0, 2, 0, 4).Gap(8).AlignItems(ui.Center)
			lblCol, icCol := pal.Text, pal.Icon
			if !canZoom {
				lblCol, icCol = pal.Disabled, pal.Disabled
			}
			ui.Icon(c, iconZoomIn).FontSize(14).TextColor(icCol).Shrink(0)
			ui.Text(c, i18n.T("页面缩放")).FontSize(12.5).FontWeight(500).TextColor(lblCol).Grow(1).SingleLine()

			capsule := ui.Row(c.Key("more-zoom-capsule")).Height(28).Padding(2).Gap(1).Radius(7.5).
				Background(pal.trackBg).Border(1, pal.trackBorder).AlignItems(ui.Center).Shrink(0)
			if !canZoom {
				capsule.Opacity(0.45)
			}
			capsule.Children(func() {
				stepBtn := func(icon *ui.SVG, label, tip string, disabled bool, run func()) {
					btnID := allocID()
					btn := m.Item().KeepOpen().Disabled(disabled).Size(25, 22).Radius(5.5).Center().
						Label(label).Tooltip(tip)
					ic := pal.Icon
					switch {
					case disabled:
						ic = pal.Disabled
					case curHover.ItemActive(btn, btnID, disabled, false):
						btn.Background(pal.stepperBtnHover)
						ic = pal.Text
						btn.Cursor(ui.CursorPointer)
					default:
						btn.Cursor(ui.CursorPointer)
					}
					btn.Children(func() {
						ui.Icon(c, icon).FontSize(12.5).TextColor(ic)
					})
					if btn.Clicked() {
						run()
					}
				}

				stepBtn(iconMinus, i18n.T("缩小页面"), a.withKey(i18n.T("缩小页面"), "zoom-out"), !canZoom || z <= prefs.MinPageZoom, func() {
					a.stepPageZoom(-1)
				})

				modified := z != prefs.DefaultPageZoom
				resetDisabled := !canZoom || !modified
				resetID := allocID()
				reset := m.Item().KeepOpen().Disabled(resetDisabled).MinWidth(50).Height(22).PaddingX(6).Radius(5.5).Center().
					Label(i18n.T("重置为 100%")).Tooltip(a.withKey(i18n.T("重置为 100%"), "zoom-reset"))
				pctCol := pal.Text.Alpha(0.84)
				switch {
				case !canZoom:
					pctCol = pal.Disabled
				case modified && curHover.ItemActive(reset, resetID, resetDisabled, false):
					reset.Background(pal.Accent).Cursor(ui.CursorPointer)
					pctCol = pal.OnAccent
				case modified:
					reset.Background(pal.badgeBg).Cursor(ui.CursorPointer)
					pctCol = pal.badgeInk
				}
				reset.Children(func() {
					ui.Text(c, fmt.Sprintf("%d%%", pct)).FontSize(12).FontWeight(600).TextColor(pctCol).NoWrap()
				})
				if reset.Clicked() {
					a.resetPageZoom()
				}

				stepBtn(iconPlus, i18n.T("放大页面"), a.withKey(i18n.T("放大页面"), "zoom-in"), !canZoom || z >= prefs.MaxPageZoom, func() {
					a.stepPageZoom(1)
				})
			})
		})

		divider()

		// 4. Document & workspace actions.
		if mobileMenu {
			if sp != nil && !sp.IsExternal() {
				if homeRow, _ := actionRow(m.Item(), iconHome, i18n.T("空间书桌"), a.firstKey("space-home"), false, false); homeRow.Clicked() {
					a.openSpaceHome()
				}
			}
			if !noDoc && d.ed != nil && !isPDF && !isBook && !isMDZ && !isDB && !wb {
				roLabel := i18n.T("只读模式")
				if d.ed.ReadOnly {
					roLabel = i18n.T("恢复编辑")
				}
				roIcon := iconLock
				if d.ed.ReadOnly {
					roIcon = iconUnlock
				}
				if roRow, _ := actionRow(m.Item(), roIcon, roLabel, "", false, false); roRow.Clicked() {
					d.ed.SetReadOnly(!d.ed.ReadOnly)
				}
			}
		}
		if splitRow, _ := actionRow(m.Item(), iconColumns2, i18n.T("添加分屏"), a.firstKey("split-add"), d == nil, false); splitRow.Clicked() {
			a.addSplitPane()
		}
		if histRow, _ := actionRow(m.Item(), iconHistory, i18n.T("版本历史…"), a.firstKey("history"), noDoc || isPDF || isBook || isMDZ, false); histRow.Clicked() {
			a.openVersions()
		}

		withSubmenuPanel := func(parentRowID int, subPanel ui.Element, width float32, build func()) {
			curSubOpen = parentRowID
			savedPill, savedHover, savedLevel, savedNext := curPill, curHover, curLevel, nextID
			subPill := editor.NewGlassMenuPanel(subPanel, morePanelRadius)
			curPill = subPill
			curHover = editor.LocalGlassMenuHover(subPanel)
			curLevel = 1
			nextID = 0
			defer func() {
				curPill, curHover, curLevel, nextID = savedPill, savedHover, savedLevel, savedNext
			}()
			styleMorePanel(subPanel, width, t, pg, func(pt *ui.Painter, r ui.Rect) {
				subPill.Paint(pt, r, pal.Accent)
			})
			applyMoreSubmenuGap(subPanel)
			build()
			curSubHi = subPill.HasHighlight()
		}

		exportTrigger, exportRowID := actionRow(m.SubmenuItem(), iconUpload, i18n.T("导出"), "", noDoc || isPDF || isBook || isMDZ, true)
		m.Submenu(exportTrigger, func(subPanel ui.Element) {
			withSubmenuPanel(exportRowID, subPanel, 0, func() {
				switch {
				case wb:
					if r, _ := actionRow(m.Item(), iconImage, i18n.T("导出 PNG 图片"), "", noDoc, false); r.Clicked() {
						a.exportWhiteboardPNG(d)
					}
					if r, _ := actionRow(m.Item(), iconCopy, i18n.T("复制为 PNG 图片"), "", noDoc, false); r.Clicked() {
						a.copyWhiteboardPNG(d)
					}
					divider()
					if r, _ := actionRow(m.Item(), iconWhiteboard, i18n.T("导出 SVG 文件"), "", noDoc, false); r.Clicked() {
						a.exportWhiteboardSVG(d)
					}
					if r, _ := actionRow(m.Item(), iconFilePDF, i18n.T("导出 PDF"), a.firstKey("export-pdf"), noDoc, false); r.Clicked() {
						a.exportPDF()
					}
				case isDB:
					if r, _ := actionRow(m.Item(), iconDatabase, i18n.T("导出 CSV 文件"), "", noDoc, false); r.Clicked() {
						_, _ = a.exportDatabaseCSV(d)
					}
				default:
					mdDisabled := noDoc || isPDF || isBook || isMDZ || isDB
					if r, _ := actionRow(m.Item(), iconFilePDF, i18n.T("导出 PDF"), a.firstKey("export-pdf"), mdDisabled, false); r.Clicked() {
						a.exportPDF()
					}
					if r, _ := actionRow(m.Item(), iconFileType, i18n.T("导出 Word (.docx)"), "", mdDisabled, false); r.Clicked() {
						a.exportDOCX()
					}
					divider()
					if r, _ := actionRow(m.Item(), iconImage, i18n.T("导出长图片…"), "", mdDisabled, false); r.Clicked() {
						a.openLongImageExport()
					}
					if r, _ := actionRow(m.Item(), iconCopy, i18n.T("复制为长图片"), "", mdDisabled, false); r.Clicked() {
						a.copyLongImage()
					}
					divider()
					if r, _ := actionRow(m.Item(), iconFileCode, i18n.T("导出 HTML 网页"), "", mdDisabled, false); r.Clicked() {
						a.exportHTML()
					}
					if r, _ := actionRow(m.Item(), iconFile, i18n.T("导出 Markdown 文件"), "", mdDisabled, false); r.Clicked() {
						a.exportMarkdown()
					}
					if r, _ := actionRow(m.Item(), iconFileArchive, i18n.T("导出 MDZip (.mdz)"), "", mdDisabled, false); r.Clicked() {
						a.exportMDZ()
					}
				}
			})
		})

		importTrigger, importRowID := actionRow(m.SubmenuItem(), iconDownload, i18n.T("导入数据"), "", sp == nil || sp.IsExternal(), true)
		m.Submenu(importTrigger, func(subPanel ui.Element) {
			withSubmenuPanel(importRowID, subPanel, 0, func() {
				if r, _ := actionRow(m.Item(), iconLink, i18n.T("从网页链接导入…"), "", false, false); r.Clicked() {
					a.openWebClipModal(a.currentDir(), "")
				}
				divider()
				if r, _ := actionRow(m.Item(), iconFolder, i18n.T("导入文件夹…"), "", false, false); r.Clicked() {
					a.pickAndImportFolder()
				}
				if r, _ := actionRow(m.Item(), iconFolderOpen, i18n.T("打开文件夹作为空间…"), "", false, false); r.Clicked() {
					a.openFolderAsSpace()
				}
				divider()
				if r, _ := actionRow(m.Item(), iconDatabase, i18n.T("从 CSV 导入数据库…"), "", false, false); r.Clicked() {
					a.pickAndImportCSV(nil)
				}
				if isDB {
					if r, _ := actionRow(m.Item(), iconDatabase, i18n.T("向当前数据库导入 CSV…"), "", false, false); r.Clicked() {
						a.pickAndImportCSV(d)
					}
				}
				divider()
				if r, _ := actionRow(m.Item(), iconFileArchive, i18n.T("从 Notion 导出导入 (ZIP)…"), "", false, false); r.Clicked() {
					a.pickAndImportNotionZIP()
				}
				if r, _ := actionRow(m.Item(), iconFolder, i18n.T("从 Notion 导出导入 (文件夹)…"), "", false, false); r.Clicked() {
					a.pickAndImportNotionFolder()
				}
			})
		})

		if printRow, _ := actionRow(m.Item(), iconPrinter, i18n.T("打印…"), "", noDoc || isBook || isMDZ || isDB, false); printRow.Clicked() {
			a.printDoc()
		}
		if revealRow, _ := actionRow(m.Item(), iconFolderOpen, i18n.RevealDocumentInFileManager(), "", noDoc, false); revealRow.Clicked() {
			a.revealIn(d.space, d.rel)
		}

		divider()

		// 5. App-wide destinations.
		if libRow, _ := actionRow(m.Item(), iconSpaces, i18n.T("资料库"), a.firstKey("library"), false, false); libRow.Clicked() {
			a.toggleLibrary()
		}
		if setRow, _ := actionRow(m.Item(), iconSettings, i18n.T("设置…"), a.firstKey("settings"), false, false); setRow.Clicked() {
			a.openSettings(tabGeneral)
		}
	})
	if subState != nil && (subState.openRow != curSubOpen || subState.subHi != curSubHi) {
		subState.openRow = curSubOpen
		subState.subHi = curSubHi
		c.AnimationFrame()
	}
}
