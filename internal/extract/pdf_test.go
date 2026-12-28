package extract

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The ledongthuc/pdf parser panics where it should return an error: a broken
// object, a bad xref table and a truncated stream all reach a bare panic. An
// unrecovered one unwound through `harbor page add` and killed the process with
// exit code 2, and the same unwinding reaches the dashboard, which re-derives
// page text through RepairIndex on start.
//
// The generators below corrupt a valid one-page PDF in the three ways that
// panic the parser, one per call site: opening the file, counting pages, and
// reading a page in the walk.

// genPDF builds a valid one-page PDF and hands mutate the object offsets and
// the body (everything before the xref table), so a caller writes the xref and
// trailer however it needs them.
func genPDF(mutate func(offsets []int, body string) string) string {
	obj := func(n int, content string) string {
		return strconv.Itoa(n) + " 0 obj\n" + content + "\nendobj\n"
	}
	stream := func(n int, data string) string {
		return strconv.Itoa(n) + " 0 obj\n<< /Length " + strconv.Itoa(len(data)) + " >>\nstream\n" + data + "\nendstream\nendobj\n"
	}
	var body string
	body += "%PDF-1.4\n"
	offsets := make([]int, 6)
	add := func(n int, s string) {
		offsets[n] = len(body)
		body += s
	}
	add(1, obj(1, "<< /Type /Catalog /Pages 2 0 R >>"))
	add(2, obj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"))
	add(3, obj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>"))
	add(4, stream(4, "BT /F1 12 Tf 72 720 Td (PROBE TEXT) Tj ET"))
	add(5, obj(5, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"))
	return mutate(offsets, body)
}

// genPDFJunkPageObjectOffset points the page tree's xref entry at junk, so
// opening succeeds and the first resolve panics: nothing here can be read.
func genPDFJunkPageObjectOffset() string {
	return genPDF(func(offsets []int, body string) string {
		start := len(body)
		body += "xref\n0 6\n0000000000 65535 f \n"
		for n := 1; n < 6; n++ {
			off := offsets[n]
			if n == 2 {
				off = 12 // inside object 1's body
			}
			body += fmt.Sprintf("%010d 00000 n \n", off)
		}
		return body + "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n" + strconv.Itoa(start) + "\n%%EOF\n"
	})
}

// genPDFBadStartxref points startxref into the middle of an object body, so the
// panic happens inside pdf.Open.
func genPDFBadStartxref() string {
	return genPDF(func(offsets []int, body string) string {
		body += "xref\n0 6\n0000000000 65535 f \n"
		for n := 1; n < 6; n++ {
			body += fmt.Sprintf("%010d 00000 n \n", offsets[n])
		}
		return body + "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n" + strconv.Itoa(offsets[3]+9) + "\n%%EOF\n"
	})
}

// genPDFSecondPageJunk gives the document two pages and points the second
// page's xref entry at junk: opening and page one succeed, so the panic waits
// for the walk to reach page two. Poppler reads both pages, which is what makes
// this the case where a recovered panic must still hand the reader its text.
func genPDFSecondPageJunk() string {
	obj := func(n int, content string) string {
		return strconv.Itoa(n) + " 0 obj\n" + content + "\nendobj\n"
	}
	stream := func(n int, data string) string {
		return strconv.Itoa(n) + " 0 obj\n<< /Length " + strconv.Itoa(len(data)) + " >>\nstream\n" + data + "\nendstream\nendobj\n"
	}
	page := func(n int) string {
		return obj(n, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>")
	}
	var body string
	body += "%PDF-1.4\n"
	offsets := make([]int, 8)
	add := func(n int, s string) {
		offsets[n] = len(body)
		body += s
	}
	add(1, obj(1, "<< /Type /Catalog /Pages 2 0 R >>"))
	add(2, obj(2, "<< /Type /Pages /Kids [3 0 R 7 0 R] /Count 2 >>"))
	add(3, page(3))
	add(4, stream(4, "BT /F1 12 Tf 72 720 Td (FIRST PAGE) Tj ET"))
	add(5, obj(5, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"))
	add(7, page(7))
	start := len(body)
	body += "xref\n0 8\n0000000000 65535 f \n"
	for n := 1; n < 8; n++ {
		off := offsets[n]
		if n == 7 {
			off = 30 // inside object 1's body
		}
		body += fmt.Sprintf("%010d 00000 n \n", off)
	}
	return body + "trailer\n<< /Size 8 /Root 1 0 R >>\nstartxref\n" + strconv.Itoa(start) + "\n%%EOF\n"
}

// TestPDFParserPanicDoesNotEscapeProcess is the regression: each malformed
// document below panicked the parser, and the panic travelled out of extractPDF
// into the caller's process — exit code 2 from `page add` and `page update
// --file`, and the same unwinding from the dashboard's RepairIndex pass on
// start.
func TestPDFParserPanicDoesNotEscapeProcess(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"broken object", genPDFJunkPageObjectOffset()},
		{"bad xref table", genPDFBadStartxref()},
		{"second page broken", genPDFSecondPageJunk()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// extractPDF is the call ArtifactBodyText makes for every PDF page
			// write. A panic reaching this test is the crash it came from.
			extractPDF(writeTemp(t, "malformed.pdf", tc.body))
		})
	}
}

// TestPDFPanicDegradesToTheSameSignals pins what a recovered panic means: the
// parser failing to read a page is a page the go-lib could not parse, not a
// fatal error, so the poppler fallback gets its chance.
func TestPDFPanicDegradesToTheSameSignals(t *testing.T) {
	t.Run("unreadable page tree yields no text and no error", func(t *testing.T) {
		text, _, pages, _, err := pdfGoLib(writeTemp(t, "junk-offset.pdf", genPDFJunkPageObjectOffset()))
		if err != nil {
			t.Fatalf("pdfGoLib error = %v, want nil (an unreadable tree is not fatal)", err)
		}
		if text != "" || pages != 0 {
			t.Errorf("text = %q pages = %d, want no text and no pages", text, pages)
		}
	})

	t.Run("bad xref survives as the open error it should have been", func(t *testing.T) {
		_, _, _, _, err := pdfGoLib(writeTemp(t, "bad-startxref.pdf", genPDFBadStartxref()))
		if err == nil {
			t.Fatal("pdfGoLib error = nil, want the open failure reported")
		}
		if !strings.Contains(err.Error(), "bad-startxref.pdf") {
			t.Errorf("error %q does not name the file", err)
		}
	})

	t.Run("a page that panics counts as a failed page", func(t *testing.T) {
		text, _, pages, failed, err := pdfGoLib(writeTemp(t, "second-page.pdf", genPDFSecondPageJunk()))
		if err != nil {
			t.Fatalf("pdfGoLib error = %v, want nil", err)
		}
		if pages != 2 || failed != 1 {
			t.Errorf("pages = %d failed = %d, want 2 pages and 1 failed", pages, failed)
		}
		if !strings.Contains(text, "FIRST PAGE") {
			t.Errorf("text = %q, want the readable page's text kept", text)
		}
	})
}

// genPDFClaimedCount builds a valid one-page PDF whose page tree claims count.
// /Count is text in the file; nothing compares it to the pages in /Kids.
func genPDFClaimedCount(count string) string {
	obj := func(n int, content string) string {
		return strconv.Itoa(n) + " 0 obj\n" + content + "\nendobj\n"
	}
	stream := func(n int, data string) string {
		return strconv.Itoa(n) + " 0 obj\n<< /Length " + strconv.Itoa(len(data)) + " >>\nstream\n" + data + "\nendstream\nendobj\n"
	}
	var body string
	body += "%PDF-1.4\n"
	offsets := make([]int, 6)
	add := func(n int, s string) {
		offsets[n] = len(body)
		body += s
	}
	add(1, obj(1, "<< /Type /Catalog /Pages 2 0 R >>"))
	add(2, obj(2, "<< /Type /Pages /Kids [3 0 R] /Count "+count+" >>"))
	add(3, obj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>"))
	add(4, stream(4, "BT /F1 12 Tf 72 720 Td (PROBE TEXT) Tj ET"))
	add(5, obj(5, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"))
	start := len(body)
	body += "xref\n0 6\n0000000000 65535 f \n"
	for n := 1; n < 6; n++ {
		body += fmt.Sprintf("%010d 00000 n \n", offsets[n])
	}
	return body + "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n" + strconv.Itoa(start) + "\n%%EOF\n"
}

// pdfGoLibWithin runs pdfGoLib under a deadline. The hangs these tests regress
// never return, so the test needs its own way out to report what happened.
func pdfGoLibWithin(t *testing.T, path string, d time.Duration) (text string, pages, failed int, err error, panicErr any) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { panicErr = recover() }()
		text, _, pages, failed, err = pdfGoLib(path)
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("pdfGoLib did not return within %s", d)
	}
	return text, pages, failed, err, panicErr
}

// TestPDFPageCountClaimCannotExhaustTheReader is the regression for a count
// harbor used to believe. A negative /Count panicked make() with "cap out of
// range", which escaped as exit 2 from `page add`. An absurd one either did the
// same or spun the walk over page numbers the document does not have.
func TestPDFPageCountClaimCannotExhaustTheReader(t *testing.T) {
	for _, count := range []string{"-1", "2910291092102"} {
		t.Run("count "+count, func(t *testing.T) {
			path := writeTemp(t, "claimed-count.pdf", genPDFClaimedCount(count))
			text, pages, failed, err, panicErr := pdfGoLibWithin(t, path, 10*time.Second)
			if panicErr != nil {
				t.Fatalf("pdfGoLib panicked: %v", panicErr)
			}
			if err != nil {
				t.Fatalf("pdfGoLib error = %v, want nil", err)
			}
			if pages != 1 || failed != 0 {
				t.Errorf("pages = %d failed = %d, want the one real page and no failures", pages, failed)
			}
			if !strings.Contains(text, "PROBE TEXT") {
				t.Errorf("text = %q, want the page the tree declares", text)
			}
		})
	}
}

// genPDFCyclicPageTree points the page tree's Kids back at the tree itself.
// ledongthuc/pdf follows that reference forever: Page(1) never returns.
func genPDFCyclicPageTree() string {
	obj := func(n int, content string) string {
		return strconv.Itoa(n) + " 0 obj\n" + content + "\nendobj\n"
	}
	var body string
	body += "%PDF-1.4\n"
	offsets := make([]int, 3)
	add := func(n int, s string) {
		offsets[n] = len(body)
		body += s
	}
	add(1, obj(1, "<< /Type /Catalog /Pages 2 0 R >>"))
	add(2, obj(2, "<< /Type /Pages /Kids [2 0 R] /Count 9 >>"))
	start := len(body)
	body += "xref\n0 3\n0000000000 65535 f \n"
	for n := 1; n < 3; n++ {
		body += fmt.Sprintf("%010d 00000 n \n", offsets[n])
	}
	return body + "trailer\n<< /Size 3 /Root 1 0 R >>\nstartxref\n" + strconv.Itoa(start) + "\n%%EOF\n"
}

// TestPDFCyclicPageTreeTerminates is the regression for a walk bounded only by
// the file's own structure: ledongthuc/pdf followed node 2's /Kids [2 0 R] on
// node 2 forever, so `page add` never returned.
func TestPDFCyclicPageTreeTerminates(t *testing.T) {
	path := writeTemp(t, "cycle.pdf", genPDFCyclicPageTree())
	text, pages, _, _, panicErr := pdfGoLibWithin(t, path, 10*time.Second)
	if panicErr != nil {
		t.Fatalf("pdfGoLib panicked: %v", panicErr)
	}
	if pages != 0 || text != "" {
		t.Errorf("pages = %d text = %q, want no pages and no text", pages, text)
	}
}

// TestPDFMalformedIsRescuedByPoppler covers the outcome a reader sees: the
// documents that panic the Go parser are ones poppler reads, so the recovered
// panic must feed the fallback rather than swallow the text.
func TestPDFMalformedIsRescuedByPoppler(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not on PATH — rescue untestable here")
	}
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"broken object", genPDFJunkPageObjectOffset(), "PROBE TEXT"},
		{"second page broken", genPDFSecondPageJunk(), "FIRST PAGE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTemp(t, "malformed.pdf", tc.body)
			text, method, _, err := extractPDF(path)
			if err != nil {
				t.Fatalf("extractPDF error = %v, want nil", err)
			}
			if method != "pdf-pdftotext" {
				t.Errorf("method = %q, want pdf-pdftotext (fallback must fire)", method)
			}
			if !strings.Contains(text, tc.want) {
				t.Errorf("text = %q, want %q", text, tc.want)
			}
			body, err := ArtifactBodyText(path, ArtifactPDF, ArtifactPDF, []byte(tc.body))
			if err != nil {
				t.Fatalf("ArtifactBodyText error = %v, want nil", err)
			}
			if !strings.Contains(body, tc.want) {
				t.Errorf("indexed text = %q, want %q", body, tc.want)
			}
		})
	}
}
