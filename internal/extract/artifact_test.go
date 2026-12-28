package extract

import (
	"errors"
	"strings"
	"testing"
)

// TestArtifactBodyTextKeepsBlockBoundaries is the regression test for words
// that were in a page but could not be found. The index's HTML path used the
// FTS-shaped helper, whose goquery Text() call concatenates block elements, so
// "<h1>Lonely Page</h1><p>nothing else</p>" indexed the single token
// "pagenothing" and a search for "nothing" returned no results.
func TestArtifactBodyTextKeepsBlockBoundaries(t *testing.T) {
	html := []byte(`<html><body><h1>Lonely Page</h1><p>nothing else here</p></body></html>`)
	got, err := ArtifactBodyText("page.html", ArtifactHTML, ArtifactHTML, html)
	if err != nil {
		t.Fatalf("artifact body text: %v", err)
	}

	if strings.Contains(got, "Pagenothing") || strings.Contains(got, "Pagenothingelse") {
		t.Fatalf("block elements were glued into one token: %q", got)
	}
	for _, word := range []string{"Page", "nothing"} {
		if !hasWord(got, word) {
			t.Errorf("body text %q lost the word %q", got, word)
		}
	}
}

// TestArtifactBodyTextSanitizesEveryFormat pins the one exit path: text is
// sanitized no matter which format produced it. The HTML path used to return
// before Sanitize, so a bidi override (the Trojan-Source class, CVE-2021-42574)
// in a page reached the index and, later, the agent's context.
func TestArtifactBodyTextSanitizesEveryFormat(t *testing.T) {
	const bidi = "\u202E"
	cases := []struct {
		name   string
		format string
		data   []byte
	}{
		{"html", ArtifactHTML, []byte("<html><body><p>safe " + bidi + "text</p></body></html>")},
		{"svg", ArtifactSVG, []byte("<svg><text>safe " + bidi + "text</text></svg>")},
		{"text", ArtifactText, []byte("safe " + bidi + "text")},
		{"markdown", ArtifactMarkdown, []byte("# safe " + bidi + "text")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ArtifactBodyText("in."+tc.format, tc.format, tc.format, tc.data)
			if err != nil {
				t.Fatalf("artifact body text: %v", err)
			}
			if strings.ContainsRune(got, '\u202E') {
				t.Errorf("bidi override survived extraction: %q", got)
			}
		})
	}
}

// TestArtifactBodyTextExcalidraw is the regression test for drawings that were
// never searchable: ArtifactBodyText had no case for the format, so every
// excalidraw page stored an empty body and no drawing text could be found.
func TestArtifactBodyTextExcalidraw(t *testing.T) {
	drawing := []byte(`{
	  "type": "excalidraw",
	  "version": 2,
	  "elements": [
	    {"id": "a", "type": "text", "text": "quarterly funnel sketch"},
	    {"id": "b", "type": "rectangle", "x": 10, "y": 10},
	    {"id": "c", "type": "text", "text": "drop-off at pricing"}
	  ],
	  "appState": {}
	}`)

	got, err := ArtifactBodyText("funnel.excalidraw", ArtifactExcalidraw, ArtifactExcalidraw, drawing)
	if err != nil {
		t.Fatalf("artifact body text: %v", err)
	}
	for _, want := range []string{"quarterly funnel sketch", "drop-off at pricing"} {
		if !strings.Contains(got, want) {
			t.Errorf("excalidraw body %q is missing %q", got, want)
		}
	}
	for _, unwanted := range []string{"rectangle", "\"x\"", "appState"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("excalidraw body %q indexed non-text element data %q", got, unwanted)
		}
	}
}

func TestArtifactBodyTextRefusesFormatChangeWithNoText(t *testing.T) {
	htmlBytes := []byte(`<!doctype html><html><body><p>not a pdf</p></body></html>`)
	cases := []struct {
		name   string
		format string
		base   string
		data   []byte
	}{
		{"html bytes claimed as pdf", ArtifactPDF, ArtifactHTML, htmlBytes},
		{"script-only html claimed as pdf", ArtifactPDF, ArtifactHTML, []byte(`<html><body><script>x()</script></body></html>`)},
		{"unparseable excalidraw over html baseline", ArtifactExcalidraw, ArtifactHTML, []byte("not json")},
		{"wrong-typed excalidraw elements", ArtifactExcalidraw, ArtifactHTML, []byte(`{"elements": "nope"}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ArtifactBodyText("in.bin", tc.format, tc.base, tc.data)
			var noText *NoTextError
			if !errors.As(err, &noText) {
				t.Fatalf("ArtifactBodyText = %q, %v, want *NoTextError", got, err)
			}
			if noText.Format != tc.format || noText.Bytes != len(tc.data) {
				t.Errorf("NoTextError = %+v, want format %q and %d bytes", noText, tc.format, len(tc.data))
			}
			if got != "" {
				t.Errorf("body text = %q, want empty alongside the refusal", got)
			}
		})
	}
}

func TestArtifactBodyTextAllowsNoTextWhenFormatMatchesOrIsImage(t *testing.T) {
	cases := []struct {
		name   string
		format string
		base   string
		data   []byte
	}{
		{"empty bytes", ArtifactText, ArtifactText, nil},
		{"script-only html", ArtifactHTML, ArtifactHTML, []byte(`<html><body><script>x()</script></body></html>`)},
		{"shape-only svg", ArtifactSVG, ArtifactSVG, []byte(`<svg><rect width="10" height="10"/></svg>`)},
		{"image", ArtifactImage, ArtifactImage, []byte("\x89PNG\r\n\x1a\nnot words")},
		{"label-free excalidraw", ArtifactExcalidraw, ArtifactExcalidraw, []byte(`{"elements":[{"type":"rectangle"}]}`)},
		{"format change to image", ArtifactImage, ArtifactHTML, []byte(`<html><body><p>words</p></body></html>`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ArtifactBodyText("in."+tc.format, tc.format, tc.base, tc.data)
			if err != nil || got != "" {
				t.Errorf("ArtifactBodyText = %q, %v, want empty and nil", got, err)
			}
		})
	}
}

func hasWord(text, word string) bool {
	for _, f := range strings.FieldsFunc(text, func(r rune) bool {
		return !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) {
		if f == word {
			return true
		}
	}
	return false
}
