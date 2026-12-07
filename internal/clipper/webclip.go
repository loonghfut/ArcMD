package clipper

import (
	"fmt"
	"strings"
	"time"
)

// MaxClipMarkdownBytes caps extracted page Markdown size at 2 MiB.
const MaxClipMarkdownBytes = 2 << 20

// WebClipErrorCode classifies web clipping failures for actionable UI handling.
type WebClipErrorCode string

const (
	ErrInvalidURL    WebClipErrorCode = "invalid_url"
	ErrBlocked       WebClipErrorCode = "blocked"
	ErrLoadFailed    WebClipErrorCode = "load_failed"
	ErrHTTPError     WebClipErrorCode = "http_error"
	ErrNeedsLogin    WebClipErrorCode = "needs_login"
	ErrTimeout       WebClipErrorCode = "timeout"
	ErrEmpty         WebClipErrorCode = "empty"
	ErrTooLarge      WebClipErrorCode = "too_large"
	ErrExtractFailed WebClipErrorCode = "extract_failed"
)

// WebClipError carries a machine-readable code alongside a user-facing message.
type WebClipError struct {
	Code    WebClipErrorCode
	Message string
	Err     error
}

func (e *WebClipError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return string(e.Code)
}

func (e *WebClipError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func newWebClipError(code WebClipErrorCode, msg string) *WebClipError {
	return &WebClipError{Code: code, Message: msg}
}

// NewWebClipError constructs a typed web-clip failure.
func NewWebClipError(code WebClipErrorCode, msg string) *WebClipError {
	return newWebClipError(code, msg)
}

// WebClipPage holds the extracted article content and metadata from a web page.
type WebClipPage struct {
	URL         string
	FinalURL    string
	Title       string
	Author      string
	Published   string
	Site        string
	Description string
	Language    string
	WordCount   int
	Markdown    string
	Images      []string
}

// BuildClipDocumentMarkdown formats an extracted WebClipPage into a clean
// ArcMD Markdown note with YAML frontmatter and an H1 heading (when not
// already present at the top of bodyMD).
func BuildClipDocumentMarkdown(page WebClipPage, bodyMD string, clippedAt time.Time) string {
	var b strings.Builder
	sourceURL := strings.TrimSpace(page.FinalURL)
	if sourceURL == "" {
		sourceURL = strings.TrimSpace(page.URL)
	}
	title := strings.TrimSpace(page.Title)
	if title == "" {
		title = "Untitled Clip"
	}

	var fm []string
	if sourceURL != "" {
		fm = append(fm, fmt.Sprintf("source: %s", yamlQuote(sourceURL)))
	}
	if s := strings.TrimSpace(page.Site); s != "" {
		fm = append(fm, fmt.Sprintf("site: %s", yamlQuote(s)))
	}
	if a := strings.TrimSpace(page.Author); a != "" {
		fm = append(fm, fmt.Sprintf("author: %s", yamlQuote(a)))
	}
	if p := strings.TrimSpace(page.Published); p != "" {
		fm = append(fm, fmt.Sprintf("published: %s", yamlQuote(p)))
	}
	if !clippedAt.IsZero() {
		fm = append(fm, fmt.Sprintf("clipped_at: %s", yamlQuote(clippedAt.Format(time.RFC3339))))
	}
	if len(fm) > 0 {
		b.WriteString("---\n")
		for _, line := range fm {
			b.WriteString(line)
			b.WriteByte('\n')
		}
		b.WriteString("---\n\n")
	}

	trimmedBody := strings.TrimSpace(bodyMD)
	if !startsWithMatchingH1(trimmedBody, title) {
		b.WriteString("# ")
		b.WriteString(title)
		b.WriteString("\n\n")
	}
	if trimmedBody != "" {
		b.WriteString(trimmedBody)
		b.WriteByte('\n')
	}
	return b.String()
}

func startsWithMatchingH1(body, title string) bool {
	if body == "" {
		return false
	}
	firstLine, _, _ := strings.Cut(body, "\n")
	firstLine = strings.TrimSpace(firstLine)
	if !strings.HasPrefix(firstLine, "# ") {
		return false
	}
	h1 := strings.TrimSpace(strings.TrimPrefix(firstLine, "# "))
	return strings.EqualFold(h1, strings.TrimSpace(title))
}

func yamlQuote(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}
