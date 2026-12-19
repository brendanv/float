package documents

// Regression tests for ExtractPDFText's work bounds: each builds a small
// adversarial PDF in-test and checks extraction stays within generous time
// and memory limits and says what it skipped.

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Generous bounds: an unbounded extractor misses them by minutes and
// gigabytes.
const (
	maxExtractTime = 5 * time.Second
	maxExtractHeap = 256 << 20 // peak live heap
)

type extractCost struct {
	elapsed   time.Duration
	allocated uint64 // bytes allocated in total
	peakHeap  uint64 // highest sampled HeapInuse growth
}

// measure runs f, sampling the heap, and fails the test if it took longer
// than maxExtractTime (scaled under the race detector) or grew the heap past
// maxExtractHeap.
func measure(t *testing.T, f func()) extractCost {
	t.Helper()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	baseAlloc, baseHeap := ms.TotalAlloc, ms.HeapInuse
	var peak atomic.Uint64
	done := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		var m runtime.MemStats
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				runtime.ReadMemStats(&m)
				if m.HeapInuse > baseHeap && m.HeapInuse-baseHeap > peak.Load() {
					peak.Store(m.HeapInuse - baseHeap)
				}
			}
		}
	}()
	start := time.Now()
	f()
	c := extractCost{elapsed: time.Since(start)}
	close(done)
	<-sampled
	runtime.ReadMemStats(&ms)
	c.allocated = ms.TotalAlloc - baseAlloc
	c.peakHeap = peak.Load()
	t.Logf("took %v, allocated %d MiB, peak heap +%d MiB", c.elapsed.Round(time.Millisecond), c.allocated>>20, c.peakHeap>>20)

	if c.elapsed > maxExtractTime {
		t.Errorf("took %v, want < %v", c.elapsed, maxExtractTime)
	}
	if c.peakHeap > maxExtractHeap {
		t.Errorf("peak heap +%d MiB, want < %d MiB", c.peakHeap>>20, maxExtractHeap>>20)
	}
	return c
}

// testLimits are the extraction budgets for these tests: the real ones, or
// an eighth of them under the race detector, which runs this single-threaded
// code several times slower (CI runs only race tests, so they must stay
// cheap there; the full-size bounds are checked by plain go test).
func testLimits() pdfLimits {
	l := defaultPDFLimits
	if raceEnabled {
		l.pageContent /= 8
		l.docContent /= 8
		l.toUnicode /= 8
		l.decodeWork /= 8
	}
	return l
}

func extractMeasured(t *testing.T, ctx context.Context, data []byte) []PageText {
	t.Helper()
	var pages []PageText
	var err error
	measure(t, func() { pages, err = extractPDFText(ctx, data, testLimits()) })
	if err != nil {
		t.Fatalf("ExtractPDFText: %v", err)
	}
	return pages
}

// A content stream of nothing but operands: the parser would stack every
// one of them (16 MiB of "1 " took 4 s and ~1 GiB of live heap). The page
// gets a note; the next page still extracts.
func TestExtractPDFTextOperandFlood(t *testing.T) {
	floods := map[string][]byte{
		"numbers": bytes.Repeat([]byte("1 "), 8<<20),
		"array":   append(append([]byte("["), bytes.Repeat([]byte("1 "), 1<<20)...), "] TJ"...),
		"names":   bytes.Repeat([]byte("/a"), 1<<20),
		"strings": bytes.Repeat([]byte("(x)<41>"), 1<<19),
		// Just under the cap between operators, over and over: allowed.
		"many operators": bytes.Repeat(append(bytes.Repeat([]byte("1 "), 1000), "n\n"...), 200),
	}
	for name, content := range floods {
		t.Run(name, func(t *testing.T) {
			b := &pdfBuilder{}
			font := b.courierFont()
			bad := b.flateStream(t, "", content)
			ok := b.stream("", []byte("BT /F1 10 Tf 72 700 Td (fine) Tj ET"))
			data := b.finish(textPage(font, bad), textPage(font, ok))
			pages := extractMeasured(t, t.Context(), data)
			if len(pages) != 2 || pages[1].Text != "fine" {
				t.Fatalf("pages = %+v", pages)
			}
			if name == "many operators" {
				if pages[0].Text != "" {
					t.Errorf("page 1 = %q, want no text and no note", pages[0].Text)
				}
				return
			}
			if !strings.Contains(pages[0].Text, "too many operands") {
				t.Errorf("page 1 = %q, want a too-many-operands note", pages[0].Text)
			}
		})
	}
}

