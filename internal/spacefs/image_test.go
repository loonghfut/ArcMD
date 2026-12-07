package spacefs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/vault"
	"golang.org/x/image/bmp"
)

func encodeSolidPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeNoisyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*37 + y*13) & 0xff),
				G: uint8((x*17 + y*43) & 0xff),
				B: uint8((x*53 + y*29) & 0xff),
				A: 0xff,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func writeFileBytes(t *testing.T, full string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

func TestReadImageResolutionAndPassthrough(t *testing.T) {
	root := t.TempDir()
	f := New(root, paragraphs)

	smallPNG := encodeSolidPNG(t, 40, 20, color.NRGBA{R: 20, G: 120, B: 220, A: 255})
	writeFileBytes(t, filepath.Join(root, "notes", "assets", "chart 1.png"), smallPNG)
	writeFileBytes(t, filepath.Join(root, "assets", "shared.png"), smallPNG)
	writeFileBytes(t, filepath.Join(root, "gallery", "深色 图.png"), smallPNG)
	writeFileBytes(t, filepath.Join(root, "notes", "plan.md"), []byte("# Plan"))

	// 1. Relative to document.
	got, err := f.ReadImage("notes/plan.md", "assets/chart%201.png#zoom=100")
	if err != nil {
		t.Fatalf("ReadImage relative: %v", err)
	}
	if got.Path != "notes/assets/chart 1.png" || got.MIMEType != "image/png" || !bytes.Equal(got.Data, smallPNG) {
		t.Fatalf("unexpected passthrough image: path=%q mime=%q len=%d", got.Path, got.MIMEType, len(got.Data))
	}
	if got.Width != 40 || got.Height != 20 || got.OutWidth != 40 || got.OutHeight != 20 {
		t.Fatalf("unexpected dimensions: %+v", got)
	}

	// 2. Relative ../assets inside space root.
	got, err = f.ReadImage("notes/plan.md", "../assets/shared.png")
	if err != nil {
		t.Fatalf("ReadImage ../assets: %v", err)
	}
	if got.Path != "assets/shared.png" {
		t.Fatalf("got path %q, want assets/shared.png", got.Path)
	}

	// 3. Fallback by bare filename across space with URL-encoded CJK + space.
	got, err = f.ReadImage("notes/plan.md", "%E6%B7%B1%E8%89%B2%20%E5%9B%BE.png")
	if err != nil {
		t.Fatalf("ReadImage bare fallback: %v", err)
	}
	if got.Path != "gallery/深色 图.png" {
		t.Fatalf("got path %q, want gallery/深色 图.png", got.Path)
	}
}

func TestReadImageSecurityAndValidation(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "space")
	f := New(root, paragraphs)

	smallPNG := encodeSolidPNG(t, 12, 12, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	writeFileBytes(t, filepath.Join(parent, "outside.png"), smallPNG)
	writeFileBytes(t, filepath.Join(root, ".arcmd", "secret.png"), smallPNG)
	writeFileBytes(t, filepath.Join(root, "notes", "readme.txt"), []byte("not an image"))
	writeFileBytes(t, filepath.Join(root, "notes", "doc.md"), []byte("# Doc"))

	// Reject remote and data URLs.
	for _, ref := range []string{"https://example.com/a.png", "http://example.com/a.png", "data:image/png;base64,AAAA", "file:///tmp/a.png"} {
		if _, err := f.ReadImage("notes/doc.md", ref); err == nil {
			t.Fatalf("expected error for non-local ref %q", ref)
		}
	}

	// Reject escaping space root.
	if _, err := f.ReadImage("notes/doc.md", "../../outside.png"); !errors.Is(err, vault.ErrOutside) {
		t.Fatalf("expected ErrOutside for escape path, got %v", err)
	}

	// Reject hidden directory image.
	if _, err := f.ReadImage("notes/doc.md", ".arcmd/secret.png"); err == nil {
		t.Fatal("expected hidden .arcmd image to be rejected")
	}

	// Reject non-image file.
	if _, err := f.ReadImage("notes/doc.md", "readme.txt"); err == nil {
		t.Fatal("expected non-image file to be rejected")
	}

	// Reject crafted huge PNG dimensions (> MaxImagePixels) before full decode.
	var bomb bytes.Buffer
	bomb.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], 10000)
	binary.BigEndian.PutUint32(ihdr[4:8], 5000) // 50M > 40M
	ihdr[8] = 8
	ihdr[9] = 6
	binary.Write(&bomb, binary.BigEndian, uint32(len(ihdr)))
	bomb.WriteString("IHDR")
	bomb.Write(ihdr)
	binary.Write(&bomb, binary.BigEndian, uint32(0))
	writeFileBytes(t, filepath.Join(root, "bomb.png"), bomb.Bytes())
	if _, err := f.ReadImage("", "bomb.png"); err == nil {
		t.Fatal("expected oversized pixel-count PNG to be rejected")
	}
}

