package testrun

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrChanged is what Shot returns, with Compare, when a route's shot
// differs from the earlier one, or two shots of it in a row differ, once
// it has said so.
var ErrChanged = errors.New("shots differ")

// tile is the side of the squares a comparison marks as changed, in
// pixels of the shot.
const tile = 16

// shownAreas is the most areas a difference names.
const shownAreas = 5

// difference is how a shot differs from an earlier one: in size, or in
// pixels.
type difference struct {
	size   string            // as "1280×4000, was 1280×3800", if the sizes differ
	pixels int               // how many differ, if the sizes do not
	areas  []image.Rectangle // where they are, each around tiles that touch
	diff   *image.RGBA       // the changed pixels marked over a faded copy of the shot
}

func (d *difference) String() string {
	if d.size != "" {
		return d.size
	}
	names := make([]string, 0, shownAreas+1)
	for _, a := range d.areas[:min(len(d.areas), shownAreas)] {
		names = append(names, fmt.Sprintf("%d×%d at %d,%d", a.Dx(), a.Dy(), a.Min.X, a.Min.Y))
	}
	if more := len(d.areas) - shownAreas; more > 0 {
		names = append(names, fmt.Sprintf("%d more areas", more))
	}
	in := names[0]
	if len(names) > 1 {
		in = strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	return fmt.Sprintf("%d pixels differ, in %s", d.pixels, in)
}

// compareShot compares the PNG now with the PNG was, and returns how they
// differ, or nil if they show the same pixels. Equal files are equal shots,
// as the pinned browser encodes the same pixels the same way; the sizes
// come from the headers, so shots of other sizes are not decoded.
func compareShot(was, now []byte) (*difference, error) {
	if bytes.Equal(was, now) {
		return nil, nil
	}
	wasSize, err := png.DecodeConfig(bytes.NewReader(was))
	if err != nil {
		return nil, fmt.Errorf("the earlier shot: %w", err)
	}
	nowSize, err := png.DecodeConfig(bytes.NewReader(now))
	if err != nil {
		return nil, err
	}
	if wasSize.Width != nowSize.Width || wasSize.Height != nowSize.Height {
		return &difference{size: fmt.Sprintf("%d×%d, was %d×%d", nowSize.Width, nowSize.Height, wasSize.Width, wasSize.Height)}, nil
	}
	a, err := decodeRGBA(was)
	if err != nil {
		return nil, fmt.Errorf("the earlier shot: %w", err)
	}
	b, err := decodeRGBA(now)
	if err != nil {
		return nil, err
	}
	d := diff(a, b)
	if d.pixels == 0 {
		return nil, nil
	}
	return d, nil
}

// decodeRGBA decodes a PNG to *image.RGBA, whichever type png.Decode gives
// it, so that two shots' pixels lie the same way in Pix.
func decodeRGBA(content []byte) (*image.RGBA, error) {
	img, err := png.Decode(bytes.NewReader(content))
	if err != nil {
		return nil, err
	}
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba, nil
	}
	rgba := image.NewRGBA(img.Bounds())
	draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	return rgba, nil
}

// diff compares was and now, of the same size, row by row, and pixel by
// pixel in the rows that differ.
func diff(was, now *image.RGBA) *difference {
	w, h := now.Rect.Dx(), now.Rect.Dy()
	row := func(img *image.RGBA, y int) []byte { return img.Pix[y*img.Stride : y*img.Stride+4*w] }
	first := 0 // the first row that differs, before which none is gone through
	for first < h && bytes.Equal(row(was, first), row(now, first)) {
		first++
	}
	d := &difference{}
	if first == h {
		return d
	}
	d.diff = image.NewRGBA(image.Rect(0, 0, w, h))
	cols := (w + tile - 1) / tile
	tiles := make([]image.Rectangle, cols*((h+tile-1)/tile)) // around the changed pixels of each
	for y := range h {
		a, b, out := row(was, y), row(now, y), row(d.diff, y)
		same := y < first || bytes.Equal(a, b)
		for x := range w {
			i := 4 * x
			if same || [4]byte(a[i:i+4]) == [4]byte(b[i:i+4]) {
				// Over white, then three quarters of the way to it.
				for c := range 3 {
					v := int(b[i+c]) + 255 - int(b[i+3])
					out[i+c] = byte(255 - (255-v)/4)
				}
				out[i+3] = 255
				continue
			}
			d.pixels++
			copy(out[i:i+4], []byte{255, 0, 0, 255})
			t := &tiles[y/tile*cols+x/tile]
			*t = t.Union(image.Rect(x, y, x+1, y+1))
		}
	}
	d.areas = areas(tiles, cols)
	return d
}

