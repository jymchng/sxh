package builtin

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code's PDF limits for Read (2.1.336): a PDF of more than 10
// pages needs pages; at most 20 pages a call; a whole PDF is sent as a
// document up to 20 MiB; pages are rendered (pdftoppm) from a PDF of up
// to 100 MiB.
const (
	pdfMaxPagesWhole   = 10
	pdfMaxPagesPerRead = 20
	pdfMaxWholeBytes   = 20 << 20
	pdfMaxRenderBytes  = 100 << 20
)

var pagesRe = regexp.MustCompile(`^(\d{1,9})(?:\s*(-)\s*(\d{1,9})?)?$`)

// pageRange is a 1-based page range; last 0 means to the end.
type pageRange struct{ first, last int }

// parsePages checks a pages parameter as Claude Code does; msg is its
// refusal.
func parsePages(s string) (pageRange, string) {
	m := pagesRe.FindStringSubmatch(strings.TrimSpace(s))
	var pr pageRange
	ok := m != nil
	if ok {
		pr.first, _ = strconv.Atoi(m[1])
		switch {
		case m[3] != "":
			pr.last, _ = strconv.Atoi(m[3])
		case m[2] == "":
			pr.last = pr.first
		}
		ok = pr.first >= 1 && (pr.last == 0 || pr.last >= pr.first)
	}
	if !ok {
		return pr, fmt.Sprintf("Invalid pages parameter: %q. Give one page (\"3\") or one range (\"1-5\"), not a list. To read several pages or ranges, read each one separately. Pages are 1-indexed.", s)
	}
	n := pdfMaxPagesPerRead + 1
	if pr.last != 0 {
		n = pr.last - pr.first + 1
	}
	if n > pdfMaxPagesPerRead {
		return pr, fmt.Sprintf("Page range %q exceeds maximum of %d pages per request. Please use a smaller range.", s, pdfMaxPagesPerRead)
	}
	return pr, ""
}

// pdfPageCount asks pdfinfo for the page count (ok=false when it
// cannot tell).
func pdfPageCount(ctx context.Context, p string) (int, bool) {
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pdfinfo", p).Output()
	if err != nil {
		return 0, false
	}
	m := regexp.MustCompile(`(?m)^Pages:\s+(\d+)`).FindSubmatch(out)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(string(m[1]))
	return n, err == nil
}

// pdf reads a PDF: the whole document, or the pages asked for as
// pictures.
// PDFPageCount is the page count of a PDF as pdfinfo reports it (false
// when pdfinfo is missing or cannot read the file).
func PDFPageCount(ctx context.Context, path string) (int, bool) { return pdfPageCount(ctx, path) }

// PDFReferencePages is the page count above which an @-mentioned PDF is
// not attached whole (Claude Code 2.1.346: more than 10 pages).
const PDFReferencePages = 10

func (r *reader) pdf() (tools.Result, error) {
	st, err := os.Stat(r.abs)
	if err != nil {
		return r.fail(err.Error())
	}
	if r.a.Pages != "" {
		pr, msg := parsePages(r.a.Pages)
		if msg != "" {
			return r.fail(msg)
		}
		return r.pdfPages(st.Size(), pr, 0)
	}
	if n, ok := pdfPageCount(r.ctx, r.abs); ok && n > pdfMaxPagesWhole {
		// Claude Code 2.1.347 (D347-51; capture
		// cc-2.1.351/r2-gaps-b/pdf-read-2.1.351.txt): a long PDF read
		// without pages returns its first ten pages as pictures.
		return r.pdfPages(st.Size(), pageRange{first: 1, last: pdfMaxPagesWhole}, n)
	}
	size := st.Size()
	if size == 0 {
		return r.fail("PDF file is empty: " + r.abs)
	}
	if size > pdfMaxWholeBytes {
		return r.fail(fmt.Sprintf("PDF file exceeds maximum allowed size of %s.", humanBytes(pdfMaxWholeBytes)))
	}
	data, err := os.ReadFile(r.abs)
	if err != nil {
		return r.fail(err.Error())
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return r.fail("File is not a valid PDF (missing %PDF- header): " + r.abs)
	}
	text := fmt.Sprintf("PDF file read: %s (%s)", r.abs, humanBytes(size))
	return tools.Result{
		Output: text,
		Parts: []tools.Part{
			{Type: tools.PartText, Text: text},
			{Type: tools.PartDocument, MediaType: "application/pdf", Data: base64.StdEncoding.EncodeToString(data)},
		},
		Data: map[string]any{"path": r.a.Path, "size": size, "read": map[string]any{"type": "pdf", "size": size}},
	}, nil
}

