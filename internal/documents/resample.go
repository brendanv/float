package documents

import (
	"image"
	"math"
	"slices"

	"golang.org/x/image/draw"
)

// scaleCatmullRom draws src, scaled to fill dst's bounds, over dst's pixels
// (Porter-Duff over, like draw.Over) with a separable Catmull-Rom filter
// whose support widens when shrinking, as golang.org/x/image/draw does.
//
// It exists to bound memory. draw.CatmullRom.Scale filters every source row
// horizontally into a float64 scratch buffer of dstWidth × srcHeight × 32
// bytes before filtering vertically (kernelScaler.makeTmpBuf in x/image's
// scale.go): about 350 MB for a 50 MP square photo scaled to 1568 px, on top
// of the decoded image. (Pre-shrinking with a cheap scaler doesn't fix that:
// the buffer is still at least dstWidth × dstHeight × 32 bytes, 79 MB at
// 1568 × 1568.) Here each source row is converted to 8-bit RGBA, filtered
// horizontally into a ring holding only the rows the vertical filter still
// needs, and dst is written one row at a time. Scratch is the ring,
// about 16 × dstWidth × (4 × srcHeight/dstHeight + 2) bytes (with uniform
// scaling at most ~100 × srcWidth, as rounding dstHeight can stretch the
// vertical ratio by up to half), plus the filter weights (about
// 16 × (srcWidth + srcHeight) bytes) and one source row (4 × srcWidth):
// under 10 MB for anything within MaxModelImageSide, whatever the output
// size, and under 1 MB for a 50 MP photo scaled to 1568 px. Output matches draw.CatmullRom.Scale with draw.Over to within
// rounding (the row conversion quantizes 16-bit sources to 8 bits first,
// which doesn't matter for an 8-bit JPEG).
func scaleCatmullRom(dst *image.RGBA, src image.Image) {
	sb, db := src.Bounds(), dst.Bounds()
	sw, sh, dw, dh := sb.Dx(), sb.Dy(), db.Dx(), db.Dy()
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	xs := kernelTaps(draw.CatmullRom, dw, sw)
	ys := kernelTaps(draw.CatmullRom, dh, sh)

	window := 0
	for _, t := range ys {
		window = max(window, len(t.w))
	}
	// ring[sy%window] holds source row sy filtered horizontally: dw
	// premultiplied RGBA pixels, 0–255 per channel.
	ring := make([][]float32, window)
	for i := range ring {
		ring[i] = make([]float32, 4*dw)
	}
	// row is one source row converted to premultiplied 8-bit RGBA; draw.Draw
	// has fast paths for the decoders' image types (YCbCr, NRGBA, Gray, ...).
	row := image.NewRGBA(image.Rect(0, 0, sw, 1))
	next := 0 // next source row (relative to sb.Min.Y) to filter into the ring

	for dy, ty := range ys {
		for ; next < ty.start+len(ty.w); next++ {
			draw.Draw(row, row.Rect, src, image.Pt(sb.Min.X, sb.Min.Y+next), draw.Src)
			out := ring[next%window]
			for dx, tx := range xs {
				pix := row.Pix[4*tx.start : 4*(tx.start+len(tx.w))]
				var r, g, b, a float32
				for k, w := range tx.w {
					p := pix[4*k : 4*k+4 : 4*k+4]
					r += w * float32(p[0])
					g += w * float32(p[1])
					b += w * float32(p[2])
					a += w * float32(p[3])
				}
				o := out[4*dx : 4*dx+4 : 4*dx+4]
				o[0], o[1], o[2], o[3] = r, g, b, a
			}
		}

		d := dst.Pix[dst.PixOffset(db.Min.X, db.Min.Y+dy):]
		for dx := range dw {
			var r, g, b, a float32
			for k, w := range ty.w {
				p := ring[(ty.start+k)%window][4*dx : 4*dx+4 : 4*dx+4]
				r += w * p[0]
				g += w * p[1]
				b += w * p[2]
				a += w * p[3]
			}
			// The kernel's negative lobes can overshoot: keep alpha in range
			// and premultiplied color within alpha, then composite.
			a = min(max(a, 0), 255)
			keep := 1 - a/255
			q := d[4*dx : 4*dx+4 : 4*dx+4]
			q[0] = uint8(min(max(r, 0), a) + float32(q[0])*keep + 0.5)
			q[1] = uint8(min(max(g, 0), a) + float32(q[1])*keep + 0.5)
			q[2] = uint8(min(max(b, 0), a) + float32(q[2])*keep + 0.5)
			q[3] = uint8(a + float32(q[3])*keep + 0.5)
		}
	}
}

// taps are the normalized filter weights of one destination column or row:
// w[k] weighs source column or row start+k.
type taps struct {
	start int
	w     []float32
}

// kernelTaps computes the weights of q for scaling sn source pixels to dn
// destination pixels along one axis, mirroring newDistrib in x/image's
// scale.go: pixel centers at +0.5, and when shrinking the support is widened
// by the scale factor so every source pixel contributes.
func kernelTaps(q *draw.Kernel, dn, sn int) []taps {
	scale := float64(sn) / float64(dn)
	halfWidth, argScale := q.Support, 1.0
	if scale > 1 {
		halfWidth *= scale
		argScale = 1 / scale
	}
	out := make([]taps, dn)
	var ws []float64
	for i := range out {
		center := (float64(i)+0.5)*scale - 0.5
		lo := max(0, int(math.Floor(center-halfWidth)))
		hi := max(lo, min(sn, int(math.Ceil(center+halfWidth))))
		w := make([]float32, hi-lo)
		total := 0.0
		ws = slices.Grow(ws[:0], hi-lo)[:hi-lo]
		clear(ws)
		for c := lo; c < hi; c++ {
			if t := math.Abs((center - float64(c)) * argScale); t < q.Support {
				ws[c-lo] = q.At(t)
				total += ws[c-lo]
			}
		}
		if total != 0 {
			for k := range ws {
				w[k] = float32(ws[k] / total)
			}
		}
		out[i] = taps{start: lo, w: w}
	}
	return out
}
