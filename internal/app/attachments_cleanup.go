package app

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/templates"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/wiki"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type cachedImageRefCount struct {
	gen    uint64
	revSum uint64
	count  int
}

type unusedAttachment struct {
	rel      string
	full     string
	size     int64
	selected bool
}

type attachmentCleanupModal struct {
	open    bool
	spaceID string
	items   []unusedAttachment
	scroll  ui.ScrollState
}

func (a *App) spaceEditorRevSum(sp *space.Space) uint64 {
	var sum uint64
	for _, d := range a.residentDocuments() {
		if d.space != sp || d.loadErr != nil {
			continue
		}
		if d.ed != nil {
			sum += d.ed.Revision()
		}
		if d.source {
			sum += d.sourceVersion
		}
	}
	return sum
}

func (a *App) cachedLocalImageRefCount(sp *space.Space, targetEval string) int {
	if sp == nil || sp.IsExternal() {
		return 0
	}
	key := sp.ID + "\x00" + targetEval
	revSum := a.spaceEditorRevSum(sp)
	if a.imgRefCache != nil {
		if c, ok := a.imgRefCache[key]; ok && c.gen == a.imgRefGen && c.revSum == revSum {
			return c.count
		}
	}
	refs := a.collectSpaceAttachmentRefs(sp, false)
	count := refs[targetEval]
	if a.imgRefCache == nil {
		a.imgRefCache = make(map[string]cachedImageRefCount)
	}
	// Cache every resolved key from this scan under the current generation & revSum
	// so opening/hovering other images in the same frame costs O(1).
	for k, n := range refs {
		a.imgRefCache[sp.ID+"\x00"+k] = cachedImageRefCount{gen: a.imgRefGen, revSum: revSum, count: n}
	}
	a.imgRefCache[key] = cachedImageRefCount{gen: a.imgRefGen, revSum: revSum, count: count}
	return count
}

// collectSpaceAttachmentRefs counts local space-relative asset references across
// every resident document (plus optional undo/redo stacks), every markdown/arcmd
// /database file on disk, and space templates. Keys are canonicalPath(full).
func (a *App) collectSpaceAttachmentRefs(sp *space.Space, includeUndo bool) map[string]int {
	return a.collectSpaceAttachmentRefsExcept(sp, includeUndo, "")
}

