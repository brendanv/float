package documents

// PDF text extraction.
//
// Parsing (xref tables and streams, object streams, filters, empty-password
// encryption, font encodings and ToUnicode CMaps) comes from
// github.com/ledongthuc/pdf (BSD-3-Clause; a maintained, fuzz-hardened fork
// of rsc.io/pdf). Its own text APIs don't suit statements: GetPlainText
// concatenates strings with no spacing, so table columns run together;
// GetTextByRow only follows Tm, so rows placed with Td collapse into one; and
// Content returns one value per glyph with no bound on work. pdfcpu
// (Apache-2.0) was also considered but has no text extraction, only raw
// content-stream dumps.
//
// So this file interprets the text operators itself on top of pdf.Interpret:
// it tracks the text and graphics matrices (Tm, Td, TD, T*, cm, q/Q, form
// XObjects), measures each shown string with the font's widths, then lays the
// strings out by position: grouped into lines by baseline, sorted left to
// right, with spaces wherever a horizontal gap separates them (more spaces for
// wider gaps, so table columns stay visibly apart).

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// Bounds on ExtractPDFText's work. A PDF is untrusted input: its page count
// and compressed streams can claim or expand to far more than its file size.
const (
	// MaxPDFPages is the number of pages extracted; later pages are
	// skipped and the last returned page ends with a note saying so.
	MaxPDFPages = 200
	// MaxPDFTextBytes caps the total extracted text across all pages. The
	// page that crosses it is cut (on a UTF-8 boundary) and ends with a
	// truncation note; no further pages are returned.
	MaxPDFTextBytes = 1 << 20
	// MaxPDFPageContentBytes caps the decoded content-stream bytes
	// interpreted for one page, form XObjects included. A page over it (for
	// example a compression bomb) gets a note instead of text.
	MaxPDFPageContentBytes = 16 << 20
)

// PDFTruncatedMarker starts every note ExtractPDFText appends when it stops
// early (page or text cap), so callers and models can tell the text is
// incomplete.
const PDFTruncatedMarker = "[text truncated:"

// PageText is the extracted text of one PDF page (1-based Number).
type PageText struct {
	Number int
	Text   string
}

// errContentTooLarge marks a page whose content streams exceed
// MaxPDFPageContentBytes.
var errContentTooLarge = errors.New("page content too large")

// Layout and parsing limits that are not part of the API.
const (
	maxFormDepth   = 8    // nested form XObjects followed
	maxStateDepth  = 1024 // q nesting kept; deeper q/Q pairs are ignored
	maxCIDWidths   = 1 << 16
	defaultWidth   = 500.0 // glyph width (1/1000 em) when a font has none
	minFontSize    = 1.0
	wordGapEm      = 0.2 // a gap wider than this many ems becomes a space
	spaceEm        = 0.5 // one output space per this many ems of gap...
	maxGapSpaces   = 4   // ...up to this many
	blankLineRatio = 2.0 // baseline gap (in line heights) that adds a blank line
)

