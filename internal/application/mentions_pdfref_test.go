package application

import "testing"

// Knowledge 03:68 (Claude Code 2.1.346, capture cc-2.1.346/pdfref): the
// note for an @-mentioned PDF of more than ten pages.
func TestPDFReferenceNote(t *testing.T) {
	want := `PDF file: /abs/eleven.pdf (11 pages, 3.2KB). This PDF is too large to read all at once. You MUST use the Read tool with the pages parameter to read specific page ranges (e.g., pages: "1-5"). Start by reading the first few pages to understand the structure, then read more as needed. Maximum 20 pages per request.`
	if got := pdfReferenceNote("/abs/eleven.pdf", 11, 3277); got != want {
		t.Fatalf("pdf_reference:\n got %q\nwant %q", got, want)
	}
}

// D347-51: an @-mentioned PDF short enough to read whole is named, not
// attached (Claude Code 2.1.351, capture
// cc-2.1.351/r2-gaps-b/pdf-read-2.1.351.txt).
func TestPDFNotShownNote(t *testing.T) {
	want := `PDF file: /abs/short.pdf (69.6KB). The content of this file is not shown here. Read the file to see it.`
	if got := pdfNotShownNote("/abs/short.pdf", 71233); got != want {
		t.Fatalf("got %q", got)
	}
}
