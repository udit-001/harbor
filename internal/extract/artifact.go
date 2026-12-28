package extract

import (
	"fmt"
	"path/filepath"
	"strings"
)

// The canonical artifact-format vocabulary. Every consumer — db validation,
// CLI inference, serving content types — reads from here; adding a format is
// one edit in this file plus whatever serving behavior it needs.
const (
	ArtifactHTML       = "html"
	ArtifactMarkdown   = "markdown"
	ArtifactPDF        = "pdf"
	ArtifactText       = "text"
	ArtifactSVG        = "svg"
	ArtifactImage      = "image"
	ArtifactExcalidraw = "excalidraw"
)

// AllArtifactFormats is the closed set, in family order.
var AllArtifactFormats = []string{ArtifactHTML, ArtifactMarkdown, ArtifactPDF, ArtifactText, ArtifactSVG, ArtifactImage, ArtifactExcalidraw}

// artifactFormats maps file extensions (lower-cased, with dot) to the artifact
// formats Harbor's library accepts. These are the byte formats the learn-tool
// detector never needed; they join the source-document formats in ArtifactFormat.
var artifactFormats = map[string]string{
	".svg": "svg",
	".png": "image", ".jpg": "image", ".jpeg": "image", ".gif": "image", ".webp": "image", ".bmp": "image",
	".excalidraw": "excalidraw",
}

// ArtifactFormat resolves an artifact's format from its source file:
// explicit override wins, then extension, then the Detect() sniffing
// (extension + magic bytes) the learn-tool extraction already uses.
// Returns "" when the format cannot be determined — callers decide whether
// that's an error. The knowledge of "which file kinds exist" lives here, in
// the extract package; nothing upstream re-derives it.
func ArtifactFormat(source, override string) string {
	if override != "" {
		return override
	}
	if f, ok := artifactFormats[strings.ToLower(filepath.Ext(source))]; ok {
		return f
	}
	switch Detect(source) {
	case FormatHTML:
		return ArtifactHTML
	case FormatMarkdown:
		return ArtifactMarkdown
	case FormatPDF:
		return ArtifactPDF
	case FormatText:
		return ArtifactText
	}
	return ""
}

// IndexRev identifies the current page-text derivation. Bump it whenever
// ArtifactBodyText produces different text for the same bytes: every page
// stamped with an older revision is re-derived from its stored file by the next
// repair pass, so a fix to extraction reaches the library that already exists.
const IndexRev = 2

// NoTextError reports that a format different from the bytes' established
// format extracted no index text from non-empty bytes. ArtifactBodyText refuses
// the change so a page cannot be written with an empty body.
type NoTextError struct {
	Format string
	Bytes  int
}

func (e *NoTextError) Error() string {
	return fmt.Sprintf("format %q extracted no text from %d non-empty bytes", e.Format, e.Bytes)
}

// ArtifactBodyText extracts the text a page contributes to the index, using the
// resolved artifact format. This is the only function that shapes page text:
// one path per format, every path through Sanitize, so the index cannot be
// fed a different shape than the one tested here. baseFormat is the format the
// bytes already belong to: the format Harbor infers from the source, or the
// page's current format when only the format changes. A format that differs
// from baseFormat returns *NoTextError when extraction yields no text from
// non-empty bytes; a matching format may have an empty body. An image has no
// text path and is never refused. PDF extraction uses the source path for its
// parser and optional fallback.
func ArtifactBodyText(source, format, baseFormat string, data []byte) (string, error) {
	var text string
	switch format {
	case ArtifactHTML, ArtifactSVG:
		text = FromHTMLFaithful(decodeText(data))
	case ArtifactText:
		text = decodeText(data)
	case ArtifactMarkdown:
		text = faithfulMarkdownText(data)
	case ArtifactExcalidraw:
		text = excalidrawText(data)
	case ArtifactPDF:
		text, _, _, _ = extractPDF(source)
	}
	text = strings.TrimSpace(Sanitize(text))
	if text == "" && len(data) > 0 && format != baseFormat && format != ArtifactImage {
		return "", &NoTextError{Format: format, Bytes: len(data)}
	}
	return text, nil
}

// ValidArtifactFormat reports whether f is one of Harbor's artifact formats.
func ValidArtifactFormat(f string) bool {
	for _, known := range AllArtifactFormats {
		if known == f {
			return true
		}
	}
	return false
}
