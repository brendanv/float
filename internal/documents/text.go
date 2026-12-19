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

//
// The PDF is untrusted, so every stage is bounded: decoded content bytes per
// page and per document, operands per operator (the parser pushes every
// operand until an operator arrives), font CMap size and decoding work, text
// output, and the caller's context.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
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
	// interpreted for one page, form XObjects included (each invocation
	// counts). A page over it (for example a compression bomb) gets a note
	// instead of text.
	MaxPDFPageContentBytes = 4 << 20
	// MaxPDFContentBytes caps the decoded bytes read for the whole document:
	// every page's content streams and form invocations (including pages that
	// failed) plus font ToUnicode maps. When it runs out, extraction stops
	// and the page it ran out on ends with a truncation note.
	MaxPDFContentBytes = 32 << 20
	// MaxPDFOperands caps the operands before a single operator in a content
	// stream or CMap (arrays and dictionaries count each element). The parser
	// holds them all in memory, so a stream of nothing but numbers would
	// otherwise grow without bound; a page over it gets a note instead of
	// text.
	MaxPDFOperands = 1 << 16
)

// PDFTruncatedMarker starts every note ExtractPDFText appends when it stops
// early (page, text or content cap, or a cancelled context), so callers and
// models can tell the text is incomplete.
const PDFTruncatedMarker = "[text truncated:"

// PageText is the extracted text of one PDF page (1-based Number).
type PageText struct {
	Number int
	Text   string
}

var (
	// errContentTooLarge marks a page whose content streams exceed
	// MaxPDFPageContentBytes.
	errContentTooLarge = errors.New("page content too large")
	// errTooManyOperands marks a stream with more than MaxPDFOperands
	// operands before one operator.
	errTooManyOperands = errors.New("too many operands")
	// errDocumentLimit marks a document-wide budget running out
	// (MaxPDFContentBytes or maxDecodeWork): extraction stops.
	errDocumentLimit = errors.New("document limit reached")
)

