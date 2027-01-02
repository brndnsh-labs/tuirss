package images

import (
	"image"
	"image/color"
)

// sixelColors leaves one of Sixel's 256 colors for transparent pixels.
const sixelColors = 255

// bin is the pixels whose colors are the same in the top six bits per channel,
// which is about as fine as Sixel's own colors (0–100 per channel).
type bin struct {
	n   float64
	sum [3]float64
}

func (b bin) at(ch int) float64 { return b.sum[ch] / b.n }

// colorBox is a group of bins that will share a color.
type colorBox struct {
	bins []bin
	mean [3]float64
	axis int     // the channel its colors differ most in
	err  float64 // how much, over all of its pixels
}

func newColorBox(bins []bin) colorBox {
	b := colorBox{bins: bins}
	var n float64
	var sum, sq [3]float64
	for _, c := range bins {
		n += c.n
		for ch := range 3 {
			sum[ch] += c.sum[ch]
			sq[ch] += c.sum[ch] * c.at(ch)
		}
	}
	for ch := range 3 {
		b.mean[ch] = sum[ch] / n
		if e := sq[ch] - sum[ch]*b.mean[ch]; e > b.err {
			b.axis, b.err = ch, e
		}
	}
	return b
}

// split divides a box at its mean. Both halves are empty of each other's colors
// and, as long as err is above zero, neither has none.
func (b colorBox) split() (lo, hi []bin) {
	i, j := 0, len(b.bins)
	for i < j {
		if b.bins[i].at(b.axis) < b.mean[b.axis] {
			i++
		} else {
			j--
			b.bins[i], b.bins[j] = b.bins[j], b.bins[i]
		}
	}
	return b.bins[:i], b.bins[i:]
}

func binOf(p []uint8) int { return int(p[0]>>2)<<12 | int(p[1]>>2)<<6 | int(p[2]>>2) }

// quantize reduces an image to the colors Sixel can show, by repeatedly
// splitting the group of colors that a single one would stand in for worst. It
// returns nil for images with partly transparent pixels. Those get blended with
// the background when they're drawn, so their final colors aren't known yet.
func quantize(img *image.RGBA) *image.Paletted {
	index := make([]int32, 1<<18) // of each bin in bins, plus one
	var bins []bin
	clear := false
	for i := 0; i < len(img.Pix); i += 4 {
		p := img.Pix[i : i+4 : i+4]
		switch p[3] {
		case 0:
			clear = true
			continue
		case 0xff:
		default:
			return nil
		}
		at := &index[binOf(p)]
		if *at == 0 {
			bins = append(bins, bin{})
			*at = int32(len(bins))
		}
		b := &bins[*at-1]
		b.n++
		for ch := range 3 {
			b.sum[ch] += float64(p[ch])
		}
	}

	var boxes []colorBox
	if len(bins) > 0 {
		boxes = append(boxes, newColorBox(append([]bin(nil), bins...))) // splitting reorders them
	}
	for len(boxes) > 0 && len(boxes) < sixelColors {
		worst := 0
		for i := range boxes {
			if boxes[i].err > boxes[worst].err {
				worst = i
			}
		}
		lo, hi := boxes[worst].split()
		if len(lo) == 0 || len(hi) == 0 {
			break // every box is a single color by now
		}
		boxes[worst] = newColorBox(lo)
		boxes = append(boxes, newColorBox(hi))
	}

	pal := make(color.Palette, 0, len(boxes)+1)
	for _, b := range boxes {
		pal = append(pal, color.RGBA{uint8(b.mean[0] + 0.5), uint8(b.mean[1] + 0.5), uint8(b.mean[2] + 0.5), 0xff})
	}
	nearest := make([]uint8, len(bins))
	for i, c := range bins {
		r, g, b := c.at(0), c.at(1), c.at(2)
		best := 0.0
		for j := range boxes {
			m := &boxes[j].mean
			dr, dg, db := r-m[0], g-m[1], b-m[2]
			if d := dr*dr + dg*dg + db*db; j == 0 || d < best {
				nearest[i], best = uint8(j), d
			}
		}
	}
	none := uint8(len(pal))
	if clear {
		pal = append(pal, color.RGBA{})
	}
	out := image.NewPaletted(img.Rect, pal)
	for i := range out.Pix {
		p := img.Pix[i*4 : i*4+4 : i*4+4]
		if p[3] == 0 {
			out.Pix[i] = none
		} else {
			out.Pix[i] = nearest[index[binOf(p)]-1]
		}
	}
	return out
}
