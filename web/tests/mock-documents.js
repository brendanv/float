// Mock documents for tests/mock-api.js: a small PDF statement and a PNG
// receipt (real, valid bytes built here), plus an in-memory store that
// answers the document RPCs the way floatd does (sniffed types, sha256
// dedupe, filters and paging, links, delete refused while linked).
import { createHash } from "node:crypto";
import { deflateSync } from "node:zlib";

// ── tiny PNG encoder ──────────────────────────────────────────────────────

const CRC_TABLE = Array.from({ length: 256 }, (_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c >>> 0;
});

function crc32(buf) {
  let c = 0xffffffff;
  for (const b of buf) c = CRC_TABLE[(c ^ b) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

function pngChunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length);
  const body = Buffer.concat([Buffer.from(type, "ascii"), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(body));
  return Buffer.concat([len, body, crc]);
}

// encodePng encodes an RGB image; pixel(x, y) returns [r, g, b].
function encodePng(width, height, pixel) {
  const raw = Buffer.alloc((width * 3 + 1) * height);
  for (let y = 0; y < height; y++) {
    const row = y * (width * 3 + 1);
    raw[row] = 0; // filter: none
    for (let x = 0; x < width; x++) {
      const [r, g, b] = pixel(x, y);
      raw[row + 1 + x * 3] = r;
      raw[row + 2 + x * 3] = g;
      raw[row + 3 + x * 3] = b;
    }
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 2; // color type: RGB
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    pngChunk("IHDR", ihdr),
    pngChunk("IDAT", deflateSync(raw)),
    pngChunk("IEND", Buffer.alloc(0)),
  ]);
}

// receiptPng draws a receipt: paper, a dark header bar, item lines with
// prices, a dashed rule and a bold total. `seed` varies the line lengths so
// different seeds give different bytes (and sha256s).
export function receiptPng(seed = 0) {
  const W = 180;
  const H = 260;
  const paper = [250, 248, 241];
  const ink = [70, 68, 62];
  const light = [168, 165, 156];
  const rects = [[40, 18, 140, 30, ink], [60, 36, 120, 41, light]];
  for (let i = 0; i < 9; i++) {
    const y = 60 + i * 15;
    const len = 50 + ((i * 37 + seed * 11) % 60);
    rects.push([16, y, 16 + len, y + 5, light], [138, y, 164, y + 5, light]);
  }
  for (let x = 16; x < 164; x += 8) rects.push([x, 200, x + 4, 202, light]);
  rects.push([16, 214, 70, 222, ink], [124, 214, 164, 222, ink]);
  rects.push([56, 240, 124, 244, light]);
  return encodePng(W, H, (x, y) => {
    for (const [x0, y0, x1, y1, c] of rects) if (x >= x0 && x < x1 && y >= y0 && y < y1) return c;
    return paper;
  });
}

// ── tiny PDF writer ───────────────────────────────────────────────────────

// textPdf builds a one-page PDF (US Letter) showing `lines` in Helvetica.
export function textPdf(lines) {
  const esc = (s) => s.replace(/[\\()]/g, (c) => `\\${c}`);
  const text = lines
    .map(([size, line], i) => `BT /F1 ${size} Tf 72 ${720 - i * 22} Td (${esc(line)}) Tj ET`)
    .join("\n");
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
    "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    `<< /Length ${Buffer.byteLength(text)} >>\nstream\n${text}\nendstream`,
  ];
  let out = "%PDF-1.4\n";
  const offsets = [];
  objects.forEach((obj, i) => {
    offsets.push(Buffer.byteLength(out));
    out += `${i + 1} 0 obj\n${obj}\nendobj\n`;
  });
  const xref = Buffer.byteLength(out);
  out += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
  for (const off of offsets) out += `${String(off).padStart(10, "0")} 00000 n \n`;
  out += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return Buffer.from(out, "latin1");
}

const STATEMENT_PDF = textPdf([
  [18, "Chase Sapphire Preferred"],
  [11, "Statement period: Mar 1 - Mar 31, 2026"],
  [11, ""],
  [11, "03/25  WHOLE FOODS MARKET            87.43"],
  [11, "03/25  AMAZON MKTPLACE               34.99"],
  [11, ""],
  [12, "New balance: $1,230.00"],
]);

const RECEIPT_PNG = receiptPng(0);

// The original file of a CSV import (batch MOCK_IMPORT_BATCH_ID), as floatd
// stores it: a document labelled csv/import, linked to the batch's
// transactions.
export const MOCK_IMPORT_CSV = Buffer.from(
  "Date,Description,Amount\n" +
    "2026-03-22,CHIPOTLE 1234,-14.75\n" +
    "2026-03-22,STARBUCKS #4821,-6.50\n" +
    "2026-03-22,METRO TRANSIT,-3.25\n",
  "utf8",
);