// ExtractPDFText returns the text layer of each page. A PDF with no text layer
// (e.g. a scan) returns pages with empty Text and no error; callers decide how to say so.
//
// Lines follow the page top to bottom; within a line, text runs left to right
// separated by spaces (several for wide gaps such as table columns). Pages whose
// content can't be read get a bracketed note in place of their text; the
// error is reserved for files that can't be opened at all or where no page
// could be read. Output is bounded by MaxPDFPages, MaxPDFTextBytes and
// MaxPDFPageContentBytes. Encrypted PDFs open only if the user password is
// empty (true of most "protected" bank statements).
func ExtractPDFText(data []byte) (pages []PageText, err error) {
	defer func() {
		if r := recover(); r != nil {
			pages = nil
			err = fmt.Errorf("documents: extract pdf text: malformed PDF: %v", r)
		}
	}()

	data = normalizePDFHeader(data)
	rd, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("documents: extract pdf text: %w", err)
	}
	n := rd.NumPage()
	if n <= 0 {
		return nil, errors.New("documents: extract pdf text: no pages")
	}
	limit := min(n, MaxPDFPages)

	total := 0
	var firstErr error
	failed := 0
	for i := 1; i <= limit; i++ {
		text, perr := pageText(rd.Page(i))
		if perr != nil {
			failed++
			if firstErr == nil {
				firstErr = perr
			}
			text = fmt.Sprintf("[text not extracted from this page: %v]", perr)
		}
		if total+len(text) > MaxPDFTextBytes {
			text = truncateUTF8(text, MaxPDFTextBytes-total)
			note := fmt.Sprintf("%s output limit of %d bytes reached on page %d of %d]", PDFTruncatedMarker, MaxPDFTextBytes, i, n)
			pages = append(pages, PageText{Number: i, Text: joinNote(text, note)})
			return pages, nil
		}
		total += len(text)
		pages = append(pages, PageText{Number: i, Text: text})
	}
	if failed == limit {
		return nil, fmt.Errorf("documents: extract pdf text: %w", firstErr)
	}
	if n > limit {
		last := &pages[len(pages)-1]
		last.Text = joinNote(last.Text, fmt.Sprintf("%s only the first %d of %d pages were extracted]", PDFTruncatedMarker, limit, n))
	}
	return pages, nil
}

// normalizePDFHeader rewrites a "%PDF-2.x" header to "%PDF-1.7" (same length,
// so offsets hold): the parser only accepts 1.x headers, and 2.0 files are
// otherwise readable.
func normalizePDFHeader(data []byte) []byte {
	if len(data) < 8 || !bytes.HasPrefix(data, []byte("%PDF-2.")) {
		return data
	}
	out := slices.Clone(data)
	copy(out, "%PDF-1.7")
	return out
}

func joinNote(text, note string) string {
	if text == "" {
		return note
	}
	return text + "\n" + note
}

// truncateUTF8 cuts s to at most n bytes without splitting a rune.
func truncateUTF8(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// pageText extracts one page's text, turning panics from malformed content
// into an error.
func pageText(p pdf.Page) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			text = ""
			err = fmt.Errorf("malformed content: %v", r)
		}
	}()
	if p.V.IsNull() {
		return "", nil
	}
	ex := &extractor{budget: MaxPDFPageContentBytes}
	if err := ex.run(p.V.Key("Contents"), p.Resources(), ident, 0); err != nil {
		return "", err
	}
	return layoutRuns(ex.runs), nil
}

// matrix is a PDF transformation matrix [a b c d e f].
type matrix [6]float64

var ident = matrix{1, 0, 0, 1, 0, 0}

// mul returns m×n: apply m, then n.
func (m matrix) mul(n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[1]*n[2],
		m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2],
		m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4],
		m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

func (m matrix) apply(x, y float64) (float64, float64) {
	return x*m[0] + y*m[2] + m[4], x*m[1] + y*m[3] + m[5]
}

func translate(tx, ty float64) matrix { return matrix{1, 0, 0, 1, tx, ty} }

func matrixArgs(args []pdf.Value) (matrix, bool) {
	if len(args) != 6 {
		return matrix{}, false
	}
	var m matrix
	for i := range m {
		m[i] = args[i].Float64()
	}
	return m, true
}

// gstate is the part of the graphics state text extraction needs. The text
// state parameters are saved and restored by q/Q like the rest.
type gstate struct {
	ctm                       matrix
	tc, tw, th, tl, tfs, rise float64
	font                      *pdfFont
}

// textRun is one shown string, in page (device) coordinates.
type textRun struct {
	x, y, end, size float64
	text            string
}

type extractor struct {
	budget    int64 // decoded content bytes still allowed for this page
	runs      []textRun
	textBytes int
}