// pdfPages renders the pages of a range as JPEG pictures (pdftoppm -jpeg
// -r 100 -cropbox, as Claude Code does).
func (r *reader) pdfPages(size int64, pr pageRange, total int) (tools.Result, error) {
	if size == 0 {
		return r.fail("PDF file is empty: " + r.abs)
	}
	if size > pdfMaxRenderBytes {
		return r.fail(fmt.Sprintf("PDF file exceeds maximum allowed size for text extraction (%s).", humanBytes(pdfMaxRenderBytes)))
	}
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		return r.fail("pdftoppm is not installed. Install poppler-utils (e.g. `brew install poppler` or `apt-get install poppler-utils`) to enable PDF page rendering.")
	}
	dir, err := os.MkdirTemp("", "sxh-pdf-")
	if err != nil {
		return r.fail(err.Error())
	}
	defer os.RemoveAll(dir)
	args := []string{"-jpeg", "-r", "100", "-cropbox", "-f", strconv.Itoa(pr.first)}
	if pr.last != 0 {
		args = append(args, "-l", strconv.Itoa(pr.last))
	}
	args = append(args, r.abs, filepath.Join(dir, "page"))
	ctx, cancel := context.WithTimeout(r.ctx, 2*time.Minute)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "pdftoppm", args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return r.fail(pdftoppmError(stderr.String(), pr, err))
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jpg") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return r.fail("pdftoppm produced no output pages. The PDF may be invalid.")
	}
	text := fmt.Sprintf("PDF pages extracted: %d page(s) from %s (%s)", len(names), r.abs, humanBytes(size))
	if total > 0 {
		text += fmt.Sprintf(". This PDF has %d pages. These are pages 1-%d. Use the pages parameter to read other pages (e.g., pages: \"%d-%d\").", total, len(names), len(names)+1, min(2*len(names), total))
	}
	parts := []tools.Part{{Type: tools.PartText, Text: text}}
	for i, n := range names {
		data, err := os.ReadFile(filepath.Join(dir, n))
		var out []byte
		var mt string
		if err == nil {
			out, mt, _, err = fitImage(data, "image/jpeg")
		}
		if err != nil {
			parts = append(parts, tools.Part{Type: tools.PartText, Text: fmt.Sprintf("[Page %d could not be processed as an image: %s]", pr.first+i, err.Error())})
			continue
		}
		parts = append(parts, tools.Part{Type: tools.PartImage, MediaType: mt, Data: base64.StdEncoding.EncodeToString(out)})
	}
	return tools.Result{
		Output: text,
		Parts:  parts,
		Data: map[string]any{"path": r.a.Path, "size": size, "read": map[string]any{
			"type": "pdf_pages", "pages": len(names), "first_page": pr.first, "size": size,
		}},
	}, nil
}

var wrongRangeRe = regexp.MustCompile(`(?i)Wrong page range given.*last page \((\d+)\)`)

// pdftoppmError maps a pdftoppm failure onto Claude Code's texts.
func pdftoppmError(stderr string, pr pageRange, err error) string {
	switch {
	case regexp.MustCompile(`(?i)password`).MatchString(stderr):
		return "PDF is password-protected. Please provide an unprotected version."
	case wrongRangeRe.MatchString(stderr):
		n, _ := strconv.Atoi(wrongRangeRe.FindStringSubmatch(stderr)[1])
		if n == 0 {
			return "PDF reports 0 pages (empty page tree). The PDF may be invalid."
		}
		what := fmt.Sprintf("pages %d-%d", pr.first, pr.last)
		switch {
		case pr.last == 0:
			what = fmt.Sprintf("pages %d-", pr.first)
		case pr.first == pr.last:
			what = fmt.Sprintf("page %d", pr.first)
		}
		pages := "pages"
		if n == 1 {
			pages = "page"
		}
		return fmt.Sprintf("Requested %s is outside the document (PDF has %d %s). Use a range within 1-%d, maximum %d pages per request (e.g. pages: \"1-%d\").", what, n, pages, n, pdfMaxPagesPerRead, min(n, pdfMaxPagesPerRead))
	case regexp.MustCompile(`(?i)damaged|corrupt|invalid|Couldn't (find trailer dictionary|read xref table)`).MatchString(stderr):
		return "PDF file is corrupted or invalid."
	}
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = err.Error()
	}
	return "pdftoppm failed: " + msg
}
