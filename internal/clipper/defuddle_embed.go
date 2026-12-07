// Defuddle bundle (v0.19.6) embedded for in-app web page extraction.
// Defuddle is MIT-licensed: Copyright (c) 2025 Steph Ango (@kepano).

package clipper

import (
	_ "embed"
	"strings"
)

//go:embed defuddle.js
var defuddleBundleJS string

// DefuddleExtractorJS returns an async-function-compatible script for MyGo's
// Page.EvalContext that isolates Defuddle from CommonJS/AMD globals, extracts
// Markdown content and metadata from the live DOM, and returns a plain JSON
// object.
func DefuddleExtractorJS() string {
	var b strings.Builder
	b.Grow(len(defuddleBundleJS) + 512)
	b.WriteString("const module = undefined, exports = undefined, define = undefined;\n")
	b.WriteString(defuddleBundleJS)
	b.WriteString("\nconst Defuddle = (self.Defuddle && (self.Defuddle.default || self.Defuddle)) || globalThis.Defuddle;\n")
	b.WriteString("if (!Defuddle) { return null; }\n")
	b.WriteString("const parsed = new Defuddle(document, { markdown: true, url: location.href }).parse();\n")
	b.WriteString("if (!parsed) { return null; }\n")
	b.WriteString(`return {
  title: parsed.title || document.title || "",
  author: parsed.author || "",
  published: parsed.published || "",
  site: parsed.site || "",
  description: parsed.description || "",
  language: parsed.language || document.documentElement?.lang || "",
  wordCount: typeof parsed.wordCount === "number" ? parsed.wordCount : 0,
  content: parsed.content || "",
  finalUrl: location.href || ""
};`)
	return b.String()
}
