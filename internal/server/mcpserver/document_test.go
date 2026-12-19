package mcpserver

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	floatv1 "github.com/brendanv/float/gen/float/v1"
)

// A PDF that can't be parsed, too large to embed: the text says why and the
// original is left out, within get_document's cap.
func TestPresentDocumentBrokenLargePDF(t *testing.T) {
	data := append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("x"), maxEmbeddedPDFBytes)...)
	res, err := presentDocument(t.Context(), &floatv1.Document{Id: "abcd0001", Filename: "big.pdf", ContentType: "application/pdf", Size: int64(len(data))}, data)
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

func TestPresentDocumentBadImage(t *testing.T) {
	_, err := presentDocument(t.Context(), &floatv1.Document{Id: "abcd0002", ContentType: "image/png"}, []byte("not a png"))
	if err == nil || !strings.Contains(err.Error(), "could not be prepared as an image") {
		t.Fatalf("err = %v, want an image preparation error", err)
	}
}
