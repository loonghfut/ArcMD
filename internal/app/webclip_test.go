package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/clipper"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func TestWebClipModalEntryImportAndImageLocalization(t *testing.T) {
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xDE, 0x00, 0x00, 0x00, 0x0C, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xD7, 0x63, 0xF8, 0xCF, 0xC0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xDD, 0x8D,
		0xB0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E,
		0x44, 0xAE, 0x42, 0x60, 0x82,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	a, tt := newTestApp(t)
	tt.SetSize(1280, 820)
	tt.Frame()

	// 1. Pasting a URL into the creation modal offers "从链接导入笔记" and opens the Web Clip modal prefilled.
	if err := tt.Click("新建"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("从网页链接导入…") {
		t.Fatalf("newModal missing web clip item: %v", tt.Texts())
	}
	a.newModal.query = "https://example.com/posts/arcmd-intro"
	tt.Frame()
	if !tt.HasText("从链接导入") {
		t.Fatalf("expected URL paste shortcut in newModal: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !a.webClipModal.open || a.webClipModal.rawURL != "https://example.com/posts/arcmd-intro" {
		t.Fatalf("expected webClipModal open & prefilled, got %+v", a.webClipModal)
	}
	if !a.modalBlocksSidebarKeys() {
		t.Fatal("webClipModal should block sidebar keys while open")
	}

	// 2. Replace with share copy containing a URL + inject mock browser fetch + test image client.
	imgURL := srv.URL + "/hero.png"
	var fetchedURL string
	a.webClipImageClient = clipper.NewSafeImageClient(true)
	a.webClipFetch = func(ctx context.Context, rawURL string) (clipper.WebClipPage, error) {
		fetchedURL = rawURL
		return clipper.WebClipPage{
			URL:       rawURL,
			FinalURL:  "https://example.com/posts/arcmd-intro",
			Title:     "原生网页剪藏测试",
			Site:      "Example",
			Author:    "Tester",
			Published: "2026-12-06",
			Markdown:  "这是正文段落。\n\n![题图](" + imgURL + ")\n",
			Images:    []string{imgURL},
		}, nil
	}
	a.webClipModal.rawURL = "【推荐阅读】来看看这篇文章 https://example.com/posts/arcmd-intro?utm_source=share，非常不错！"
	tt.Frame()

	if err := tt.Click("导入"); err != nil {
		t.Fatalf("click 导入: %v", err)
	}
	tt.Frame()

	if fetchedURL != "https://example.com/posts/arcmd-intro?utm_source=share" {
		t.Fatalf("expected extracted share URL, got %q", fetchedURL)
	}
	if a.webClipModal.open {
		t.Fatalf("expected modal closed after import, err=%q", a.webClipModal.errMsg)
	}
	if a.doc == nil || vault.Title(a.doc.rel) != "原生网页剪藏测试" {
		t.Fatalf("expected imported document opened, got %+v", a.doc)
	}
	content, err := vault.Read(root(a), a.doc.rel)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, `source: "https://example.com/posts/arcmd-intro"`) {
		t.Fatalf("missing frontmatter source in:\n%s", content)
	}
	if strings.Contains(content, imgURL) || !strings.Contains(content, "assets/clip-01.png") {
		t.Fatalf("expected image localized to assets/clip-01.png, got:\n%s", content)
	}
	if _, err := os.Stat(filepath.Join(root(a), "assets", "clip-01.png")); err != nil {
		t.Fatalf("expected downloaded image file on disk: %v", err)
	}
}

func TestWebClipNeedsLoginShowsBrowserLoginButton(t *testing.T) {
	a, tt := newTestApp(t)
	tt.SetSize(1280, 820)
	tt.Frame()

	var loginOpened string
	a.openWebClipLogin = func(u string) { loginOpened = u }
	a.webClipFetch = func(ctx context.Context, rawURL string) (clipper.WebClipPage, error) {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrNeedsLogin, "网站要求登录或人机验证，请在剪藏浏览器中登录后重试")
	}

	a.openWebClipModal("", "https://zhuanlan.zhihu.com/p/12345")
	tt.Frame()
	if err := tt.Click("导入"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if !a.webClipModal.open || !a.webClipModal.needsLogin {
		t.Fatalf("expected modal to stay open with needsLogin=true, got %+v", a.webClipModal)
	}
	if !tt.HasText("在剪藏浏览器中登录") {
		t.Fatalf("expected login button in modal, texts=%v", tt.Texts())
	}
	if err := tt.Click("在剪藏浏览器中登录"); err != nil {
		t.Fatalf("click login button: %v", err)
	}
	if loginOpened != "https://zhuanlan.zhihu.com/p/12345" {
		t.Fatalf("expected login browser opened for zhihu URL, got %q", loginOpened)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.webClipModal.open {
		t.Fatal("expected Escape to close webClipModal")
	}
}