// streamSize returns the decoded size of a content stream (or array of
// streams), reading at most limit+1 bytes.
func streamSize(v pdf.Value, limit int64) int64 {
	var total int64
	read := func(s pdf.Value) {
		if s.Kind() != pdf.Stream || total > limit {
			return
		}
		rc := s.Reader()
		defer func() { _ = rc.Close() }()
		n, err := io.Copy(io.Discard, io.LimitReader(rc, limit-total+1))
		if err != nil {
			panic(err)
		}
		total += n
	}
	if v.Kind() == pdf.Array {
		for i := 0; i < v.Len() && total <= limit; i++ {
			read(v.Index(i))
		}
	} else {
		read(v)
	}
	return total
}

// run interprets one content stream (a page's Contents, or a form XObject)
// with the given resources and initial CTM.
func (ex *extractor) run(strm, res pdf.Value, ctm matrix, depth int) error {
	if strm.Kind() != pdf.Stream && strm.Kind() != pdf.Array {
		return nil
	}
	size := streamSize(strm, ex.budget)
	if size > ex.budget {
		return fmt.Errorf("%w (over %d decoded bytes)", errContentTooLarge, MaxPDFPageContentBytes)
	}
	ex.budget -= size

	g := gstate{ctm: ctm, th: 1}
	var stack []gstate
	tm, tlm := ident, ident
	var formErr error
	fonts := map[string]*pdfFont{} // by resource name; resources are per stream

	nextLine := func(tx, ty float64) {
		tlm = translate(tx, ty).mul(tlm)
		tm = tlm
	}
	show := func(raw string) {
		f := g.font
		if f == nil {
			f = fallbackFont
		}
		tx := 0.0
		for _, code := range f.codes(raw) {
			w := f.width(code)/1000*g.tfs + g.tc
			if !f.twoByte && code == ' ' {
				w += g.tw
			}
			tx += w * g.th
		}
		trm := tm.mul(g.ctm)
		x, y := trm.apply(0, g.rise)
		end, _ := trm.apply(tx, g.rise)
		tm = translate(tx, 0).mul(tm)

		if ex.textBytes > MaxPDFTextBytes {
			return
		}
		text := cleanText(f.decode(raw))
		if text == "" {
			return
		}
		size := g.tfs * math.Sqrt(math.Abs(trm[0]*trm[3]-trm[1]*trm[2]))
		ex.textBytes += len(text)
		ex.runs = append(ex.runs, textRun{x: x, y: y, end: end, size: max(size, minFontSize), text: text})
	}

	pdf.Interpret(strm, func(stk *pdf.Stack, op string) {
		args := make([]pdf.Value, stk.Len())
		for i := len(args) - 1; i >= 0; i-- {
			args[i] = stk.Pop()
		}
		switch op {
		case "q":
			if len(stack) < maxStateDepth {
				stack = append(stack, g)
			}
		case "Q":
			if n := len(stack); n > 0 {
				g = stack[n-1]
				stack = stack[:n-1]
			}
		case "cm":
			if m, ok := matrixArgs(args); ok {
				g.ctm = m.mul(g.ctm)
			}
		case "BT":
			tm, tlm = ident, ident
		case "Tc":
			if len(args) == 1 {
				g.tc = args[0].Float64()
			}
		case "Tw":
			if len(args) == 1 {
				g.tw = args[0].Float64()
			}
		case "Tz":
			if len(args) == 1 {
				g.th = args[0].Float64() / 100
			}
		case "TL":
			if len(args) == 1 {
				g.tl = args[0].Float64()
			}
		case "Ts":
			if len(args) == 1 {
				g.rise = args[0].Float64()
			}
		case "Tf":
			if len(args) == 2 {
				name := args[0].Name()
				f, ok := fonts[name]
				if !ok {
					f = loadFont(res.Key("Font").Key(name))
					fonts[name] = f
				}
				g.font = f
				g.tfs = args[1].Float64()
			}
		case "Td", "TD":
			if len(args) == 2 {
				if op == "TD" {
					g.tl = -args[1].Float64()
				}
				nextLine(args[0].Float64(), args[1].Float64())
			}
		case "Tm":
			if m, ok := matrixArgs(args); ok {
				tm, tlm = m, m
			}
		case "T*":
			nextLine(0, -g.tl)
		case "Tj":
			if len(args) == 1 {
				show(args[0].RawString())
			}
		case "'":
			if len(args) == 1 {
				nextLine(0, -g.tl)
				show(args[0].RawString())
			}
		case "\"":
			if len(args) == 3 {
				g.tw = args[0].Float64()
				g.tc = args[1].Float64()
				nextLine(0, -g.tl)
				show(args[2].RawString())
			}
		case "TJ":
			if len(args) != 1 {
				return
			}
			a := args[0]
			for i := 0; i < a.Len(); i++ {
				el := a.Index(i)
				if el.Kind() == pdf.String {
					show(el.RawString())
				} else {
					tm = translate(-el.Float64()/1000*g.tfs*g.th, 0).mul(tm)
				}
			}
		case "Do":
			if len(args) != 1 || depth >= maxFormDepth || formErr != nil {
				return
			}
			xo := res.Key("XObject").Key(args[0].Name())
			if xo.Key("Subtype").Name() != "Form" {
				return
			}
			formRes := xo.Key("Resources")
			if formRes.Kind() != pdf.Dict {
				formRes = res
			}
			fm, ok := matrixArgs(arrayValues(xo.Key("Matrix")))
			if !ok {
				fm = ident
			}
			formErr = ex.run(xo, formRes, fm.mul(g.ctm), depth+1)
		}
	})
	return formErr
}

