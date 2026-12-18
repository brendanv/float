package ledger

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/journal"
	"github.com/brendanv/float/internal/txlock"
)

// ---- Document handlers ----

const dateLayout = "2006-01-02"

// errDocumentNotFound is wrapped by lookups of an unknown document ID so
// documentErr maps it to NotFound.
var errDocumentNotFound = errors.New("document not found")

func toProtoDocument(d documents.Document, linkedFids []string) *floatv1.Document {
	return &floatv1.Document{
		Id:          d.ID,
		Filename:    d.Filename,
		ContentType: d.ContentType,
		Size:        d.Size,
		Sha256:      d.SHA256,
		UploadedAt:  d.UploadedAt.UTC().Format(time.RFC3339),
		Title:       d.Title,
		Date:        d.Date,
		Notes:       d.Notes,
		Labels:      slices.Clone(d.Labels),
		LinkedFids:  slices.Clone(linkedFids),
	}
}

// documentErr maps a document handler failure to a Connect error: errors that
// already carry a Connect code pass through, unknown documents and
// transactions become NotFound, invalid IDs InvalidArgument, and everything
// else is logged as Internal.
func documentErr(ctx context.Context, err error, msg string, attrs ...any) error {
	var ce *connect.Error
	switch {
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, errDocumentNotFound), errors.Is(err, journal.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, documents.ErrInvalidID):
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return rpcErr(ctx, err, msg, attrs...)
}

func validateDocumentID(id string) error {
	if id == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if !documents.ValidID(id) {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%w %q: want 8 lowercase hex characters", documents.ErrInvalidID, id))
	}
	return nil
}

func validateDocumentDate(field, date string) error {
	if date == "" {
		return nil
	}
	if _, err := time.Parse(dateLayout, date); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s %q: want YYYY-MM-DD", field, date))
	}
	return nil
}

// sanitizeFilename reduces a client-supplied filename to its final path
// element (either separator) with control characters removed and surrounding
// space trimmed. It is only ever displayed, never used as a path. Returns ""
// when nothing usable is left.
func sanitizeFilename(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." {
		return ""
	}
	return name
}

// findDocument loads documents.json and returns the document with id, or an
// error wrapping errDocumentNotFound.
func (h *Handler) findDocument(id string) (documents.Document, []documents.Document, error) {
	docs, err := documents.Load(h.dataDir)
	if err != nil {
		return documents.Document{}, nil, err
	}
	d, ok := documents.Find(docs, id)
	if !ok {
		return documents.Document{}, docs, fmt.Errorf("document %q: %w", id, errDocumentNotFound)
	}
	return d, docs, nil
}

// cachedDocumentLinks returns the document -> linked fids map computed from
// the cached unfiltered transaction list. Not for use inside the lock.
func (h *Handler) cachedDocumentLinks(ctx context.Context) (map[string][]string, error) {
	txns, err := cachedTransactions(ctx, h.cache, h.hl, nil)
	if err != nil {
		return nil, err
	}
	return documentLinks(txns), nil
}

// linkedFidsOnDisk returns the fids currently linked to id, queried from
// hledger directly. Safe inside the lock, before any write of the callback.
func (h *Handler) linkedFidsOnDisk(ctx context.Context, id string) ([]string, error) {
	txns, err := h.hl.Transactions(ctx, "tag:"+documents.LinkMetaKey+"="+id)
	if err != nil {
		return nil, fmt.Errorf("lookup transactions linked to document %s: %w", id, err)
	}
	return documentLinks(txns)[id], nil
}

