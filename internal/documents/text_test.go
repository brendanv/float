package documents

import (
	"bytes"
	"cmp"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

func TestExtractPDFTextStatement(t *testing.T) {
	pages, err := ExtractPDFText(t.Context(), readFixture(t, "statement.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].Number != 1 || pages[1].Number != 2 {
		t.Fatalf("pages = %+v, want numbers 1 and 2", pages)
	}
	p1, p2 := pages[0].Text, pages[1].Text
	lines := strings.Split(p1, "\n")

	// Each transaction is one line: date, description, amount in order,
	// separated by whitespace.
	var rowLines []int
	for _, row := range statementRows {
		re := regexp.MustCompile(`^` + regexp.QuoteMeta(row[0]) + `\s+` + regexp.QuoteMeta(row[1]) + `\s+` + regexp.QuoteMeta(row[2]) + `$`)
		found := -1
		for i, l := range lines {
			if re.MatchString(l) {
				found = i
				break
			}
		}
		if found < 0 {
			t.Errorf("no line matching %s in page 1:\n%s", re, p1)
			continue
		}
		rowLines = append(rowLines, found)
	}
	for i := 1; i < len(rowLines); i++ {
		if rowLines[i] <= rowLines[i-1] {
			t.Errorf("rows out of order: line indexes %v", rowLines)
		}
	}

	for _, want := range []string{
		"First Example Bank",
		"Statement period: 2026-11-01 to 2026-11-30",
		"Account: Checking ****1234",
		"Page 1 of 2",
	} {
		if !strings.Contains(p1, want) {
			t.Errorf("page 1 missing %q:\n%s", want, p1)
		}
	}
	for _, re := range []string{`(?m)^Opening balance\s+1,250\.00$`, `(?m)^Date\s+Description\s+Amount$`} {
		if !regexp.MustCompile(re).MatchString(p1) {
			t.Errorf("page 1 does not match %s:\n%s", re, p1)
		}
	}
	// Kerning inside TJ must not split a word.
	if strings.Contains(p1, "GR OCERY") {
		t.Errorf("kern split a word:\n%s", p1)
	}

	// Page 2: CID font, cm transform, TJ word-space adjustment.
	if !regexp.MustCompile(`(?m)^Closing balance\s+3,000\.43$`).MatchString(p2) {
		t.Errorf("page 2 closing balance line:\n%s", p2)
	}
	if !strings.Contains(p2, "Questions? Call 1-800-555-0100.") || !strings.Contains(p2, "Page 2 of 2") {
		t.Errorf("page 2:\n%s", p2)
	}
	if strings.Contains(p1+p2, PDFTruncatedMarker) {
		t.Error("unexpected truncation marker")
	}
}

func TestExtractPDFTextNoTextLayer(t *testing.T) {
	pages, err := ExtractPDFText(t.Context(), readFixture(t, "scan.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].Number != 1 || pages[0].Text != "" {
		t.Fatalf("pages = %+v, want one page with empty text", pages)
	}
}

func TestExtractPDFTextErrors(t *testing.T) {
	tests := map[string][]byte{
		"truncated": readFixture(t, "truncated.pdf"),
		"empty":     nil,
		"not a pdf": []byte("hello, this is not a PDF at all, just some text\n%%EOF\n"),
		"png bytes": pngBytes(t, 10, 10),
		"header only, garbage body": []byte("%PDF-1.4\n" + strings.Repeat("garbage ", 50) +
			"\nstartxref\n12\n%%EOF\n"),
		"no pages": (&pdfBuilder{}).finish(),
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			pages, err := ExtractPDFText(t.Context(), data)
			if err == nil {
				t.Fatalf("want error, got %+v", pages)
			}
		})
	}
}

// Random corruption of a valid file must never panic.
func TestExtractPDFTextCorruptNoPanic(t *testing.T) {
	orig := readFixture(t, "statement.pdf")
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 500 {
		data := bytes.Clone(orig)
		switch i % 3 {
		case 0: // flip bytes
			for range 1 + rng.IntN(20) {
				data[rng.IntN(len(data))] = byte(rng.IntN(256))
			}
		case 1: // cut out a chunk but keep the trailer
			a := rng.IntN(len(data) - 200)
			b := a + rng.IntN(200)
			data = append(data[:a:a], data[b:]...)
		case 2: // overwrite a run with digits (offsets, lengths)
			a := rng.IntN(len(data) - 10)
			for j := a; j < a+10; j++ {
				data[j] = byte('0' + rng.IntN(10))
			}
		}
		_, _ = ExtractPDFText(t.Context(), data) // must not panic
	}
}

// textPage is a page body for pdfBuilder.finish using Courier as /F1.
func textPage(font, content int) string {
	return fmt.Sprintf("<< /Type /Page /Parent %%[1]d 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>", font, content)
}

func TestExtractPDFTextPageCap(t *testing.T) {
	b := &pdfBuilder{}
	font := b.courierFont()
	n := MaxPDFPages + 5
	bodies := make([]string, n)
	for i := range n {
		c := b.stream("", fmt.Appendf(nil, "BT /F1 10 Tf 72 700 Td (page %d) Tj ET", i+1))
		bodies[i] = textPage(font, c)
	}
	pages, err := ExtractPDFText(t.Context(), b.finish(bodies...))
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != MaxPDFPages {
		t.Fatalf("got %d pages, want %d", len(pages), MaxPDFPages)
	}
	last := pages[len(pages)-1].Text
	if !strings.HasPrefix(last, fmt.Sprintf("page %d\n", MaxPDFPages)) || !strings.Contains(last, PDFTruncatedMarker) ||
		!strings.Contains(last, fmt.Sprintf("first %d of %d pages", MaxPDFPages, n)) {
		t.Errorf("last page text = %q", last)
	}
}

func TestExtractPDFTextOutputCap(t *testing.T) {
	b := &pdfBuilder{}
	font := b.courierFont()
	line := strings.Repeat("x", 100)
	var content strings.Builder
	content.WriteString("BT /F1 10 Tf 12 TL 72 700 Td\n")
	for range 3000 { // ~300 KB of text per page
		fmt.Fprintf(&content, "(%s) ' ", line)
	}
	content.WriteString("ET")
	var bodies []string
	for range 5 {
		bodies = append(bodies, textPage(font, b.flateStream(t, "", []byte(content.String()))))
	}
	pages, err := ExtractPDFText(t.Context(), b.finish(bodies...))
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, p := range pages {
		total += len(p.Text)
	}
	if len(pages) != 4 {
		t.Errorf("got %d pages, want the cap hit on page 4", len(pages))
	}
	last := pages[len(pages)-1].Text
	if !strings.Contains(last, PDFTruncatedMarker) || !strings.Contains(last, "page 4 of 5") {
		t.Errorf("last page does not end with the marker: %q", last[max(0, len(last)-200):])
	}
	if total > MaxPDFTextBytes+200 {
		t.Errorf("total text %d bytes, cap %d", total, MaxPDFTextBytes)
	}
}

// A small file whose content stream inflates past the per-page cap gets a
// note for that page, and the other pages still extract.
func TestExtractPDFTextCompressionBomb(t *testing.T) {
	b := &pdfBuilder{}
	font := b.courierFont()
	bomb := b.flateStream(t, "", bytes.Repeat([]byte(" "), MaxPDFPageContentBytes+1024))
	ok := b.stream("", []byte("BT /F1 10 Tf 72 700 Td (fine) Tj ET"))
	data := b.finish(textPage(font, bomb), textPage(font, ok))
	if len(data) > 100<<10 {
		t.Fatalf("bomb fixture is %d bytes; expected it to compress well", len(data))
	}
	pages, err := ExtractPDFText(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || !strings.Contains(pages[0].Text, "too large") || pages[1].Text != "fine" {
		t.Fatalf("pages = %+v", pages)
	}

	// Every page failing is an error.
	b = &pdfBuilder{}
	font = b.courierFont()
	bomb = b.flateStream(t, "", bytes.Repeat([]byte(" "), MaxPDFPageContentBytes+1024))
	if _, err := ExtractPDFText(t.Context(), b.finish(textPage(font, bomb))); err == nil {
		t.Fatal("want error when no page can be read")
	}
}

func TestExtractPDFTextFormXObjectAndPDF2(t *testing.T) {
	b := &pdfBuilder{}
	font := b.courierFont()
	form := b.stream(fmt.Sprintf(" /Type /XObject /Subtype /Form /BBox [0 0 600 800] /Matrix [1 0 0 1 0 -100] /Resources << /Font << /F1 %d 0 R >> >>", font),
		[]byte("BT /F1 10 Tf 72 700 Td (inside form) Tj 200 0 Td (-1.00) Tj ET"))
	content := b.stream("", []byte("BT /F1 10 Tf 72 700 Td (top line) Tj ET /Fm1 Do"))
	data := b.finish(fmt.Sprintf("<< /Type /Page /Parent %%[1]d 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 %d 0 R >> /XObject << /Fm1 %d 0 R >> >> /Contents %d 0 R >>", font, form, content))
	data = bytes.Replace(data, []byte("%PDF-1.4"), []byte("%PDF-2.0"), 1)

	pages, err := ExtractPDFText(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if want := regexp.MustCompile(`^top line\n\n?inside form\s+-1\.00$`); len(pages) != 1 || !want.MatchString(pages[0].Text) {
		t.Fatalf("pages = %+v", pages)
	}
}

// helveticaWidths adds a simple font with Helvetica's proportional widths
// for the glyphs the tests use (narrow l, i, f), so repeated narrow glyphs
// sit closer together than the old fake-bold threshold.
func (b *pdfBuilder) helveticaWidths() int {
	w := map[byte]int{' ': 278, 'C': 722, 'W': 944, 'a': 556, 'e': 556, 'f': 278, 'i': 222, 'l': 222, 'm': 833, 'o': 556, 's': 500, 'B': 667, 'n': 556, 'k': 500}
	var ws []string
	for c := byte(32); c <= 126; c++ {
		ws = append(ws, fmt.Sprint(cmp.Or(w[c], 556)))
	}
	return b.add("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding /FirstChar 32 /LastChar 126 /Widths [" + strings.Join(ws, " ") + "] >>")
}

// Producers that emit one glyph per string must not lose repeated narrow
// letters to the fake-bold dedupe ("Williams Coffee", not "Wil iams Cof ee"),
// while real fake bold (the same text redrawn ~0.02 em to the right) still
// collapses to one copy.
func TestExtractPDFTextRepeatedGlyphs(t *testing.T) {
	const phrase = "Williams Coffee"
	var tj, tjs strings.Builder
	for _, c := range phrase {
		fmt.Fprintf(&tj, "(%c) ", c)
		fmt.Fprintf(&tjs, "(%c) Tj ", c)
	}
	tests := map[string]struct{ content, want string }{
		"TJ array, one glyph per string": {"BT /F1 10 Tf 72 700 Td [" + tj.String() + "] TJ ET", phrase},
		"Tj per glyph":                   {"BT /F1 10 Tf 72 700 Td " + tjs.String() + "ET", phrase},
		"fake bold word": {
			"BT /F1 10 Tf 72 700 Td (Bank) Tj ET BT /F1 10 Tf 72.2 700 Td (Bank) Tj ET", "Bank",
		},
		"fake bold per glyph": {
			"BT /F1 10 Tf 72 700 Td " + tjs.String() + "ET BT /F1 10 Tf 72.2 700 Td " + tjs.String() + "ET", phrase,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			b := &pdfBuilder{}
			font := b.helveticaWidths()
			c := b.stream("", []byte(tt.content))
			pages, err := ExtractPDFText(t.Context(), b.finish(textPage(font, c)))
			if err != nil {
				t.Fatal(err)
			}
			if len(pages) != 1 || pages[0].Text != tt.want {
				t.Fatalf("pages = %+v, want %q", pages, tt.want)
			}
		})
	}
}

func TestLayoutRuns(t *testing.T) {
	tests := []struct {
		name string
		runs []textRun
		want string
	}{
		{"empty", nil, ""},
		{
			"word gap is one space, column gap is more",
			[]textRun{
				{x: 40, y: 700, end: 70, size: 10, text: "world"},
				{x: 10, y: 700, end: 37, size: 10, text: "hello"},
				{x: 120, y: 700, end: 140, size: 10, text: "1.00"},
			},
			"hello world    1.00",
		},
		{
			"adjacent runs join",
			[]textRun{{x: 10, y: 700, end: 20, size: 10, text: "ab"}, {x: 20.5, y: 700, end: 30, size: 10, text: "cd"}},
			"abcd",
		},
		{
			"small baseline jitter stays on one line",
			[]textRun{{x: 10, y: 700, end: 20, size: 10, text: "a"}, {x: 40, y: 698.5, end: 50, size: 10, text: "b"}},
			"a    b",
		},
		{
			"fake bold dedupe",
			[]textRun{{x: 10, y: 700, end: 50, size: 10, text: "Bank"}, {x: 10.4, y: 700, end: 50.4, size: 10, text: "Bank"}},
			"Bank",
		},
		{
			"fake bold of one narrow glyph dedupes",
			[]textRun{{x: 10, y: 700, end: 12.22, size: 10, text: "l"}, {x: 10.2, y: 700, end: 12.42, size: 10, text: "l"}},
			"l",
		},
		{
			"narrow glyph repeated next to itself stays",
			[]textRun{{x: 10, y: 700, end: 12.22, size: 10, text: "l"}, {x: 12.22, y: 700, end: 14.44, size: 10, text: "l"}},
			"ll",
		},
		{
			"existing space not doubled",
			[]textRun{{x: 10, y: 700, end: 40, size: 10, text: "Total "}, {x: 43, y: 700, end: 60, size: 10, text: "5"}},
			"Total 5",
		},
		{
			"lines top to bottom, blank line for a big gap",
			[]textRun{
				{x: 10, y: 100, end: 20, size: 10, text: "footer"},
				{x: 10, y: 700, end: 20, size: 10, text: "first"},
				{x: 10, y: 688, end: 20, size: 10, text: "second"},
			},
			"first\nsecond\n\nfooter",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := layoutRuns(tt.runs); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTruncateUTF8(t *testing.T) {
	s := "aé€" // 1 + 2 + 3 bytes
	for n, want := range []string{"", "a", "a", "aé", "aé", "aé", "aé€", "aé€"} {
		if got := truncateUTF8(s, n); got != want {
			t.Errorf("truncateUTF8(%q, %d) = %q, want %q", s, n, got, want)
		}
	}
}