// ── fixture ───────────────────────────────────────────────────────────────

function sha256(buf) {
  return createHash("sha256").update(buf).digest("hex");
}

export const MOCK_STATEMENT_ID = "d0c5a1b2";
export const MOCK_RECEIPT_ID = "d0c5e3f4";
export const MOCK_IMPORT_CSV_ID = "d0c5c5f6";

// The import batch whose CSV is MOCK_IMPORT_CSV_ID (mockImports in
// mock-api.js reports the document on it) and that batch's transactions in
// mockTransactions, which the document is linked to.
export const MOCK_IMPORT_BATCH_ID = "2026-02-28-c3d4e5f6";
export const MOCK_IMPORT_CSV_FIDS = ["c3d4e5f6", "c3d4e5f7", "c3d4e5f8"];

// Transactions in mockTransactions that link the statement (their
// documentIds say so too).
export const MOCK_STATEMENT_FIDS = ["a1b2c3d4", "a1b2c3d5"];

// Document metadata as ListDocuments returns it, minus linkedFids (the store
// derives those from the transactions' documentIds).
export const mockDocuments = [
  {
    id: MOCK_STATEMENT_ID,
    filename: "chase-statement-2026-03.pdf",
    contentType: "application/pdf",
    size: String(STATEMENT_PDF.length),
    sha256: sha256(STATEMENT_PDF),
    uploadedAt: "2026-04-02T09:15:00Z",
    title: "Chase Sapphire, March 2026",
    date: "2026-03-31",
    notes: "Monthly statement",
    labels: ["statement"],
  },
  {
    id: MOCK_RECEIPT_ID,
    filename: "IMG_4021.png",
    contentType: "image/png",
    size: String(RECEIPT_PNG.length),
    sha256: sha256(RECEIPT_PNG),
    uploadedAt: "2026-03-26T18:40:00Z",
    title: "",
    date: "2026-03-25",
    notes: "",
    labels: ["receipt"],
  },
  {
    id: MOCK_IMPORT_CSV_ID,
    filename: "chase-checking-2026-02-28-c3d4e5f6.csv",
    contentType: "text/csv",
    size: String(MOCK_IMPORT_CSV.length),
    sha256: sha256(MOCK_IMPORT_CSV),
    uploadedAt: "2026-02-28T20:05:00Z",
    title: "",
    date: "2026-02-28",
    notes: "",
    labels: ["csv", "import"],
    importBatchId: MOCK_IMPORT_BATCH_ID,
  },
];

export const mockDocumentContent = {
  [MOCK_STATEMENT_ID]: STATEMENT_PDF,
  [MOCK_RECEIPT_ID]: RECEIPT_PNG,
  [MOCK_IMPORT_CSV_ID]: MOCK_IMPORT_CSV,
};

const MAX_SIZE = 25 << 20;

// sniff mirrors documents.SniffUpload: the type comes from the bytes; a text
// document is UTF-8 text named *.csv, *.txt, *.md or *.json.
const TEXT_TYPES_BY_EXT = { ".csv": "text/csv", ".txt": "text/plain", ".md": "text/markdown", ".json": "application/json" };
function sniff(buf, filename = "") {
  if (buf.subarray(0, 5).toString("latin1") === "%PDF-") return "application/pdf";
  if (buf[0] === 0x89 && buf.subarray(1, 4).toString("latin1") === "PNG") return "image/png";
  if (buf[0] === 0xff && buf[1] === 0xd8 && buf[2] === 0xff) return "image/jpeg";
  if (buf.subarray(0, 4).toString("latin1") === "GIF8") return "image/gif";
  if (buf.subarray(0, 4).toString("latin1") === "RIFF" && buf.subarray(8, 12).toString("latin1") === "WEBP") return "image/webp";
  const brand = buf.subarray(4, 12).toString("latin1");
  if (/^ftyp(heic|heix|mif1|msf1|hevc)/.test(brand)) {
    throw rpcError(400, "invalid_argument", "unsupported document type: HEIC/HEIF is not supported; export the image as JPEG");
  }
  const text = buf.toString("utf8");
  const textType = TEXT_TYPES_BY_EXT[/\.[^.]*$/.exec(filename)?.[0].toLowerCase()];
  if (textType && !text.includes("\ufffd") && !/^\s*</.test(text) && !text.includes("\0")) return textType;
  throw rpcError(400, "invalid_argument", "unsupported document type: text/plain; charset=utf-8 (allowed: PDF, JPEG, PNG, WebP, GIF); text files are also accepted when named *.csv, *.txt, *.md or *.json");
}

