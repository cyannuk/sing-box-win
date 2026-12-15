// Package icon draws the application icons, so no binary assets are needed.
package icon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

type Kind int

const (
	Stopped Kind = iota
	Starting
	Running
	Failed
)

var colors = map[Kind]color.NRGBA{
	Stopped:  {0x80, 0x88, 0x90, 0xff},
	Starting: {0xe0, 0xa0, 0x30, 0xff},
	Running:  {0x2e, 0xa0, 0x43, 0xff},
	Failed:   {0xd7, 0x3a, 0x49, 0xff},
}

// Draw renders a size×size icon: a colored disc with a white ring and a
// white center dot, antialiased by 4×4 supersampling.
func Draw(kind Kind, size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fill := colors[kind]
	white := color.NRGBA{0xff, 0xff, 0xff, 0xff}
	center := float64(size) / 2
	outer := center - 0.5
	ringOuter := outer * 0.68
	ringInner := outer * 0.50
	dot := outer * 0.22
	const samples = 4
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var discHits, whiteHits int
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					px := float64(x) + (float64(sx)+0.5)/samples - center
					py := float64(y) + (float64(sy)+0.5)/samples - center
					d := math.Hypot(px, py)
					if d > outer {
						continue
					}
					discHits++
					if (d <= ringOuter && d >= ringInner) || d <= dot {
						whiteHits++
					}
				}
			}
			if discHits == 0 {
				continue
			}
			total := float64(samples * samples)
			wf := float64(whiteHits) / float64(discHits)
			mix := func(a, b uint8) uint8 { return uint8(float64(a)*(1-wf) + float64(b)*wf + 0.5) }
			img.SetNRGBA(x, y, color.NRGBA{
				R: mix(fill.R, white.R),
				G: mix(fill.G, white.G),
				B: mix(fill.B, white.B),
				A: uint8(255*float64(discHits)/total + 0.5),
			})
		}
	}
	return img
}

// PNG returns the icon encoded as PNG (accepted by CreateIconFromResourceEx).
func PNG(kind Kind, size int) []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, Draw(kind, size))
	return buf.Bytes()
}