// areas joins tiles, cols to a row, that touch, at a side or a corner,
// and returns the area around the changed pixels of each group, from the
// top.
func areas(tiles []image.Rectangle, cols int) []image.Rectangle {
	seen := make([]bool, len(tiles))
	var found []image.Rectangle
	for start := range tiles {
		if seen[start] || tiles[start].Empty() {
			continue
		}
		var area image.Rectangle
		seen[start] = true
		group := []int{start}
		for len(group) > 0 {
			i := group[len(group)-1]
			group = group[:len(group)-1]
			area = area.Union(tiles[i])
			x, y := i%cols, i/cols
			for ny := y - 1; ny <= y+1; ny++ {
				for nx := x - 1; nx <= x+1; nx++ {
					j := ny*cols + nx
					if nx < 0 || nx >= cols || ny < 0 || j >= len(tiles) || seen[j] || tiles[j].Empty() {
						continue
					}
					seen[j] = true
					group = append(group, j)
				}
			}
		}
		found = append(found, area)
	}
	return found
}

// compare compares pngs, the shots of route, with the earlier ones in
// earlier and, with o.Screens, its screens, and says how they differ,
// writing a diff beside each shot, file, that does. A route with no
// earlier shot is new. When one differs, the route is taken again, by
// retake: if the two takes differ, the route is unstable. compare reports
// whether the route differs or is unstable.
func (o ShotOptions) compare(route string, pngs [][]byte, file, earlier string, retake func() ([][]byte, error)) (bool, error) {
	var was [][]byte
	for n := 1; o.Screens || n == 1; n++ {
		name := earlier
		if o.Screens {
			name = screenFile(earlier, n)
		}
		content, err := os.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return false, err
		}
		was = append(was, content)
	}
	if len(was) == 0 {
		o.sayf("%s: new", route)
		return false, nil
	}
	label := func(n int) string {
		if o.Screens {
			return fmt.Sprintf("%s, screen %d", route, n+1)
		}
		return route
	}
	var said []string
	diffs := map[string]*image.RGBA{} // by file
	for n := range max(len(was), len(pngs)) {
		shot := file
		if o.Screens {
			shot = screenFile(file, n+1)
		}
		diffFile := strings.TrimSuffix(shot, filepath.Ext(shot)) + ".diff.png"
		// One left by an earlier run would read as this run's.
		if err := os.Remove(diffFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		switch {
		case n >= len(was):
			said = append(said, label(n)+": new")
		case n >= len(pngs):
			said = append(said, label(n)+": gone")
		default:
			d, err := compareShot(was[n], pngs[n])
			if err != nil {
				return false, fmt.Errorf("%s: %w", label(n), err)
			}
			if d == nil {
				continue
			}
			line := label(n) + ": " + d.String()
			if d.diff != nil {
				line += ": " + diffFile
				diffs[diffFile] = d.diff
			}
			said = append(said, line)
		}
	}
	if len(said) == 0 {
		return false, nil
	}
	again, err := retake()
	if err != nil {
		return false, err
	}
	if len(again) != len(pngs) {
		o.sayf("%s: unstable: two shots in a row differ: %d screens, then %d", route, len(pngs), len(again))
		return true, nil
	}
	for n := range pngs {
		d, err := compareShot(pngs[n], again[n])
		if err != nil {
			return false, fmt.Errorf("%s: %w", label(n), err)
		}
		if d != nil {
			o.sayf("%s: unstable: two shots in a row differ: %s", label(n), d)
			return true, nil
		}
	}
	for name, img := range diffs {
		if err := writePNG(name, img); err != nil {
			return false, err
		}
	}
	for _, line := range said {
		o.sayf("%s", line)
	}
	return true, nil
}

// writePNG writes img to the file name, fast rather than small.
func writePNG(name string, img image.Image) (err error) {
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, img)
}
