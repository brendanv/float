package documents

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // decoder registration; image.Decode returns a GIF's first frame
	"image/jpeg"
	_ "image/png" // decoder registration

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decoder registration
)

const (
	// DefaultModelImageEdge is the long-edge pixel limit for images sent to a
	// model: about what vision models use internally, so larger images only
	// cost bytes.
	DefaultModelImageEdge = 1568
	// MaxModelImagePixels is the largest image (width × height, from the
	// header) ModelImage will decode, guarding against decompression bombs:
	// a small file can declare a huge canvas and decoding allocates it all.
	// 50 MP covers any phone camera.
	MaxModelImagePixels = 50_000_000
	// MaxModelImageSide is the largest width or height ModelImage will decode:
	// the JPEG and GIF format limit (WebP's is 16383). Only PNG can declare
	// more, and a 50 MP image a million pixels wide is no photo or scan; the
	// cap keeps the resampler's per-axis buffers (filter weights, one source
	// row) small however lopsided the image is.
	MaxModelImageSide = 1<<16 - 1
	// MaxModelImageDecodedBytes caps the memory decoding allocates: pixels
	// times bytes per pixel of the header's color model (8 for a 16-bit
	// RGBA PNG, so a 50 MP one would need 400 MB).
	MaxModelImageDecodedBytes = 256 << 20
	// ModelImageQuality is the JPEG quality of ModelImage output.
	ModelImageQuality = 85
)

// ErrImageTooLarge is returned by ModelImage for images over
// MaxModelImagePixels, MaxModelImageSide or MaxModelImageDecodedBytes.
var ErrImageTooLarge = errors.New("image too large")

// modelImageFormats are the image.DecodeConfig format names ModelImage accepts.
var modelImageFormats = map[string]bool{"jpeg": true, "png": true, "gif": true, "webp": true}

// ModelImage decodes a JPEG/PNG/WebP/GIF document and returns a JPEG whose long
// edge is at most maxEdge pixels (no upscaling), for sending to an AI model.
//
// maxEdge <= 0 means DefaultModelImageEdge. GIFs use their first frame.
// Transparent areas become white (JPEG has no alpha; black would hide dark
// text). A JPEG's EXIF orientation is applied, so phone photos come out
// upright; metadata (EXIF, GPS) is not copied to the output. Non-image input
// wraps ErrUnsupportedType; an image over MaxModelImagePixels wraps
// ErrImageTooLarge.
//
// Downscaling uses Catmull-Rom, widened when shrinking (as x/image/draw
// does), so fine print on receipts stays legible instead of aliasing as it
// does with ApproxBiLinear. It is slower, but runs once per request on at most
// MaxModelImagePixels. The resampler is scaleCatmullRom rather than
// draw.CatmullRom.Scale, whose scratch buffer (32 bytes × output width ×
// source height, ~350 MB for a 50 MP photo) the decode budget doesn't cover;
// scaleCatmullRom streams rows and needs a few MB beyond the output image.
func ModelImage(data []byte, maxEdge int) ([]byte, error) {
	if maxEdge <= 0 {
		maxEdge = DefaultModelImageEdge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("documents: model image: %w: %v", ErrUnsupportedType, err)
	}
	if !modelImageFormats[format] {
		return nil, fmt.Errorf("documents: model image: %w: %s", ErrUnsupportedType, format)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("documents: model image: invalid dimensions %dx%d", cfg.Width, cfg.Height)
	}
	if err := checkDecodeSize(cfg); err != nil {
		return nil, fmt.Errorf("documents: model image: %w", err)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("documents: model image: decode %s: %w", format, err)
	}

	sb := src.Bounds()
	w, h := fitWithin(sb.Dx(), sb.Dy(), maxEdge)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	if w == sb.Dx() && h == sb.Dy() {
		draw.Draw(dst, dst.Bounds(), src, sb.Min, draw.Over)
	} else {
		scaleCatmullRom(dst, src)
	}

	out := dst
	if format == "jpeg" {
		out = orient(dst, jpegOrientation(data))
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: ModelImageQuality}); err != nil {
		return nil, fmt.Errorf("documents: model image: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// checkDecodeSize refuses images whose header promises more than
// MaxModelImagePixels, MaxModelImageSide or MaxModelImageDecodedBytes, before
// decoding allocates them.
func checkDecodeSize(cfg image.Config) error {
	if cfg.Width > MaxModelImageSide || cfg.Height > MaxModelImageSide {
		return fmt.Errorf("%dx%d: %w (max %d pixels per side)", cfg.Width, cfg.Height, ErrImageTooLarge, MaxModelImageSide)
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if pixels > MaxModelImagePixels {
		return fmt.Errorf("%dx%d: %w (max %d pixels)", cfg.Width, cfg.Height, ErrImageTooLarge, MaxModelImagePixels)
	}
	if decoded := pixels * decodedBytesPerPixel(cfg.ColorModel) / 2; decoded > MaxModelImageDecodedBytes {
		return fmt.Errorf("%dx%d: %w (decodes to %d MiB, max %d MiB)", cfg.Width, cfg.Height, ErrImageTooLarge, decoded>>20, MaxModelImageDecodedBytes>>20)
	}
	return nil
}

// decodedBytesPerPixel is twice the bytes per pixel the decoder allocates
// for an image of color model m (twice, so 4:2:0 YCbCr's 1.5 is whole).
// Models it doesn't know count as the widest, 16-bit RGBA.
func decodedBytesPerPixel(m color.Model) int64 {
	switch m {
	case color.GrayModel, color.AlphaModel:
		return 2
	case color.Gray16Model, color.Alpha16Model:
		return 4
	case color.YCbCrModel:
		// JPEG and lossy WebP decode to YCbCr: 3 bytes per pixel at 4:4:4,
		// 1.5 at the usual 4:2:0. The header doesn't say which, so assume 4:4:4.
		return 6
	case color.RGBAModel, color.NRGBAModel, color.CMYKModel, color.NYCbCrAModel:
		return 8
	case color.RGBA64Model, color.NRGBA64Model:
		return 16
	}
	if _, ok := m.(color.Palette); ok {
		return 2
	}
	return 16
}

// fitWithin scales w×h so the long edge is at most maxEdge, keeping the aspect
// ratio; it never upscales and never returns a zero dimension.
func fitWithin(w, h, maxEdge int) (int, int) {
	long := max(w, h)
	if long <= maxEdge {
		return w, h
	}
	scale := float64(maxEdge) / float64(long)
	nw := max(1, int(float64(w)*scale+0.5))
	nh := max(1, int(float64(h)*scale+0.5))
	return min(nw, maxEdge), min(nh, maxEdge)
}

// jpegOrientation returns the EXIF orientation (1–8) of a JPEG, or 1 when it
// has none or the metadata is malformed. It walks the marker segments up to
// the image data looking for an APP1 "Exif" segment.
func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	i := 2
	for i+4 <= len(data) {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		switch {
		case marker == 0xFF: // fill byte
			i++
			continue
		case marker == 0x01 || marker >= 0xD0 && marker <= 0xD8: // no length
			i += 2
			continue
		case marker == 0xDA || marker == 0xD9: // start of scan / end of image
			return 1
		}
		segLen := int(binary.BigEndian.Uint16(data[i+2:]))
		if segLen < 2 || i+2+segLen > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+segLen]
		if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			if o := exifOrientation(seg[6:]); o != 0 {
				return o
			}
		}
		i += 2 + segLen
	}
	return 1
}

