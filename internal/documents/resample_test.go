package documents

import (
	"image"
	"image/color"
	"math/rand/v2"
	"runtime"
	"testing"

	"golang.org/x/image/draw"
)

// noisyNRGBA is a w×h image of random colors with random alpha, the worst
// case for kernel overshoot and premultiplication.
func noisyNRGBA(w, h int) *image.NRGBA {
	r := rand.New(rand.NewPCG(1, 2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.IntN(256))
	}
	return img
}

func whiteRGBA(w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	return dst
}

// scaleCatmullRom must produce what draw.CatmullRom.Scale does, which it
// replaces only to bound memory.
func TestScaleCatmullRomMatchesXImage(t *testing.T) {
	ycc := image.NewYCbCr(image.Rect(0, 0, 301, 199), image.YCbCrSubsampleRatio420)
	for i := range ycc.Y {
		ycc.Y[i] = uint8(i * 7)
	}
	for i := range ycc.Cb {
		ycc.Cb[i], ycc.Cr[i] = uint8(i*3), uint8(255-i*5)
	}
	gray := image.NewGray(image.Rect(0, 0, 400, 60))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i % 251 * 13)
	}
	pal := image.NewPaletted(image.Rect(0, 0, 90, 90), color.Palette{color.Black, color.White, color.Transparent})
	for i := range pal.Pix {
		pal.Pix[i] = uint8(i % 3)
	}
	offset := noisyNRGBA(200, 200).SubImage(image.Rect(13, 27, 177, 150))

	tests := []struct {
		name   string
		src    image.Image
		dw, dh int
	}{
		{"noisy NRGBA 4.5x", noisyNRGBA(300, 200), 67, 45},
		{"noisy NRGBA 1.3x", noisyNRGBA(130, 70), 100, 54},
		{"YCbCr 4:2:0", ycc, 120, 79},
		{"gray wide", gray, 100, 15},
		{"paletted with transparency", pal, 31, 31},
		{"sub-image with offset bounds", offset, 50, 37},
		{"one axis unscaled", noisyNRGBA(1, 500), 1, 100},
		{"to one pixel", noisyNRGBA(40, 3), 13, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := whiteRGBA(tt.dw, tt.dh)
			draw.CatmullRom.Scale(want, want.Bounds(), tt.src, tt.src.Bounds(), draw.Over, nil)
			got := whiteRGBA(tt.dw, tt.dh)
			scaleCatmullRom(got, tt.src)
			maxDiff := 0
			for i := range got.Pix {
				d := int(got.Pix[i]) - int(want.Pix[i])
				maxDiff = max(maxDiff, d, -d)
			}
			// Rounding differs: x/image works in 16-bit and float64, this
			// in 8-bit rows and float32.
			if maxDiff > 2 {
				t.Errorf("max channel difference from draw.CatmullRom = %d, want <= 2", maxDiff)
			}
		})
	}
}

// Resizing a large photo must not allocate in proportion to the source:
// draw.CatmullRom.Scale needed dstWidth × srcHeight × 32 bytes of scratch
// (~290 MB here), which the decode budget doesn't count.
func TestScaleCatmullRomMemory(t *testing.T) {
	side := 6000
	if raceEnabled || testing.Short() {
		side = 3000 // allocation doesn't depend on the source size; time does
	}
	// What the JPEG decoder returns for a phone photo.
	src := image.NewYCbCr(image.Rect(0, 0, side, side), image.YCbCrSubsampleRatio420)
	for i := range src.Y {
		src.Y[i] = uint8(i)
	}
	w, h := fitWithin(side, side, DefaultModelImageEdge)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	dst := whiteRGBA(w, h)
	scaleCatmullRom(dst, src)
	runtime.ReadMemStats(&after)

	allocated := after.TotalAlloc - before.TotalAlloc
	scratch := allocated - uint64(len(dst.Pix))
	t.Logf("%dx%d -> %dx%d: allocated %.1f MB (output %.1f MB, scratch %.2f MB)",
		side, side, w, h, float64(allocated)/1e6, float64(len(dst.Pix))/1e6, float64(scratch)/1e6)
	if scratch > 4<<20 {
		t.Errorf("scratch = %d bytes, want < 4 MiB", scratch)
	}
	runtime.KeepAlive(src)
}
