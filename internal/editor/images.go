package editor

import (
	"fmt"
	stdcolor "image/color"
	"math"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
)

// ImageProblem distinguishes recovery actions from an opaque decode failure.
type ImageProblem uint8

const (
	ImageInvalid ImageProblem = iota
	ImageMissing
	ImageUnsupported
	ImageUnreadable
	ImageRemote
)

const maxSVGDimension = 16384

func validSVGDimensions(w, h float32) (float32, float32, bool) {
	if !(w > 0 && h > 0) || math.IsNaN(float64(w)) || math.IsNaN(float64(h)) || math.IsInf(float64(w), 0) || math.IsInf(float64(h), 0) {
		return 0, 0, false
	}
	if w > maxSVGDimension || h > maxSVGDimension {
		scale := float64(maxSVGDimension) / max(float64(w), float64(h))
		w = max(1, float32(float64(w)*scale))
		h = max(1, float32(float64(h)*scale))
	}
	return w, h, true
}

// SVGImageResource validates svg's dimensions and pre-builds stable light and
// dark SVG handles so per-frame painting hits MyGo's pointer-keyed SVG cache.
func SVGImageResource(svg *ui.SVG, local bool) ImageResource {
	if svg == nil {
		return ImageResource{Problem: ImageUnsupported, Local: local}
	}
	sw, sh := svg.Size()
	vw, vh, ok := validSVGDimensions(sw, sh)
	if !ok {
		return ImageResource{Problem: ImageUnsupported, Local: local}
	}
	return ImageResource{
		SVG:     svg.WithDark(false),
		SVGDark: svg.WithDark(true),
		Width:   int(math.Ceil(float64(vw))),
		Height:  int(math.Ceil(float64(vh))),
		Local:   local,
	}
}

// RasterizeSVGResource validates svg and pre-rasterizes light (and optionally
// dark) GPU-ready bitmaps off the UI thread so smooth scrolling does not
// re-rasterize complex vector scenes on every fractional scroll frame.
func RasterizeSVGResource(svg *ui.SVG, local, adaptive bool) ImageResource {
	res := SVGImageResource(svg, local)
	if res.Problem != ImageInvalid || res.SVG == nil {
		return res
	}
	vw, vh, ok := validSVGDimensions(res.SVG.Size())
	if !ok {
		return res
	}
	const maxRasterSide = 1600
	pw := max(1, int(math.Round(float64(vw)*2)))
	ph := max(1, int(math.Round(float64(vh)*2)))
	if pw > maxRasterSide || ph > maxRasterSide {
		scale := float64(maxRasterSide) / float64(max(pw, ph))
		pw = max(1, int(math.Round(float64(pw)*scale)))
		ph = max(1, int(math.Round(float64(ph)*scale)))
	}
	if rgba := res.SVG.Image(pw, ph, stdcolor.NRGBA{R: 0x1F, G: 0x20, B: 0x23, A: 0xFF}); rgba != nil {
		res.Bitmap = ui.NewBitmap(rgba)
	}
	if adaptive && res.SVGDark != nil {
		if rgba := res.SVGDark.Image(pw, ph, stdcolor.NRGBA{R: 0xE3, G: 0xE4, B: 0xE7, A: 0xFF}); rgba != nil {
			res.BitmapDark = ui.NewBitmap(rgba)
		}
	}
	return res
}

// snapSVGRect rounds fractional DIP coordinates and dimensions so smooth
// scrolling does not flip SVG target pixel heights by 1px and miss MyGo's cache.
func snapSVGRect(r ui.Rect) ui.Rect {
	return ui.Rect{
		X: float32(math.Round(float64(r.X))),
		Y: float32(math.Round(float64(r.Y))),
		W: max(1, float32(math.Round(float64(r.W)))),
		H: max(1, float32(math.Round(float64(r.H)))),
	}
}

// ImageResource is a decoded picture, a picture whose header dimensions are
// already known while its pixels decode in the background, or the reason it
// could not be loaded. Local means the host can reveal its file or the nearest
// existing folder.
type ImageResource struct {
	Bitmap        *ui.Bitmap
	BitmapDark    *ui.Bitmap
	SVG           *ui.SVG
	SVGDark       *ui.SVG
	Width, Height int
	Loading       bool
	Deferred      bool
	LoadedAt      time.Time
	Problem       ImageProblem
	Local         bool
	// Frames and Delays animate a GIF: Bitmap is its first frame, which
	// prints, and shows when the system reduces motion.
	Frames []*ui.Bitmap
	Delays []time.Duration
}

// HasValidSVG reports whether r holds an SVG with finite, positive dimensions.
func (r ImageResource) HasValidSVG() bool {
	if r.SVG == nil {
		return false
	}
	_, _, ok := validSVGDimensions(r.SVG.Size())
	return ok
}

// SVGFor returns the cached light or dark SVG handle without allocating per frame.
func (r ImageResource) SVGFor(dark bool) *ui.SVG {
	if !r.HasValidSVG() {
		return nil
	}
	if dark && r.SVGDark != nil {
		return r.SVGDark
	}
	return r.SVG
}

// BitmapFor returns the dark-theme bitmap when available, falling back to Bitmap.
func (r ImageResource) BitmapFor(dark bool) *ui.Bitmap {
	if dark && r.BitmapDark != nil {
		return r.BitmapDark
	}
	return r.Bitmap
}

// HasVisual reports whether the resource has a decoded raster bitmap or vector SVG.
func (r ImageResource) HasVisual() bool {
	if r.Bitmap != nil {
		w, h := r.Bitmap.Size()
		if w > 0 && h > 0 {
			return true
		}
	}
	return r.HasValidSVG()
}

// IntrinsicSize returns the picture's natural DIP width and height, preferring
// explicit source dimensions or SVG metrics and falling back to Bitmap pixels.
func (r ImageResource) IntrinsicSize() (float32, float32) {
	if r.SVG != nil {
		if vw, vh, ok := validSVGDimensions(r.SVG.Size()); ok {
			return vw, vh
		}
		return 0, 0
	}
	if r.Width > 0 && r.Height > 0 {
		if vw, vh, ok := validSVGDimensions(float32(r.Width), float32(r.Height)); ok {
			return vw, vh
		}
	}
	if r.Bitmap != nil {
		w, h := r.Bitmap.Size()
		if w > 0 && h > 0 {
			return float32(w), float32(h)
		}
	}
	return 0, 0
}

func runsReferenceImage(runs []document.Run, src string) bool {
	for _, r := range runs {
		if r.IsImage() && (src == "" || r.Image.URL == src) {
			return true
		}
	}
	return false
}

// InvalidateImage drops a cached image entry (such as a placeholder whose
// background decode just finished) so the next frame picks up the new resource.
func (e *Editor) InvalidateImage(src string) {
	if e.images != nil {
		delete(e.images, src)
	}
	for id, cached := range e.cache {
		if runsReferenceImage(cached.runs, src) {
			delete(e.cache, id)
			delete(e.heightHints, id)
		}
	}
	e.ready = false
}

