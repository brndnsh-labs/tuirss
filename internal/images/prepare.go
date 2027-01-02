package images

import (
	"bytes"
	"fmt"
	"image"
	"sync"

	"golang.org/x/image/draw"
)

// Box is the space an image may take up, and what it's drawn with.
type Box struct {
	MaxW, MaxH   int // pixels
	CellW, CellH int // the size of a terminal cell in pixels
	Sixel        bool
}

// shape is everything a prepared picture's pixels depend on.
type shape struct {
	w, h         int
	cellW, cellH int
	sixel        bool
}

// Size is how large an image is drawn, in pixels: as large as fits, but never
// larger than it is.
func (b Box) Size(in Info) (w, h int) {
	if in.W <= 0 || in.H <= 0 {
		return 0, 0
	}
	s := min(1, float64(b.MaxW)/float64(in.W), float64(b.MaxH)/float64(in.H))
	return max(int(float64(in.W)*s), 1), max(int(float64(in.H)*s), 1)
}

// Cells is how many terminal cells an image takes up.
func (b Box) Cells(in Info) (cols, rows int) {
	w, h := b.Size(in)
	return (w + b.CellW - 1) / b.CellW, (h + b.CellH - 1) / b.CellH
}

func (b Box) shape(in Info) shape {
	w, h := b.Size(in)
	return shape{w, h, b.CellW, b.CellH, b.Sixel}
}

// largeOnes lets images of over largeImage pixels be prepared one at a time. They
// take hundreds of megabytes while that lasts.
var largeOnes sync.Mutex

const largeImage = 16_000_000

// prepare decodes an image and makes the picture that's drawn in box. Bubble
// Tea could draw the original, but it scales and encodes while the whole
// interface waits, so as much of that as possible is done here:
//
//   - The picture is shrunk, and padded to whole cells, so that each of its
//     pixels is one on the screen and it isn't scaled again.
//   - For Sixel it only uses as many colors as Sixel has. Picking them is most
//     of the work of encoding an image.
func prepare(data []byte, box Box) (Info, image.Image, error) {
	info, err := readInfo(data)
	if err != nil {
		return Info{}, nil, err
	}
	if info.W*info.H > largeImage {
		largeOnes.Lock()
		defer largeOnes.Unlock()
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Info{}, nil, fmt.Errorf("%w: %w", errFormat, err)
	}
	w, h := box.Size(info)
	cols, rows := box.Cells(info)
	pic := image.NewRGBA(image.Rect(0, 0, cols*box.CellW, rows*box.CellH))
	to := image.Rect(0, 0, w, h)
	if b := img.Bounds(); b.Size() == to.Size() {
		draw.Draw(pic, to, img, b.Min, draw.Src)
	} else {
		shrink(pic, to, img)
	}
	if box.Sixel {
		if p := quantize(pic); p != nil {
			return info, p, nil
		}
	}
	return info, pic, nil
}

// scaleBuffer is how many pixels are scaled at once, each of which takes 32
// bytes meanwhile.
const scaleBuffer = 1 << 20

// shrink draws all of img in the rectangle to. The scaler needs a buffer as wide
// as the result and as high as the original, which is huge for tall images. So
// those get their new width first and then their new height, in pieces.
func shrink(dst draw.Image, to image.Rectangle, img image.Image) {
	b, w := img.Bounds(), to.Dx()
	if w*b.Dy() <= scaleBuffer {
		draw.CatmullRom.Scale(dst, to, img, b, draw.Src, nil)
		return
	}
	mid := image.NewRGBA(image.Rect(0, 0, w, b.Dy()))
	step := max(scaleBuffer/w, 1)
	scaler := draw.CatmullRom.NewScaler(w, step, b.Dx(), step) // reuses its buffer
	for y := 0; y < b.Dy(); y += step {
		end := min(y+step, b.Dy())
		scaler.Scale(mid, image.Rect(0, y, w, end),
			img, image.Rect(b.Min.X, b.Min.Y+y, b.Max.X, b.Min.Y+end), draw.Src, nil)
	}
	step = max(scaleBuffer/b.Dy(), 1)
	scaler = draw.CatmullRom.NewScaler(step, to.Dy(), step, b.Dy())
	for x := 0; x < w; x += step {
		end := min(x+step, w)
		scaler.Scale(dst, image.Rect(to.Min.X+x, to.Min.Y, to.Min.X+end, to.Max.Y),
			mid, image.Rect(x, 0, end, b.Dy()), draw.Src, nil)
	}
}
