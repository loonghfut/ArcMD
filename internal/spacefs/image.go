package spacefs

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/vault"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Image reading and encoding limits so local notes can show pictures to vision
// models without unbounded memory use or oversized API payloads.
const (
	MaxRawImageBytes     = 20 << 20
	MaxImagePixels       = 40_000_000
	MaxImageDimension    = 1568
	MaxEncodedImageBytes = 1 << 20
)

// Image is a local image read from a space and prepared for a model request.
type Image struct {
	Path      string
	MIMEType  string
	Data      []byte
	Width     int
	Height    int
	OutWidth  int
	OutHeight int
}

// ReadImage resolves imgPath (optionally relative to docPath) inside the space,
// decodes it safely, and returns a bounded PNG, JPEG, or WebP payload.
func (f *FS) ReadImage(docPath, imgPath string) (*Image, error) {
	variants, err := normalizeImageRef(imgPath)
	if err != nil {
		return nil, err
	}
	resolvedRel, fullPath, err := f.resolveImageFile(docPath, imgPath, variants)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s: no such image", imgPath)
		}
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return nil, fmt.Errorf("%s: not a readable image file", resolvedRel)
	}
	if info.Size() > MaxRawImageBytes {
		return nil, fmt.Errorf("%s: image exceeds %d MiB limit", resolvedRel, MaxRawImageBytes>>20)
	}
	file, err := os.Open(fullPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, MaxRawImageBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > MaxRawImageBytes {
		return nil, fmt.Errorf("%s: image exceeds %d MiB limit", resolvedRel, MaxRawImageBytes>>20)
	}
	return encodePreparedImage(resolvedRel, raw)
}