// Every page draws the same big stream. The budget is document-wide, so
// extraction stops once MaxPDFContentBytes have been read (200 pages sharing
// a 16 MiB stream took 2m36s and allocated 45 GB).
func TestExtractPDFTextDocumentBudget(t *testing.T) {
	lim := testLimits()
	tests := map[string]int{
		"over the page cap":  int(4*lim.pageContent) / 7,
		"under the page cap": int(lim.pageContent-1024) / 7,
	}
	for name, reps := range tests {
		t.Run(name, func(t *testing.T) {
			b := &pdfBuilder{}
			font := b.courierFont()
			shared := b.flateStream(t, "", append([]byte("BT /F1 10 Tf 72 700 Td (shared) Tj ET\n"), bytes.Repeat([]byte("0 0 Td "), reps)...))
			bodies := make([]string, MaxPDFPages)
			for i := range bodies {
				bodies[i] = textPage(font, shared)
			}
			data := b.finish(bodies...)
			if len(data) > 100<<10 {
				t.Fatalf("fixture is %d bytes; expected it to compress well", len(data))
			}
			pages := extractMeasured(t, t.Context(), data)
			// Each page reads the stream, or the page cap's worth of it.
			perPage := min(int64(reps)*7+40, lim.pageContent+1)
			want := int(lim.docContent/perPage) + 1
			if len(pages) > want+1 || len(pages) < want-1 {
				t.Errorf("got %d pages, want about %d", len(pages), want)
			}
			last := pages[len(pages)-1].Text
			if !strings.Contains(last, PDFTruncatedMarker) || !strings.Contains(last, "document limit reached") ||
				!strings.Contains(last, fmt.Sprintf("of %d]", MaxPDFPages)) {
				t.Errorf("last page = %q, want a document-limit note", last)
			}
			if name == "under the page cap" && !strings.HasPrefix(pages[0].Text, "shared") {
				t.Errorf("page 1 = %q", pages[0].Text)
			}
		})
	}
}

// bigCMap is a ToUnicode CMap mapping code 0x0041 to "A" entries times (in
// blocks of 100, as producers write them).
func bigCMap(entries int) []byte {
	var s strings.Builder
	s.WriteString("/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n1 begincodespacerange <0000> <FFFF> endcodespacerange\n")
	for done := 0; done < entries; {
		n := min(100, entries-done)
		fmt.Fprintf(&s, "%d beginbfchar\n", n)
		for range n {
			s.WriteString("<0041> <0041>\n")
		}
		s.WriteString("endbfchar\n")
		done += n
	}
	s.WriteString("endcmap CMapName currentdict /CMap defineresource pop end end\n")
	return []byte(s.String())
}

// cmapFont adds a Type0 font whose ToUnicode CMap is cmap.
func (b *pdfBuilder) cmapFont(t *testing.T, cmap []byte) int {
	tu := b.flateStream(t, "", cmap)
	desc := b.add("<< /Type /Font /Subtype /CIDFontType2 /BaseFont /X /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /DW 500 >>")
	return b.add(fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /X /Encoding /Identity-H /DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>", desc, tu))
}

// Fonts are loaded once per document and their CMaps charged once: a form
// drawn many times on many pages must not re-parse its font (a 64 MiB CMap
// drawn by 3 form invocations took 6.8 s and allocated 2.8 GB).
func TestExtractPDFTextFontLoads(t *testing.T) {
	lim := int(testLimits().toUnicode)
	tests := []struct {
		name     string
		entries  int
		pages    int
		does     int
		wantText bool
	}{
		// 16× maxToUnicodeBytes (64 MiB): the font's text is dropped with a note.
		{"oversized CMap", 16 * lim / 14, 1, 1000, false},
		// ¾ of it (3 MiB): decoded, but parsed once for 50 pages × 200 draws.
		{"large CMap", 3 * lim / 4 / 14, 50, 200, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &pdfBuilder{}
			font := b.cmapFont(t, bigCMap(tt.entries))
			form := b.stream(fmt.Sprintf(" /Type /XObject /Subtype /Form /BBox [0 0 600 800] /Resources << /Font << /F1 %d 0 R >> >>", font),
				[]byte("BT /F1 10 Tf 72 700 Td <0041> Tj ET"))
			content := b.stream("", bytes.Repeat([]byte("/Fm1 Do\n"), tt.does))
			body := fmt.Sprintf("<< /Type /Page /Parent %%[1]d 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /Fm1 %d 0 R >> >> /Contents %d 0 R >>", form, content)
			bodies := make([]string, tt.pages)
			for i := range bodies {
				bodies[i] = body
			}
			pages := extractMeasured(t, t.Context(), b.finish(bodies...))
			if len(pages) != tt.pages {
				t.Fatalf("got %d pages, want %d", len(pages), tt.pages)
			}
			for _, p := range pages {
				if tt.wantText {
					// Every draw lands on the same spot, so the layout folds them into one.
					if p.Text != "A" {
						t.Fatalf("page %d = %q, want \"A\"", p.Number, p.Text)
					}
				} else if !strings.Contains(p.Text, "ToUnicode map is over") || strings.Contains(p.Text, "A") {
					t.Fatalf("page %d = %q, want a skipped-font note", p.Number, p.Text)
				}
			}
		})
	}
}

