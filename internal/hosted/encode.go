// Package hosted lets a panel fetch and loop animations that displayd encodes
// and serves itself, instead of receiving them as paced frame pushes.
//
// The pieces are an encoder that turns panel frames into a GIF the Pixoo
// firmware plays cleanly, a bounded in-memory store served at
// /hosted/{device}/{key}.gif, and a Deliverer that plays a hosted URL, waits
// for the panel to fetch it, and pushes the same frames when it does not.
package hosted

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"

	"github.com/csubj/displays/internal/device"
)

// ErrTooManyColors is returned by Encode when the frames need more than the
// 256 colours a GIF palette can hold. The caller pushes those frames instead:
// quantising would change the pixels the panel shows.
var ErrTooManyColors = errors.New("hosted: frames use more than 256 colours")

// Encode turns RGB24 frames into a looping GIF shaped for the Pixoo firmware:
// one global palette, no transparency, every frame composited with disposal
// "none", the first frame full canvas and each later frame cropped to the
// pixels that changed, and one delay for all frames.
//
// When the frames use at most 256 colours the palette is exactly those
// colours and decoding reproduces the frames pixel for pixel. Otherwise the
// two closest colours are merged, the one with fewer pixels folded into the
// other, until 256 remain; a merge further apart than MaxMergeDistance is
// ErrTooManyColors.
func Encode(frames []device.Frame, delayMS int) ([]byte, error) {
	if len(frames) == 0 {
		return nil, errors.New("hosted: no frames to encode")
	}
	w, h := frames[0].Width, frames[0].Height
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("hosted: frame size %dx%d", w, h)
	}
	for i, f := range frames {
		if f.Width != w || f.Height != h {
			return nil, fmt.Errorf("hosted: frame %d is %dx%d, frame 0 is %dx%d", i, f.Width, f.Height, w, h)
		}
		if len(f.Pixels) != w*h*3 {
			return nil, fmt.Errorf("hosted: frame %d has %d bytes, want %d (RGB24)", i, len(f.Pixels), w*h*3)
		}
	}

	pal, index, err := palette(frames)
	if err != nil {
		return nil, err
	}

	cs := (delayMS + 5) / 10 // GIF delays are hundredths of a second
	if cs < 2 {
		cs = 2 // decoders treat 0-1 cs as "as fast as possible", often 100 ms
	}

	g := &gif.GIF{
		Config:    image.Config{ColorModel: pal, Width: w, Height: h},
		LoopCount: 0, // forever
	}
	for i, f := range frames {
		r := image.Rect(0, 0, w, h)
		if i > 0 {
			r = changed(frames[i-1].Pixels, f.Pixels, w, h)
		}
		img := image.NewPaletted(r, pal)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				p := (y*w + x) * 3
				img.SetColorIndex(x, y, index[rgbKey(f.Pixels[p:p+3])])
			}
		}
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, cs)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
	}

	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		return nil, fmt.Errorf("hosted: encode gif: %w", err)
	}
	return buf.Bytes(), nil
}

func rgbKey(p []byte) uint32 { return uint32(p[0])<<16 | uint32(p[1])<<8 | uint32(p[2]) }

func keyRGBA(k uint32) color.RGBA {
	return color.RGBA{R: uint8(k >> 16), G: uint8(k >> 8), B: uint8(k), A: 0xFF}
}

// MaxMergeDistance is the furthest (Euclidean RGB) that two colours may be
// merged to fit the 256-colour palette. Fog backgrounds have many
// near-identical greys, so real merges are a few steps; anything this far
// apart would visibly change the picture, and the frames are pushed instead.
const MaxMergeDistance = 32

// maxMergeColors bounds the merge, which is cubic in the colour count. The
// embedded boards need at most ~270 colours; a frame set far beyond 256 is
// not one a few merges can fix, so it is pushed without trying.
const maxMergeColors = 512

// palette maps every colour of the frames to a palette index. Colours are
// kept in first-seen order, so the output is deterministic for the same
// frames, and merged per Encode when there are more than 256.
func palette(frames []device.Frame) (color.Palette, map[uint32]uint8, error) {
	count := map[uint32]int{}
	var order []uint32
	for _, f := range frames {
		for p := 0; p < len(f.Pixels); p += 3 {
			k := rgbKey(f.Pixels[p : p+3])
			if count[k] == 0 {
				order = append(order, k)
			}
			count[k]++
		}
	}

	// into[k] is the colour k is drawn as; live are the surviving colours in
	// first-seen order.
	if len(order) > maxMergeColors {
		return nil, nil, ErrTooManyColors
	}
	into := map[uint32]uint32{}
	live := order
	for len(live) > 256 {
		bi, bj, bd := -1, -1, int(^uint(0)>>1)
		for i := 0; i < len(live); i++ {
			for j := i + 1; j < len(live); j++ {
				if d := dist2(live[i], live[j]); d < bd {
					bi, bj, bd = i, j, d
				}
			}
		}
		if bd > MaxMergeDistance*MaxMergeDistance {
			return nil, nil, ErrTooManyColors
		}
		keep, drop := bi, bj
		if count[live[bj]] > count[live[bi]] {
			keep, drop = bj, bi
		}
		k, d := live[keep], live[drop]
		into[d] = k
		count[k] += count[d]
		live = append(live[:drop:drop], live[drop+1:]...)
	}

	index := make(map[uint32]uint8, len(order))
	pal := make(color.Palette, 0, len(live))
	for _, k := range live {
		index[k] = uint8(len(pal))
		pal = append(pal, keyRGBA(k))
	}
	for _, k := range order {
		r := k
		for {
			n, merged := into[r]
			if !merged {
				break
			}
			r = n
		}
		index[k] = index[r]
	}
	return pal, index, nil
}

func dist2(a, b uint32) int {
	dr := int(a>>16&0xFF) - int(b>>16&0xFF)
	dg := int(a>>8&0xFF) - int(b>>8&0xFF)
	db := int(a&0xFF) - int(b&0xFF)
	return dr*dr + dg*dg + db*db
}

// changed is the bounding box of the pixels that differ between two frames.
// An unchanged frame still needs a non-empty image, so it gets the 1x1 patch
// at the origin, which redraws a pixel with its own colour.
func changed(prev, cur []byte, w, h int) image.Rectangle {
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := (y*w + x) * 3
			if prev[p] == cur[p] && prev[p+1] == cur[p+1] && prev[p+2] == cur[p+2] {
				continue
			}
			minX, minY = min(minX, x), min(minY, y)
			maxX, maxY = max(maxX, x), max(maxY, y)
		}
	}
	if maxX < 0 {
		return image.Rect(0, 0, 1, 1)
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}