// EvictBitmaps drops decoded raster bitmaps while preserving scroll, caret,
// undo history, and embedded PDF/book viewer state (such as for backgrounded
// pinned documents).
func (e *Editor) EvictBitmaps() {
	if e == nil {
		return
	}
	if len(e.images) > 0 {
		clear(e.images)
	}
	for id, cached := range e.cache {
		if runsReferenceImage(cached.runs, "") {
			delete(e.cache, id)
		}
	}
	for i := range e.rows {
		if f := e.rows[i].picture; f != nil && (f.resource.Bitmap != nil || f.resource.BitmapDark != nil || len(f.resource.Frames) > 0) {
			f.resource.Bitmap = nil
			f.resource.BitmapDark = nil
			f.resource.Frames = nil
			f.resource.Delays = nil
			f.resource.Deferred = true
		}
		if l := e.rows[i].layout; l != nil {
			for j := range l.objects {
				if obj := &l.objects[j]; obj.hasImage && (obj.imageRes.Bitmap != nil || obj.imageRes.BitmapDark != nil || len(obj.imageRes.Frames) > 0) {
					obj.imageRes.Bitmap = nil
					obj.imageRes.BitmapDark = nil
					obj.imageRes.Frames = nil
					obj.imageRes.Delays = nil
					obj.imageRes.Deferred = true
				}
			}
		}
	}
	e.header.coverImage = nil
	e.header.coverRes = ImageResource{}
	for _, v := range e.pdfs {
		if v != nil {
			v.ClearBitmaps()
		}
	}
	for _, v := range e.books {
		if v != nil {
			v.ClearBitmaps()
		}
	}
	for _, section := range e.noteSections {
		if section.editor != nil {
			section.editor.EvictBitmaps()
		}
	}
	e.ready = false
}

// ClearImages releases all cached decoded image and embedded PDF bitmaps owned by this editor.
func (e *Editor) ClearImages() {
	if e == nil {
		return
	}
	if e.images != nil {
		clear(e.images)
		e.images = nil
	}
	for id, cached := range e.cache {
		if runsReferenceImage(cached.runs, "") {
			delete(e.cache, id)
			delete(e.heightHints, id)
		}
	}
	for _, v := range e.pdfs {
		if v != nil {
			v.ClearBitmaps()
		}
	}
	clear(e.pdfs)
	e.pdfs = nil
	for _, v := range e.books {
		if v != nil {
			v.ClearBitmaps()
		}
	}
	clear(e.books)
	e.books = nil
	for _, section := range e.noteSections {
		if section.editor != nil {
			section.editor.ClearImages()
		}
	}
	clear(e.noteSections)
}

type imageEnterState struct {
	id      string
	start   time.Time
	pending bool
}

// FocusInsertedImage focuses a freshly inserted picture's caption line (with
// its default filename alt selected so typing immediately writes a caption)
// and triggers its Polaroid-to-page spring expansion.
func (e *Editor) FocusInsertedImage(id string) {
	e.sync()
	leaf, ok := e.Engine.LeafByID(id)
	if !ok {
		e.RequestFocus = true
		return
	}
	e.SetSelection(leaf.Start, leaf.End)
	e.imageCaptionID = id
	e.imageEnter = imageEnterState{id: id, pending: true}
	e.ready = false
	e.RequestFocus = true
	e.reveal = true
}

func (e *Editor) captionVisible(b *document.Block) bool {
	if e.printing || b == nil || isAtomicVisualBlock(b) {
		return false
	}
	if e.imageCaptionID == b.ID {
		return true
	}
	return e.captionedImages[b.ID] && strings.TrimSpace(b.Text()) != ""
}

// frameAt is the frame of an animated picture at now, and how long until
// the next; a still picture is its bitmap, for ever.
func (r ImageResource) frameAt(now time.Time) (*ui.Bitmap, time.Duration) {
	if len(r.Frames) < 2 || len(r.Delays) != len(r.Frames) {
		return r.Bitmap, 0
	}
	var total time.Duration
	for _, d := range r.Delays {
		total += d
	}
	if total <= 0 {
		return r.Bitmap, 0
	}
	at := time.Duration(now.UnixNano()) % total
	if at < 0 {
		at += total
	}
	for i, d := range r.Delays {
		if at < d {
			return r.Frames[i], d - at
		}
		at -= d
	}
	return r.Frames[0], r.Delays[0]
}

// imageFigure owns the geometry shared by drawing, hit targets and printing.
// Like Textus, figures are centered at their natural size, constrained only by
// the column; failed pictures become a compact, actionable dashed card.
type imageFigure struct {
	resource           ImageResource
	bounds             ui.Rect
	contentH           float32
	compact            bool
	expandable         bool
	name               string
	title, alt, reason *ui.TextLayout
	altY, reasonY      float32
	actions            []imageAction
}

type imageAction struct {
	key, label string
	bounds     ui.Rect
}

type imageViewer struct {
	open, actual bool
	zoom         float32
	pan          ui.Point
	shownScale   float32
	shownPan     ui.Point
	zoomAtTime   time.Time
	openedAt     time.Time
	origin       ui.Rect
	name         string
	bitmap       *ui.Bitmap
	bitmapDark   *ui.Bitmap
	frames       []*ui.Bitmap
	delays       []time.Duration
	width        int
	height       int
	svg          *ui.SVG
	svgDark      *ui.SVG
	scroll       ui.ScrollState
}

func (v *imageViewer) hasVisual() bool {
	if v.bitmap != nil {
		w, h := v.bitmap.Size()
		if w > 0 && h > 0 {
			return true
		}
	}
	if v.svg != nil {
		_, _, ok := validSVGDimensions(v.svg.Size())
		return ok
	}
	return false
}

func (v *imageViewer) svgFor(dark bool) *ui.SVG {
	if dark && v.svgDark != nil {
		return v.svgDark
	}
	return v.svg
}

func (v *imageViewer) bitmapFor(dark bool) *ui.Bitmap {
	if dark && v.bitmapDark != nil {
		return v.bitmapDark
	}
	return v.bitmap
}

func (v *imageViewer) intrinsicSize() (float32, float32) {
	if v.bitmap != nil {
		if v.width > 0 && v.height > 0 {
			return float32(v.width), float32(v.height)
		}
		w, h := v.bitmap.Size()
		return float32(w), float32(h)
	}
	if v.svg != nil {
		if vw, vh, ok := validSVGDimensions(v.svg.Size()); ok {
			return vw, vh
		}
	}
	return 0, 0
}

// ReplaceImage preserves the current composition and makes the replacement a
// separate undo step. Invalidating both URLs also clears a cached load failure.
func (e *Editor) ReplaceImage(id, expected, next string) bool {
	e.UnmarkText()
	if !e.Engine.ReplaceImage(id, expected, next) {
		return false
	}
	delete(e.images, expected)
	delete(e.images, next)
	e.ready = false
	e.sync()
	return true
}