func normalizeImageRef(raw string) ([]string, error) {
	ref := strings.TrimSpace(raw)
	if len(ref) >= 2 && strings.HasPrefix(ref, "<") && strings.HasSuffix(ref, ">") {
		ref = strings.TrimSpace(ref[1 : len(ref)-1])
	}
	if ref == "" {
		return nil, errors.New("image path is required")
	}
	lower := strings.ToLower(ref)
	for _, scheme := range []string{"http://", "https://", "data:", "file:"} {
		if strings.HasPrefix(lower, scheme) {
			return nil, fmt.Errorf("%s: read_image only supports local images inside this space", ref)
		}
	}
	if i := strings.IndexAny(ref, "#?"); i >= 0 {
		ref = ref[:i]
	}
	ref = strings.ReplaceAll(strings.TrimSpace(ref), `\`, "/")
	if ref == "" {
		return nil, errors.New("image path is required")
	}
	variants := []string{ref}
	if decoded, err := url.PathUnescape(ref); err == nil {
		decoded = strings.ReplaceAll(strings.TrimSpace(decoded), `\`, "/")
		if decoded != "" && decoded != ref {
			variants = append(variants, decoded)
		}
	}
	return variants, nil
}

func (f *FS) resolveImageFile(docPath, orig string, variants []string) (string, string, error) {
	sawOutside := false
	tryCandidate := func(root, cand string) (string, string, bool) {
		cand = strings.ReplaceAll(strings.TrimSpace(cand), `\`, "/")
		if cand == "" {
			return "", "", false
		}
		cleaned := path.Clean(cand)
		if cleaned == "." || cleaned == "" {
			return "", "", false
		}
		if cleaned == ".." || strings.HasPrefix(cleaned, "../") || path.IsAbs(cleaned) {
			sawOutside = true
			return "", "", false
		}
		if hidden(cleaned) {
			return "", "", false
		}
		full, err := vault.Resolve(root, cleaned)
		if err != nil {
			if errors.Is(err, vault.ErrOutside) {
				sawOutside = true
			}
			return "", "", false
		}
		info, err := os.Stat(full)
		if err != nil || !info.Mode().IsRegular() {
			return "", "", false
		}
		return cleaned, full, true
	}

	if files := f.selection(); files != nil {
		docRel := cleanRel(docPath)
		if docRel == "" || !vault.IsDocument(docRel) || hidden(docRel) {
			return "", "", fmt.Errorf("%s: document path is required in external file mode", orig)
		}
		root, docBase, err := f.location(docRel)
		if err != nil {
			return "", "", err
		}
		for _, v := range variants {
			trimmed := strings.TrimPrefix(v, "/")
			if rel, full, ok := tryCandidate(root, trimmed); ok {
				return rel, full, nil
			}
			if !strings.Contains(trimmed, "/") {
				for _, cand := range []string{
					path.Join(vault.DocAssetsDirName(docBase), trimmed),
					path.Join("assets", trimmed),
				} {
					if rel, full, ok := tryCandidate(root, cand); ok {
						return rel, full, nil
					}
				}
			}
		}
		if sawOutside {
			return "", "", fmt.Errorf("%s: %w", orig, vault.ErrOutside)
		}
		return "", "", fmt.Errorf("%s: no such image", orig)
	}

	docRel := ""
	docDir := ""
	if strings.TrimSpace(docPath) != "" {
		docRel = cleanRel(docPath)
		if docRel != "" {
			docDir = path.Dir(docRel)
			if docDir == "." {
				docDir = ""
			}
		}
	}

	for _, v := range variants {
		if !strings.HasPrefix(v, "/") && docDir != "" {
			joined := path.Clean(path.Join(docDir, v))
			if rel, full, ok := tryCandidate(f.Root, joined); ok {
				return rel, full, nil
			}
		}
		trimmed := strings.TrimPrefix(v, "/")
		if rel, full, ok := tryCandidate(f.Root, trimmed); ok {
			return rel, full, nil
		}
		if !strings.Contains(trimmed, "/") {
			var cands []string
			if docRel != "" {
				cands = append(cands, path.Join(docDir, vault.DocAssetsDirName(docRel), trimmed))
			}
			if docDir != "" {
				cands = append(cands, path.Join(docDir, "assets", trimmed))
			}
			cands = append(cands, path.Join("assets", trimmed))
			for _, cand := range cands {
				if rel, full, ok := tryCandidate(f.Root, cand); ok {
					return rel, full, nil
				}
			}
			if rel, full, ok := findSpaceImageByName(f.Root, trimmed); ok {
				return rel, full, nil
			}
		}
	}

	if sawOutside {
		return "", "", fmt.Errorf("%s: %w", orig, vault.ErrOutside)
	}
	return "", "", fmt.Errorf("%s: no such image", orig)
}

func findSpaceImageByName(root, baseName string) (string, string, bool) {
	var foundRel, foundFull string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || !strings.EqualFold(d.Name(), baseName) {
			return nil
		}
		rel, rErr := filepath.Rel(root, p)
		if rErr != nil {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		if hidden(slashRel) {
			return nil
		}
		full, vErr := vault.Resolve(root, slashRel)
		if vErr != nil {
			return nil
		}
		info, stErr := os.Stat(full)
		if stErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		foundRel, foundFull = slashRel, full
		return fs.SkipAll
	})
	return foundRel, foundFull, foundFull != ""
}

func encodePreparedImage(rel string, raw []byte) (*Image, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("%s: unsupported or invalid image", rel)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return nil, fmt.Errorf("%s: image dimensions %dx%d exceed %d pixel limit", rel, cfg.Width, cfg.Height, MaxImagePixels)
	}
	if (format == "png" || format == "jpeg" || format == "webp") &&
		cfg.Width <= MaxImageDimension && cfg.Height <= MaxImageDimension &&
		len(raw) <= MaxEncodedImageBytes {
		return &Image{
			Path:      rel,
			MIMEType:  "image/" + format,
			Data:      raw,
			Width:     cfg.Width,
			Height:    cfg.Height,
			OutWidth:  cfg.Width,
			OutHeight: cfg.Height,
		}, nil
	}

	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: decode image: %w", rel, err)
	}
	bounds := decoded.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil, fmt.Errorf("%s: empty image bounds", rel)
	}
	outW, outH := scaledDimensions(srcW, srcH, MaxImageDimension)
	var scaled image.Image = decoded
	if outW != srcW || outH != srcH {
		dst := image.NewRGBA(image.Rect(0, 0, outW, outH))
		draw.BiLinear.Scale(dst, dst.Bounds(), decoded, bounds, draw.Over, nil)
		scaled = dst
	}

	if imageHasAlpha(scaled) {
		var buf bytes.Buffer
		if err := png.Encode(&buf, scaled); err == nil && buf.Len() <= MaxEncodedImageBytes {
			return &Image{
				Path:      rel,
				MIMEType:  "image/png",
				Data:      buf.Bytes(),
				Width:     srcW,
				Height:    srcH,
				OutWidth:  outW,
				OutHeight: outH,
			}, nil
		}
	}

	flat := image.NewRGBA(image.Rect(0, 0, outW, outH))
	draw.Draw(flat, flat.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), scaled, scaled.Bounds().Min, draw.Over)

	for _, quality := range []int{85, 72} {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, flat, &jpeg.Options{Quality: quality}); err != nil {
			return nil, fmt.Errorf("%s: encode jpeg: %w", rel, err)
		}
		if buf.Len() <= MaxEncodedImageBytes {
			return &Image{
				Path:      rel,
				MIMEType:  "image/jpeg",
				Data:      buf.Bytes(),
				Width:     srcW,
				Height:    srcH,
				OutWidth:  outW,
				OutHeight: outH,
			}, nil
		}
	}
	return nil, fmt.Errorf("%s: image remains larger than %d KiB after compression", rel, MaxEncodedImageBytes>>10)
}

func scaledDimensions(w, h, maxDim int) (int, int) {
	if w <= maxDim && h <= maxDim {
		return w, h
	}
	if w >= h {
		return maxDim, max(1, int(math.Round(float64(h)*float64(maxDim)/float64(w))))
	}
	return max(1, int(math.Round(float64(w)*float64(maxDim)/float64(h)))), maxDim
}

func imageHasAlpha(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return !o.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a != 0xffff {
				return true
			}
		}
	}
	return false
}