// The parser's CMap lookup is linear in its entries, so decoding many
// distinct codes through a large CMap is charged against maxDecodeWork.
func TestExtractPDFTextDecodeWork(t *testing.T) {
	b := &pdfBuilder{}
	font := b.cmapFont(t, bigCMap(int(testLimits().toUnicode/2/14)))
	var content strings.Builder
	content.WriteString("BT /F1 10 Tf 72 700 Td <")
	for code := range 1 << 16 {
		fmt.Fprintf(&content, "%04X", code)
	}
	content.WriteString("> Tj ET")
	c := b.flateStream(t, "", []byte(content.String()))
	data := b.finish(textPage(font, c))
	pages := extractMeasured(t, t.Context(), data)
	if len(pages) != 1 || !strings.Contains(pages[0].Text, "font decoding work") {
		t.Fatalf("pages = %+v, want a decoding-limit note", pages)
	}
}

func TestExtractPDFTextContext(t *testing.T) {
	statement := readFixture(t, "statement.pdf")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pages, err := ExtractPDFText(ctx, statement)
	if err != nil || len(pages) != 1 || !strings.Contains(pages[0].Text, "extraction stopped (context canceled) on page 1 of 2") {
		t.Fatalf("cancelled: pages = %+v, err = %v", pages, err)
	}

	// A deadline that expires mid-document stops between operators.
	b := &pdfBuilder{}
	font := b.courierFont()
	heavy := b.flateStream(t, "", bytes.Repeat([]byte("0 0 Td "), int(testLimits().pageContent-1024)/7))
	bodies := make([]string, 20)
	for i := range bodies {
		bodies[i] = textPage(font, heavy)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	pages, err = extractPDFText(ctx, b.finish(bodies...), testLimits())
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v after a 50ms deadline", d)
	}
	if last := pages[len(pages)-1].Text; !strings.Contains(last, "extraction stopped (context deadline exceeded)") {
		t.Errorf("last page = %q", last)
	}
}

// Fonts shared by several pages are cached by PDF object, which needs the
// parser's object numbers (read by reflection; see objectNumber).
func TestObjectNumber(t *testing.T) {
	data := readFixture(t, "statement.pdf")
	pages, err := ExtractPDFText(t.Context(), data)
	if err != nil || len(pages) != 2 {
		t.Fatal(pages, err)
	}
	b := &pdfBuilder{}
	font := b.courierFont()
	c1 := b.stream("", []byte("BT /F1 10 Tf 72 700 Td (one) Tj ET"))
	c2 := b.stream("", []byte("BT /F1 10 Tf 72 700 Td (two) Tj ET"))
	rd := openPDF(t, b.finish(textPage(font, c1), textPage(font, c2)))
	f1 := rd.Page(1).Resources().Key("Font").Key("F1")
	f2 := rd.Page(2).Resources().Key("Font").Key("F1")
	n1, n2 := objectNumber(f1), objectNumber(f2)
	if n1 == 0 || n1 != n2 {
		t.Errorf("objectNumber = %d, %d; want equal and non-zero (did the pdf package's Value change?)", n1, n2)
	}
	if n1 != uint64(font)<<16+1 {
		t.Errorf("objectNumber = %d, want object %d generation 0", n1, font)
	}
}

// The parser opens a decoder for every stream of a Contents array before
// reading any, so a long array of (even empty) streams is refused.
func TestExtractPDFTextManyContentStreams(t *testing.T) {
	b := &pdfBuilder{}
	font := b.courierFont()
	empty := b.flateStream(t, "", nil)
	refs := strings.TrimSpace(strings.Repeat(fmt.Sprintf("%d 0 R ", empty), 100_000))
	ok := b.stream("", []byte("BT /F1 10 Tf 72 700 Td (fine) Tj ET"))
	data := b.finish(
		fmt.Sprintf("<< /Type /Page /Parent %%[1]d 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 %d 0 R >> >> /Contents [%s] >>", font, refs),
		textPage(font, ok),
	)
	pages := extractMeasured(t, t.Context(), data)
	if len(pages) != 2 || !strings.Contains(pages[0].Text, "content streams") || pages[1].Text != "fine" {
		t.Fatalf("pages = %+v", pages)
	}
}
