package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/clipper"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	webClipSessionName  = "arcmd-web-clip"
	webClipLoadTimeout  = 30 * time.Second
	webClipPollInterval = 600 * time.Millisecond
)

const webClipScrollScript = `new Promise((resolve) => {
  const step = Math.max(400, innerHeight);
  let y = 0;
  const timer = setInterval(() => {
    y += step;
    scrollTo(0, y);
    if (y >= document.documentElement.scrollHeight || y > step * 30) {
      clearInterval(timer);
      scrollTo(0, 0);
      resolve(true);
    }
  }, 120);
});`

type webClipModalState struct {
	open           bool
	dir            string
	rawURL         string
	downloadImages bool
	busy           bool
	stage          string
	errMsg         string
	needsLogin     bool
	loginURL       string
	focusPending   bool
	seq            uint64
	cancel         context.CancelFunc
}

type downloadedClipImage struct {
	url  string
	data []byte
	ext  string
}

func (a *App) openWebClipModal(dir, prefill string) {
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() {
		a.notify("请在普通空间中导入网页笔记。")
		return
	}
	m := &a.webClipModal
	m.open = true
	m.dir = cleanRelDir(dir)
	if !m.busy {
		m.rawURL = strings.TrimSpace(prefill)
		m.downloadImages = true
		m.stage = ""
		m.errMsg = ""
		m.needsLogin = false
		m.loginURL = ""
	} else if trimmed := strings.TrimSpace(prefill); trimmed != "" {
		m.rawURL = trimmed
	}
	m.focusPending = true
}

func (a *App) closeWebClipModal() {
	m := &a.webClipModal
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.seq++
	m.busy = false
	m.stage = ""
	m.open = false
}

func (a *App) webClipSession() *mygo.Session {
	if a.webClipSess == nil {
		a.webClipSess = mygo.NewSession(webClipSessionName)
	}
	return a.webClipSess
}

func configureClipBrowserPage(pg *mygo.Page) {
	if pg == nil {
		return
	}
	pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	pg.OnWillDownload(func(e *mygo.DownloadEvent) {
		e.PreventDefault()
	})
	pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !clipper.IsAllowedNavigation(e.URL) {
			e.PreventDefault()
		}
	})
}

func (a *App) openWebClipLoginWindow(rawURL string) {
	parsed, err := clipper.ParseClipURL(rawURL)
	if err != nil {
		a.webClipModal.errMsg = i18n.T(err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if clipper.ResolvesToBlockedAddress(ctx, parsed.Hostname()) {
		a.webClipModal.errMsg = i18n.T("该域名指向本机或局域网地址，不能剪藏")
		return
	}
	if a.openWebClipLogin != nil {
		a.openWebClipLogin(parsed.String())
		return
	}
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:  i18n.T("登录网站 · ArcMD 剪藏浏览器"),
		Width:  1100,
		Height: 800,
		URL:    parsed.String(),
		Page: mygo.PageOptions{
			Session:   a.webClipSession(),
			Untrusted: true,
			UserAgent: clipper.BrowserUserAgent,
		},
	})
	pg := w.Page()
	configureClipBrowserPage(pg)
	pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if req.UserInitiated && clipper.IsAllowedNavigation(req.URL) {
			_ = pg.LoadURL(req.URL)
		}
		return nil
	})
}