func (a *App) collectSpaceAttachmentRefsExcept(sp *space.Space, includeUndo bool, excludeRel string) map[string]int {
	counts := map[string]int{}
	if sp == nil || sp.IsExternal() {
		return counts
	}

	addRef := func(docRel, raw string) {
		u := strings.TrimSpace(raw)
		if u == "" || isRemoteImageURL(u) || strings.HasPrefix(strings.ToLower(u), "data:") {
			return
		}
		if target, _, isSection := wiki.ParseSectionRef(u); isSection {
			u = target
			if u == "" {
				return
			}
		}
		if full, err := resolveSpaceImage(sp, docRel, u); err == nil {
			counts[canonicalPath(full)]++
		}
	}

	checkModelDoc := func(rel string, doc *model.Document) {
		if doc == nil {
			return
		}
		addRef(rel, doc.Cover)
		var walk func([]*model.Block)
		walk = func(blocks []*model.Block) {
			for _, b := range blocks {
				if b.Kind == "image" {
					addRef(rel, b.URL)
				}
				for _, r := range b.Runs {
					if r.Image.URL != "" {
						addRef(rel, r.Image.URL)
					}
					if r.Style.Link != "" {
						addRef(rel, r.Style.Link)
					}
				}
				walk(b.Children)
			}
		}
		walk(doc.Blocks)
	}

	checkFrontmatter := func(rel string, text string) {
		fm, _, hasFM, _ := database.SplitFrontmatter(text)
		if !hasFM || fm == nil {
			return
		}
		for _, k := range []string{"cover", "Cover", "image", "files", "attachments"} {
			if fv, ok := fm.Get(k); ok {
				if fv.Kind == database.FMList {
					for _, item := range fv.List {
						addRef(rel, item)
					}
				} else if fv.Scalar != "" {
					addRef(rel, fv.Scalar)
				}
			}
		}
		// Scan raw YAML lines for any relative image/asset paths in custom keys.
		for _, line := range strings.Split(fm.Format(), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if strings.HasPrefix(trimmed, "- ") {
				val := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
				val = strings.Trim(val, `"'`)
				if isImage(val) || strings.Contains(val, "/") {
					addRef(rel, val)
				}
				continue
			}
			if _, after, ok := strings.Cut(trimmed, ":"); ok {
				val := strings.TrimSpace(after)
				val = strings.Trim(val, `"'`)
				if val != "" && (isImage(val) || strings.Contains(val, "/")) {
					addRef(rel, val)
				}
			}
		}
	}

	checkMarkdownText := func(rel, text string) {
		checkFrontmatter(rel, text)
		if doc, err := imageDocument(rel, text); err == nil {
			checkModelDoc(rel, doc)
		}
	}

	resident := map[string]bool{}
	for _, d := range a.residentDocuments() {
		if d.space != sp || d.loadErr != nil || (excludeRel != "" && d.rel == excludeRel) {
			continue
		}
		resident[d.rel] = true
		if d.source && d.sourceHasPendingEdits() {
			checkMarkdownText(d.rel, d.sourceEffectiveText())
			continue
		}
		if d.diskText != "" && vault.IsMarkdown(d.rel) {
			checkFrontmatter(d.rel, d.diskText)
		}
		if d.ed != nil {
			checkModelDoc(d.rel, d.ed.Doc)
			if includeUndo {
				curSet := map[string]bool{}
				d.ed.Doc.MapImages(func(u string) string {
					if u != "" {
						curSet[u] = true
					}
					return u
				})
				for _, u := range d.ed.ImageURLs() {
					if !curSet[u] {
						addRef(d.rel, u)
					}
				}
			}
		}
		if d.isDatabase() {
			db := d.dbView.Store.Database()
			if db != nil {
				addRef(d.rel, db.Cover)
			}
			for _, rec := range d.dbView.Store.Records() {
				addRef(d.rel, rec.Cover)
				for _, val := range rec.Props {
					for _, f := range val.List {
						addRef(d.rel, f)
					}
					if val.Text != "" {
						addRef(d.rel, val.Text)
					}
				}
			}
		}
	}

	docs, err := vault.List(sp.Root)
	if err == nil {
		for _, entry := range docs {
			if (excludeRel != "" && entry.Path == excludeRel) || resident[entry.Path] || vault.IsWhiteboard(entry.Path) || vault.IsPDF(entry.Path) || vault.IsBook(entry.Path) || vault.IsMDZ(entry.Path) {
				continue
			}
			if vault.IsDatabase(entry.Path) {
				text, rerr := vault.Read(sp.Root, entry.Path)
				if rerr != nil {
					continue
				}
				if db, derr := database.DecodeDatabaseMarkdown(text); derr == nil && db != nil {
					addRef(entry.Path, db.Cover)
				}
				continue
			}
			text, rerr := vault.Read(sp.Root, entry.Path)
			if rerr != nil {
				continue
			}
			checkMarkdownText(entry.Path, text)
		}
	}

	if tpls, terr := templates.List(sp.Root); terr == nil {
		for _, tpl := range tpls {
			if excludeRel != "" && tpl.Path == excludeRel {
				continue
			}
			text, rerr := vault.Read(sp.Root, tpl.Path)
			if rerr != nil {
				continue
			}
			checkMarkdownText(tpl.Path, text)
		}
	}

	return counts
}

// canSafelyMutateSpaceImage reports whether src resolves to a regular file strictly
// inside d.space.Root and is referenced at most once in the entire space.
func (a *App) canSafelyMutateSpaceImage(d *document, src string) (full, relSlash string, ok bool) {
	if d == nil || d.space == nil || d.space.IsExternal() || src == "" || isRemoteImageURL(src) || strings.HasPrefix(strings.ToLower(strings.TrimSpace(src)), "data:") {
		return "", "", false
	}
	if _, _, isSection := wiki.ParseSectionRef(src); isSection {
		return "", "", false
	}
	resolved, err := resolveSpaceImage(d.space, d.rel, src)
	if err != nil || resolved == "" {
		return "", "", false
	}
	rootEval := canonicalPath(d.space.Root)
	targetEval := canonicalPath(resolved)
	relToRoot, relErr := filepath.Rel(rootEval, targetEval)
	if relErr != nil || !filepath.IsLocal(relToRoot) || relToRoot == "." {
		return "", "", false
	}
	if info, stErr := os.Lstat(resolved); stErr != nil || !info.Mode().IsRegular() {
		return "", "", false
	}
	if a.cachedLocalImageRefCount(d.space, targetEval) > 1 {
		return "", "", false
	}
	return resolved, filepath.ToSlash(relToRoot), true
}