function rpcError(status, code, message) {
  return { rpcError: { status, code, message } };
}

function docDate(d) {
  return d.date || d.uploadedAt.slice(0, 10);
}

// createDocumentStore returns per-page document state and handle(method,
// req), which answers a document RPC with { body, undoable, before } or
// throws { rpcError: { status, code, message } }; it returns null for other
// methods. linkedFor(id) is the set of FIDs linked to a document, for the
// ListTransactions tag:float-docs= filter; documentIdsFor(fid) is a
// transaction's documentIds (in link order, like the float-docs tag), and
// bulkEdit(req) applies BulkEditTransactions' attach/detach operations and
// returns `before`. `transactions` are every row the mock serves (their
// FIDs are the ones that exist, for attachFids).
//
// Undo: `before` is the state a write started from; remember(hash, before)
// files it under the snapshot hash the response carried, and undo(hash,
// newHash) restores it (keeping the state it replaced under newHash, so
// undoing the undo redoes). A hash the store never saw changes nothing.
export function createDocumentStore(transactions) {
  const docs = mockDocuments.map((d) => ({ ...d, labels: [...d.labels] }));
  const content = new Map(Object.entries(mockDocumentContent));
  const links = new Map(docs.map((d) => [d.id, new Set()]));
  const txDocs = new Map(); // fid → document IDs, in link order
  const link = (id, fid) => {
    links.get(id).add(fid);
    const ids = txDocs.get(fid) ?? [];
    if (!ids.includes(id)) txDocs.set(fid, [...ids, id]);
  };
  const unlink = (id, fid) => {
    links.get(id)?.delete(fid);
    txDocs.set(fid, (txDocs.get(fid) ?? []).filter((x) => x !== id));
  };
  const knownFids = new Set(transactions.map((tx) => tx.fid).filter(Boolean));
  for (const tx of transactions) {
    for (const id of tx.documentIds ?? []) if (links.has(id)) link(id, tx.fid);
  }
  // Like an import, the CSV document is linked to its batch's transactions.
  for (const fid of MOCK_IMPORT_CSV_FIDS) if (knownFids.has(fid)) link(MOCK_IMPORT_CSV_ID, fid);
  let uploads = 0;

  // capture / restore copy the whole store (it is a handful of documents).
  const capture = () => ({
    docs: docs.map((d) => ({ ...d, labels: [...d.labels] })),
    content: new Map(content),
    links: new Map([...links].map(([id, fids]) => [id, new Set(fids)])),
    txDocs: new Map([...txDocs].map(([fid, ids]) => [fid, [...ids]])),
  });
  // restore takes over a captured state (undo uses each one once).
  const restore = (state) => {
    docs.splice(0, docs.length, ...state.docs);
    for (const [map, from] of [[content, state.content], [links, state.links], [txDocs, state.txDocs]]) {
      map.clear();
      for (const [k, v] of from) map.set(k, v);
    }
  };
  const snapshots = new Map(); // snapshot hash → state before that write

  const withLinks = (d) => ({ ...d, linkedFids: [...(links.get(d.id) ?? [])].sort() });
  const find = (id) => {
    const d = docs.find((x) => x.id === id);
    if (!d) throw rpcError(404, "not_found", `document "${id}": document not found`);
    return d;
  };

  function list(req) {
    let out = docs.map(withLinks);
    for (const label of req.labels ?? []) out = out.filter((d) => d.labels.includes(label));
    if (req.linkFilter === "DOCUMENT_LINK_FILTER_LINKED") out = out.filter((d) => d.linkedFids.length > 0);
    if (req.linkFilter === "DOCUMENT_LINK_FILTER_UNLINKED") out = out.filter((d) => d.linkedFids.length === 0);
    if (req.dateFrom) out = out.filter((d) => docDate(d) >= req.dateFrom);
    if (req.dateTo) out = out.filter((d) => docDate(d) <= req.dateTo);
    if (req.search) {
      const q = req.search.toLowerCase();
      out = out.filter((d) => [d.filename, d.title, d.notes].some((s) => s.toLowerCase().includes(q)));
    }
    out.sort((a, b) => docDate(b).localeCompare(docDate(a)) || b.uploadedAt.localeCompare(a.uploadedAt));
    const total = out.length;
    const offset = req.offset || 0;
    const limit = req.limit || 0;
    return { documents: out.slice(offset, limit > 0 ? offset + limit : undefined), total };
  }

  function upload(req) {
    const buf = Buffer.from(req.content || "", "base64");
    if (!req.filename) throw rpcError(400, "invalid_argument", "filename is required");
    if (buf.length === 0) throw rpcError(400, "invalid_argument", "content is required (the document is empty)");
    if (buf.length > MAX_SIZE) {
      throw rpcError(400, "invalid_argument", `document is ${buf.length} bytes; the maximum is ${MAX_SIZE} bytes (25 MiB)`);
    }
    const contentType = sniff(buf, req.filename);
    const hash = sha256(buf);
    const existing = docs.find((d) => d.sha256 === hash);
    const fids = [...new Set(req.attachFids ?? [])];
    // Like floatd, an unknown fid fails the whole upload and writes nothing.
    for (const fid of fids) {
      if (!knownFids.has(fid)) throw rpcError(404, "not_found", `transaction ${fid}: not found`);
    }
    const before = capture();
    if (existing) {
      // Only new links are a change; nothing new means no snapshot.
      const added = fids.filter((fid) => !links.get(existing.id).has(fid));
      for (const fid of added) link(existing.id, fid);
      return { body: { document: withLinks(existing), alreadyExisted: true }, undoable: added.length > 0, before };
    }
    uploads++;
    const doc = {
      id: `d0c50${uploads.toString(16).padStart(3, "0")}`,
      filename: req.filename,
      contentType,
      size: String(buf.length),
      sha256: hash,
      uploadedAt: `2026-03-28T12:${String(uploads).padStart(2, "0")}:00Z`,
      title: req.title ?? "",
      date: req.date ?? "",
      notes: req.notes ?? "",
      labels: [...new Set(req.labels ?? [])].sort(),
    };
    docs.push(doc);
    content.set(doc.id, buf);
    links.set(doc.id, new Set());
    for (const fid of fids) link(doc.id, fid);
    return { body: { document: withLinks(doc) }, undoable: true, before };
  }

  function update(req) {
    const d = find(req.id);
    const before = capture();
    if (req.title !== undefined) d.title = req.title;
    if (req.date !== undefined) d.date = req.date;
    if (req.notes !== undefined) d.notes = req.notes;
    const labels = new Set(d.labels);
    for (const l of req.addLabels ?? []) labels.add(l);
    for (const l of req.removeLabels ?? []) labels.delete(l);
    d.labels = [...labels].sort();
    return { body: { document: withLinks(d) }, undoable: true, before };
  }

  function remove(req) {
    const d = find(req.id);
    const linked = [...links.get(d.id)].sort();
    if (linked.length > 0 && !req.unlink) {
      throw rpcError(400, "failed_precondition", `document ${d.id} is linked to ${linked.join(", ")}; set unlink to delete it anyway`);
    }
    const before = capture();
    for (const fid of linked) unlink(d.id, fid);
    docs.splice(docs.indexOf(d), 1);
    content.delete(d.id);
    links.delete(d.id);
    return { body: req.unlink ? { unlinkedFids: linked } : {}, undoable: true, before };
  }

  function handle(method, req) {
    switch (method) {
      case "ListDocuments":
        return { body: list(req), undoable: false };
      case "GetDocument":
        return { body: { document: withLinks(find(req.id)) }, undoable: false };
      case "GetDocumentContent": {
        const d = find(req.id);
        return {
          body: { content: content.get(d.id).toString("base64"), contentType: d.contentType, filename: d.filename },
          undoable: false,
        };
      }
      case "UploadDocument":
        return upload(req);
      case "UpdateDocument":
        return update(req);
      case "DeleteDocument":
        return remove(req);
      default:
        return null;
    }
  }

  // bulkEdit applies the attach/detach operations of a BulkEditTransactions
  // request (proto JSON: { attachDocument: { documentId } }); like floatd,
  // attaching an unknown document fails the whole request and writes nothing.
  function bulkEdit(req) {
    const ops = req.operations ?? [];
    for (const op of ops) if (op.attachDocument) find(op.attachDocument.documentId);
    const before = capture();
    for (const op of ops) {
      for (const fid of req.fids ?? []) {
        if (op.attachDocument) link(op.attachDocument.documentId, fid);
        if (op.detachDocument) unlink(op.detachDocument.documentId, fid);
      }
    }
    return before;
  }

  function undo(hash, newHash) {
    const state = snapshots.get(hash);
    if (!state) return;
    snapshots.delete(hash);
    snapshots.set(newHash, capture());
    restore(state);
  }

  return {
    handle,
    bulkEdit,
    remember: (hash, before) => {
      if (before) snapshots.set(hash, before);
    },
    undo,
    linkedFor: (id) => links.get(id) ?? new Set(),
    documentIdsFor: (fid) => txDocs.get(fid) ?? [],
  };
}