func TestReadImageResizeAlphaAndFormatConversion(t *testing.T) {
	root := t.TempDir()
	f := New(root, paragraphs)

	// 1. Oversized opaque image (2400x1200) scales down to 1568x784.
	large := encodeNoisyPNG(t, 2400, 1200)
	writeFileBytes(t, filepath.Join(root, "large.png"), large)
	got, err := f.ReadImage("", "large.png")
	if err != nil {
		t.Fatalf("ReadImage large: %v", err)
	}
	if got.Width != 2400 || got.Height != 1200 || got.OutWidth != 1568 || got.OutHeight != 784 {
		t.Fatalf("unexpected scaled dimensions: %+v", got)
	}
	if len(got.Data) == 0 || len(got.Data) > MaxEncodedImageBytes {
		t.Fatalf("unexpected encoded size %d", len(got.Data))
	}

	// 2. Transparent PNG (1800x900) scales down and stays PNG with alpha preserved.
	alpha := encodeSolidPNG(t, 1800, 900, color.NRGBA{R: 10, G: 20, B: 30, A: 128})
	writeFileBytes(t, filepath.Join(root, "alpha.png"), alpha)
	gotAlpha, err := f.ReadImage("", "alpha.png")
	if err != nil {
		t.Fatalf("ReadImage alpha: %v", err)
	}
	if gotAlpha.MIMEType != "image/png" || gotAlpha.OutWidth != 1568 || gotAlpha.OutHeight != 784 {
		t.Fatalf("unexpected alpha output: mime=%q out=%dx%d", gotAlpha.MIMEType, gotAlpha.OutWidth, gotAlpha.OutHeight)
	}
	decodedAlpha, err := png.Decode(bytes.NewReader(gotAlpha.Data))
	if err != nil {
		t.Fatalf("decode output alpha PNG: %v", err)
	}
	_, _, _, a := decodedAlpha.At(100, 100).RGBA()
	if a == 0xffff {
		t.Fatalf("expected alpha transparency to be preserved, got opaque alpha=%d", a)
	}

	// 3. BMP and GIF are transcoded into PNG/JPEG.
	bmpImg := image.NewRGBA(image.Rect(0, 0, 32, 24))
	var bmpBuf bytes.Buffer
	if err := bmp.Encode(&bmpBuf, bmpImg); err != nil {
		t.Fatalf("bmp.Encode: %v", err)
	}
	writeFileBytes(t, filepath.Join(root, "sample.bmp"), bmpBuf.Bytes())
	gotBMP, err := f.ReadImage("", "sample.bmp")
	if err != nil {
		t.Fatalf("ReadImage bmp: %v", err)
	}
	if gotBMP.MIMEType != "image/jpeg" && gotBMP.MIMEType != "image/png" {
		t.Fatalf("unexpected bmp mime: %q", gotBMP.MIMEType)
	}

	pal := image.NewPaletted(image.Rect(0, 0, 20, 20), color.Palette{color.Black, color.White})
	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, pal, nil); err != nil {
		t.Fatalf("gif.Encode: %v", err)
	}
	writeFileBytes(t, filepath.Join(root, "anim.gif"), gifBuf.Bytes())
	gotGIF, err := f.ReadImage("", "anim.gif")
	if err != nil {
		t.Fatalf("ReadImage gif: %v", err)
	}
	if gotGIF.MIMEType != "image/jpeg" && gotGIF.MIMEType != "image/png" {
		t.Fatalf("unexpected gif mime: %q", gotGIF.MIMEType)
	}
}

func TestReadImageExternalSelectionMode(t *testing.T) {
	parent := t.TempDir()
	docDir := filepath.Join(parent, "folder")
	otherDir := filepath.Join(parent, "other")
	smallPNG := encodeSolidPNG(t, 16, 16, color.NRGBA{R: 0, G: 200, B: 0, A: 255})

	docFull := filepath.Join(docDir, "note.md")
	writeFileBytes(t, docFull, []byte("# External"))
	writeFileBytes(t, filepath.Join(docDir, "assets", "ok.png"), smallPNG)
	writeFileBytes(t, filepath.Join(otherDir, "secret.png"), smallPNG)

	f := New(t.TempDir(), paragraphs)
	f.SetFiles(map[string]string{"note.md": docFull})

	got, err := f.ReadImage("note.md", "assets/ok.png")
	if err != nil {
		t.Fatalf("external ReadImage: %v", err)
	}
	if got.Path != "assets/ok.png" || !bytes.Equal(got.Data, smallPNG) {
		t.Fatalf("unexpected external image: %+v", got)
	}
	if _, err := f.ReadImage("note.md", "../other/secret.png"); !errors.Is(err, vault.ErrOutside) {
		t.Fatalf("expected ErrOutside in external mode, got %v", err)
	}
}