func isSVGPathOrName(p string) bool {
	return strings.EqualFold(filepath.Ext(strings.TrimSpace(p)), ".svg")
}

func isAttachmentCandidatePath(sp *space.Space, relSlash string) bool {
	if sp == nil || sp.IsExternal() || relSlash == "" {
		return false
	}
	if vault.IsDocument(relSlash) {
		return false
	}
	aname := attachmentAssetsName(sp)
	parts := strings.Split(relSlash, "/")
	for _, seg := range parts[:max(0, len(parts)-1)] {
		if strings.HasPrefix(seg, ".") || seg == "node_modules" {
			return false
		}
		if vault.IsAssetsDirNameWith(seg, aname) {
			return true
		}
	}
	folder := attachmentFolder(sp)
	if folder == "" {
		return false
	}
	if folder == "." {
		return isImage(relSlash) || isSVGPathOrName(relSlash)
	}
	return relSlash == folder || strings.HasPrefix(relSlash, folder+"/")
}

func (a *App) scanUnusedAttachments(sp *space.Space) []unusedAttachment {
	if sp == nil || sp.IsExternal() || sp.Root == "" {
		return nil
	}
	used := a.collectSpaceAttachmentRefs(sp, true)
	rootEval := canonicalPath(sp.Root)
	var unused []unusedAttachment
	_ = filepath.WalkDir(sp.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != sp.Root && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}
		rel, relErr := filepath.Rel(sp.Root, p)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if !isAttachmentCandidatePath(sp, relSlash) {
			return nil
		}
		info, stErr := d.Info()
		if stErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		targetEval := canonicalPath(p)
		if relEval, err := filepath.Rel(rootEval, targetEval); err != nil || !filepath.IsLocal(relEval) {
			return nil
		}
		if used[targetEval] > 0 {
			return nil
		}
		unused = append(unused, unusedAttachment{
			rel:      relSlash,
			full:     p,
			size:     info.Size(),
			selected: true,
		})
		return nil
	})
	sort.Slice(unused, func(i, j int) bool { return unused[i].rel < unused[j].rel })
	return unused
}

func (a *App) openAttachmentCleanup(sp *space.Space) {
	if sp == nil || sp.IsExternal() {
		a.notify("外部空间不支持清理未引用附件。")
		return
	}
	items := a.scanUnusedAttachments(sp)
	if len(items) == 0 {
		a.notify("空间「%s」没有未引用的附件。", sp.Name)
		return
	}
	a.cleanupModal = attachmentCleanupModal{
		open:    true,
		spaceID: sp.ID,
		items:   items,
	}
}

func formatAttachmentBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
	}
}

func addCleanableAttachmentAncestors(sp *space.Space, fileRel string, out map[string]bool) {
	if sp == nil || sp.IsExternal() {
		return
	}
	aname := attachmentAssetsName(sp)
	folder := attachmentFolder(sp)
	cur := filepath.ToSlash(fileRel)
	for {
		i := strings.LastIndexByte(cur, '/')
		if i <= 0 {
			break
		}
		cur = cur[:i]
		if cur == "." || cur == ".." {
			break
		}
		cleanable := false
		for _, seg := range strings.Split(cur, "/") {
			if vault.IsAssetsDirNameWith(seg, aname) {
				cleanable = true
				break
			}
		}
		if !cleanable && folder != "" && folder != "." && strings.HasPrefix(cur, folder+"/") {
			cleanable = true
		}
		if !cleanable {
			break
		}
		out[cur] = true
	}
}

