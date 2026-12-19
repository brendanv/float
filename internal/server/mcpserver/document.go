package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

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
	// resultOverhead is headroom for the metadata block and JSON framing
	// when deciding whether the embedded PDF still fits.
	resultOverhead = 64 << 10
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
	HowToRead   string   `json:"how_to_read"`
}

// getDocument reads a document's metadata and bytes and presents them to
// the model: an image block for images, extracted text (and, when small
// enough, the original as an embedded resource) for PDFs.
func getDocument(c floatv1connect.LedgerServiceClient) rpc {
	return rpc{
		input: (&floatv1.GetDocumentRequest{}).ProtoReflect().Descriptor(),
		call: func(ctx context.Context, header http.Header, args []byte) (any, error) {
			req, err := decodeRequest[floatv1.GetDocumentRequest, *floatv1.GetDocumentRequest](header, args)
			if err != nil {
				return nil, err
			}
			meta, err := c.GetDocument(ctx, req)
			if err != nil {
				return nil, err
			}
			creq := connect.NewRequest(&floatv1.GetDocumentContentRequest{Id: req.Msg.Id})
			forwardHeaders(header, creq.Header())
			content, err := c.GetDocumentContent(ctx, creq)
			if err != nil {
				return nil, err
			}
			return presentDocument(ctx, meta.Msg.GetDocument(), content.Msg.Content)
		},
	}
}

func presentDocument(ctx context.Context, d *floatv1.Document, data []byte) (*mcp.CallToolResult, error) {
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
	}
	if info.LinkedFIDs == nil {
		info.LinkedFIDs = []string{}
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
		text, hasText := pdfText(ctx, data)
		embed := len(data) <= maxEmbeddedPDFBytes &&
			base64.StdEncoding.EncodedLen(len(data))+2*len(text)+resultOverhead <= getDocumentMaxResultBytes
		switch {
		case hasText:
			info.HowToRead = "The next block is the PDF's text layer, page by page (\"--- page N ---\" markers); " +
				"table columns are separated by runs of spaces. Lines starting with \"" + documents.PDFTruncatedMarker + "\" mean the text is incomplete."
		default:
			info.HowToRead = "The next block explains why no text could be read from this PDF."
		}
		if embed {
			info.HowToRead += " The block after it is the original PDF, for clients that pass PDFs to the model."
		} else {
			info.HowToRead += fmt.Sprintf(" The original PDF (%d KiB) was omitted for size (max %d KiB).", len(data)>>10, maxEmbeddedPDFBytes>>10)
		}
		blocks = append(blocks, &mcp.TextContent{Text: text})
		if embed {
			blocks = append(blocks, &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
				URI:      documentURI(info.ID, info.Filename),
				MIMEType: "application/pdf",
				Blob:     data,
			}})
		}
	default:
		info.HowToRead = fmt.Sprintf("float cannot present %q documents to a model; ask the user for the figures you need.", ct)
	}

	head, err := json.Marshal(info)
	if err != nil {
		return nil, fmt.Errorf("marshal document metadata: %w", err)
	}
	return &mcp.CallToolResult{Content: append([]mcp.Content{&mcp.TextContent{Text: string(head)}}, blocks...)}, nil
}

// pdfText returns the PDF's text with page markers, or an explanation when
// there is none; ok reports whether any page had text.
func pdfText(ctx context.Context, data []byte) (text string, ok bool) {
	pages, err := documents.ExtractPDFText(ctx, data)
	if err != nil {
		return fmt.Sprintf("Text could not be extracted from this PDF (%v). It may be password-protected or damaged. "+
			"Ask the user for the figures you need, or to upload images of the pages instead — do not guess.", err), false
	}
	var b strings.Builder
	for _, p := range pages {
		if strings.TrimSpace(p.Text) != "" {
			ok = true
		}
		fmt.Fprintf(&b, "--- page %d ---\n%s\n", p.Number, p.Text)
	}
	if !ok {
		return noTextLayer, false
	}
	return b.String(), true
}

// documentURI names a document for an embedded resource. It is an
// identifier only; float does not serve MCP resources.
func documentURI(id, filename string) string {
	if filename == "" {
		return "float://documents/" + id
	}
	return "float://documents/" + id + "/" + url.PathEscape(filename)
}