func (h *Handler) UploadDocument(ctx context.Context, req *connect.Request[floatv1.UploadDocumentRequest]) (*connect.Response[floatv1.UploadDocumentResponse], error) {
	msg := req.Msg
	filename := sanitizeFilename(msg.Filename)
	if filename == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("filename is required"))
	}
	if len(msg.Content) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("content is required (the document is empty)"))
	}
	if len(msg.Content) > documents.MaxSize {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("document is %d bytes; the maximum is %d bytes (25 MiB)", len(msg.Content), documents.MaxSize))
	}
	contentType, _, err := documents.Sniff(msg.Content)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := validateDocumentDate("date", msg.Date); err != nil {
		return nil, err
	}
	attachFids := slices.Clone(msg.AttachFids)
	slices.Sort(attachFids)
	attachFids = slices.Compact(attachFids)
	for _, fid := range attachFids {
		if strings.TrimSpace(fid) == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("attach_fids must not contain empty values"))
		}
	}

	sum := sha256.Sum256(msg.Content)
	shaHex := hex.EncodeToString(sum[:])

	// The blob path must be declared before taking the lock, so the ID is
	// minted from a pre-lock read and re-checked against the in-lock read.
	preDocs, err := documents.Load(h.dataDir)
	if err != nil {
		return nil, rpcErr(ctx, err, "upload document: load documents failed")
	}
	id, err := documents.NewID(preDocs)
	if err != nil {
		return nil, rpcErr(ctx, err, "upload document: mint id failed")
	}
	newDoc := documents.Document{
		ID:          id,
		Filename:    filename,
		ContentType: contentType,
		Size:        int64(len(msg.Content)),
		SHA256:      shaHex,
		UploadedAt:  time.Now().UTC().Truncate(time.Second),
		Title:       msg.Title,
		Date:        msg.Date,
		Notes:       msg.Notes,
		Labels:      documents.NormalizeLabels(msg.Labels),
	}
	paths := []string{documents.FilePath(h.dataDir), documents.BlobPath(h.dataDir, newDoc)}

	var (
		result        documents.Document
		alreadyExists bool
	)
	fn := func() error {
		docs, err := documents.Load(h.dataDir)
		if err != nil {
			return err
		}
		if existing, ok := documents.FindBySHA256(docs, shaHex); ok {
			result, alreadyExists = existing, true
			if len(attachFids) == 0 {
				return txlock.ErrNoChanges
			}
			changed, err := h.attachDocument(ctx, existing.ID, attachFids)
			if err != nil {
				return err
			}
			if len(changed) == 0 {
				return txlock.ErrNoChanges
			}
			return nil
		}
		if _, taken := documents.Find(docs, newDoc.ID); taken {
			return connect.NewError(connect.CodeAborted, errors.New("document id collision with a concurrent upload; retry"))
		}
		// Link first: an unknown fid fails before any document file is written.
		if len(attachFids) > 0 {
			if _, err := h.attachDocument(ctx, newDoc.ID, attachFids); err != nil {
				return err
			}
		}
		if err := documents.WriteBlob(h.dataDir, newDoc, msg.Content); err != nil {
			return err
		}
		if err := documents.Save(h.dataDir, append(docs, newDoc)); err != nil {
			return err
		}
		result = newDoc
		return nil
	}

	commitMsg := "upload document " + filename
	if len(attachFids) > 0 {
		commitMsg = fmt.Sprintf("upload document %s and attach to %d transaction(s)", filename, len(attachFids))
		err = h.lock.DoWith(ctx, commitMsg, paths, fn)
	} else {
		err = h.lock.DoConfig(ctx, commitMsg, paths, fn)
	}
	if err != nil {
		return nil, documentErr(ctx, err, "upload document failed", "filename", filename)
	}

	links, err := h.cachedDocumentLinks(ctx)
	if err != nil {
		return nil, rpcErr(ctx, err, "upload document: read links failed")
	}
	return connect.NewResponse(&floatv1.UploadDocumentResponse{
		Document:       toProtoDocument(result, links[result.ID]),
		AlreadyExisted: alreadyExists,
	}), nil
}