func (a *App) runAttachmentCleanup() {
	m := &a.cleanupModal
	sp := a.state.Get(m.spaceID)
	if sp == nil {
		m.open = false
		return
	}
	var trashed int
	var freed int64
	var failed int
	dirCandidates := map[string]bool{}
	for _, it := range m.items {
		if !it.selected {
			continue
		}
		kept, ok := a.keepDeleted(sp.ID, sp.Name, sp.Root, it.rel)
		if err := a.trashItem(it.full); err != nil {
			if ok {
				a.bin.Forget(kept)
			}
			failed++
			continue
		}
		trashed++
		freed += it.size
		addCleanableAttachmentAncestors(sp, it.rel, dirCandidates)
	}
	if len(dirCandidates) > 0 {
		dirs := make([]string, 0, len(dirCandidates))
		for d := range dirCandidates {
			dirs = append(dirs, d)
		}
		sort.Slice(dirs, func(i, j int) bool {
			di, dj := strings.Count(dirs[i], "/"), strings.Count(dirs[j], "/")
			if di != dj {
				return di > dj
			}
			return len(dirs[i]) > len(dirs[j])
		})
		for _, d := range dirs {
			if full, rErr := vault.Resolve(sp.Root, d); rErr == nil {
				if entries, rdErr := os.ReadDir(full); rdErr == nil && len(entries) == 0 {
					_ = os.Remove(full)
				}
			}
		}
	}
	m.open = false
	a.invalidateResolvedImages()
	a.refreshTree()
	switch {
	case trashed > 0 && failed > 0:
		a.notify("已清理 %d 个未引用附件（释放 %s），另有 %d 个失败。", trashed, formatAttachmentBytes(freed), failed)
	case trashed > 0:
		a.notify("已清理 %d 个未引用附件（释放 %s），可在「最近删除」中恢复。", trashed, formatAttachmentBytes(freed))
	case failed > 0:
		a.notify("清理未引用附件失败，请检查文件权限。")
	}
}

func (a *App) attachmentCleanupView(c *ui.Context) {
	m := &a.cleanupModal
	if !m.open {
		return
	}
	sp := a.state.Get(m.spaceID)
	if sp == nil {
		m.open = false
		return
	}
	a.spaceModal(c, "attachment-cleanup", &m.open, func(t *ui.Theme) {
		ui.Column(c).Width(modalBodyWidth(c, 520)).Gap(12).Children(func() {
			var totalSize, selectedSize int64
			var selectedCount int
			for _, it := range m.items {
				totalSize += it.size
				if it.selected {
					selectedCount++
					selectedSize += it.size
				}
			}
			allSelected := len(m.items) > 0 && selectedCount == len(m.items)

			ui.Text(c, i18n.T("清理未引用附件")).FontSize(16).FontWeight(600).TextColor(t.Text)
			ui.Text(c, fmt.Sprintf(i18n.T("共发现 %d 个未引用附件，合计 %s；清理后将移入「最近删除」和系统废纸篓，30 天内可恢复。"),
				len(m.items), formatAttachmentBytes(totalSize))).FontSize(13).TextColor(t.TextMuted)

			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				toggleAll := allSelected
				if ui.Checkbox(c.Key("cleanup-select-all"), &toggleAll, i18n.T("全选")).Clicked() {
					for i := range m.items {
						m.items[i].selected = toggleAll
					}
				}
				ui.Box(c).Grow(1)
				ui.Text(c, fmt.Sprintf(i18n.T("已选 %d / %d 项（%s）"), selectedCount, len(m.items), formatAttachmentBytes(selectedSize))).
					FontSize(12).TextColor(t.TextMuted)
			})

			ui.Scroll(c.Key("cleanup-list")).MaxHeight(300).TrackScroll(&m.scroll).Children(func() {
				ui.Column(c).Gap(4).Children(func() {
					for i := range m.items {
						it := &m.items[i]
						ui.Row(c.Key("cleanup-row-"+it.rel)).Height(32).Padding(0, 6).Radius(8).
							AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Checkbox(c.Key("cleanup-cb-"+it.rel), &it.selected, it.rel).Grow(1).MinWidth(0)
							ui.Text(c, formatAttachmentBytes(it.size)).FontSize(12).TextColor(t.TextMuted).NoWrap().Shrink(0)
							btn := ui.ButtonBase(c.Key("cleanup-reveal-"+it.rel)).Size(26, 26).Radius(6).Center().
								Cursor(ui.CursorPointer).Label(i18n.T("在文件夹中显示")).Tooltip(i18n.T("在文件夹中显示"))
							if btn.Hovered() {
								btn.Background(hoverFill(t))
							}
							btn.Children(func() {
								ui.Icon(c, iconFolderOpen).FontSize(14).TextColor(t.TextMuted)
							})
							if btn.Clicked() {
								if a.revealFile != nil {
									a.revealFile(it.full)
								} else {
									mygo.Shell.ShowItemInFolder(it.full)
								}
							}
						})
					}
				})
			})

			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Grow(1)
				if a.button(c, "cleanup-cancel", i18n.T("取消"), sbtnSecondary, false).Clicked() {
					m.open = false
				}
				label := fmt.Sprintf(i18n.T("移至废纸篓 (%d)"), selectedCount)
				if a.button(c, "cleanup-confirm", label, sbtnDanger, selectedCount == 0).Clicked() {
					a.runAttachmentCleanup()
				}
			})
		})
	})
}
