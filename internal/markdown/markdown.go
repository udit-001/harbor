package markdown

import (
	"bytes"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

// md is the shared goldmark instance, configured with the link renderer that
// applies the URL allowlist. Package-private — callers use Render.
var md = goldmark.New(
	goldmark.WithExtensions(
		extension.Table,
		&linkRenderer{},
	),
)

// Render converts markdown to HTML. On a render error (essentially
// unreachable for valid markdown input) it returns a generic fallback so
// callers never need to handle the error path individually.
func Render(text string) string {
	var buf bytes.Buffer
	if err := md.Convert([]byte(text), &buf); err != nil {
		return "<p>Content unavailable.</p>"
	}
	return buf.String()
}