// exifOrientation reads tag 0x0112 from IFD0 of a TIFF-structured EXIF
// block, returning 0 if absent or invalid.
func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 0
	}
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	if bo.Uint16(tiff[2:]) != 42 {
		return 0
	}
	off := int64(bo.Uint32(tiff[4:]))
	if off < 8 || off+2 > int64(len(tiff)) {
		return 0
	}
	ifd := int(off)
	n := int(bo.Uint16(tiff[ifd:]))
	for k := range n {
		e := ifd + 2 + 12*k
		if e+12 > len(tiff) {
			return 0
		}
		if bo.Uint16(tiff[e:]) != 0x0112 {
			continue
		}
		if bo.Uint16(tiff[e+2:]) != 3 { // SHORT
			return 0
		}
		if v := int(bo.Uint16(tiff[e+8:])); v >= 1 && v <= 8 {
			return v
		}
		return 0
	}
	return 0
}

// orient returns img transformed for display according to an EXIF
// orientation value (1 or unknown: unchanged).
func orient(img *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return img
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	// src returns the source pixel shown at destination (x, y).
	src := map[int]func(x, y int) (int, int){
		2: func(x, y int) (int, int) { return w - 1 - x, y },         // mirror horizontal
		3: func(x, y int) (int, int) { return w - 1 - x, h - 1 - y }, // rotate 180
		4: func(x, y int) (int, int) { return x, h - 1 - y },         // mirror vertical
		5: func(x, y int) (int, int) { return y, x },                 // transpose
		6: func(x, y int) (int, int) { return y, h - 1 - x },         // rotate 90 clockwise
		7: func(x, y int) (int, int) { return w - 1 - y, h - 1 - x }, // transverse
		8: func(x, y int) (int, int) { return w - 1 - y, x },         // rotate 90 counter-clockwise
	}[o]
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			sx, sy := src(x, y)
			si := img.PixOffset(sx+img.Rect.Min.X, sy+img.Rect.Min.Y)
			di := out.PixOffset(x, y)
			copy(out.Pix[di:di+4], img.Pix[si:si+4])
		}
	}
	return out
}