// Layout and parsing limits that are not part of the API.
const (
	maxFormDepth      = 8    // nested form XObjects followed
	maxContentStreams = 1024 // streams in one Contents array (the parser opens a decoder for each up front)
	maxStateDepth     = 1024 // q nesting kept; deeper q/Q pairs are ignored
	maxCIDWidths      = 1 << 16
	maxToUnicodeBytes = 4 << 20 // one font's decoded ToUnicode CMap
	// maxDifferences caps a simple font's /Encoding /Differences array (a
	// valid one has at most 256 codes and 256 names); a longer one is ignored.
	maxDifferences = 512
	// maxDecodeWork caps the document's glyph-decoding work, in CMap entries
	// scanned: the parser's CMap lookup is linear in its entries, so each
	// distinct code a font decodes costs that font's entry count once.
	maxDecodeWork = 1 << 27
	// ctxCheckOps is how many operators run between context checks.
	ctxCheckOps = 1 << 10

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
// could be read. Work and output are bounded by MaxPDFPages, MaxPDFTextBytes,
// MaxPDFPageContentBytes, MaxPDFContentBytes and MaxPDFOperands. Encrypted
// PDFs open only if the user password is empty (true of most "protected"
// bank statements).
//
// When ctx is done, extraction stops between operators: the pages so far are
// returned, the last one ending with a truncation note, and no error (check
// ctx.Err() to tell).
func ExtractPDFText(ctx context.Context, data []byte) ([]PageText, error) {
	return extractPDFText(ctx, data, defaultPDFLimits)
}

// pdfLimits are the byte and work budgets of one extraction; tests scale
// them down to exercise the bounds cheaply under the race detector.
type pdfLimits struct {
	pageContent int64 // MaxPDFPageContentBytes
	docContent  int64 // MaxPDFContentBytes
	toUnicode   int64 // maxToUnicodeBytes
	decodeWork  int64 // maxDecodeWork
}

var defaultPDFLimits = pdfLimits{
	pageContent: MaxPDFPageContentBytes,
	docContent:  MaxPDFContentBytes,
	toUnicode:   maxToUnicodeBytes,
	decodeWork:  maxDecodeWork,
}

func extractPDFText(ctx context.Context, data []byte, lim pdfLimits) (pages []PageText, err error) {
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

	doc := &docState{
		ctx:        ctx,
		lim:        lim,
		budget:     lim.docContent,
		decodeWork: lim.decodeWork,
		fonts:      map[fontKey]*pdfFont{},
	}
	total := 0
	var firstErr error
	failed := 0
	for i := 1; i <= limit; i++ {
		var text string
		var perr error
		if err := ctx.Err(); err != nil {
			perr = err
		} else {
			text, perr = doc.pageText(rd.Page(i), i, MaxPDFTextBytes-total)
		}
		var stop string
		switch {
		case perr == nil:
		case errors.Is(perr, context.Canceled) || errors.Is(perr, context.DeadlineExceeded):
			stop = fmt.Sprintf("%s extraction stopped (%v) on page %d of %d]", PDFTruncatedMarker, perr, i, n)
		case errors.Is(perr, errDocumentLimit):
			stop = fmt.Sprintf("%s %v on page %d of %d]", PDFTruncatedMarker, perr, i, n)
		default:
			failed++
			if firstErr == nil {
				firstErr = perr
			}
			text = joinNote(text, fmt.Sprintf("[text not extracted from this page: %v]", perr))
		}
		if stop != "" {
			pages = append(pages, PageText{Number: i, Text: joinNote(truncateUTF8(text, MaxPDFTextBytes-total), stop)})
			return pages, nil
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

// docState is what extraction shares across a document's pages: the
// remaining budgets, the context and the loaded fonts.
type docState struct {
	ctx        context.Context
	lim        pdfLimits
	budget     int64 // decoded bytes still allowed (lim.docContent)
	decodeWork int64 // CMap entries still allowed to scan (lim.decodeWork)
	fonts      map[fontKey]*pdfFont
	ops        int // operators run, for periodic context checks
}

// abort carries an error out of pdf.Interpret, which has no way to stop
// early; pageText recovers it.
type abort struct{ err error }

// pageText extracts one page's text, turning panics from malformed content
// into an error. On an error the text laid out so far is returned with it.
// textLimit is the output still allowed; runs past it are dropped.
func (doc *docState) pageText(p pdf.Page, number, textLimit int) (text string, err error) {
	ex := &extractor{doc: doc, budget: doc.lim.pageContent, textLimit: textLimit}
	defer func() {
		if r := recover(); r != nil {
			if a, ok := r.(abort); ok {
				text, err = ex.text(), a.err
				return
			}
			text = ""
			err = fmt.Errorf("malformed content: %v", r)
		}
	}()
	if p.V.IsNull() {
		return "", nil
	}
	if err := ex.run(p.V.Key("Contents"), p.Resources(), ident, 0, fmt.Sprintf("p%d", number)); err != nil {
		return ex.text(), err
	}
	return ex.text(), nil
}

// text lays out the runs collected so far.
func (ex *extractor) text() string {
	text := layoutRuns(ex.runs)
	if ex.skipped {
		text = joinNote(text, fmt.Sprintf("[some text not extracted from this page: a font's ToUnicode map is over %d KiB or %d operands]", ex.doc.lim.toUnicode>>10, MaxPDFOperands))
	}
	return text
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

// extractor interprets one page.
type extractor struct {
	doc       *docState
	budget    int64 // decoded content bytes still allowed for this page
	textLimit int   // text bytes still allowed for this page
	runs      []textRun
	textBytes int
	skipped   bool // text in a font whose CMap was over a limit was dropped
}

// readStream pre-reads a content stream (or array of streams) or CMap,
// charging what it read to the document budget (and, for page content, to
// the page budget), and reports why it may not be interpreted: over capBytes
// (overCap), over what the document has left (errDocumentLimit), or too many
// operands. Interpreting it reads it again, now known to be bounded.
func (ex *extractor) readStream(v pdf.Value, capBytes int64, overCap error, page bool) (scanStats, error) {
	docLeft := ex.doc.budget
	limit := min(capBytes, docLeft)
	st := scanStream(v, limit)
	ex.doc.budget = max(docLeft-st.size, 0)
	if page {
		ex.budget = max(ex.budget-st.size, 0)
	}
	switch {
	case st.size > limit && capBytes < docLeft:
		return st, overCap
	case st.size > limit:
		return st, fmt.Errorf("%w (%d MiB of decoded content read)", errDocumentLimit, ex.doc.lim.docContent>>20)
	case st.tooMany:
		return st, fmt.Errorf("%w (over %d before one operator)", errTooManyOperands, MaxPDFOperands)
	}
	return st, nil
}

// scanStats is what scanStream learned about a stream.
type scanStats struct {
	size     int64 // decoded bytes read, at most limit+1
	operands int64 // operand tokens (array and dictionary elements included)
	tooMany  bool  // more than MaxPDFOperands before one operator
}

// scanStream reads the decoded bytes of a stream (or array of streams), at
// most limit+1, counting operands per operator.
func scanStream(v pdf.Value, limit int64) scanStats {
	sc := &contentScanner{}
	read := func(s pdf.Value) {
		if s.Kind() != pdf.Stream || sc.size > limit || sc.tooMany {
			return
		}
		rc := s.Reader()
		defer func() { _ = rc.Close() }()
		_, err := io.Copy(sc, io.LimitReader(rc, limit-sc.size+1))
		if err != nil && !errors.Is(err, errTooManyOperands) {
			panic(err)
		}
	}
	if v.Kind() == pdf.Array {
		for i := 0; i < v.Len() && sc.size <= limit && !sc.tooMany; i++ {
			read(v.Index(i))
		}
	} else {
		read(v)
	}
	return scanStats{size: sc.size, operands: sc.operands, tooMany: sc.tooMany}
}

// contentScanner is a minimal PDF content-stream tokenizer (an io.Writer fed
// the decoded bytes) that counts operands between operators, the way
// pdf.Interpret would stack them. It only needs to be close enough to bound
// memory, not to parse.
type contentScanner struct {
	size     int64
	operands int64
	run      int // operands since the last operator
	tooMany  bool

	depth   int  // open [ and << (barewords inside are operands, not operators)
	inTok   bool // in a regular token
	tok     []byte
	inStr   int // literal string nesting depth
	escape  bool
	inHex   bool
	comment bool
	pendLT  bool // saw '<', deciding between hex string and <<
	pendGT  bool // saw '>' outside a hex string, waiting for the second
}

func isPDFSpace(c byte) bool {
	return c == 0 || c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' '
}

func isPDFDelim(c byte) bool {
	return strings.IndexByte("()<>[]{}/%", c) >= 0
}

func (s *contentScanner) operand() {
	s.operands++
	s.run++
	if s.run > MaxPDFOperands {
		s.tooMany = true
	}
}

func (s *contentScanner) endToken() {
	if !s.inTok {
		return
	}
	s.inTok = false
	t := s.tok
	s.tok = s.tok[:0]
	switch {
	case len(t) == 0:
	case t[0] == '/' || t[0] == '+' || t[0] == '-' || t[0] == '.' || (t[0] >= '0' && t[0] <= '9'):
		s.operand()
	case string(t) == "true" || string(t) == "false" || string(t) == "null":
		s.operand()
	case s.depth > 0:
		s.operand()
	default:
		s.run = 0 // an operator consumes the stack
	}
}

func (s *contentScanner) Write(p []byte) (int, error) {
	s.size += int64(len(p))
	for _, c := range p {
		if s.tooMany {
			break
		}
		s.step(c)
	}
	if s.tooMany {
		return len(p), errTooManyOperands
	}
	return len(p), nil
}

func (s *contentScanner) step(c byte) {
	switch {
	case s.comment:
		if c == '\n' || c == '\r' {
			s.comment = false
		}
		return
	case s.inStr > 0:
		switch {
		case s.escape:
			s.escape = false
		case c == '\\':
			s.escape = true
		case c == '(':
			s.inStr++
		case c == ')':
			s.inStr--
		}
		return
	case s.inHex:
		if c == '>' {
			s.inHex = false
		}
		return
	case s.pendLT:
		s.pendLT = false
		if c == '<' {
			s.depth++
			return
		}
		s.operand()
		s.inHex = c != '>'
		return
	case s.pendGT:
		s.pendGT = false
		if c == '>' {
			s.depth = max(s.depth-1, 0)
			return
		}
	}
	if isPDFSpace(c) || isPDFDelim(c) {
		s.endToken()
	}
	switch {
	case isPDFSpace(c):
	case c == '%':
		s.comment = true
	case c == '(':
		s.operand()
		s.inStr = 1
	case c == '<':
		s.pendLT = true
	case c == '>':
		s.pendGT = true
	case c == '[':
		s.depth++
	case c == ']':
		s.depth = max(s.depth-1, 0)
	case c == '{' || c == '}' || c == ')':
	case c == '/':
		s.inTok = true
		s.tok = append(s.tok[:0], '/')
	default:
		s.inTok = true
		if len(s.tok) < 8 {
			s.tok = append(s.tok, c)
		}
	}
}

// run interprets one content stream (a page's Contents, or a form XObject)
// with the given resources and initial CTM. resPath names where res came
// from (page, then form names), for font caching.
func (ex *extractor) run(strm, res pdf.Value, ctm matrix, depth int, resPath string) error {
	if strm.Kind() != pdf.Stream && strm.Kind() != pdf.Array {
		return nil
	}
	if strm.Kind() == pdf.Array && strm.Len() > maxContentStreams {
		return fmt.Errorf("%w (over %d content streams)", errContentTooLarge, maxContentStreams)
	}
	if _, err := ex.readStream(strm, ex.budget, fmt.Errorf("%w (over %d decoded bytes)", errContentTooLarge, ex.doc.lim.pageContent), true); err != nil {
		return err
	}

	g := gstate{ctm: ctm, th: 1}
	var stack []gstate
	tm, tlm := ident, ident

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

		if ex.textBytes > ex.textLimit {
			return
		}
		if f.skipped && raw != "" {
			ex.skipped = true
		}
		text := cleanText(f.decode(ex.doc, raw))
		if text == "" {
			return
		}
		size := g.tfs * math.Sqrt(math.Abs(trm[0]*trm[3]-trm[1]*trm[2]))
		ex.textBytes += len(text)
		ex.runs = append(ex.runs, textRun{x: x, y: y, end: end, size: max(size, minFontSize), text: text})
	}

	pdf.Interpret(strm, func(stk *pdf.Stack, op string) {
		if ex.doc.ops++; ex.doc.ops%ctxCheckOps == 0 {
			if err := ex.doc.ctx.Err(); err != nil {
				panic(abort{err})
			}
		}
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
				g.font = ex.font(res, args[0].Name(), resPath)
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
			if len(args) != 1 || depth >= maxFormDepth {
				return
			}
			name := args[0].Name()
			xo := res.Key("XObject").Key(name)
			if xo.Key("Subtype").Name() != "Form" {
				return
			}
			formRes := xo.Key("Resources")
			formPath := resPath
			if formRes.Kind() == pdf.Dict {
				formPath = resPath + "/" + name
			} else {
				formRes = res
			}
			fm, ok := matrixArgs(arrayValues(xo.Key("Matrix")))
			if !ok {
				fm = ident
			}
			if err := ex.run(xo, formRes, fm.mul(g.ctm), depth+1, formPath); err != nil {
				panic(abort{err})
			}
		}
	})
	return nil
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
	enc     pdf.TextEncoding // nil: codes are used as they are
	twoByte bool             // Type0 (CID) font: 2-byte codes
	first   int
	widths  []float64       // simple fonts, from FirstChar
	cidW    map[int]float64 // Type0 fonts, from the descendant's W array
	dw      float64         // width for codes with no entry

	// Decoding is memoized per code when the parser's decoder costs more
	// than a table lookup (a ToUnicode CMap scan, a Differences walk).
	// cost is what one uncached code costs from docState.decodeWork.
	memo    map[int]string // nil: decode whole strings with enc
	cost    int64
	skipped bool // the font's CMap was over a limit; its text is dropped
}

var fallbackFont = &pdfFont{dw: defaultWidth}

// fontKey identifies a loaded font within a document: the PDF object it was
// read from plus its resource name (a font written inline in a resource
// dictionary has its container's object), or, if the parser doesn't expose
// object numbers, where its resources came from.
type fontKey struct {
	obj  uint64
	path string
	name string
}

// objectNumber returns the number and generation of the PDF object v was
// read from (or is inside), +1 so that 0 means unknown. The parser doesn't
// export it; reading the unexported field keeps fonts shared across pages
// and forms loaded once per document, and the fallback (TestFontCache
// catches a parser change) only costs repeated loads.
func objectNumber(v pdf.Value) uint64 {
	p := reflect.ValueOf(v).FieldByName("ptr")
	if !p.IsValid() || p.Kind() != reflect.Struct || p.NumField() != 2 {
		return 0
	}
	id, gen := p.Field(0), p.Field(1)
	if !id.CanUint() || !gen.CanUint() {
		return 0
	}
	return (id.Uint()<<16 | gen.Uint()&0xffff) + 1
}

// font returns the font named in res, loading it on first use in the
// document. Its ToUnicode CMap is charged to the document budget once.
func (ex *extractor) font(res pdf.Value, name, resPath string) *pdfFont {
	v := res.Key("Font").Key(name)
	if v.Kind() != pdf.Dict {
		return fallbackFont
	}
	key := fontKey{obj: objectNumber(v), name: name}
	if key.obj == 0 {
		key.path = resPath
	}
	if f, ok := ex.doc.fonts[key]; ok {
		return f
	}
	f := ex.loadFont(v)
	ex.doc.fonts[key] = f
	return f
}

// usesCMap reports whether the parser decodes the font through its
// ToUnicode CMap (it does for Identity-H and for fonts with no Encoding).
func usesCMap(v pdf.Value) bool {
	enc := v.Key("Encoding")
	return enc.IsNull() || enc.Kind() == pdf.Name && enc.Name() == "Identity-H"
}

func (ex *extractor) loadFont(v pdf.Value) *pdfFont {
	f := &pdfFont{cost: 1}
	encoder := true
	if usesCMap(v) {
		if tu := v.Key("ToUnicode"); tu.Kind() == pdf.Stream {
			st, err := ex.readStream(tu, ex.doc.lim.toUnicode, errContentTooLarge, false)
			switch {
			case errors.Is(err, errDocumentLimit):
				panic(abort{err})
			case err != nil:
				f.skipped = true
				encoder = false
			}
			f.cost = max(st.operands/2, 1)
		}
	} else if d := v.Key("Encoding").Key("Differences"); d.Len() > maxDifferences {
		encoder = false
	} else {
		f.cost = int64(max(d.Len(), 1))
	}
	if encoder {
		pf := pdf.Font{V: v}
		f.enc = pf.Encoder()
	}

	if v.Key("Subtype").Name() == "Type0" {
		f.twoByte = true
		desc := v.Key("DescendantFonts").Index(0)
		f.dw = 1000
		if dw := desc.Key("DW"); dw.Kind() == pdf.Integer || dw.Kind() == pdf.Real {
			f.dw = dw.Float64()
		}
		f.cidW = parseCIDWidths(desc.Key("W"))
		if f.enc != nil && usesCMap(v) {
			f.memo = map[int]string{}
		}
		return f
	}
	if f.enc != nil {
		f.memo = map[int]string{}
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
	n := min(w.Len(), 4*maxCIDWidths) // elements visited, even if they add no widths
	for i := 0; i < n && len(out) < maxCIDWidths; {
		first := int(w.Index(i).Int64())
		if i+1 >= n {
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
		if i+2 >= n {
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

// decode returns the Unicode text of a shown string. Memoized fonts decode
// code by code, each new code charged to doc.decodeWork.
func (f *pdfFont) decode(doc *docState, raw string) string {
	switch {
	case f.skipped:
		return ""
	case f.enc == nil:
		return raw
	case f.memo == nil:
		return f.enc.Decode(raw)
	}
	var b strings.Builder
	var buf [2]byte
	for _, code := range f.codes(raw) {
		s, ok := f.memo[code]
		if !ok {
			if doc.decodeWork < f.cost {
				panic(abort{fmt.Errorf("%w (font decoding work)", errDocumentLimit)})
			}
			doc.decodeWork -= f.cost
			if f.twoByte {
				buf[0], buf[1] = byte(code>>8), byte(code)
				s = f.enc.Decode(string(buf[:2]))
			} else {
				buf[0] = byte(code)
				s = f.enc.Decode(string(buf[:1]))
			}
			f.memo[code] = s
		}
		b.WriteString(s)
	}
	return b.String()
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
				// Fake bold: the same string drawn again slightly offset,
				// starting before the previous copy's midpoint. A repeated
				// glyph drawn next to the first ("ll" one run per glyph)
				// starts at its end, so it stays.
				if d := r.x - prev.x; r.text == prev.text && (d == 0 || d < 0.5*(prev.end-prev.x)) {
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
