package extract

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/ledongthuc/pdf"
)

// Every call into ledongthuc/pdf in this file recovers the panic the library
// raises instead of letting it unwind through ArtifactBodyText, out of `page
// add`, and out of the dashboard, which re-derives page text through
// RepairIndex. The library panics where it should return an error: a broken
// object, a bad xref table and a truncated stream all reach a bare panic.

// extractPDF extracts text from a text-layer PDF. The zero-dependency path is
// the pure-Go ledongthuc/pdf library; when that yields no usable text, or
// skips pages it could not parse (the Go lib reads some PDFs poorly), it
// falls back to the optional poppler `pdftotext` binary when present on PATH
// (LookPath — never a build or hard runtime dependency). PDF ingestion
// therefore works out of the box anywhere, while tricky PDFs are rescued where
// poppler is installed.
func extractPDF(path string) (string, string, int, error) {
	text, method, pages, failedPages, err := pdfGoLib(path)
	if err != nil {
		return "", "", 0, err
	}
	if prefersPoppler(text, failedPages) {
		if _, err := exec.LookPath("pdftotext"); err == nil {
			if out, err := pdftotextText(path); err == nil && textual(out) {
				text, method = out, "pdf-pdftotext"
				if _, err := exec.LookPath("pdfinfo"); err == nil {
					if n, err := pdfinfoPages(path); err == nil && n > 0 {
						pages = n
					}
				}
			}
		}
	}
	return text, method, pages, nil
}

// prefersPoppler reports whether the go-lib extraction is untrustworthy
// enough to prefer the poppler fallback: no usable text at all, or any page
// the go-lib failed to parse (a silent skip leaves the extraction
// incomplete — partial text must not block the fallback).
func prefersPoppler(text string, failedPages int) bool {
	return !textual(text) || failedPages > 0
}

// pdfGoLib extracts via the pure-Go ledongthuc/pdf library (no system deps).
// Page text that fails to parse is skipped and counted in the returned
// failedPages — a partial extraction is a real signal for the caller, not a
// successful one. A zero-text result is valid (the caller tries the poppler
// fallback) and is not an error.
func pdfGoLib(path string) (text string, method string, pages int, failedPages int, err error) {
	f, r, err := openPDF(path)
	if err != nil {
		return "", "", 0, 0, fmt.Errorf("open pdf %s: %w", path, err)
	}
	defer f.Close()
	slots, truncated := pageSlots(r)
	if truncated {
		failedPages++
	}
	var parts []string
	for _, p := range slots {
		if p.V.IsNull() {
			failedPages++
			continue
		}
		t, ok := pageText(p)
		if !ok {
			failedPages++
			continue
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, "\n"), "pdf", len(slots), failedPages, nil
}

// maxPageTreeDepth bounds nesting. A balanced page tree holding a million
// pages is about twenty levels deep, so sixty-four means the structure is not a
// tree: a cycle grows depth without end, and stops here.
const maxPageTreeDepth = 64

// maxPageTreeNodes bounds the nodes a walk visits. A tree with more entries than
// this repeats one subtree into a fan-out bomb rather than declaring pages: the
// walk stops, and the caller reports the extraction incomplete so poppler can
// try. A hundred thousand pages is already hundreds of megabytes of text in
// the search index.
const maxPageTreeNodes = 100_000

// pageSlots lists the pages a PDF's page tree holds, in reading order. A slot
// whose object does not resolve is a zero Page, which the caller counts as a
// failed page. truncated reports that the walk stopped at a bound rather than
// at the end of the tree.
//
// /Count is never consulted. It is a number written in the file, and a hostile
// or broken one used to reach make() as a negative length and the page walk as
// an arbitrary iteration count: -1 crashed `page add`, an absurd value spun it.
// The tree, not its claim, says how many pages exist, and the nodes it actually
// holds say when the walk ends.
func pageSlots(r *pdf.Reader) (slots []pdf.Page, truncated bool) {
	root, ok := safeValue(func() pdf.Value { return r.Trailer().Key("Root").Key("Pages") })
	if !ok {
		return nil, false
	}

	type kind int
	const (
		subtree kind = iota
		leaf
		hole
	)
	type node struct {
		value pdf.Value
		kind  kind
		depth int
	}

	stack := []node{{value: root}}
	for nodes := 0; len(stack) > 0; nodes++ {
		if nodes == maxPageTreeNodes {
			return slots, true
		}
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch it.kind {
		case hole:
			slots = append(slots, pdf.Page{})
		case leaf:
			slots = append(slots, pdf.Page{V: it.value})
		default:
			if it.depth >= maxPageTreeDepth {
				return slots, true
			}
			kids, ok := safeValue(func() pdf.Value { return it.value.Key("Kids") })
			if !ok || kids.IsNull() {
				continue
			}
			// Push in reverse: the stack pops the tree's own reading order.
			for i := kids.Len() - 1; i >= 0; i-- {
				kid, ok := safeValue(func() pdf.Value { return kids.Index(i) })
				if !ok {
					stack = append(stack, node{kind: hole, depth: it.depth + 1})
					continue
				}
				typ, ok := safeValue(func() pdf.Value { return kid.Key("Type") })
				if !ok {
					continue
				}
				switch typ.Name() {
				case "Pages":
					stack = append(stack, node{value: kid, kind: subtree, depth: it.depth + 1})
				case "Page":
					stack = append(stack, node{value: kid, kind: leaf, depth: it.depth + 1})
				}
			}
		}
	}
	return slots, false
}

// pageText reads one page's text, recovering the parser panic a broken content
// stream raises: a page harbor cannot read is a failed page, never a fatal one.
func pageText(p pdf.Page) (text string, ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			text, ok = "", false
		}
	}()
	t, err := p.GetPlainText(nil)
	if err != nil {
		return "", false
	}
	return t, true
}

// safeValue resolves one step of the page tree, turning the parser's panic into
// the absence its caller already handles.
func safeValue(get func() pdf.Value) (v pdf.Value, ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			v, ok = pdf.Value{}, false
		}
	}()
	return get(), true
}

// openPDF opens a PDF, reporting a parser panic as the open error the library
// returns for every other unreadable document. The file is opened here instead
// of being left to pdf.Open, because the parser panics from inside NewReader on
// a bad xref table, and a handle created inside that call is unreachable when
// the panic unwinds: nothing closes it. The descriptor then leaks, and on
// Windows the open handle also keeps the file locked against deletion.
func openPDF(path string) (f *os.File, r *pdf.Reader, err error) {
	f, err = os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if rec := recover(); rec != nil {
			f.Close()
			f, r, err = nil, nil, fmt.Errorf("parser panic: %v", rec)
		}
	}()
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	r, err = pdf.NewReader(f, info.Size())
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, r, nil
}

// pdftotextText runs `pdftotext -layout <path> -` and returns stdout.
func pdftotextText(path string) (string, error) {
	cmd := exec.Command("pdftotext", "-layout", path, "-")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// pdfinfoPages reads the page count from `pdfinfo <path>`.
func pdfinfoPages(path string) (int, error) {
	cmd := exec.Command("pdfinfo", path)
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	re := regexp.MustCompile(`(?m)^Pages:\s+(\d+)\s*$`)
	m := re.FindSubmatch(out)
	if len(m) < 2 {
		return 0, nil
	}
	return atoi(m[1]), nil
}

func atoi(b []byte) int {
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// textual reports whether extracted text has any usable content.
func textual(s string) bool {
	return strings.TrimSpace(s) != ""
}
