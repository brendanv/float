package documents

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// testImage is w×h with the left half red and the right half blue.
func testImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{R: 255, A: 255}
			if x >= w/2 {
				c = color.RGBA{B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, testImage(w, h)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, testImage(w, h), &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gifBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}, color.RGBA{G: 255, A: 255}}
	red := image.NewPaletted(image.Rect(0, 0, w, h), pal)   // all index 0
	green := image.NewPaletted(image.Rect(0, 0, w, h), pal) // second frame
	for i := range green.Pix {
		green.Pix[i] = 2
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{Image: []*image.Paletted{red, green}, Delay: []int{10, 10}}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// decodeJPEG checks out is a JPEG and decodes it.
func decodeJPEG(t *testing.T, out []byte) image.Image {
	t.Helper()
	if ct, _, err := Sniff(out); err != nil || ct != "image/jpeg" {
		t.Fatalf("output sniffs as %q (%v), want image/jpeg", ct, err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestModelImageSizes(t *testing.T) {
	tests := []struct {
		name         string
		data         []byte
		maxEdge      int
		wantW, wantH int
	}{
		{"landscape png downscaled", pngBytes(t, 1000, 750), 400, 400, 300},
		{"portrait jpeg downscaled", jpegBytes(t, 750, 1000), 400, 300, 400},
		{"small png not upscaled", pngBytes(t, 100, 50), 1568, 100, 50},
		{"exactly at the limit", pngBytes(t, 1568, 10), 1568, 1568, 10},
		{"extreme aspect keeps 1px", pngBytes(t, 5000, 1), 1568, 1568, 1},
		{"zero maxEdge means default", pngBytes(t, 1600, 100), 0, DefaultModelImageEdge, 98},
		{"custom edge", jpegBytes(t, 800, 600), 400, 400, 300},
		{"gif", gifBytes(t, 1000, 500), 400, 400, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := ModelImage(tt.data, tt.maxEdge)
			if err != nil {
				t.Fatal(err)
			}
			b := decodeJPEG(t, out).Bounds()
			if b.Dx() != tt.wantW || b.Dy() != tt.wantH {
				t.Errorf("got %dx%d, want %dx%d", b.Dx(), b.Dy(), tt.wantW, tt.wantH)
			}
		})
	}
}

// near reports whether c is within tol of want on each RGB channel.
func near(c color.Color, want color.RGBA, tol int) bool {
	r, g, b, _ := c.RGBA()
	d := func(a uint32, b uint8) bool {
		v := int(a>>8) - int(b)
		return v >= -tol && v <= tol
	}
	return d(r, want.R) && d(g, want.G) && d(b, want.B)
}

var (
	red   = color.RGBA{R: 255, A: 255}
	blue  = color.RGBA{B: 255, A: 255}
	white = color.RGBA{R: 255, G: 255, B: 255, A: 255}
)

func TestModelImageContent(t *testing.T) {
	// Colors survive scaling: left red, right blue.
	img := decodeJPEG(t, must(ModelImage(pngBytes(t, 1000, 500), 800)))
	if !near(img.At(100, 200), red, 40) || !near(img.At(700, 200), blue, 40) {
		t.Errorf("scaled colors: left %v right %v", img.At(100, 200), img.At(700, 200))
	}

	// GIF: first frame (red), not the second (green).
	img = decodeJPEG(t, must(ModelImage(gifBytes(t, 20, 20), 0)))
	if !near(img.At(10, 10), red, 40) {
		t.Errorf("gif pixel %v, want the first frame's red", img.At(10, 10))
	}

	// Transparency becomes white, both when scaled and when not.
	for _, size := range []int{50, 800} {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, size, size))); err != nil {
			t.Fatal(err)
		}
		img = decodeJPEG(t, must(ModelImage(buf.Bytes(), 400)))
		if !near(img.At(10, 10), white, 8) {
			t.Errorf("size %d: transparent pixel became %v, want white", size, img.At(10, 10))
		}
	}
}