// ReplaceImageURLs replaces every image block URL present in replacements in a
// single undoable edit, returning the number of blocks updated.
func (e *Editor) ReplaceImageURLs(replacements map[string]string) int {
	if e.ReadOnly || len(replacements) == 0 {
		return 0
	}
	e.UnmarkText()
	changed := 0
	e.Engine.Edit(func() {
		for _, leaf := range e.Doc.Leaves() {
			if leaf.Block.Kind == "image" {
				next, ok := replacements[leaf.Block.URL]
				if ok && next != "" && next != leaf.Block.URL {
					delete(e.images, leaf.Block.URL)
					delete(e.images, next)
					leaf.Block.URL = next
					changed++
				}
				continue
			}
			for i := range leaf.Block.Runs {
				if !leaf.Block.Runs[i].IsImage() {
					continue
				}
				oldURL := leaf.Block.Runs[i].Image.URL
				next, ok := replacements[oldURL]
				if !ok || next == "" || next == oldURL {
					continue
				}
				delete(e.images, oldURL)
				delete(e.images, next)
				delete(e.cache, leaf.Block.ID)
				delete(e.heightHints, leaf.Block.ID)
				leaf.Block.Runs[i].Image.URL = next
				changed++
			}
		}
	})
	if changed > 0 {
		e.ready = false
		e.sync()
	}
	return changed
}