func (a *App) fetchWebClipViaBrowser(ctx context.Context, rawURL string) (clipper.WebClipPage, error) {
	parsed, err := clipper.ParseClipURL(rawURL)
	if err != nil {
		return clipper.WebClipPage{}, err
	}
	if clipper.ResolvesToBlockedAddress(ctx, parsed.Hostname()) {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrBlocked, i18n.T("该域名指向本机或局域网地址，不能剪藏"))
	}

	a.webClipMu.Lock()
	defer a.webClipMu.Unlock()

	if err := ctx.Err(); err != nil {
		return clipper.WebClipPage{}, err
	}

	w := mygo.NewWindow(mygo.WindowOptions{
		Hidden: true,
		Width:  1280,
		Height: 900,
		Page: mygo.PageOptions{
			Session:              a.webClipSession(),
			Untrusted:            true,
			BackgroundThrottling: mygo.ThrottlingOff,
			UserAgent:            clipper.BrowserUserAgent,
		},
	})
	defer w.Destroy()

	pg := w.Page()
	pg.SetAudioMuted(true)
	configureClipBrowserPage(pg)
	pg.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })

	var (
		loadMu  sync.Mutex
		loadErr *mygo.LoadError
	)
	offFail := pg.OnDidFailLoad(func(le *mygo.LoadError) {
		if le == nil || le.Code == -3 {
			return
		}
		loadMu.Lock()
		if loadErr == nil {
			loadErr = le
		}
		loadMu.Unlock()
	})
	defer offFail()

	if err := pg.LoadURL(parsed.String()); err != nil {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrLoadFailed, fmt.Sprintf("%s：%v", i18n.T("网页打开失败"), err))
	}

	deadline := time.Now().Add(webClipLoadTimeout)
	prevLen := -1
	scrolled := false

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return clipper.WebClipPage{}, ctx.Err()
		case <-time.After(webClipPollInterval):
		}

		loadMu.Lock()
		curLoadErr := loadErr
		loadMu.Unlock()
		if curLoadErr != nil {
			msg := curLoadErr.Description
			if msg == "" {
				msg = fmt.Sprintf("code %d", curLoadErr.Code)
			}
			return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrLoadFailed, fmt.Sprintf("%s：%s", i18n.T("网页打开失败"), msg))
		}

		length := evalClipBodyLength(ctx, pg)
		if length > 0 && !scrolled {
			scrolled = true
			evalCtx, evalCancel := context.WithTimeout(ctx, 4*time.Second)
			_, _ = pg.EvalContext(evalCtx, webClipScrollScript)
			evalCancel()
			continue
		}
		if length > 0 && length == prevLen && !pg.IsLoading() {
			break
		}
		prevLen = length
	}

	loadMu.Lock()
	curLoadErr := loadErr
	loadMu.Unlock()
	if curLoadErr != nil {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrLoadFailed, fmt.Sprintf("%s：%s", i18n.T("网页打开失败"), curLoadErr.Description))
	}
	if prevLen <= 0 && evalClipBodyLength(ctx, pg) <= 0 {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrTimeout, i18n.T("网页加载超时"))
	}

	rawExtracted, err := pg.EvalContext(ctx, clipper.DefuddleExtractorJS())
	if err != nil {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrExtractFailed, fmt.Sprintf("%s：%v", i18n.T("提取正文失败"), err))
	}
	return buildClipPageFromEval(parsed.String(), pg.URL(), rawExtracted)
}

func evalClipBodyLength(ctx context.Context, pg *mygo.Page) int {
	evalCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	v, err := pg.EvalContext(evalCtx, "document.readyState === 'loading' ? 0 : (document.body?.innerText.length ?? 0)")
	if err != nil {
		return 0
	}
	return intFromAny(v)
}

func buildClipPageFromEval(origURL, pageURL string, raw any) (clipper.WebClipPage, error) {
	obj, ok := raw.(map[string]any)
	if !ok || obj == nil {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrEmpty, i18n.T("没有找到网页正文，可能需要登录或页面是空的"))
	}
	finalURL := strFromAny(obj["finalUrl"])
	if finalURL == "" {
		finalURL = pageURL
	}
	if finalURL == "" {
		finalURL = origURL
	}
	title := strFromAny(obj["title"])
	wordCount := intFromAny(obj["wordCount"])
	if clipper.IsAccessGate(finalURL, title, wordCount) {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrNeedsLogin, i18n.T("网站要求登录或人机验证，请在剪藏浏览器中登录后重试"))
	}
	rawContent := strFromAny(obj["content"])
	if strings.TrimSpace(rawContent) == "" {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrEmpty, i18n.T("没有找到网页正文，可能需要登录或页面是空的"))
	}
	md := clipper.CleanClipMarkdown(rawContent)
	if len(md) > clipper.MaxClipMarkdownBytes {
		return clipper.WebClipPage{}, clipper.NewWebClipError(clipper.ErrTooLarge, i18n.T("网页正文超过 2 MiB，暂不支持剪藏"))
	}
	return clipper.WebClipPage{
		URL:         origURL,
		FinalURL:    finalURL,
		Title:       title,
		Author:      strFromAny(obj["author"]),
		Published:   strFromAny(obj["published"]),
		Site:        strFromAny(obj["site"]),
		Description: strFromAny(obj["description"]),
		Language:    strFromAny(obj["language"]),
		WordCount:   wordCount,
		Markdown:    md,
		Images:      clipper.CollectImageURLs(md),
	}, nil
}