func TestModelImageWebP(t *testing.T) {
	for name, wantMax := range map[string]int{"lossy.webp": 150, "alpha-lossless.webp": 0} {
		t.Run(name, func(t *testing.T) {
			data := readFixture(t, name)
			if ct, _, err := Sniff(data); err != nil || ct != "image/webp" {
				t.Fatalf("fixture sniffs as %q (%v)", ct, err)
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if wantMax != 0 && max(cfg.Width, cfg.Height) != wantMax {
				t.Fatalf("fixture is %dx%d", cfg.Width, cfg.Height)
			}
			edge := max(cfg.Width, cfg.Height) / 2
			b := decodeJPEG(t, must(ModelImage(data, edge))).Bounds()
			if max(b.Dx(), b.Dy()) != edge {
				t.Errorf("got %dx%d from %dx%d, want long edge %d", b.Dx(), b.Dy(), cfg.Width, cfg.Height, edge)
			}
		})
	}
}

// withEXIFOrientation inserts an APP1 Exif segment with the given
// orientation right after the JPEG's SOI marker.
func withEXIFOrientation(t *testing.T, jpg []byte, o uint16, bo binary.ByteOrder) []byte {
	t.Helper()
	tiff := make([]byte, 8+2+12+4)
	if bo == binary.LittleEndian {
		copy(tiff, "II")
	} else {
		copy(tiff, "MM")
	}
	bo.PutUint16(tiff[2:], 42)
	bo.PutUint32(tiff[4:], 8)
	bo.PutUint16(tiff[8:], 1)       // one entry
	bo.PutUint16(tiff[10:], 0x0112) // Orientation
	bo.PutUint16(tiff[12:], 3)      // SHORT
	bo.PutUint32(tiff[14:], 1)      // count
	bo.PutUint16(tiff[18:], o)
	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	seg = append(seg, payload...)
	out := append([]byte{}, jpg[:2]...)
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

func TestModelImageEXIFOrientation(t *testing.T) {
	src := jpegBytes(t, 400, 200) // left red, right blue
	tests := []struct {
		o                          uint16
		w, h                       int
		first, second              color.RGBA // samples: top-left area, bottom-right area
		firstX, firstY, secX, secY int
	}{
		{1, 400, 200, red, blue, 20, 100, 380, 100},
		{2, 400, 200, blue, red, 20, 100, 380, 100}, // mirrored
		{3, 400, 200, blue, red, 20, 100, 380, 100}, // rotated 180
		{6, 200, 400, red, blue, 100, 20, 100, 380}, // 90 CW: left half on top
		{8, 200, 400, blue, red, 100, 20, 100, 380}, // 90 CCW: right half on top
		{5, 200, 400, red, blue, 100, 20, 100, 380}, // transpose
		{7, 200, 400, blue, red, 100, 20, 100, 380}, // transverse
		{9, 400, 200, red, blue, 20, 100, 380, 100}, // invalid value ignored
	}
	for _, tt := range tests {
		for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			img := decodeJPEG(t, must(ModelImage(withEXIFOrientation(t, src, tt.o, bo), 0)))
			b := img.Bounds()
			if b.Dx() != tt.w || b.Dy() != tt.h {
				t.Errorf("orientation %d (%v): got %dx%d, want %dx%d", tt.o, bo, b.Dx(), b.Dy(), tt.w, tt.h)
				continue
			}
			if !near(img.At(tt.firstX, tt.firstY), tt.first, 40) || !near(img.At(tt.secX, tt.secY), tt.second, 40) {
				t.Errorf("orientation %d (%v): samples %v %v", tt.o, bo, img.At(tt.firstX, tt.firstY), img.At(tt.secX, tt.secY))
			}
		}
	}

	// Orientation is applied after scaling: the long edge still fits.
	b := decodeJPEG(t, must(ModelImage(withEXIFOrientation(t, jpegBytes(t, 800, 600), 6, binary.BigEndian), 400))).Bounds()
	if b.Dx() != 300 || b.Dy() != 400 {
		t.Errorf("rotated + scaled: got %dx%d, want 300x400", b.Dx(), b.Dy())
	}
}

func TestJPEGOrientationMalformed(t *testing.T) {
	jpg := jpegBytes(t, 8, 8)
	good := withEXIFOrientation(t, jpg, 6, binary.LittleEndian)
	tests := map[string][]byte{
		"no exif":     jpg,
		"not a jpeg":  []byte("hello"),
		"truncated":   good[:30],
		"bad tiff":    bytes.Replace(good, []byte("II*\x00"), []byte("XX*\x00"), 1),
		"bad offset":  bytes.Replace(good, []byte("II*\x00\x08\x00\x00\x00"), []byte("II*\x00\xff\xff\x00\x00"), 1),
		"wrong type":  bytes.Replace(good, []byte{0x12, 0x01, 0x03, 0x00}, []byte{0x12, 0x01, 0x04, 0x00}, 1),
		"huge length": append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF}, []byte("Exif\x00\x00")...),
	}
	for name, data := range tests {
		if got := jpegOrientation(data); got != 1 {
			t.Errorf("%s: orientation %d, want 1", name, got)
		}
	}
	if got := jpegOrientation(good); got != 6 {
		t.Errorf("good: orientation %d, want 6", got)
	}
}

// setPNGSize rewrites a PNG's IHDR dimensions (and CRC) without changing its
// pixel data: a tiny file that claims a huge canvas.
func setPNGSize(t *testing.T, data []byte, w, h uint32) []byte {
	t.Helper()
	out := bytes.Clone(data)
	// signature (8) + length (4) + "IHDR" (4) + width + height ...
	if string(out[12:16]) != "IHDR" {
		t.Fatal("no IHDR")
	}
	binary.BigEndian.PutUint32(out[16:], w)
	binary.BigEndian.PutUint32(out[20:], h)
	binary.BigEndian.PutUint32(out[29:], crc32.ChecksumIEEE(out[12:29]))
	return out
}