func imageName(src string) string {
	if u, err := url.Parse(src); err == nil && u.Host != "" {
		src = u.EscapedPath()
		if src == "" || src == "/" {
			return u.Host
		}
	}
	if decoded, err := url.PathUnescape(src); err == nil {
		src = decoded
	}
	src = strings.ReplaceAll(src, `\`, "/")
	if name := path.Base(src); name != "." && name != "/" && name != "" {
		return name
	}
	return i18n.T("未命名图片")
}

func (p ImageProblem) text() string {
	switch p {
	case ImageMissing:
		return i18n.T("这个路径下没有文件。")
	case ImageUnsupported:
		return i18n.T("文件存在，但格式不受支持或图片已损坏。")
	case ImageUnreadable:
		return i18n.T("无法读取图片，请检查文件及访问权限。")
	case ImageRemote:
		return i18n.T("无法加载网络图片，请检查网络、访问权限或替换为本地图片。")
	default:
		return i18n.T("图片路径无效，请重新选择图片。")
	}
}

func normalizeSVGResource(resource ImageResource) ImageResource {
	if resource.SVG != nil {
		if !resource.HasValidSVG() {
			resource.SVG = nil
			resource.SVGDark = nil
			if resource.Bitmap == nil && !resource.Loading && !resource.Deferred {
				resource.Problem = ImageUnsupported
			}
		} else if resource.SVGDark == nil {
			resource.SVGDark = resource.SVG.WithDark(true)
			resource.SVG = resource.SVG.WithDark(false)
		}
	}
	return resource
}

func (e *Editor) imageResource(src string, o Options) ImageResource {
	if resource, ok := e.images[src]; ok && !resource.Loading && !resource.Deferred {
		return resource
	}
	resource := ImageResource{}
	if o.LoadImage != nil {
		resource = normalizeSVGResource(o.LoadImage(src))
		if e.images == nil {
			e.images = make(map[string]ImageResource)
		}
		e.images[src] = resource
	}
	return resource
}

func (e *Editor) probeImageResource(src string, o Options) ImageResource {
	if resource, ok := e.images[src]; ok && !resource.Loading && !resource.Deferred {
		return resource
	}
	if e.printing || o.ProbeImage == nil {
		return e.imageResource(src, o)
	}
	if resource, ok := e.images[src]; ok && resource.Deferred {
		return resource
	}
	resource := normalizeSVGResource(o.ProbeImage(src))
	if e.images == nil {
		e.images = make(map[string]ImageResource)
	}
	e.images[src] = resource
	return resource
}

func (e *Editor) imagePreloadOverscan() float32 {
	vp := e.viewport
	if vp <= 0 {
		vp = 900
	}
	return max(float32(1200), vp)
}

func (e *Editor) layoutImageResource(src string, y float32, o Options) ImageResource {
	if e.printing || o.ProbeImage == nil {
		return e.imageResource(src, o)
	}
	vp := max(e.viewport, 900)
	overscan := e.imagePreloadOverscan()
	if y <= e.Scroll.Y+vp+overscan && y+vp >= e.Scroll.Y-overscan {
		return e.imageResource(src, o)
	}
	return e.probeImageResource(src, o)
}

func (e *Editor) syncViewportImages(c *ui.Context, o Options) {
	if e.printing || o.ProbeImage == nil || o.LoadImage == nil {
		return
	}
	overscan := e.imagePreloadOverscan()
	vp := max(e.viewport, 900)
	winTop, winBottom := e.Scroll.Y-overscan, e.Scroll.Y+vp+overscan

	if cover := e.Doc.Cover; cover != "" && !strings.HasPrefix(cover, "gradient:") {
		cr := e.header.coverRect
		if cr.Y+cr.H >= winTop && cr.Y <= winBottom && e.header.coverImage == nil {
			res := e.imageResource(cover, o)
			if res.Bitmap != nil {
				e.header.coverImage = res.Bitmap
				e.header.coverRes = res
			}
		}
	}

	needRelayout := false
	for i := range e.visibleRows(overscan) {
		ir := e.indexedRow(i)
		if ir.rect.Y+ir.rect.H < winTop || ir.rect.Y > winBottom {
			continue
		}
		r := &e.rows[i]
		if f := r.picture; f != nil && f.resource.Deferred {
			oldW, oldH := f.resource.IntrinsicSize()
			res := e.imageResource(r.leaf.Block.URL, o)
			f.resource = res
			newW, newH := res.IntrinsicSize()
			if (oldW != newW || oldH != newH) || (!res.Loading && !res.Deferred && !res.HasVisual()) {
				needRelayout = true
			}
		}
		if l := r.layout; l != nil {
			for j := range l.objects {
				obj := &l.objects[j]
				if !obj.hasImage || !obj.imageRes.Deferred {
					continue
				}
				oldW, oldH := obj.imageRes.IntrinsicSize()
				res := e.imageResource(obj.image.URL, o)
				obj.imageRes = res
				newW, newH := res.IntrinsicSize()
				if (oldW != newW || oldH != newH) || (!res.Loading && !res.Deferred && !res.HasVisual()) {
					e.InvalidateImage(obj.image.URL)
					needRelayout = true
				}
			}
		}
	}
	if needRelayout {
		e.ready = false
		c.After(0)
	}

	if o.TrimImages != nil {
		keepMargin := max(float32(3200), vp*3.5)
		keepTop, keepBottom := e.Scroll.Y-keepMargin, e.Scroll.Y+vp+keepMargin
		keep := make(map[string]bool, 16)
		if cover := e.Doc.Cover; cover != "" && !strings.HasPrefix(cover, "gradient:") {
			cr := e.header.coverRect
			if cr.Y+cr.H >= keepTop && cr.Y <= keepBottom {
				keep[cover] = true
			}
		}
		for i := range e.visibleRows(keepMargin) {
			ir := e.indexedRow(i)
			if ir.rect.Y+ir.rect.H < keepTop || ir.rect.Y > keepBottom {
				continue
			}
			r := &e.rows[i]
			if r.picture != nil {
				keep[r.leaf.Block.URL] = true
			}
			if r.layout != nil {
				for j := range r.layout.objects {
					if obj := &r.layout.objects[j]; obj.hasImage {
						keep[obj.image.URL] = true
					}
				}
			}
		}
		if evicted := o.TrimImages(keep); len(evicted) > 0 {
			evictSet := make(map[string]bool, len(evicted))
			for _, u := range evicted {
				evictSet[u] = true
				delete(e.images, u)
			}
			if cover := e.Doc.Cover; evictSet[cover] {
				e.header.coverImage = nil
				e.header.coverRes = ImageResource{}
			}
			for i := range e.rows {
				r := &e.rows[i]
				if f := r.picture; f != nil && evictSet[r.leaf.Block.URL] {
					f.resource.Bitmap = nil
					f.resource.Frames = nil
					f.resource.Delays = nil
					f.resource.Deferred = true
				}
				if l := r.layout; l != nil {
					for j := range l.objects {
						if obj := &l.objects[j]; obj.hasImage && evictSet[obj.image.URL] {
							obj.imageRes.Bitmap = nil
							obj.imageRes.Frames = nil
							obj.imageRes.Delays = nil
							obj.imageRes.Deferred = true
						}
					}
				}
			}
		}
	}
}

func (e *Editor) layoutImage(r *row, o Options) float32 {
	b := r.leaf.Block
	f := &imageFigure{resource: e.layoutImageResource(b.URL, r.rect.Y, o), name: imageName(b.URL)}
	r.picture = f
	x, y, w := r.rect.X, r.rect.Y+16, r.rect.W
	iw, ih := f.resource.IntrinsicSize()
	if iw > 0 && ih > 0 && (f.resource.HasVisual() || f.resource.Loading || f.resource.Deferred) {
		z := e.zoomFactor()
		var pw, ph float32
		preferredW := b.ImageWidth * z
		preferredH := b.ImageHeight * z
		if e.imageResize.id == b.ID {
			preferredW = e.imageResize.width
			preferredH = 0
		}
		switch {
		case preferredW > 0 && preferredH > 0:
			pw, ph = preferredW, preferredH
			if pw > w {
				s := w / pw
				pw = w
				ph *= s
			}
		case preferredW > 0:
			scale := min(w, preferredW) / max(1, iw)
			pw, ph = min(w, iw*scale), ih*scale
		case preferredH > 0:
			scale := preferredH / max(1, ih)
			if iw*scale > w {
				scale = w / max(1, iw)
			}
			pw, ph = min(w, iw*scale), ih*scale
		default:
			scale := min(z, w/max(1, iw))
			pw, ph = min(w, iw*scale), ih*scale
		}
		if e.printing && ph > 850 {
			// A whole picture fits an A4 page; the interactive view has no
			// fixed height limit, so tall screenshots remain readable.
			s := 850 / ph
			pw *= s
			ph *= s
		}
		f.contentH = ph
		if !e.printing && e.imageMaxHeight > 0 && ph > e.imageMaxHeight {
			f.expandable = true
			if !e.imageExpanded[b.ID] {
				f.compact = true
				ph = e.imageMaxHeight
			}
		}
		fx := x + (w-pw)/2
		switch b.Align {
		case "left":
			fx = x
		case "right":
			fx = x + w - pw
		}
		f.bounds = ui.Rect{X: fx, Y: y, W: pw, H: ph}
		r.x, r.y = x, y+ph+8
		bottom := y + ph
		if e.captionVisible(b) {
			_, h := r.layout.Size()
			bottom = r.y + max(20, h)
		}
		r.rect.H = bottom - r.rect.Y + 18
		return r.rect.H
	}
	if f.resource.Loading || f.resource.Deferred {
		ph := min(float32(220), max(96, w*0.42))
		f.bounds = ui.Rect{X: x, Y: y, W: w, H: ph}
		r.x, r.y = x, y+ph+8
		r.rect.H = y + ph - r.rect.Y + 18
		return r.rect.H
	}
	title := i18n.T("无法显示图片：") + f.name
	if f.resource.Problem == ImageMissing {
		title = i18n.T("找不到图片：") + f.name
	}
	alt := strings.TrimSpace(b.Text())
	if alt == f.name {
		alt = ""
	}
	headFont := ui.Font{Family: "system-ui", Size: 14, Weight: 600, LineHeight: 1.45}
	altFont := ui.Font{Family: "system-ui", Size: 14, Italic: true, LineHeight: 1.45}
	reasonFont := ui.Font{Family: "system-ui", Size: 13, LineHeight: 1.45}
	natural := func(text string, font ui.Font) float32 {
		l := ui.ShapeText(text, font, 0)
		width, _ := l.Size()
		return width
	}
	cardW := min(w, max(natural(title, headFont)+22, natural(alt, altFont), natural(f.resource.Problem.text(), reasonFont), 250)+28)
	cardW = min(cardW, 640)
	cardX := x + (w-cardW)/2
	switch b.Align {
	case "left":
		cardX = x
	case "right":
		cardX = x + w - cardW
	}
	f.bounds = ui.Rect{X: cardX, Y: y, W: cardW}
	inner := max(1, cardW-28)
	f.title = ui.ShapeText(title, headFont, max(1, inner-22))
	_, headH := f.title.Size()
	cursor := float32(10) + max(18, headH)
	if alt != "" {
		cursor += 2
		f.altY = cursor
		f.alt = ui.ShapeText(alt, altFont, inner)
		_, h := f.alt.Size()
		cursor += h
	}
	f.reasonY = cursor + 2
	f.reason = ui.ShapeText(f.resource.Problem.text(), reasonFont, inner)
	_, reasonH := f.reason.Size()
	cursor = f.reasonY + reasonH
	if !e.printing {
		var actions []imageAction
		if o.ReplaceImage != nil {
			actions = append(actions, imageAction{key: "choose", label: i18n.T("重新选择图片…")})
		}
		if o.RevealImage != nil && f.resource.Local {
			actions = append(actions, imageAction{key: "reveal", label: i18n.T("在文件夹中显示")})
		}
		if len(actions) > 0 {
			cursor += 8
			x := float32(14)
			for _, action := range actions {
				bw := min(inner, natural(action.label, ui.Font{Family: "system-ui", Size: 13})+20)
				if x > 14 && x+bw > cardW-14 {
					x = 14
					cursor += 34
				}
				action.bounds = ui.Rect{X: f.bounds.X + x, Y: y + cursor, W: bw, H: 28}
				f.actions = append(f.actions, action)
				x += bw + 6
			}
			cursor += 28
		}
	}
	f.bounds.H = cursor + 10
	r.x, r.y = f.bounds.X+14, y+f.altY
	if e.captionVisible(b) {
		// Captions are editable through the block's text input. Keep the
		// editing line outside the recovery card and its action targets.
		r.x, r.y = x, y+f.bounds.H+8
		_, h := r.layout.Size()
		r.rect.H = r.y + max(20, h) - r.rect.Y + 18
	} else {
		r.rect.H = y + f.bounds.H - r.rect.Y + 18
	}
	return r.rect.H
}

func (e *Editor) paintImage(p *ui.Painter, bounds ui.Rect, row row, t *ui.Theme) {
	f := row.picture
	dx, dy := e.visualOffset(row)
	r := f.bounds
	r.X, r.Y = r.X+bounds.X+dx, r.Y+bounds.Y+dy

	drawBody := func() {
		if f.resource.HasVisual() {
			var src ui.ImageSource
			var isSVG bool
			if bitmap := f.resource.BitmapFor(t.Dark); bitmap != nil {
				if !e.printing && !e.reduceMotion && r.Y+r.H > bounds.Y+e.Scroll.Y && r.Y < bounds.Y+e.Scroll.Y+e.viewport {
					// An animated GIF in view plays.
					frame, next := f.resource.frameAt(p.Now())
					if next > 0 {
						bitmap = frame
						p.After(next)
					}
				}
				src = bitmap
			} else if svg := f.resource.SVGFor(t.Dark); svg != nil {
				src = svg
				isSVG = true
			}
			p.Shadow(r, 8, 0, 2, 10, 0, e.page.ImageShadow)
			barBox, viewH, contentH, scrollY, compact := e.imageVScrollFor(row)
			p.Clip(r, 8, func() {
				imgRect := r
				if compact {
					imgRect = ui.Rect{X: r.X, Y: r.Y - scrollY, W: r.W, H: contentH}
				}
				if isSVG {
					imgRect = snapSVGRect(imgRect)
				}
				p.Image(src, imgRect, ui.Contain)
				if !e.printing && !e.reduceMotion && !f.resource.LoadedAt.IsZero() {
					const fadeDur = 120 * time.Millisecond
					if elapsed := p.Now().Sub(f.resource.LoadedAt); elapsed >= 0 && elapsed < fadeDur {
						u := float32(elapsed) / float32(fadeDur)
						veil := (1 - u) * (1 - u)
						p.Fill(r, t.Background.Alpha(veil), 0)
						p.AnimationFrame()
					}
				}
				if compact && scrollY < contentH-viewH-1 {
					fadeH := min(float32(36), r.H)
					paintBottomFade(p, ui.Rect{
						X: r.X,
						Y: r.Y + r.H - fadeH,
						W: r.W,
						H: fadeH,
					}, t.Background, 0.80)
				}
			})
			if compact && (e.hovered(f.bounds, 0) || e.imageVBarDrag == row.leaf.Block.ID || scrollY > 0) {
				barBox.X += bounds.X + dx
				barBox.Y += bounds.Y + dy
				p.Scrollbar(ui.Scrollbar{Box: barBox, Horizontal: false, View: viewH, Content: contentH, Offset: scrollY}, ui.ScrollbarState{Dragging: e.imageVBarDrag == row.leaf.Block.ID})
			}
			if !e.printing && e.imageResize.id == row.leaf.Block.ID && row.rect.W > 0 {
				pct := max(1, min(100, int(math.Round(float64(f.bounds.W/row.rect.W*100)))))
				txt := ui.ShapeText(fmt.Sprintf("%d%%", pct), ui.Font{Family: "system-ui", Size: 12, Weight: 600}, 0)
				tw, th := txt.Size()
				pill := ui.Rect{X: r.X + (r.W-tw-20)/2, Y: r.Y + 10, W: tw + 20, H: max(24, th+8)}
				p.Fill(pill, e.page.Scrim.Alpha(0.75), pill.H/2)
				p.TextLayout(txt, pill.X+10, pill.Y+(pill.H-th)/2, e.page.OnScrim)
			}
		} else if f.resource.Loading || f.resource.Deferred {
			p.Fill(r, e.page.CodeFill, 8)
			p.Stroke(r, e.page.CodeBorder, 8, 1)
			ic := min(float32(20), min(r.W, r.H)/2)
			if ic >= 12 {
				p.Icon(iconImage, ui.Rect{X: r.X + (r.W-ic)/2, Y: r.Y + (r.H-ic)/2, W: ic, H: ic}, e.page.Placeholder)
			}
		} else {
			p.StrokeDashed(r, e.page.Caption, 8, 1)
			p.Icon(iconImage, ui.Rect{X: r.X + 14, Y: r.Y + 12, W: 16, H: 16}, e.page.Caption)
			p.TextLayout(f.title, r.X+36, r.Y+10, t.Text)
			if f.alt != nil {
				p.TextLayout(f.alt, r.X+14, r.Y+f.altY, e.page.Caption)
			}
			p.TextLayout(f.reason, r.X+14, r.Y+f.reasonY, e.page.Caption)
		}
		selection := e.Selection().Range
		if !e.printing && e.focused && (selection.Start == selection.End && e.Engine.LeafAt(e.Caret).Block.ID == row.leaf.Block.ID || selection.End > row.leaf.Start && selection.Start <= row.leaf.End) {
			p.Stroke(ui.Rect{X: r.X - 3, Y: r.Y - 3, W: r.W + 6, H: r.H + 6}, t.Accent, 10, 2)
		}
	}

	if !e.printing && !e.reduceMotion && e.imageEnter.id == row.leaf.Block.ID {
		if e.imageEnter.pending {
			e.imageEnter.start = p.Now()
			e.imageEnter.pending = false
		}
		const dur = 220 * time.Millisecond
		elapsed := p.Now().Sub(e.imageEnter.start)
		if elapsed >= 0 && elapsed < dur {
			u := float32(elapsed) / float32(dur)
			inv := 1 - u
			ease := 1 - inv*inv*inv
			scale := 0.82 + 0.18*ease
			deg := -4.0 * (1 - ease)
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			p.Transform(ui.Rotation(deg).Then(ui.Scaling(scale, scale)), cx, cy, drawBody)
			p.AnimationFrame()
		} else {
			e.imageEnter = imageEnterState{}
			drawBody()
		}
	} else {
		if e.imageEnter.id == row.leaf.Block.ID && e.reduceMotion {
			e.imageEnter = imageEnterState{}
		}
		drawBody()
	}

	if !e.printing && e.imageCaptionID == row.leaf.Block.ID && row.leaf.Block.Text() == "" {
		ph := ui.ShapeText(i18n.T("添加图片说明…"), ui.Font{Family: "system-ui", Size: 13}, 0)
		pw, _ := ph.Size()
		p.TextLayout(ph, bounds.X+row.rect.X+dx+(row.rect.W-pw)/2, bounds.Y+row.y+dy, e.page.Placeholder)
	}
}

// paintFileDropPreview draws the dashed drop slot and a tilted Polaroid card
// beside the pointer while files are dragged over the document.
func (e *Editor) paintFileDropPreview(p *ui.Painter, bounds ui.Rect, t *ui.Theme) {
	if e.printing || e.fileOver < 0 {
		return
	}
	y := bounds.Y + e.fileOver - 4
	slot := ui.Rect{X: bounds.X + e.padding, Y: y - 14, W: max(48, e.bodyWidth()), H: 28}
	p.Fill(slot, t.Accent.Alpha(0.06), 7)
	p.StrokeDashed(slot, t.Accent.Alpha(0.65), 7, 1.25)
	hint := ui.ShapeText(i18n.T("松手插入图片"), ui.Font{Family: "system-ui", Size: 12, Weight: 500}, 0)
	hw, hh := hint.Size()
	if slot.W > hw+16 {
		p.TextLayout(hint, slot.X+(slot.W-hw)/2, slot.Y+(slot.H-hh)/2, t.Accent.Alpha(0.85))
	}

	if !e.pointerInside && !e.fileDragInside {
		return
	}
	card := ui.Rect{
		X: bounds.X + e.pointer.X + 14,
		Y: bounds.Y + e.pointer.Y - 46,
		W: 96,
		H: 78,
	}
	deg := float32(-4.5)
	if e.reduceMotion {
		deg = 0
	}
	cx, cy := card.X+card.W/2, card.Y+card.H/2
	p.Transform(ui.Rotation(deg), cx, cy, func() {
		p.Shadow(card, 8, 0, 6, 18, 0, e.page.MathShadow)
		p.Fill(card, e.page.Popover, 8)
		p.Stroke(card, e.page.MathBorder, 8, 1)
		photo := ui.Rect{X: card.X + 7, Y: card.Y + 7, W: card.W - 14, H: card.H - 24}
		p.Fill(photo, t.Accent.Alpha(0.11), 4)
		p.Icon(iconImage, ui.Rect{X: photo.X + (photo.W-20)/2, Y: photo.Y + (photo.H-20)/2, W: 20, H: 20}, t.Accent)
		bar := ui.Rect{X: card.X + 20, Y: card.Y + card.H - 11, W: card.W - 40, H: 4}
		p.Fill(bar, e.page.Placeholder.Alpha(0.45), 2)
	})
}

func (e *Editor) imageControls(c *ui.Context, o Options) {
	if e.printing || e.dragActive {
		return
	}
	for i := range e.visibleRows(0) {
		// The row is copied only once it is a picture in view: the copy
		// escapes into the controls' callbacks, and copying every row of a
		// long page made each frame allocate megabytes.
		if r := &e.rows[i]; r.picture == nil || r.rect.Y+r.rect.H < e.Scroll.Y || r.rect.Y > e.Scroll.Y+e.viewport {
			continue
		}
		row := *e.indexedRow(i)
		f := row.picture
		id, src := row.leaf.Block.ID, row.leaf.Block.URL
		key := c.Key("image:" + id)
		if f.resource.Loading || f.resource.Deferred {
			continue
		}
		if !f.resource.HasVisual() {
			r := f.bounds
			status := ui.Box(key.Key("status")).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
				Role(ui.RoleImage).Label(i18n.T("无法显示图片：") + f.name + "。" + row.leaf.Block.Text() + "。" + f.resource.Problem.text()).Tooltip(src)
			if status.Hovered() {
				e.hoverID = row.leaf.Owner
			}
			if status.Clicked() {
				e.clearBlocks()
				if e.imageCaptionID != "" {
					e.imageCaptionID, e.ready = "", false
				}
				e.FocusBlock(id)
				e.RequestFocus = true
			}
			status.PopoverMenu(func(m *ui.Menu) {
				isRemote := !f.resource.Local && isRemoteHTTPImageURL(src)
				hasTop := false
				if isRemote && o.ReloadImage != nil {
					hasTop = true
					if GlassMenuItem(m, iconRefreshCW, i18n.T("重新加载")).Chosen() {
						o.ReloadImage(src)
					}
				}
				if !e.ReadOnly && o.ReplaceImage != nil {
					hasTop = true
					if GlassMenuItem(m, iconImage, i18n.T("重新选择图片…")).Chosen() {
						o.ReplaceImage(id, src)
					}
				}
				if src != "" {
					hasTop = true
					if GlassMenuItem(m, iconCopy, imageCopyLinkLabel(src)).Chosen() {
						c.Services().WriteClipboard(src)
					}
				}
				if isRemote && o.OpenImageExternal != nil {
					hasTop = true
					if GlassMenuItem(m, iconGlobe, i18n.T("在浏览器中打开")).Chosen() {
						o.OpenImageExternal(src)
					}
				}
				if o.RevealImage != nil && f.resource.Local {
					hasTop = true
					if GlassMenuItem(m, iconExternalLink, i18n.T("在文件夹中显示")).Chosen() {
						o.RevealImage(src)
					}
				}
				if !e.ReadOnly {
					if hasTop {
						m.Separator()
					}
					if GlassDangerMenuItem(m, iconTrash, i18n.T("删除")).Chosen() {
						e.deleteAtomicBlock(id, true)
						e.RequestFocus = true
					}
				}
			}, GlassPopoverMenuOptions(c.Theme(), e.page))
		}
		for _, action := range f.actions {
			b := e.imageButton(key.Key(action.key), action.label, action.bounds)
			if b.Clicked() {
				if action.key == "choose" {
					o.ReplaceImage(id, src)
				} else {
					o.RevealImage(src)
				}
			}
		}
		if f.resource.Loading || f.resource.Deferred {
			continue
		}
		if !f.resource.HasVisual() {
			continue
		}
		r := f.bounds
		picture := ui.Box(key).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
			Focusable().Role(ui.RoleButton).Label(i18n.T("查看图片：") + f.name).Tooltip(row.leaf.Block.Text()).Cursor(ui.CursorPointer)
		if picture.Hovered() {
			e.hoverID = row.leaf.Owner
		}
		if picture.Clicked() {
			e.FocusBlock(id)
			if e.imageCaptionID != "" {
				e.imageCaptionID, e.ready = "", false
			}
		}
		picture.HandleInput(func(ev ui.InputEvent) bool {
			if e.handleImageBoxInput(id, r, ev) {
				return true
			}
			if ev.Kind != ui.InputKeyDown {
				return false
			}
			switch ev.Key {
			case ui.KeyBackspace, ui.KeyDelete:
				if e.ReadOnly {
					e.refused = true
					return true
				}
				e.deleteAtomicBlock(id, ev.Key == ui.KeyBackspace)
			case ui.KeyLeft, ui.KeyUp:
				e.SetSelection(max(0, row.leaf.Start-1), max(0, row.leaf.Start-1))
			case ui.KeyRight, ui.KeyDown:
				e.SetSelection(min(e.Len(), row.leaf.End+1), min(e.Len(), row.leaf.End+1))
			default:
				return false
			}
			e.RequestFocus = true
			return true
		})
		open := func() {
			e.openImageLightbox(c, f.name, f.resource, picture.Bounds(), src, o)
		}
		if picture.DoubleClicked() || picture.Focused() && (picture.Shortcut(0, ui.KeyEnter) || picture.Shortcut(0, ui.KeySpace)) {
			open()
		}
		if picture.Focused() {
			picture.Border(2, c.Theme().Accent).Radius(8)
		}
		picture.PopoverMenu(func(m *ui.Menu) {
			blk := row.leaf.Block
			isRemote := !f.resource.Local && isRemoteHTTPImageURL(src)
			// 1. View & layout.
			if GlassMenuItem(m, iconMaximize, i18n.T("放大查看")).Chosen() {
				open()
			}
			if f.expandable {
				toggleLabel := i18n.T("展开完整图片")
				if !f.compact {
					toggleLabel = i18n.T("收起图片")
				}
				if GlassMenuItem(m, iconFit, toggleLabel).Chosen() {
					e.ToggleImageExpand(id)
				}
			}
			if !e.ReadOnly {
				GlassSubmenuItem(m, iconAlignCenter, i18n.T("大小与对齐"), func(sub *ui.Menu) {
					if GlassChoiceItem(sub, i18n.T("左对齐"), blk.Align == "left").Chosen() {
						e.SetBlockAlign(id, "left")
					}
					if GlassChoiceItem(sub, i18n.T("居中"), blk.Align == "" || blk.Align == "center").Chosen() {
						e.SetBlockAlign(id, "")
					}
					if GlassChoiceItem(sub, i18n.T("右对齐"), blk.Align == "right").Chosen() {
						e.SetBlockAlign(id, "right")
					}
					sub.Separator()
					colW := max(float32(120), row.rect.W/e.zoomFactor())
					widthChoices := []struct {
						label string
						width float32
					}{
						{"25%", float32(math.Round(float64(colW * 0.25)))},
						{"50%", float32(math.Round(float64(colW * 0.50)))},
						{"75%", float32(math.Round(float64(colW * 0.75)))},
						{i18n.T("适应栏宽"), float32(math.Round(float64(colW)))},
						{i18n.T("原始尺寸"), 0},
					}
					for _, wc := range widthChoices {
						checked := false
						if wc.width == 0 {
							checked = blk.ImageWidth == 0 && blk.ImageHeight == 0
						} else if blk.ImageWidth > 0 && math.Abs(float64(blk.ImageWidth-wc.width)) <= 2 {
							checked = true
						}
						if GlassChoiceItem(sub, wc.label, checked).Chosen() {
							e.SetImageWidth(id, wc.width)
						}
					}
				})
			}

			// 2. Copy & export.
			absPath := ""
			if f.resource.Local && o.ResolveImagePath != nil {
				absPath = o.ResolveImagePath(src)
			}
			mdText := imageBlockMarkdown(blk)
			if o.CopyImage != nil || src != "" || absPath != "" || mdText != "" || o.SaveImageAs != nil {
				m.Separator()
				if o.CopyImage != nil {
					if GlassMenuItem(m, iconCopy, i18n.T("复制图片")).Chosen() {
						o.CopyImage(src)
					}
				}
				if src != "" || absPath != "" || mdText != "" {
					GlassSubmenuItem(m, iconLink, i18n.T("复制更多"), func(sub *ui.Menu) {
						if src != "" {
							if GlassMenuItem(sub, iconLink, imageCopyLinkLabel(src)).Chosen() {
								c.Services().WriteClipboard(src)
							}
						}
						if absPath != "" {
							if GlassMenuItem(sub, iconFolderOpen, i18n.T("复制绝对路径")).Chosen() {
								c.Services().WriteClipboard(absPath)
							}
						}
						if mdText != "" {
							if GlassMenuItem(sub, iconFileCode, i18n.T("复制 Markdown")).Chosen() {
								c.Services().WriteClipboard(mdText)
							}
						}
					})
				}
				if o.SaveImageAs != nil {
					if GlassMenuItem(m, iconDownload, i18n.T("另存为…")).Chosen() {
						o.SaveImageAs(src)
					}
				}
			}

			// 3. Edit & replace.
			canCrop := o.CropImage != nil && f.resource.Local && f.resource.Bitmap != nil && len(f.resource.Frames) == 0
			canTransform := o.TransformImage != nil && f.resource.Local && f.resource.Bitmap != nil && len(f.resource.Frames) == 0
			if !e.ReadOnly {
				m.Separator()
				if GlassMenuItem(m, iconPencil, i18n.T("编辑图片说明…")).Chosen() {
					e.FocusBlock(id)
					e.imageCaptionID, e.ready, e.RequestFocus = id, false, true
				}
				if canCrop {
					if GlassMenuItem(m, iconFrame, i18n.T("裁剪图片…")).Chosen() {
						e.openCropper(id, src, f.resource.Bitmap)
					}
				}
				if canTransform {
					GlassSubmenuItem(m, iconRotateCw, i18n.T("旋转与翻转"), func(sub *ui.Menu) {
						if GlassMenuItem(sub, iconRotateCw, i18n.T("顺时针旋转 90°")).Chosen() {
							o.TransformImage(id, -1, src, ImageRotateCW)
						}
						if GlassMenuItem(sub, iconRotateCcw, i18n.T("逆时针旋转 90°")).Chosen() {
							o.TransformImage(id, -1, src, ImageRotateCCW)
						}
						if GlassMenuItem(sub, iconRefreshCW, i18n.T("旋转 180°")).Chosen() {
							o.TransformImage(id, -1, src, ImageRotate180)
						}
						sub.Separator()
						if GlassMenuItem(sub, iconFlipHorizontal, i18n.T("水平翻转")).Chosen() {
							o.TransformImage(id, -1, src, ImageFlipH)
						}
						if GlassMenuItem(sub, iconFlipVertical, i18n.T("垂直翻转")).Chosen() {
							o.TransformImage(id, -1, src, ImageFlipV)
						}
					})
				}
				if o.ReplaceImage != nil {
					if GlassMenuItem(m, iconImage, i18n.T("重新选择图片…")).Chosen() {
						o.ReplaceImage(id, src)
					}
				}
			}

			// 4. File & cloud actions.
			canUpload := !e.ReadOnly && o.UploadImageToHost != nil && f.resource.Local && !isAbsoluteImageURL(src)
			canDownload := !e.ReadOnly && o.DownloadImageLocal != nil && isRemote
			hasFileGroup := (f.resource.Local && (o.RevealImage != nil || o.OpenImageExternal != nil || canUpload)) ||
				(isRemote && (o.OpenImageExternal != nil || canDownload))
			if hasFileGroup {
				m.Separator()
				if f.resource.Local {
					if o.RevealImage != nil {
						if GlassMenuItem(m, iconExternalLink, i18n.T("在文件夹中显示")).Chosen() {
							o.RevealImage(src)
						}
					}
					if o.OpenImageExternal != nil {
						if GlassMenuItem(m, iconFolderOpen, i18n.T("用默认应用打开")).Chosen() {
							o.OpenImageExternal(src)
						}
					}
					if canUpload {
						if GlassMenuItem(m, iconUploadCloud, i18n.T("上传到图床")).Chosen() {
							o.UploadImageToHost(id, -1, src)
						}
					}
				} else if isRemote {
					if o.OpenImageExternal != nil {
						if GlassMenuItem(m, iconGlobe, i18n.T("在浏览器中打开")).Chosen() {
							o.OpenImageExternal(src)
						}
					}
					if canDownload {
						if GlassMenuItem(m, iconDownload, i18n.T("下载到本地附件")).Chosen() {
							o.DownloadImageLocal(id, -1, src)
						}
					}
				}
			}

			// 5. Delete.
			if !e.ReadOnly {
				m.Separator()
				if GlassDangerMenuItem(m, iconTrash, i18n.T("删除")).Chosen() {
					e.deleteAtomicBlock(id, true)
					e.RequestFocus = true
				}
				if f.resource.Local && o.CanTrashImage != nil && o.TrashImageFile != nil && o.CanTrashImage(src) {
					if GlassDangerMenuItem(m, iconTrash, i18n.T("删除并移至废纸篓")).Chosen() {
						e.deleteAtomicBlock(id, true)
						o.TrashImageFile(src)
						e.RequestFocus = true
					}
				}
			}
		}, GlassPopoverMenuOptions(c.Theme(), e.page))
		e.imageHandles(c, row)
		if (picture.Hovered() || picture.Focused() || e.hovered(r, 0)) && r.W >= 100 && r.H >= 56 {
			button := e.imageButton(key.Key("zoom"), i18n.T("放大查看"), ui.Rect{X: r.X + r.W - 82, Y: r.Y + 8, W: 74, H: 28})
			button.Background(e.page.Popover)
			if button.Clicked() {
				open()
			}
		}
		if f.expandable && r.W >= 100 && r.H >= 72 {
			toggleLabel := i18n.T("展开完整图片")
			if !f.compact {
				toggleLabel = i18n.T("收起图片")
			}
			tw, _ := ui.ShapeText(toggleLabel, ui.Font{Family: "system-ui", Size: 13}, 0).Size()
			bw := min(r.W-16, max(float32(96), tw+28))
			btn := e.imageButton(key.Key("expand"), toggleLabel, ui.Rect{X: r.X + (r.W-bw)/2, Y: r.Y + r.H - 36, W: bw, H: 28})
			btn.Background(e.page.Popover.Alpha(0.92))
			if btn.Clicked() {
				e.ToggleImageExpand(id)
			}
		}
	}
}

func (e *Editor) imageButton(c *ui.Context, label string, r ui.Rect) ui.Element {
	b := ui.ButtonBase(c).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
		Radius(14).Border(1, e.page.TableLine).Label(label).Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(e.page.Hover)
	}
	if b.FocusVisible() {
		b.Border(2, c.Theme().Accent)
	}
	b.Children(func() { ui.Text(c, label).FontSize(13).MinWidth(0).MaxLines(1).TextColor(c.Theme().Text) })
	return b
}

// Explicit typing reveals the editable description; reading and pasting keep
// filenames and alt text out of a successfully loaded picture's layout.
func (e *Editor) editImageCaption() {
	if b := e.Engine.LeafAt(e.Caret).Block; b.Kind == "image" && !isAtomicVisualBlock(b) {
		if e.captionedImages == nil {
			e.captionedImages = map[string]bool{}
		}
		e.captionedImages[b.ID] = true
		if e.imageCaptionID != b.ID {
			e.imageCaptionID, e.ready = b.ID, false
		}
	}
}

func (e *Editor) imagePreview(c *ui.Context) {
	v := &e.imageViewer
	if !v.open || !v.hasVisual() {
		v.bitmap = nil
		v.frames = nil
		v.delays = nil
		v.width = 0
		v.height = 0
		v.svg = nil
		v.svgDark = nil
		return
	}
	w, h := c.Size()
	w, h = max(200, w-48), max(160, h-48)
	ui.DialogBase(c.Key("image-preview"), &v.open, func(backdrop, panel ui.Element) {
		backdrop.Background(e.page.Scrim).Transition(ui.ElementTransition{
			Duration: 150 * time.Millisecond,
			Enter:    &ui.Motion{Opacity: 0},
		})
		panel.Size(w, h).Padding(12).Gap(10).Radius(12).Background(c.Theme().Background).Label(i18n.T("图片预览")).
			Transition(ui.ElementTransition{
				Duration: 165 * time.Millisecond,
				Enter:    &ui.Motion{Opacity: 0, Scale: 0.97},
			})
		ui.Row(c).Height(32).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, v.name).Grow(1).MinWidth(0).MaxLines(1).FontSize(14).FontWeight(600)
			label := i18n.T("原始大小")
			if v.actual {
				label = i18n.T("适应窗口")
			}
			if ui.Button(c, label).Clicked() {
				v.actual = !v.actual
				v.scroll = ui.ScrollState{}
				v.zoom, v.pan = 0, ui.Point{}
			}
			vw, vh := w-24, h-66
			if ui.Button(c, "−").Label(i18n.T("缩小图片")).Clicked() {
				v.zoomAt(v.scaleFor(vw, vh)/1.15, vw/2, vh/2, vw, vh)
			}
			ui.Text(c, fmt.Sprintf("%.0f%%", v.scaleFor(vw, vh)*100)).FontSize(12).Width(42)
			if ui.Button(c, "+").Label(i18n.T("放大图片")).Clicked() {
				v.zoomAt(v.scaleFor(vw, vh)*1.15, vw/2, vh/2, vw, vh)
			}
			if ui.Button(c, i18n.T("关闭")).Tooltip(i18n.T("关闭 (Esc)")).Clicked() {
				v.open = false
			}
		})
		e.imageCanvas(c, w-24, h-66)
	})
}

func (e *Editor) openImageLightbox(c *ui.Context, name string, res ImageResource, origin ui.Rect, src string, o Options) {
	bmp := res.Bitmap
	if o.LoadRawImage != nil && res.Local && bmp != nil && len(res.Frames) == 0 {
		bw, bh := bmp.Size()
		if (res.Width > bw || res.Height > bh) && res.Width > 0 && res.Height > 0 {
			if raw := o.LoadRawImage(src); raw != nil {
				bmp = ui.NewBitmap(raw)
			}
		}
	}
	e.imageViewer = imageViewer{
		open:       true,
		name:       name,
		bitmap:     bmp,
		bitmapDark: res.BitmapDark,
		frames:     res.Frames,
		delays:     res.Delays,
		width:      res.Width,
		height:     res.Height,
		svg:        res.SVGFor(false),
		svgDark:    res.SVGFor(true),
		origin:     origin,
		openedAt:   c.Now(),
	}
}

func imageBlockMarkdown(b *document.Block) string {
	if b == nil {
		return ""
	}
	align := b.Align
	if align == "center" {
		align = ""
	}
	return exportImageMarkdown(b, align)
}

func inlineImageMarkdown(img document.InlineImage, link string) string {
	var body string
	if img.Width > 0 || img.Height > 0 {
		body = formatMarkdownHTMLImgTag(img)
	}
	if body == "" {
		alt := strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace(img.Alt)
		body = "![" + alt + "](" + formatMarkdownDest(img.URL) + ")"
	}
	if link != "" {
		return "[" + body + "](" + formatMarkdownDest(link) + ")"
	}
	return body
}

func imageCopyLinkLabel(src string) string {
	if isRemoteHTTPImageURL(src) {
		return i18n.T("复制图片链接")
	}
	return i18n.T("复制相对路径")
}

func isAbsoluteImageURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") || path.IsAbs(s) || strings.HasPrefix(s, `\\`) {
		return true
	}
	return len(s) >= 3 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) && s[1] == ':' && (s[2] == '/' || s[2] == '\\')
}
