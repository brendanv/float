package documents

// Builds the PDF fixtures in testdata/ and small PDFs for individual tests.
// The committed fixtures are checked against a fresh build, so they can't
// drift from this code; regenerate them with
//
//	go test ./internal/documents -run TestPDFFixtures -update-fixtures
//
// Fixture streams are uncompressed so the bytes are deterministic across Go
// versions (compress/flate output is not guaranteed to be).

import (
	"bytes"
	"compress/zlib"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ledongthuc/pdf"
)

var updateFixtures = flag.Bool("update-fixtures", false, "rewrite testdata/*.pdf from the builders")

// pdfBuilder assembles a PDF with a correct xref table. Objects are numbered
// from 1 in the order they are added.
type pdfBuilder struct {
	objs []string
}

func (b *pdfBuilder) add(body string) int {
	b.objs = append(b.objs, body)
	return len(b.objs)
}

// reserve adds a placeholder object to fill later with set (for objects that
// refer to objects added after them, like a Pages tree).
func (b *pdfBuilder) reserve() int { return b.add("null") }

func (b *pdfBuilder) set(id int, body string) { b.objs[id-1] = body }

// stream adds a stream object; extra goes into its dictionary.
func (b *pdfBuilder) stream(extra string, data []byte) int {
	return b.add(fmt.Sprintf("<< /Length %d%s >>\nstream\n%s\nendstream", len(data), extra, data))
}

// flateStream adds a FlateDecode stream.
func (b *pdfBuilder) flateStream(t *testing.T, extra string, data []byte) int {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.stream(" /Filter /FlateDecode"+extra, buf.Bytes())
}

func (b *pdfBuilder) bytes(root int) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(b.objs))
	for i, body := range b.objs {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(b.objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(b.objs)+1, root, xref)
	return out.Bytes()
}

// pages adds a Pages tree and Catalog for the given page objects (each
// "<< ... /Parent %[1]d 0 R ... >>" with %[1]d standing for the Pages id) and
// returns the finished file.
func (b *pdfBuilder) finish(pageBodies ...string) []byte {
	pagesID := b.reserve()
	kids := make([]string, len(pageBodies))
	for i, body := range pageBodies {
		kids[i] = fmt.Sprintf("%d 0 R", b.add(fmt.Sprintf(body, pagesID)))
	}
	b.set(pagesID, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids)))
	root := b.add(fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesID))
	return b.bytes(root)
}

// courierFont adds Courier with an explicit Widths array (every glyph 600).
func (b *pdfBuilder) courierFont() int {
	widths := strings.TrimSpace(strings.Repeat("600 ", 126-32+1))
	return b.add("<< /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding /FirstChar 32 /LastChar 126 /Widths [" + widths + "] >>")
}

