package mcpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/documents"
)

// textPDF builds a PDF with one page per entry of pages, each line of an
// entry shown with Courier, plus padding bytes in an unused stream object
// (to reach a file size). It is a minimal builder for this package's tests;
// internal/documents has the full one.
func textPDF(pages []string, padding int) []byte {
	var objs []string
	add := func(body string) int { objs = append(objs, body); return len(objs) }
	stream := func(data string) int {
		return add(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(data), data))
	}
	font := add("<< /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding >>")
	if padding > 0 {
		stream(strings.Repeat("%", padding))
	}
	pagesID := add("null")
	var kids []string
	for _, text := range pages {
		var c strings.Builder
		c.WriteString("BT /F1 10 Tf 12 TL 72 760 Td\n")
		for line := range strings.SplitSeq(text, "\n") {
			r := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`)
			fmt.Fprintf(&c, "(%s) Tj T*\n", r.Replace(line))
		}
		c.WriteString("ET")
		content := stream(c.String())
		kids = append(kids, fmt.Sprintf("%d 0 R", add(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>", pagesID, font, content))))
	}
	objs[pagesID-1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))
	root := add(fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesID))

	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, body := range objs {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, root, xref)
	return out.Bytes()
}

// pageLines is a page of n lines of filler, each naming its page so the
// test can tell where text came from.
func pageLines(page, n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("page %03d line %02d %s", page, i, strings.Repeat("x", 80))
	}
	return strings.Join(lines, "\n")
}

func pdfDoc(data []byte) *floatv1.Document {
	return &floatv1.Document{Id: "abcd0003", Filename: "long.pdf", ContentType: "application/pdf", Size: int64(len(data))}
}

func decodeResult(t *testing.T, res *mcp.CallToolResult) (documentInfo, string, bool) {
	t.Helper()
	var meta documentInfo
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &meta); err != nil {
		t.Fatal(err)
	}
	text := res.Content[1].(*mcp.TextContent).Text
	embedded := false
	if len(res.Content) == 3 {
		_, embedded = res.Content[2].(*mcp.EmbeddedResource)
	}
	return meta, text, embedded
}

var pageMarker = regexp.MustCompile(`(?m)^--- page (\d+) ---$`)

// A PDF whose text is several times the per-call budget is read in several
// calls following next_first_page; every page appears exactly once, each
// result stays within the budget, and only the first carries the original.
func TestPresentDocumentPaging(t *testing.T) {
	const n = 40
	pages := make([]string, n)
	for i := range pages {
		pages[i] = pageLines(i+1, 50) // ~5 KB of text per page
	}
	pages[17] = pageLines(18, 900) // one page bigger than the budget on its own
	data := textPDF(pages, 0)

	seen := map[int]int{}
	first, calls := 1, 0
	for first != 0 {
		calls++
		if calls > n {
			t.Fatal("paging does not terminate")
		}
		res, err := presentDocument(t.Context(), pdfDoc(data), data, pageRange{first: first})
		if err != nil {
			t.Fatal(err)
		}
		meta, text, embedded := decodeResult(t, res)
		if meta.PageCount != n {
			t.Fatalf("page_count = %d, want %d", meta.PageCount, n)
		}
		if embedded != (first == 1) {
			t.Errorf("first_page %d: embedded PDF = %v, want it only on the first call", first, embedded)
		}
		if len(text) > pdfTextBudget+200 {
			t.Errorf("first_page %d: %d bytes of text, budget %d", first, len(text), pdfTextBudget)
		}
		markers := pageMarker.FindAllStringSubmatch(text, -1)
		if len(markers) == 0 {
			t.Fatalf("first_page %d: no pages in:\n%s", first, text[:min(len(text), 500)])
		}
		for j, m := range markers {
			p, _ := strconv.Atoi(m[1])
			if j == 0 && p != first {
				t.Errorf("first_page %d: text starts at page %d", first, p)
			}
			seen[p]++
			if !strings.Contains(text, fmt.Sprintf("page %03d line 00", p)) {
				t.Errorf("page %d's own text is missing", p)
			}
		}
		last, _ := strconv.Atoi(markers[len(markers)-1][1])
		if meta.NextFirstPage != 0 {
			if meta.NextFirstPage != last+1 {
				t.Errorf("next_first_page = %d after page %d", meta.NextFirstPage, last)
			}
			note := fmt.Sprintf("[pages %d–%d not shown; call get_document with first_page=%d]\n", last+1, n, last+1)
			if !strings.HasSuffix(text, note) || !strings.Contains(meta.HowToRead, fmt.Sprintf("first_page=%d", last+1)) {
				t.Errorf("first_page %d: text does not end with %q", first, note)
			}
		} else if last != n {
			t.Errorf("no next_first_page but the last page shown is %d", last)
		}
		if last == 18 && len(markers) == 1 && !strings.Contains(text, documents.PDFTruncatedMarker+" page 18 is longer than") {
			t.Errorf("oversized page 18 has no cut note")
		}
		first = meta.NextFirstPage
	}
	for p := 1; p <= n; p++ {
		if seen[p] != 1 {
			t.Errorf("page %d shown %d times, want once", p, seen[p])
		}
	}
	if calls < 4 {
		t.Errorf("%d calls; expected the text to need several", calls)
	}

	// max_pages caps a call below the budget.
	res, err := presentDocument(t.Context(), pdfDoc(data), data, pageRange{first: 5, max: 3})
	if err != nil {
		t.Fatal(err)
	}
	meta, text, embedded := decodeResult(t, res)
	if got := pageMarker.FindAllString(text, -1); len(got) != 3 || meta.NextFirstPage != 8 || embedded {
		t.Errorf("first_page 5 max_pages 3: %v, next %d, embedded %v", got, meta.NextFirstPage, embedded)
	}
}

// The size check measures the encoded result: JSON escapes <, > and & as
// \u003c etc., six times their size. A document whose text and notes are
// full of them, with a PDF just under the embed limit, would fit by a raw
// byte count but not encoded; the original is dropped instead of failing.
func TestPresentDocumentEscapedSize(t *testing.T) {
	text := strings.Repeat("<a&b> ", 9) // 54 bytes, 324 encoded
	pages := []string{strings.TrimSpace(strings.Repeat(text+"\n", 1000))}
	data := textPDF(pages, maxEmbeddedPDFBytes-100<<10)
	if len(data) > maxEmbeddedPDFBytes || len(data) < maxEmbeddedPDFBytes-200<<10 {
		t.Fatalf("fixture is %d bytes", len(data))
	}
	d := pdfDoc(data)

	res, err := presentDocument(t.Context(), d, data, pageRange{first: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, embedded := decodeResult(t, res); !embedded {
		t.Fatal("small notes: want the PDF embedded")
	}

	d.Notes = strings.Repeat("<&>", 100<<10) // 300 KiB raw, 1.8 MiB encoded
	res, err = presentDocument(t.Context(), d, data, pageRange{first: 1})
	if err != nil {
		t.Fatal(err)
	}
	meta, got, embedded := decodeResult(t, res)
	if embedded || !strings.Contains(meta.HowToRead, "would be over the size limit") {
		t.Errorf("embedded = %v, how_to_read = %q; want the PDF dropped for size", embedded, meta.HowToRead)
	}
	if !strings.Contains(got, "<a&b>") {
		t.Error("text missing")
	}
	if _, size, err := toolResult(res); err != nil || size > getDocumentMaxResultBytes {
		t.Errorf("result size = %d (%v), cap %d", size, err, getDocumentMaxResultBytes)
	}
}

// A PDF that can't be parsed, too large to embed: the text says why and the
// original is left out, within get_document's cap.
func TestPresentDocumentBrokenLargePDF(t *testing.T) {
	data := append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("x"), maxEmbeddedPDFBytes)...)
	res, err := presentDocument(t.Context(), &floatv1.Document{Id: "abcd0001", Filename: "big.pdf", ContentType: "application/pdf", Size: int64(len(data))}, data, pageRange{first: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) != 2 {
		t.Fatalf("%d blocks, want metadata and text only", len(res.Content))
	}
	var meta documentInfo
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &meta); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(meta.HowToRead, "omitted for size") {
		t.Errorf("how_to_read = %q, want the omitted-for-size note", meta.HowToRead)
	}
	if text := res.Content[1].(*mcp.TextContent).Text; !strings.Contains(text, "could not be extracted") || !strings.Contains(text, "do not guess") {
		t.Errorf("text = %q, want the extraction failure", text)
	}
	if _, size, err := toolResult(res); err != nil || size > getDocumentMaxResultBytes || size > 64<<10 {
		t.Errorf("result size = %d (%v), want small", size, err)
	}
}

// A CSV the user attached (no import batch) is presented as text too, but not
// described as an import's original file.
func TestPresentDocumentAttachedCSV(t *testing.T) {
	data := []byte("date,description,amount\n2026-01-15,COFFEE,-4.50\n")
	d := &floatv1.Document{Id: "abcd0010", Filename: "export.csv", ContentType: documents.ContentTypeCSV, Size: int64(len(data))}
	res, err := presentDocument(t.Context(), d, data, pageRange{first: 1})
	if err != nil {
		t.Fatal(err)
	}
	meta, text, _ := decodeResult(t, res)
	if text != string(data) || meta.ImportBatchID != "" {
		t.Errorf("text = %q, batch = %q", text, meta.ImportBatchID)
	}
	if strings.Contains(meta.HowToRead, "original CSV file of an import") || !strings.Contains(meta.HowToRead, "not been imported") {
		t.Errorf("HowToRead = %q", meta.HowToRead)
	}

	for _, ct := range []string{documents.ContentTypeText, documents.ContentTypeMarkdown, documents.ContentTypeJSON} {
		d := &floatv1.Document{Id: "abcd0011", Filename: "notes", ContentType: ct, Size: 5}
		res, err := presentDocument(t.Context(), d, []byte("hello"), pageRange{first: 1})
		if err != nil {
			t.Fatalf("%s: %v", ct, err)
		}
		meta, text, _ := decodeResult(t, res)
		if text != "hello" || !strings.Contains(meta.HowToRead, ct) {
			t.Errorf("%s: text = %q, HowToRead = %q", ct, text, meta.HowToRead)
		}
	}
}

func TestPresentDocumentBadImage(t *testing.T) {
	_, err := presentDocument(t.Context(), &floatv1.Document{Id: "abcd0002", ContentType: "image/png"}, []byte("not a png"), pageRange{first: 1})
	if err == nil || !strings.Contains(err.Error(), "could not be prepared as an image") {
		t.Fatalf("err = %v, want an image preparation error", err)
	}
}

// An import's original CSV comes back as text, cut at textBudget with a
// note, and carries its import batch in the metadata.
func TestPresentDocumentCSV(t *testing.T) {
	small := []byte("date,description,amount\n2026-01-15,COFFEE,-4.50\n")
	big := bytes.Repeat([]byte("2026-01-15,COFFEE SHOP DOWNTOWN,-4.50\n"), textBudget/20)
	tests := []struct {
		name      string
		data      []byte
		truncated bool
	}{
		{"small", small, false},
		{"over budget", big, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &floatv1.Document{Id: "abcd0009", Filename: "bank-2026-01-15-a1b2c3d4.csv", ContentType: documents.ContentTypeCSV,
				Size: int64(len(tt.data)), ImportBatchId: "bank/2026-01-15-a1b2c3d4"}
			res, err := presentDocument(t.Context(), d, tt.data, pageRange{first: 1})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Content) != 2 {
				t.Fatalf("got %d blocks, want 2", len(res.Content))
			}
			meta, text, _ := decodeResult(t, res)
			if meta.ImportBatchID != "bank/2026-01-15-a1b2c3d4" || meta.HowToRead == "" {
				t.Errorf("metadata = %+v", meta)
			}
			if !tt.truncated {
				if text != string(tt.data) {
					t.Errorf("text = %q, want the file", text)
				}
				return
			}
			if !strings.HasPrefix(text, string(tt.data[:1000])) || !strings.Contains(text, "[truncated: showing the first") {
				t.Errorf("truncated text tail = %q", text[max(len(text)-200, 0):])
			}
			if len(text) > textBudget+200 {
				t.Errorf("text is %d bytes, want about %d", len(text), textBudget)
			}
		})
	}
	if _, err := presentDocument(t.Context(), &floatv1.Document{Id: "abcd0009", ContentType: documents.ContentTypeCSV}, small, pageRange{first: 2}); err == nil {
		t.Error("first_page on a CSV: want error")
	}
}
