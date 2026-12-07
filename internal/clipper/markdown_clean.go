package clipper

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// redirectWrappers maps known site redirect hosts to the query parameter
// carrying the real target URL.
var redirectWrappers = map[string]string{
	"sspai.com":       "target",
	"link.zhihu.com":  "target",
	"link.juejin.cn":  "target",
	"link.csdn.net":   "target",
	"www.jianshu.com": "url",
	"weibo.cn":        "u",
}

// textOnlyHosts are auto-generated search/recommendation links that should keep
// the anchor text while stripping the noisy URL.
var textOnlyHosts = map[string]bool{
	"zhida.zhihu.com": true,
}

var (
	clipTrackingParamRe = regexp.MustCompile(`(?i)^(?:utm_\w+|spm|gclid|fbclid|mc_cid|mc_eid|zd_token|zhida_source)$`)
	// Matches Markdown links or images: (!?) [text] ( <url> "title" )
	// Supports one level of nested brackets inside text and one level of parens inside url.
	mdLinkPattern = regexp.MustCompile(`(!?)\[((?:[^\[\]]|\[[^\]]*\])*)\]\((<?)(https?://(?:[^\s()<>]|\([^\s()<>]*\))+)(>?)((?:\s+"[^"]*")?)\)`)
	multiBlankRe  = regexp.MustCompile(`\n{3,}`)
)

// CleanClipMarkdown normalizes links in extracted web-clip Markdown: unwraps
// redirect wrappers (Zhihu, Juejin, CSDN, Jianshu, SSPai, Weibo), removes
// search-referral links while preserving text, strips tracking query params,
// and collapses excessive blank lines.
func CleanClipMarkdown(markdown string) string {
	cleaned := mdLinkPattern.ReplaceAllStringFunc(markdown, func(match string) string {
		parts := mdLinkPattern.FindStringSubmatch(match)
		if len(parts) < 7 {
			return match
		}
		bang, text, open, href, closeBr, title := parts[1], parts[2], parts[3], parts[4], parts[5], parts[6]
		if bang != "" {
			return match
		}
		u := parseHTTPURL(href)
		if u == nil {
			return match
		}
		if textOnlyHosts[strings.ToLower(u.Hostname())] {
			return text
		}
		target := cleanClipLinkURL(unwrapRedirect(u))
		return "[" + text + "](" + open + target + closeBr + title + ")"
	})
	cleaned = strings.TrimSpace(multiBlankRe.ReplaceAllString(cleaned, "\n\n"))
	if cleaned == "" {
		return ""
	}
	return cleaned + "\n"
}

// CollectImageURLs returns deduplicated http(s) image URLs referenced in
// markdown in appearance order, capped at maxWebClipImages.
func CollectImageURLs(markdown string) []string {
	seen := make(map[string]bool)
	var urls []string
	for _, parts := range mdLinkPattern.FindAllStringSubmatch(markdown, -1) {
		if len(parts) < 5 || parts[1] != "!" {
			continue
		}
		imgURL := parts[4]
		if imgURL == "" || seen[imgURL] {
			continue
		}
		seen[imgURL] = true
		urls = append(urls, imgURL)
		if len(urls) >= maxWebClipImages {
			break
		}
	}
	return urls
}

// RewriteImageURLs replaces downloaded remote image URLs in markdown with
// their local relative paths while preserving alt text and optional titles.
func RewriteImageURLs(markdown string, replacements map[string]string) string {
	if len(replacements) == 0 {
		return markdown
	}
	return mdLinkPattern.ReplaceAllStringFunc(markdown, func(match string) string {
		parts := mdLinkPattern.FindStringSubmatch(match)
		if len(parts) < 7 || parts[1] != "!" {
			return match
		}
		localPath, ok := replacements[parts[4]]
		if !ok || localPath == "" {
			return match
		}
		return "![" + parts[2] + "](" + localPath + parts[6] + ")"
	})
}

func unwrapRedirect(u *url.URL) *url.URL {
	host := strings.ToLower(u.Hostname())
	param, ok := redirectWrappers[host]
	if !ok {
		return u
	}
	if host == "sspai.com" && u.Path != "/link" {
		return u
	}
	if host == "www.jianshu.com" && !strings.HasPrefix(u.Path, "/go-wild") {
		return u
	}
	if host == "weibo.cn" && u.Path != "/sinaurl" {
		return u
	}
	target := parseHTTPURL(u.Query().Get(param))
	if target == nil {
		return u
	}
	return target
}

func cleanClipLinkURL(u *url.URL) string {
	q := u.Query()
	changed := false
	for key := range q {
		if clipTrackingParamRe.MatchString(key) {
			q.Del(key)
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return readableClipURL(u.String())
}

func readableClipURL(href string) string {
	decoded, err := url.PathUnescape(href)
	if err != nil {
		return href
	}
	// Restore percent-encoded unicode while keeping Markdown-ambiguous characters escaped.
	var b strings.Builder
	b.Grow(len(decoded))
	for i := 0; i < len(decoded); i++ {
		ch := decoded[i]
		if ch <= 0x20 || ch == '(' || ch == ')' || ch == '<' || ch == '>' {
			fmt.Fprintf(&b, "%%%02X", ch)
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func parseHTTPURL(raw string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil
	}
	s := strings.ToLower(u.Scheme)
	if s != "http" && s != "https" || u.Host == "" {
		return nil
	}
	return u
}
