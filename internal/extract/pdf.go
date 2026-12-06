package extract

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/ledongthuc/pdf"
)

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
// Pages that are null or fail to parse are skipped and counted in the returned
// failedPages — a partial extraction is a real signal for the caller, not a
// successful one. A zero-text result is valid (the caller tries the poppler
// fallback) and is not an error.
func pdfGoLib(path string) (text string, method string, pages int, failedPages int, err error) {
	f, r, err := openPDF(path)
	if err != nil {
		return "", "", 0, 0, fmt.Errorf("open pdf %s: %w", path, err)
	}
	defer f.Close()
	pages = pageCount(r)
	parts := make([]string, 0, pages)
	for i := 1; i <= pages; i++ {
		t, ok := pageText(r, i)
		if !ok {
			failedPages++
			continue
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, "\n"), "pdf", pages, failedPages, nil
}

// The three calls below are the only places harbor touches ledongthuc/pdf, and
// each recovers a panic into the failure its caller already handles at that
// call site. The library panics where it should return an error — a broken
// object, a bad xref table and a truncated stream all reach a bare panic — and
// an unrecovered one unwinds through ArtifactBodyText, out of `page add`, and
// out of the dashboard, which re-derives page text through RepairIndex.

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

// pageCount reports the document's page count, or 0 when the parser panics
// resolving the page tree: nothing is readable, so the empty text sends the
// caller to its poppler fallback.
func pageCount(r *pdf.Reader) (pages int) {
	defer func() {
		if rec := recover(); rec != nil {
			pages = 0
		}
	}()
	return r.NumPage()
}

// pageText reads one page's text. ok is false when the page is null, fails to
// parse, or panics the parser mid-walk: a page harbor cannot read is a failed
// page, never a fatal one.
func pageText(r *pdf.Reader, num int) (text string, ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			text, ok = "", false
		}
	}()
	p := r.Page(num)
	if p.V.IsNull() {
		return "", false
	}
	t, err := p.GetPlainText(nil)
	if err != nil {
		return "", false
	}
	return t, true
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