func strFromAny(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func intFromAny(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

func (a *App) startWebClipImport() {
	m := &a.webClipModal
	if m.busy {
		return
	}
	sp := a.state.ActiveSpace()
	if sp == nil || sp.IsExternal() {
		m.errMsg = i18n.T("请在普通空间中导入网页笔记。")
		return
	}
	parsed, err := clipper.ParseClipURL(m.rawURL)
	if err != nil {
		m.errMsg = i18n.T(err.Error())
		m.needsLogin = false
		return
	}

	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	m.cancel = cancel
	m.seq++
	runSeq := m.seq
	m.busy = true
	m.errMsg = ""
	m.needsLogin = false
	m.loginURL = parsed.String()
	m.stage = i18n.T("正在打开并提取网页正文…")

	spID := sp.ID
	dir := m.dir
	downloadImages := m.downloadImages
	targetURL := parsed.String()
	fetchFn := a.webClipFetch
	if fetchFn == nil {
		fetchFn = a.fetchWebClipViaBrowser
	}
	imgClient := a.webClipImageClient
	post := a.asyncPost()

	run := func() {
		defer cancel()
		page, fetchErr := fetchFn(ctx, targetURL)
		if fetchErr != nil {
			applyErr := func() {
				if a.webClipModal.seq != runSeq {
					return
				}
				a.webClipModal.busy = false
				a.webClipModal.stage = ""
				a.webClipModal.cancel = nil
				var wcErr *clipper.WebClipError
				a.webClipModal.needsLogin = errors.As(fetchErr, &wcErr) && wcErr.Code == clipper.ErrNeedsLogin
				a.webClipModal.errMsg = i18n.T(fetchErr.Error())
			}
			if post != nil {
				post(applyErr)
			} else {
				applyErr()
			}
			return
		}

		var downloaded []downloadedClipImage
		failedImgs := 0
		if downloadImages && len(page.Images) > 0 {
			if post != nil {
				n := len(page.Images)
				post(func() {
					if a.webClipModal.seq == runSeq {
						a.webClipModal.stage = fmt.Sprintf(i18n.T("正在下载 %d 张图片到本地…"), n)
					}
				})
			}
			if imgClient == nil {
				imgClient = clipper.NewSafeImageClient(false)
			}
			referer := page.FinalURL
			if referer == "" {
				referer = targetURL
			}
			var mu sync.Mutex
			items := make([]downloadedClipImage, len(page.Images))
			_, _, failedImgs = clipper.DownloadImages(ctx, imgClient, referer, page.Images, func(idx int, imgURL string, data []byte, ext string) (string, error) {
				mu.Lock()
				items[idx] = downloadedClipImage{url: imgURL, data: data, ext: ext}
				mu.Unlock()
				return fmt.Sprintf("pending-%d", idx), nil
			})
			for _, it := range items {
				if len(it.data) > 0 {
					downloaded = append(downloaded, it)
				}
			}
		}

		finish := func() {
			a.finishWebClipImport(runSeq, spID, dir, page, downloaded, failedImgs)
		}
		if post != nil {
			post(finish)
		} else {
			finish()
		}
	}

	if post != nil {
		go run()
	} else {
		run()
	}
}

func (a *App) finishWebClipImport(runSeq uint64, spID, dir string, page clipper.WebClipPage, downloaded []downloadedClipImage, failedImgs int) {
	m := &a.webClipModal
	if m.seq != runSeq {
		return
	}
	m.busy = false
	m.stage = ""
	m.cancel = nil

	sp := a.state.Get(spID)
	if sp == nil || sp.IsExternal() {
		m.errMsg = i18n.T("目标空间不可用，无法写入导入的笔记。")
		return
	}

	title := clipper.SafeDocTitle(page.Title)
	finalRel, err := vault.CreateFile(sp.Root, dir, title, ".md", "")
	if err != nil {
		m.errMsg = fmt.Sprintf(i18n.T("导入网页笔记失败。%v"), err)
		return
	}
	docDir := cleanRelDir(path.Dir(finalRel))

	replacements := make(map[string]string, len(downloaded))
	savedImgs := 0
	for i, img := range downloaded {
		safeName := fmt.Sprintf("clip-%02d%s", i+1, img.ext)
		relURL, _, assetErr := a.writeSpaceImageAsset(sp, docDir, finalRel, safeName, img.data)
		if assetErr != nil {
			failedImgs++
			continue
		}
		replacements[img.url] = relURL
		savedImgs++
	}

	bodyMD := clipper.RewriteImageURLs(page.Markdown, replacements)
	now := time.Now()
	fullMD := a.formatNewMarkdown(clipper.BuildClipDocumentMarkdown(page, bodyMD, now))
	if err := vault.Write(sp.Root, finalRel, fullMD); err != nil {
		if full, rErr := vault.Resolve(sp.Root, finalRel); rErr == nil {
			_ = os.Remove(full)
		}
		m.errMsg = fmt.Sprintf(i18n.T("导入网页笔记失败。%v"), err)
		return
	}

	_ = history.Record(a.historyRoot(sp), finalRel, fullMD, now, false)
	a.noteExternalWrite(sp, finalRel)
	if dir != "" {
		sp.SetExpanded(dir, true)
		a.saveState()
	}
	a.clearPicks("")
	delete(a.pageTrees, sp.ID)
	a.refreshTree()
	a.refreshSearch()
	if a.state.ActiveSpace() != sp {
		a.switchSpaceOnly(sp.ID)
	}
	a.openIn(sp, finalRel)

	m.open = false
	m.rawURL = ""
	m.errMsg = ""
	m.needsLogin = false
	m.loginURL = ""

	docTitle := vault.Title(finalRel)
	switch {
	case savedImgs > 0 && failedImgs > 0:
		a.notify("已导入「%s」，%d 张图片已保存到本地，%d 张保留原链接。", docTitle, savedImgs, failedImgs)
	case savedImgs > 0:
		a.notify("已导入「%s」，%d 张图片已保存到本地。", docTitle, savedImgs)
	default:
		a.notify("已导入「%s」。", docTitle)
	}
}

func (a *App) webClipModalView(c *ui.Context) {
	m := &a.webClipModal
	if !m.open {
		return
	}
	a.spaceModal(c, "web-clip-modal", &m.open, func(t *ui.Theme) {
		ui.Column(c.Key("web-clip-modal-body")).Width(modalBodyWidth(c, 440)).Gap(12).Children(func() {
			ui.Row(c.Key("web-clip-head")).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, i18n.T("导入网页笔记")).FontSize(16).FontWeight(600).Grow(1)
				closeBtn := iconButton(c, "web-clip-close", iconX, i18n.T("关闭"), i18n.T("关闭"), false)
				if closeBtn.Clicked() {
					a.closeWebClipModal()
				}
			})

			ui.Text(c, i18n.T("粘贴网页或分享链接")).FontSize(12.5).TextColor(t.TextMuted)

			in := a.textArea(c.Key("web-clip-url-input"), &m.rawURL).
				Lines(3, 5).WidthPercent(100).Disabled(m.busy).
				Placeholder(i18n.T("例如 https://example.com/article 或分享口令…")).
				Label(i18n.T("网页或分享链接"))
			if m.focusPending && !m.busy {
				in.Focus(ui.FocusOptions{PreventScroll: true})
				m.focusPending = false
			}
			if in.Changed() && m.errMsg != "" {
				m.errMsg = ""
				m.needsLogin = false
			}
			if !m.busy && strings.TrimSpace(m.rawURL) != "" &&
				((in.Focused() && !in.Composing() && c.Modifiers() == 0 && c.Shortcut(0, ui.KeyEnter)) ||
					in.Shortcut(ui.Cmd, ui.KeyEnter)) {
				m.rawURL = strings.TrimRight(m.rawURL, "\r\n")
				a.startWebClipImport()
				return
			}

			ui.Checkbox(c.Key("web-clip-download-images"), &m.downloadImages, i18n.T("本次导入时下载图片到本地")).Disabled(m.busy)

			if m.busy && m.stage != "" {
				ui.Text(c, m.stage).FontSize(12.5).TextColor(t.TextMuted)
			}
			if m.errMsg != "" {
				ui.Column(c.Key("web-clip-error")).Gap(8).Padding(10, 12).Radius(10).
					Background(t.Danger.Alpha(0.10)).Border(1, t.Danger.Alpha(0.32)).Children(func() {
					ui.Text(c, m.errMsg).FontSize(12.5).TextColor(t.Danger)
					if m.needsLogin {
						loginTarget := m.loginURL
						if loginTarget == "" {
							loginTarget = m.rawURL
						}
						ui.Row(c).Justify(ui.Start).Children(func() {
							if a.button(c, "web-clip-login", i18n.T("在剪藏浏览器中登录"), sbtnSecondary, false).Clicked() {
								a.openWebClipLoginWindow(loginTarget)
							}
						})
					}
				})
			}

			ui.Row(c.Key("web-clip-actions")).Gap(8).Justify(ui.End).Children(func() {
				if a.button(c, "web-clip-cancel", i18n.T("取消"), sbtnSecondary, false).Clicked() {
					a.closeWebClipModal()
				}
				importDisabled := m.busy || strings.TrimSpace(m.rawURL) == ""
				importLabel := i18n.T("导入")
				if m.busy {
					importLabel = i18n.T("导入中…")
				}
				if a.button(c, "web-clip-submit", importLabel, sbtnPrimary, importDisabled).Clicked() {
					a.startWebClipImport()
				}
			})
		})
	})
}
