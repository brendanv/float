package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/gen/float/v1/floatv1connect"
	"github.com/brendanv/float/internal/documents"
)

const (
	// getDocumentMaxResultBytes replaces maxResultBytes for get_document,
	// whose result carries an image or a PDF (base64) on purpose.
	getDocumentMaxResultBytes = 6 << 20
	// maxEmbeddedPDFBytes is the largest PDF get_document returns as an
	// embedded resource (4 MiB once base64-encoded). Larger originals are
	// omitted and the text says so; the extracted text is always returned.
	maxEmbeddedPDFBytes = 3 << 20
	// pdfTextBudget is the most PDF text (page markers included) one
	// get_document call returns, about 16k tokens: well under the tool
	// output limits of MCP clients (Claude Code's default is ~25k tokens).
	// Longer documents are paged with first_page; one page longer than this
	// is cut with a note.
	pdfTextBudget = 64 << 10
	// textBudget is the most of a text document (an import's CSV, an attached
	// CSV, TXT, Markdown or JSON file) get_document returns; longer files are
	// cut with a note.
	textBudget = 64 << 10
	// extractTimeout bounds PDF text extraction per call (it is also bounded
	// by work limits in documents.ExtractPDFText; this is the wall-clock
	// backstop). When hit, the text so far is returned with a note.
	extractTimeout = 20 * time.Second
)

// noTextLayer is the PDF text block when no page has any text.
const noTextLayer = "This PDF has no text layer (probably a scanned image). Ask the user for the figures you need, " +
	"or to upload photos/images of the pages instead — do not guess."