func (h *Handler) ListDocuments(ctx context.Context, req *connect.Request[floatv1.ListDocumentsRequest]) (*connect.Response[floatv1.ListDocumentsResponse], error) {
	msg := req.Msg
	if err := validateDocumentDate("date_from", msg.DateFrom); err != nil {
		return nil, err
	}
	if err := validateDocumentDate("date_to", msg.DateTo); err != nil {
		return nil, err
	}
	switch msg.LinkFilter {
	case floatv1.DocumentLinkFilter_DOCUMENT_LINK_FILTER_UNSPECIFIED,
		floatv1.DocumentLinkFilter_DOCUMENT_LINK_FILTER_LINKED,
		floatv1.DocumentLinkFilter_DOCUMENT_LINK_FILTER_UNLINKED:
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown link_filter %d", msg.LinkFilter))
	}
	if msg.Limit < 0 || msg.Offset < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("limit and offset must not be negative"))
	}

	docs, err := documents.Load(h.dataDir)
	if err != nil {
		return nil, rpcErr(ctx, err, "list documents: load failed")
	}
	links, err := h.cachedDocumentLinks(ctx)
	if err != nil {
		return nil, rpcErr(ctx, err, "list documents: read links failed")
	}

	loc := h.loadCfg().Location()
	wantLabels := documents.NormalizeLabels(msg.Labels)
	search := strings.ToLower(strings.TrimSpace(msg.Search))

	type entry struct {
		doc  documents.Document
		date string // effective date: document date, else upload date
	}
	var matched []entry
	for _, d := range docs {
		linked := len(links[d.ID]) > 0
		switch msg.LinkFilter {
		case floatv1.DocumentLinkFilter_DOCUMENT_LINK_FILTER_LINKED:
			if !linked {
				continue
			}
		case floatv1.DocumentLinkFilter_DOCUMENT_LINK_FILTER_UNLINKED:
			if linked {
				continue
			}
		}
		if !containsAll(d.Labels, wantLabels) {
			continue
		}
		date := d.Date
		if date == "" {
			date = d.UploadedAt.In(loc).Format(dateLayout)
		}
		if msg.DateFrom != "" && date < msg.DateFrom {
			continue
		}
		if msg.DateTo != "" && date > msg.DateTo {
			continue
		}
		if search != "" &&
			!strings.Contains(strings.ToLower(d.Filename), search) &&
			!strings.Contains(strings.ToLower(d.Title), search) &&
			!strings.Contains(strings.ToLower(d.Notes), search) {
			continue
		}
		matched = append(matched, entry{doc: d, date: date})
	}
	slices.SortFunc(matched, func(a, b entry) int {
		if c := cmp.Compare(b.date, a.date); c != 0 {
			return c
		}
		if c := b.doc.UploadedAt.Compare(a.doc.UploadedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.doc.ID, b.doc.ID)
	})

	page, total, _ := paginate(matched, msg.Offset, msg.Limit)
	out := make([]*floatv1.Document, len(page))
	for i, e := range page {
		out[i] = toProtoDocument(e.doc, links[e.doc.ID])
	}
	return connect.NewResponse(&floatv1.ListDocumentsResponse{Documents: out, Total: total}), nil
}

// containsAll reports whether have includes every element of want.
func containsAll(have, want []string) bool {
	for _, w := range want {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}

func (h *Handler) GetDocument(ctx context.Context, req *connect.Request[floatv1.GetDocumentRequest]) (*connect.Response[floatv1.GetDocumentResponse], error) {
	if err := validateDocumentID(req.Msg.Id); err != nil {
		return nil, err
	}
	d, _, err := h.findDocument(req.Msg.Id)
	if err != nil {
		return nil, documentErr(ctx, err, "get document failed", "id", req.Msg.Id)
	}
	links, err := h.cachedDocumentLinks(ctx)
	if err != nil {
		return nil, rpcErr(ctx, err, "get document: read links failed")
	}
	return connect.NewResponse(&floatv1.GetDocumentResponse{Document: toProtoDocument(d, links[d.ID])}), nil
}

func (h *Handler) GetDocumentContent(ctx context.Context, req *connect.Request[floatv1.GetDocumentContentRequest]) (*connect.Response[floatv1.GetDocumentContentResponse], error) {
	if err := validateDocumentID(req.Msg.Id); err != nil {
		return nil, err
	}
	d, _, err := h.findDocument(req.Msg.Id)
	if err != nil {
		return nil, documentErr(ctx, err, "get document content failed", "id", req.Msg.Id)
	}
	data, err := os.ReadFile(documents.BlobPath(h.dataDir, d))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("document %s: file is missing from the data directory", d.ID))
		}
		return nil, rpcErr(ctx, err, "get document content: read failed", "id", d.ID)
	}
	return connect.NewResponse(&floatv1.GetDocumentContentResponse{
		Content:     data,
		ContentType: d.ContentType,
		Filename:    d.Filename,
	}), nil
}

