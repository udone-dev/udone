package testrun

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// encodePNG encodes img at level.
func encodePNG(tb testing.TB, img image.Image, level png.CompressionLevel) []byte {
	tb.Helper()
	var b bytes.Buffer
	require.NoError(tb, (&png.Encoder{CompressionLevel: level}).Encode(&b, img))
	return b.Bytes()
}

// white is an all white image of w by h, with the pixels at points black.
func white(w, h int, points ...image.Point) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.White)
		}
	}
	for _, p := range points {
		img.Set(p.X, p.Y, color.Black)
	}
	return img
}

func TestCompareShot(t *testing.T) {
	// Opaque, png.Decode gives it as *image.RGBA, and the NRGBA ones as
	// *image.NRGBA.
	opaque := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for i := range opaque.Pix {
		opaque.Pix[i] = 255
	}
	tests := map[string]struct {
		was, now image.Image
		want     string // "" for no difference
	}{
		"the same":                 {was: white(40, 40), now: white(40, 40)},
		"the same, another type":   {was: opaque, now: white(40, 40)},
		"another size":             {was: white(40, 40), now: white(40, 60), want: "40×60, was 40×40"},
		"a pixel":                  {was: white(40, 40), now: white(40, 40, image.Pt(20, 3)), want: "1 pixels differ, in 1×1 at 20,3"},
		"pixels in tiles touching": {was: white(40, 40), now: white(40, 40, image.Pt(15, 15), image.Pt(16, 17)), want: "2 pixels differ, in 2×3 at 15,15"},
		"pixels apart": {
			was: white(40, 40), now: white(40, 40, image.Pt(1, 1), image.Pt(38, 38), image.Pt(1, 38)),
			want: "3 pixels differ, in 1×1 at 1,1, 1×1 at 1,38 and 1×1 at 38,38",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Another level, so the files differ wherever the pixels do not.
			d, err := compareShot(encodePNG(t, tt.was, png.BestSpeed), encodePNG(t, tt.now, png.BestCompression))

			require.NoError(t, err)
			if tt.want == "" {
				assert.Nil(t, d)
				return
			}
			require.NotNil(t, d)
			assert.Equal(t, tt.want, d.String())
		})
	}
}

// TestCompareShot_Diff marks the changed pixels over a faded copy of the
// shot.
func TestCompareShot_Diff(t *testing.T) {
	now := white(20, 20, image.Pt(5, 5))
	now.Set(10, 10, color.NRGBA{A: 255}) // black, the same in both
	was := white(20, 20)
	was.Set(10, 10, color.NRGBA{A: 255})

	d, err := compareShot(encodePNG(t, was, png.DefaultCompression), encodePNG(t, now, png.DefaultCompression))

	require.NoError(t, err)
	require.NotNil(t, d)
	assert.Equal(t, color.RGBA{R: 255, A: 255}, d.diff.At(5, 5), "changed")
	assert.Equal(t, color.RGBA{R: 192, G: 192, B: 192, A: 255}, d.diff.At(10, 10), "black, faded")
	assert.Equal(t, color.RGBA{R: 255, G: 255, B: 255, A: 255}, d.diff.At(0, 0), "white")
}

func TestDifference_String_MoreAreas(t *testing.T) {
	d := &difference{pixels: 7, areas: make([]image.Rectangle, 7)}

	assert.Equal(t, "7 pixels differ, in 0×0 at 0,0, 0×0 at 0,0, 0×0 at 0,0, 0×0 at 0,0, 0×0 at 0,0 and 2 more areas", d.String())
}