// helveticaBoldFont adds a standard-14 font with no Widths, so extraction
// has to estimate.
func (b *pdfBuilder) helveticaBoldFont() int {
	return b.add("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
}

// cidFont adds a Type0 (Identity-H) font whose 2-byte codes are the ASCII
// values, with a ToUnicode CMap and a W array; the way most modern statement
// generators embed fonts. Encode text for it with cidHex.
func (b *pdfBuilder) cidFont() int {
	cmap := `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def
/CMapName /Adobe-Identity-UCS def
/CMapType 2 def
1 begincodespacerange
<0000> <FFFF>
endcodespacerange
1 beginbfrange
<0020> <007E> <0020>
endbfrange
endcmap
CMapName currentdict /CMap defineresource pop
end
end`
	toUnicode := b.stream("", []byte(cmap))
	desc := b.add("<< /Type /Font /Subtype /CIDFontType2 /BaseFont /ExampleSans /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /DW 500 /W [32 [278] 44 46 278 48 57 556] >>")
	return b.add(fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /ExampleSans /Encoding /Identity-H /DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>", desc, toUnicode))
}

// cidHex encodes ASCII text as a hex string of 2-byte codes for cidFont.
func cidHex(s string) string {
	var b strings.Builder
	b.WriteByte('<')
	for i := range len(s) {
		fmt.Fprintf(&b, "%04X", s[i])
	}
	b.WriteByte('>')
	return b.String()
}

// statementRows are the transactions on the statement fixture, top to bottom.
var statementRows = [][3]string{
	{"2026-11-03", "COFFEE ROASTERS", "-42.17"},
	{"2026-11-07", "PAYROLL DEPOSIT", "2,500.00"},
	{"2026-11-12", "GROCERY MART", "-118.36"},
	{"2026-11-20", "ELECTRIC UTILITY", "-89.04"},
	{"2026-11-28", "TRANSFER TO SAVINGS", "-500.00"},
}

// buildStatementPDF is a two-page bank statement. Page 1 draws the table
// column by column (all amounts, then dates, then descriptions), mixing Tm,
// Td, T*, TJ word spacing and kerning, so only position-based layout gets
// the rows right. Page 2 uses a CID font inside a cm transform.
func buildStatementPDF() []byte {
	b := &pdfBuilder{}
	courier := b.courierFont()
	bold := b.helveticaBoldFont()
	cid := b.cidFont()

	var p1 strings.Builder
	p1.WriteString("BT /F2 14 Tf 72 740 Td (First Example Bank) Tj ET\n")
	p1.WriteString("BT /F1 10 Tf 72 720 Td (Statement period: 2026-11-01 to 2026-11-30) Tj 0 -14 Td (Account: Checking ****1234) Tj ET\n")
	p1.WriteString("BT /F1 10 Tf 72 680 Td (Opening balance) Tj 328 0 Td (1,250.00) Tj ET\n")
	p1.WriteString("BT /F2 10 Tf 1 0 0 1 72 660 Tm (Date) Tj 1 0 0 1 160 660 Tm (Description) Tj 1 0 0 1 400 660 Tm (Amount) Tj ET\n")
	p1.WriteString("0.5 G 72 655 m 540 655 l S\n")
	// Amounts column first, right-aligned at x=460 (Courier: 6pt per char).
	p1.WriteString("BT /F1 10 Tf\n")
	for i, row := range statementRows {
		fmt.Fprintf(&p1, "1 0 0 1 %d %d Tm (%s) Tj\n", 460-6*len(row[2]), 640-14*i, row[2])
	}
	p1.WriteString("ET\n")
	// Dates, placed with relative Td moves.
	p1.WriteString("BT /F1 10 Tf 72 640 Td")
	for i, row := range statementRows {
		if i > 0 {
			p1.WriteString(" 0 -14 Td")
		}
		fmt.Fprintf(&p1, " (%s) Tj", row[0])
	}
	p1.WriteString(" ET\n")
	// Descriptions: T* with leading, TJ with a word-space adjustment and a kern.
	p1.WriteString("BT /F1 10 Tf 14 TL 160 640 Td [(COFFEE) -600 (ROASTERS)] TJ T* (PAYROLL DEPOSIT) Tj T* [(GR) 30 (OCERY MART)] TJ T* (ELECTRIC UTILITY) Tj T* (TRANSFER TO SAVINGS) Tj ET\n")
	p1.WriteString("BT /F1 8 Tf 72 72 Td (Page 1 of 2) Tj ET\n")
	c1 := b.stream("", []byte(p1.String()))

	var p2 strings.Builder
	p2.WriteString("q 1 0 0 1 72 700 cm\n")
	fmt.Fprintf(&p2, "BT /F3 10 Tf 0 0 Td [%s -600 %s] TJ 328 0 Td %s Tj ET\n", cidHex("Closing"), cidHex("balance"), cidHex("3,000.43"))
	fmt.Fprintf(&p2, "BT /F3 10 Tf 0 -20 Td %s Tj ET\n", cidHex("Questions? Call 1-800-555-0100."))
	p2.WriteString("Q\n")
	fmt.Fprintf(&p2, "BT /F3 8 Tf 72 72 Td %s Tj ET\n", cidHex("Page 2 of 2"))
	c2 := b.stream("", []byte(p2.String()))

	res := fmt.Sprintf("/Resources << /Font << /F1 %d 0 R /F2 %d 0 R /F3 %d 0 R >> >>", courier, bold, cid)
	return b.finish(
		fmt.Sprintf("<< /Type /Page /Parent %%[1]d 0 R /MediaBox [0 0 612 792] %s /Contents %d 0 R >>", res, c1),
		fmt.Sprintf("<< /Type /Page /Parent %%[1]d 0 R /MediaBox [0 0 612 792] %s /Contents %d 0 R >>", res, c2),
	)
}

// buildScanPDF is one page with only an image and vector drawing, like a
// scanned statement: no text layer.
func buildScanPDF() []byte {
	b := &pdfBuilder{}
	img := b.stream(" /Type /XObject /Subtype /Image /Width 2 /Height 2 /ColorSpace /DeviceRGB /BitsPerComponent 8",
		[]byte{0xff, 0xff, 0xff, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0xff, 0xff, 0xff})
	content := b.stream("", []byte("0.9 g 72 500 468 200 re f\n0 G 72 480 m 540 480 l S\nq 468 0 0 300 72 150 cm /Im1 Do Q\n"))
	return b.finish(fmt.Sprintf("<< /Type /Page /Parent %%[1]d 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /Im1 %d 0 R >> >> /Contents %d 0 R >>", img, content))
}

// buildTruncatedPDF is the statement cut off mid-file (an interrupted
// download).
func buildTruncatedPDF() []byte {
	full := buildStatementPDF()
	return full[:len(full)/2]
}

var pdfFixtures = map[string]func() []byte{
	"statement.pdf": buildStatementPDF,
	"scan.pdf":      buildScanPDF,
	"truncated.pdf": buildTruncatedPDF,
}

func TestPDFFixtures(t *testing.T) {
	for name, build := range pdfFixtures {
		path := filepath.Join("testdata", name)
		want := build()
		if *updateFixtures {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run with -update-fixtures to create)", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is out of date; run: go test ./internal/documents -run TestPDFFixtures -update-fixtures", path)
		}
	}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func openPDF(t *testing.T, data []byte) *pdf.Reader {
	t.Helper()
	rd, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return rd
}