func (h *Handler) UpdateDocument(ctx context.Context, req *connect.Request[floatv1.UpdateDocumentRequest]) (*connect.Response[floatv1.UpdateDocumentResponse], error) {
	msg := req.Msg
	if err := validateDocumentID(msg.Id); err != nil {
		return nil, err
	}
	if msg.Date != nil {
		if err := validateDocumentDate("date", *msg.Date); err != nil {
			return nil, err
		}
	}
	pre, _, err := h.findDocument(msg.Id)
	if err != nil {
		return nil, documentErr(ctx, err, "update document failed", "id", msg.Id)
	}

	var updated documents.Document
	err = h.lock.DoConfig(ctx, "update document "+pre.Filename, []string{documents.FilePath(h.dataDir)}, func() error {
		d, docs, err := h.findDocument(msg.Id)
		if err != nil {
			return err
		}
		next := d
		if msg.Title != nil {
			next.Title = *msg.Title
		}
		if msg.Date != nil {
			next.Date = *msg.Date
		}
		if msg.Notes != nil {
			next.Notes = *msg.Notes
		}
		remove := documents.NormalizeLabels(msg.RemoveLabels)
		next.Labels = slices.DeleteFunc(
			documents.NormalizeLabels(append(slices.Clone(d.Labels), msg.AddLabels...)),
			func(l string) bool { return slices.Contains(remove, l) })

		updated = next
		if next.Title == d.Title && next.Date == d.Date && next.Notes == d.Notes && slices.Equal(next.Labels, documents.NormalizeLabels(d.Labels)) {
			return txlock.ErrNoChanges
		}
		for i := range docs {
			if docs[i].ID == next.ID {
				docs[i] = next
			}
		}
		return documents.Save(h.dataDir, docs)
	})
	if err != nil {
		return nil, documentErr(ctx, err, "update document failed", "id", msg.Id)
	}
	links, err := h.cachedDocumentLinks(ctx)
	if err != nil {
		return nil, rpcErr(ctx, err, "update document: read links failed")
	}
	return connect.NewResponse(&floatv1.UpdateDocumentResponse{Document: toProtoDocument(updated, links[updated.ID])}), nil
}

func (h *Handler) DeleteDocument(ctx context.Context, req *connect.Request[floatv1.DeleteDocumentRequest]) (*connect.Response[floatv1.DeleteDocumentResponse], error) {
	msg := req.Msg
	if err := validateDocumentID(msg.Id); err != nil {
		return nil, err
	}
	pre, _, err := h.findDocument(msg.Id)
	if err != nil {
		return nil, documentErr(ctx, err, "delete document failed", "id", msg.Id)
	}
	// Content type never changes, so the blob path from the pre-lock read is
	// the one the in-lock callback deletes.
	paths := []string{documents.FilePath(h.dataDir), documents.BlobPath(h.dataDir, pre)}

	var unlinked []string
	fn := func() error {
		d, docs, err := h.findDocument(msg.Id)
		if err != nil {
			return err
		}
		linked, err := h.linkedFidsOnDisk(ctx, d.ID)
		if err != nil {
			return err
		}
		if len(linked) > 0 {
			if !msg.Unlink {
				return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
					"document %s is linked to %d transaction(s): %s; detach them first or set unlink",
					d.ID, len(linked), strings.Join(linked, ", ")))
			}
			if unlinked, err = h.detachDocument(ctx, d.ID, linked); err != nil {
				return err
			}
		}
		if err := documents.RemoveBlob(h.dataDir, d); err != nil {
			return err
		}
		return documents.Save(h.dataDir, slices.DeleteFunc(docs, func(x documents.Document) bool { return x.ID == d.ID }))
	}

	commitMsg := "delete document " + pre.Filename
	if msg.Unlink {
		err = h.lock.DoWith(ctx, commitMsg, paths, fn)
	} else {
		err = h.lock.DoConfig(ctx, commitMsg, paths, fn)
	}
	if err != nil {
		return nil, documentErr(ctx, err, "delete document failed", "id", msg.Id)
	}
	resp := &floatv1.DeleteDocumentResponse{}
	if msg.Unlink {
		resp.UnlinkedFids = unlinked
	}
	return connect.NewResponse(resp), nil
}