// documentInfo is get_document's first (metadata) content block.
type documentInfo struct {
	ID          string   `json:"id"`
	Filename    string   `json:"filename"`
	ContentType string   `json:"content_type"`
	Size        int64    `json:"size"`
	UploadedAt  string   `json:"uploaded_at,omitempty"`
	Title       string   `json:"title,omitempty"`
	Date        string   `json:"date,omitempty"`
	Notes       string   `json:"notes,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	LinkedFIDs  []string `json:"linked_fids"`
	// CSV import originals: the import batch (float-import tag) it came from.
	ImportBatchID string `json:"import_batch_id,omitempty"`
	// PDFs: pages of extracted text (a note on the last says if the file
	// has more that couldn't be extracted), and where the next call should
	// start when this one stopped early.
	PageCount     int    `json:"page_count,omitempty"`
	NextFirstPage int    `json:"next_first_page,omitempty"`
	HowToRead     string `json:"how_to_read"`
}

// pageRange is the PDF pages a get_document call asked for.
type pageRange struct {
	first int // 1-based
	max   int // 0: as many as fit pdfTextBudget
}

// getDocument reads a document's metadata and bytes and presents them to
// the model: an image block for images, extracted text (and, on the first
// page range, the original when small enough) for PDFs.
func getDocument(c floatv1connect.LedgerServiceClient) rpc {
	return rpc{
		input: (&floatv1.GetDocumentToolInput{}).ProtoReflect().Descriptor(),
		call: func(ctx context.Context, header http.Header, args []byte) (any, error) {
			in := &floatv1.GetDocumentToolInput{}
			if err := decodeArgs(args, in); err != nil {
				return nil, err
			}
			if in.FirstPage < 0 || in.MaxPages < 0 {
				return nil, errors.New("invalid arguments: first_page and max_pages must not be negative")
			}
			mreq := connect.NewRequest(&floatv1.GetDocumentRequest{Id: in.Id})
			forwardHeaders(header, mreq.Header())
			meta, err := c.GetDocument(ctx, mreq)
			if err != nil {
				return nil, err
			}
			creq := connect.NewRequest(&floatv1.GetDocumentContentRequest{Id: in.Id})
			forwardHeaders(header, creq.Header())
			content, err := c.GetDocumentContent(ctx, creq)
			if err != nil {
				return nil, err
			}
			return presentDocument(ctx, meta.Msg.GetDocument(), content.Msg.Content, pageRange{first: max(int(in.FirstPage), 1), max: int(in.MaxPages)})
		},
	}
}

func presentDocument(ctx context.Context, d *floatv1.Document, data []byte, pr pageRange) (*mcp.CallToolResult, error) {
	info := documentInfo{
		ID:          d.GetId(),
		Filename:    d.GetFilename(),
		ContentType: d.GetContentType(),
		Size:        d.GetSize(),
		UploadedAt:  d.GetUploadedAt(),
		Title:       d.GetTitle(),
		Date:        d.GetDate(),
		Notes:       d.GetNotes(),
		Labels:      d.GetLabels(),
		LinkedFIDs:  d.GetLinkedFids(),

		ImportBatchID: d.GetImportBatchId(),
	}
	if info.LinkedFIDs == nil {
		info.LinkedFIDs = []string{}
	}
	if pr.first > 1 && info.ContentType != "application/pdf" {
		return nil, fmt.Errorf("invalid arguments: first_page applies to PDFs only; %s is %s", info.ID, info.ContentType)
	}

	var blocks []mcp.Content
	switch ct := info.ContentType; {
	case strings.HasPrefix(ct, "image/"):
		img, err := documents.ModelImage(data, documents.DefaultModelImageEdge)
		if err != nil {
			return nil, fmt.Errorf("document %s (%s) could not be prepared as an image: %w; ask the user for the figures you need", info.ID, ct, err)
		}
		info.HowToRead = fmt.Sprintf("The next block is the %s as a JPEG image (long edge at most %d px). "+
			"Read the figures from it; if any are illegible, ask the user rather than guessing.", ct, documents.DefaultModelImageEdge)
		blocks = append(blocks, &mcp.ImageContent{Data: img, MIMEType: "image/jpeg"})
	case ct == "application/pdf":
		return presentPDF(ctx, info, data, pr)
	case documents.IsText(ct):
		text := truncateUTF8(string(data), textBudget)
		switch {
		case ct == documents.ContentTypeCSV && info.ImportBatchID != "":
			info.HowToRead = "The next block is the original CSV file of an import (its transactions are already in the ledger; see import_batch_id)."
		case ct == documents.ContentTypeCSV:
			info.HowToRead = "The next block is a CSV file the user attached. It has not been imported; to record its rows as transactions use import_structured_transactions."
		default:
			info.HowToRead = fmt.Sprintf("The next block is a %s file the user attached, as text.", ct)
		}
		if shown := len(text); shown < len(data) {
			text += fmt.Sprintf("\n[truncated: showing the first %d of %d bytes]\n", shown, len(data))
			info.HowToRead += fmt.Sprintf(" It is cut at %d of %d bytes; the rest is not shown.", shown, len(data))
		}
		blocks = append(blocks, &mcp.TextContent{Text: text})
	default:
		info.HowToRead = fmt.Sprintf("float cannot present %q documents to a model; ask the user for the figures you need.", ct)
	}
	return documentResult(info, blocks...)
}

// presentPDF returns a page range of the PDF's text, plus (on the first
// range) the original as an embedded resource when it fits.
func presentPDF(ctx context.Context, info documentInfo, data []byte, pr pageRange) (*mcp.CallToolResult, error) {
	ectx, cancel := context.WithTimeout(ctx, extractTimeout)
	defer cancel()
	pages, extractErr := documents.ExtractPDFText(ectx, data)

	var text string
	switch {
	case extractErr != nil:
		text = fmt.Sprintf("Text could not be extracted from this PDF (%v). It may be password-protected or damaged. "+
			"Ask the user for the figures you need, or to upload images of the pages instead — do not guess.", extractErr)
		info.HowToRead = "The next block explains why no text could be read from this PDF."
	case !hasText(pages):
		text = noTextLayer
		info.HowToRead = "The next block explains why no text could be read from this PDF."
	default:
		info.PageCount = len(pages)
		if pr.first > len(pages) {
			return nil, fmt.Errorf("invalid arguments: first_page %d is past the last page of text (%d)", pr.first, len(pages))
		}
		text, info.NextFirstPage = pageText(pages, pr)
		info.HowToRead = "The next block is the PDF's text layer, page by page (\"--- page N ---\" markers); " +
			"table columns are separated by runs of spaces. Lines starting with \"" + documents.PDFTruncatedMarker + "\" mean the text is incomplete."
		if ectx.Err() != nil && ctx.Err() == nil {
			info.HowToRead += fmt.Sprintf(" Extraction stopped after %v; later pages are missing.", extractTimeout)
		}
		if info.NextFirstPage > 0 {
			info.HowToRead += fmt.Sprintf(" Only part of the document is shown: call get_document again with first_page=%d for the rest.", info.NextFirstPage)
		}
	}
	textBlock := &mcp.TextContent{Text: text}

	if pr.first > 1 {
		return documentResult(info, textBlock)
	}
	if len(data) > maxEmbeddedPDFBytes {
		info.HowToRead += fmt.Sprintf(" The original PDF (%d KiB) was omitted for size (max %d KiB).", len(data)>>10, maxEmbeddedPDFBytes>>10)
		return documentResult(info, textBlock)
	}
	withPDF := info
	withPDF.HowToRead += " The block after it is the original PDF, for clients that pass PDFs to the model."
	res, err := documentResult(withPDF, textBlock, &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
		URI:      documentURI(info.ID, info.Filename),
		MIMEType: "application/pdf",
		Blob:     data,
	}})
	if err != nil {
		return nil, err
	}
	// Measure the encoded result rather than estimate it: JSON escapes
	// <, > and & in the text six-fold.
	if _, size, err := toolResult(res); err != nil || size <= getDocumentMaxResultBytes {
		return res, err
	}
	info.HowToRead += " The original PDF was omitted: with it the result would be over the size limit."
	return documentResult(info, textBlock)
}

func hasText(pages []documents.PageText) bool {
	for _, p := range pages {
		if strings.TrimSpace(p.Text) != "" {
			return true
		}
	}
	return false
}

// pageText formats the pages from pr.first (1-based, ≤ len(pages)) with
// "--- page N ---" markers, stopping at pr.max pages or pdfTextBudget bytes
// on a page boundary; a first page over the budget alone is cut with a note.
// If pages remain, the text ends with a note naming the next first_page,
// which is also returned (0 when the last page was shown).
func pageText(pages []documents.PageText, pr pageRange) (string, int) {
	var b strings.Builder
	shown := 0
	i := pr.first - 1
	for ; i < len(pages) && (pr.max == 0 || shown < pr.max); i++ {
		p := pages[i]
		block := fmt.Sprintf("--- page %d ---\n%s\n", p.Number, p.Text)
		if b.Len()+len(block) > pdfTextBudget {
			if shown > 0 {
				break
			}
			cut := fmt.Sprintf("%s page %d is longer than the %d KiB returned per call; the rest of it is not shown]\n", documents.PDFTruncatedMarker, p.Number, pdfTextBudget>>10)
			head := fmt.Sprintf("--- page %d ---\n", p.Number)
			body := truncateUTF8(p.Text, pdfTextBudget-len(head)-len(cut)-1)
			block = head + body + "\n" + cut
		}
		b.WriteString(block)
		shown++
	}
	if i >= len(pages) {
		return b.String(), 0
	}
	next := pages[i].Number
	fmt.Fprintf(&b, "[pages %d–%d not shown; call get_document with first_page=%d]\n", next, pages[len(pages)-1].Number, next)
	return b.String(), next
}

// truncateUTF8 cuts s to at most n bytes without splitting a rune.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	n = max(n, 0)
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// documentResult is the metadata block followed by blocks.
func documentResult(info documentInfo, blocks ...mcp.Content) (*mcp.CallToolResult, error) {
	head, err := json.Marshal(info)
	if err != nil {
		return nil, fmt.Errorf("marshal document metadata: %w", err)
	}
	return &mcp.CallToolResult{Content: append([]mcp.Content{&mcp.TextContent{Text: string(head)}}, blocks...)}, nil
}

// documentURI names a document for an embedded resource. It is an
// identifier only; float does not serve MCP resources.
func documentURI(id, filename string) string {
	if filename == "" {
		return "float://documents/" + id
	}
	return "float://documents/" + id + "/" + url.PathEscape(filename)
}