func TestModelImageErrors(t *testing.T) {
	bomb := setPNGSize(t, pngBytes(t, 4, 4), 10000, 10000)
	if _, err := ModelImage(bomb, 0); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("bomb: err = %v, want ErrImageTooLarge", err)
	}
	for name, data := range map[string][]byte{
		"empty":     nil,
		"pdf":       readFixture(t, "statement.pdf"),
		"text":      []byte("just some text"),
		"truncated": pngBytes(t, 10, 10)[:20],
	} {
		if _, err := ModelImage(data, 0); !errors.Is(err, ErrUnsupportedType) {
			t.Errorf("%s: err = %v, want ErrUnsupportedType", name, err)
		}
	}
	// A valid header with corrupt pixel data is a decode error.
	pngData := pngBytes(t, 10, 10)
	if _, err := ModelImage(pngData[:len(pngData)-20], 0); err == nil {
		t.Error("corrupt png: want error")
	}
}

// setPNGFormat rewrites a PNG's IHDR bit depth and color type (and CRC).
func setPNGFormat(t *testing.T, data []byte, depth, colorType byte) []byte {
	t.Helper()
	out := bytes.Clone(data)
	out[24], out[25] = depth, colorType
	binary.BigEndian.PutUint32(out[29:], crc32.ChecksumIEEE(out[12:29]))
	return out
}

// The decode budget counts bytes per pixel: a 16-bit RGBA PNG under the
// pixel cap still decodes to far more memory than an 8-bit one.
func TestModelImageDecodedBytes(t *testing.T) {
	// 7000×7000 = 49 MP: under MaxModelImagePixels, but 392 MB at 16-bit
	// RGBA. Refused from the header alone, before any allocation.
	big := setPNGFormat(t, setPNGSize(t, pngBytes(t, 4, 4), 7000, 7000), 16, 6)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(big))
	if err != nil || cfg.ColorModel != color.NRGBA64Model {
		t.Fatalf("fixture header: %v, %v", cfg.ColorModel, err)
	}
	if _, err := ModelImage(big, 0); !errors.Is(err, ErrImageTooLarge) || !strings.Contains(err.Error(), "decodes to") {
		t.Errorf("16-bit 49 MP: err = %v, want ErrImageTooLarge (decoded bytes)", err)
	}

	tests := []struct {
		name  string
		w, h  int
		model color.Model
		ok    bool
	}{
		{"8-bit RGBA 49 MP", 7000, 7000, color.NRGBAModel, true},
		{"16-bit RGBA 49 MP", 7000, 7000, color.NRGBA64Model, false},
		{"16-bit RGBA 30 MP", 6000, 5000, color.RGBA64Model, true},
		{"16-bit gray 49 MP", 7000, 7000, color.Gray16Model, true},
		{"YCbCr 48 MP", 8000, 6000, color.YCbCrModel, true},
		{"paletted 49 MP", 7000, 7000, color.Palette{color.Black, color.White}, true},
		{"unknown model 30 MP", 6000, 5000, color.ModelFunc(func(c color.Color) color.Color { return c }), true},
		{"unknown model 40 MP", 8000, 5000, color.ModelFunc(func(c color.Color) color.Color { return c }), false},
		{"8-bit RGBA 51 MP", 10000, 5100, color.NRGBAModel, false},
		{"widest side", MaxModelImageSide, 700, color.NRGBAModel, true},
		{"wider than MaxModelImageSide", MaxModelImageSide + 1, 10, color.GrayModel, false},
		{"taller than MaxModelImageSide", 1, 1_000_000, color.GrayModel, false},
	}
	for _, tt := range tests {
		err := checkDecodeSize(image.Config{Width: tt.w, Height: tt.h, ColorModel: tt.model})
		if tt.ok != (err == nil) || err != nil && !errors.Is(err, ErrImageTooLarge) {
			t.Errorf("%s: err = %v, want ok=%v", tt.name, err, tt.ok)
		}
	}
}

func TestFitWithin(t *testing.T) {
	tests := []struct{ w, h, edge, wantW, wantH int }{
		{100, 100, 50, 50, 50},
		{100, 100, 200, 100, 100},
		{3, 2, 2, 2, 1},
		{10000, 3, 100, 100, 1},
		{1, 10000, 100, 1, 100},
	}
	for _, tt := range tests {
		if w, h := fitWithin(tt.w, tt.h, tt.edge); w != tt.wantW || h != tt.wantH {
			t.Errorf("fitWithin(%d, %d, %d) = %d, %d; want %d, %d", tt.w, tt.h, tt.edge, w, h, tt.wantW, tt.wantH)
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func BenchmarkModelImage12MP(b *testing.B) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, testImage(4032, 3024), nil); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	for b.Loop() {
		if _, err := ModelImage(data, DefaultModelImageEdge); err != nil {
			b.Fatal(err)
		}
	}
}