func arrayValues(v pdf.Value) []pdf.Value {
	if v.Kind() != pdf.Array {
		return nil
	}
	out := make([]pdf.Value, v.Len())
	for i := range out {
		out[i] = v.Index(i)
	}
	return out
}

// cleanText replaces control characters (including line breaks inside a
// shown string) with spaces and drops NULs and replacement characters, which
// are what undecodable glyph codes turn into.
func cleanText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 0 || r == utf8.RuneError || r == 0xFEFF:
		case unicode.IsControl(r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// pdfFont is what extraction needs from a font: how to split a string into
// codes, each code's advance width, and how to decode it to Unicode.
type pdfFont struct {
	enc     pdf.TextEncoding
	twoByte bool // Type0 (CID) font: 2-byte codes
	first   int
	widths  []float64       // simple fonts, from FirstChar
	cidW    map[int]float64 // Type0 fonts, from the descendant's W array
	dw      float64         // width for codes with no entry
}

var fallbackFont = &pdfFont{dw: defaultWidth}

func loadFont(v pdf.Value) *pdfFont {
	if v.Kind() != pdf.Dict {
		return fallbackFont
	}
	return newPDFFont(v)
}

func newPDFFont(v pdf.Value) *pdfFont {
	pf := pdf.Font{V: v}
	f := &pdfFont{enc: pf.Encoder()}
	if v.Key("Subtype").Name() == "Type0" {
		f.twoByte = true
		desc := v.Key("DescendantFonts").Index(0)
		f.dw = 1000
		if dw := desc.Key("DW"); dw.Kind() == pdf.Integer || dw.Kind() == pdf.Real {
			f.dw = dw.Float64()
		}
		f.cidW = parseCIDWidths(desc.Key("W"))
		return f
	}

	scale := 1.0
	if v.Key("Subtype").Name() == "Type3" {
		// Type3 widths are in glyph space; FontMatrix maps it to text space.
		if fm := v.Key("FontMatrix"); fm.Len() == 6 && fm.Index(0).Float64() != 0 {
			scale = fm.Index(0).Float64() * 1000
		}
	}
	f.first = int(v.Key("FirstChar").Int64())
	ws := v.Key("Widths")
	for i := 0; i < ws.Len() && i < 256; i++ {
		f.widths = append(f.widths, ws.Index(i).Float64()*scale)
	}
	f.dw = v.Key("FontDescriptor").Key("MissingWidth").Float64() * scale
	if len(f.widths) == 0 {
		// Standard 14 fonts may omit Widths; estimate.
		f.dw = defaultWidth
	}
	return f
}

// parseCIDWidths reads a CIDFont W array: runs of "c [w1 w2 ...]" and
// "cfirst clast w".
func parseCIDWidths(w pdf.Value) map[int]float64 {
	out := map[int]float64{}
	for i := 0; i < w.Len() && len(out) < maxCIDWidths; {
		first := int(w.Index(i).Int64())
		if i+1 >= w.Len() {
			break
		}
		next := w.Index(i + 1)
		if next.Kind() == pdf.Array {
			for j := 0; j < next.Len() && len(out) < maxCIDWidths; j++ {
				out[first+j] = next.Index(j).Float64()
			}
			i += 2
			continue
		}
		if i+2 >= w.Len() {
			break
		}
		last := int(next.Int64())
		width := w.Index(i + 2).Float64()
		for c := first; c <= last && len(out) < maxCIDWidths; c++ {
			out[c] = width
		}
		i += 3
	}
	return out
}

// codes splits a shown string into character codes.
func (f *pdfFont) codes(raw string) []int {
	if !f.twoByte {
		out := make([]int, len(raw))
		for i := range len(raw) {
			out[i] = int(raw[i])
		}
		return out
	}
	out := make([]int, 0, (len(raw)+1)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		out = append(out, int(raw[i])<<8|int(raw[i+1]))
	}
	return out
}

func (f *pdfFont) width(code int) float64 {
	if f.twoByte {
		if w, ok := f.cidW[code]; ok {
			return w
		}
		return f.dw
	}
	if i := code - f.first; i >= 0 && i < len(f.widths) && f.widths[i] > 0 {
		return f.widths[i]
	}
	return f.dw
}

func (f *pdfFont) decode(raw string) string {
	if f.enc == nil {
		return raw
	}
	return f.enc.Decode(raw)
}

// layoutRuns turns positioned runs into text: lines top to bottom, runs left
// to right, spaces for horizontal gaps.
func layoutRuns(runs []textRun) string {
	if len(runs) == 0 {
		return ""
	}
	slices.SortStableFunc(runs, func(a, b textRun) int {
		switch {
		case a.y > b.y:
			return -1
		case a.y < b.y:
			return 1
		}
		return 0
	})

	var lines [][]textRun
	var lineY, lineSize float64
	for _, r := range runs {
		if len(lines) > 0 && lineY-r.y <= 0.5*max(lineSize, r.size) {
			lines[len(lines)-1] = append(lines[len(lines)-1], r)
			continue
		}
		lines = append(lines, []textRun{r})
		lineY, lineSize = r.y, r.size
	}

	var b strings.Builder
	prevY, prevSize := 0.0, 0.0
	for li, line := range lines {
		slices.SortStableFunc(line, func(a, b textRun) int {
			switch {
			case a.x < b.x:
				return -1
			case a.x > b.x:
				return 1
			}
			return 0
		})
		if li > 0 {
			b.WriteByte('\n')
			if prevY-line[0].y > blankLineRatio*1.2*max(prevSize, line[0].size) {
				b.WriteByte('\n')
			}
		}
		prevY, prevSize = line[0].y, line[0].size

		var lb strings.Builder
		var prev *textRun
		for i := range line {
			r := &line[i]
			if prev != nil {
				// Fake bold: the same string drawn again slightly offset.
				if r.text == prev.text && math.Abs(r.x-prev.x) < 0.3*r.size {
					continue
				}
				gap := r.x - prev.end
				size := max(prev.size, r.size)
				if gap > wordGapEm*size {
					n := min(max(int(math.Round(gap/(spaceEm*size))), 1), maxGapSpaces)
					if strings.HasSuffix(prev.text, " ") || strings.HasPrefix(r.text, " ") {
						n--
					}
					lb.WriteString(strings.Repeat(" ", n))
				}
			}
			lb.WriteString(r.text)
			prev = r
		}
		b.WriteString(strings.TrimRight(lb.String(), " "))
	}
	return strings.TrimSpace(b.String())
}
