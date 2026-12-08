// Command genicon draws the Ternterm icon and writes every file that needs it:
//
//	build/appicon.png            1024x1024, used by wails build
//	build/windows/icon.ico       16..256 px, the .exe and taskbar icon
//	docs/ternterm.svg            for the README
//	frontend/src/assets/logo.svg the menu bar logo
//
// The icon is a terminal prompt ">_" on a terminal tile, where the ">" is a
// swallow (燕) in flight, wings raised and forked tail streaming: the bird
// says "fast", the tile and cursor say "terminal".
//
// The shapes are defined once, as SVG path data on a 64x64 grid, and both
// written to the SVG and rasterized with golang.org/x/image/vector, so the
// files can't drift apart. Run from the repository root:
//
//	go run ./cmd/genicon
//	go run ./cmd/genicon -preview strip.png   # sizes 128..16 on light/dark
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/image/vector"
)

type shape struct {
	fill string // #rrggbb
	d    string // SVG path data using only M, L, Q and Z (absolute)
}

const (
	bg      = "#17202b" // terminal background
	rim     = "#2f4660"
	wing    = "#3d63b8" // swallow blue, light enough to read on bg
	wingFar = "#2b4a8f"
	belly   = "#f3ead9"
	throat  = "#e0473f"
	beak    = "#aeb8c6"
	teal    = "#5dcaa5" // cursor
)

var shapes = []shape{
	// A lighter rim keeps the tile visible on dark taskbars.
	{rim, roundRect(2, 2, 60, 60, 13)},
	{bg, roundRect(3.2, 3.2, 57.6, 57.6, 11.8)},
	// The cursor "_" of the prompt: the swallow itself is the ">".
	{teal, roundRect(42, 50, 16, 5, 1.6)},
	// Swallow flying up and to the right, wings raised behind it.
	// Far wing (behind the body).
	{wingFar, "M45 22 Q43 10 35 4 Q38.5 13 39.5 25 Z"},
	// Forked tail streamers trailing down-left.
	{wing, "M31.5 33 Q19 40 6 50 Q19 44.5 30.5 37 Z"},
	{wing, "M31 35.5 Q22 44 13 57 Q24.5 47 33 38 Z"},
	// Body and head (blue back).
	{wing, "M28 35.5 Q37 23 47 19.5 Q55.5 18.5 55.5 25 Q54 32 43 35.5 Q34 38 28 35.5 Z"},
	// Near wing, swept up and back from the shoulder.
	{wing, "M43 24 Q31 11 7 5 Q17.5 13 23 21.5 Q28.5 29.5 35.5 31.5 Z"},
	// Cream belly.
	{belly, "M30.5 36 Q40 36.5 47.5 31.5 Q52.5 29 54.5 28.5 Q51 35.5 42 38 Q35 39.5 30.5 36 Z"},
	// Red face and throat.
	{throat, ellipse(51.6, 27.6, 2.7, 2.2)},
	// Beak (black on a real swallow; light here so it shows on the dark tile).
	{beak, "M55 22.4 L59.4 23.7 L55.2 25.3 Z"},
	// Eye.
	{bg, ellipse(51.6, 22.6, 1, 1)},
}

// ellipse returns path data for an ellipse made of 8 quadratic curves.
func ellipse(cx, cy, rx, ry float64) string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }
	k := 1 / math.Cos(math.Pi/8) // control points sit outside the curve
	var b strings.Builder
	for i := 0; i <= 8; i++ {
		a := float64(i) * math.Pi / 4
		x, y := cx+rx*math.Cos(a), cy+ry*math.Sin(a)
		if i == 0 {
			b.WriteString("M" + f(x) + " " + f(y))
			continue
		}
		m := a - math.Pi/8
		b.WriteString(" Q" + f(cx+rx*k*math.Cos(m)) + " " + f(cy+ry*k*math.Sin(m)) + " " + f(x) + " " + f(y))
	}
	return b.String() + " Z"
}

// roundRect returns path data for a rectangle with corners of radius r
// (quadratic curves are close enough to circular arcs at icon sizes).
func roundRect(x, y, w, h, r float64) string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	p := func(a, b float64) string { return f(a) + " " + f(b) }
	return "M" + p(x+r, y) +
		" L" + p(x+w-r, y) + " Q" + p(x+w, y) + " " + p(x+w, y+r) +
		" L" + p(x+w, y+h-r) + " Q" + p(x+w, y+h) + " " + p(x+w-r, y+h) +
		" L" + p(x+r, y+h) + " Q" + p(x, y+h) + " " + p(x, y+h-r) +
		" L" + p(x, y+r) + " Q" + p(x, y) + " " + p(x+r, y) + " Z"
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) == 3 && os.Args[1] == "-preview" {
		return preview(os.Args[2])
	}
	svg := svgDoc()
	for _, p := range []string{"docs/ternterm.svg", "frontend/src/assets/logo.svg"} {
		if err := write(p, []byte(svg)); err != nil {
			return err
		}
	}

	big, err := encodePNG(render(1024))
	if err != nil {
		return err
	}
	if err := write("build/appicon.png", big); err != nil {
		return err
	}

	var pngs [][]byte
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	for _, s := range sizes {
		b, err := encodePNG(render(s))
		if err != nil {
			return err
		}
		pngs = append(pngs, b)
	}
	return write("build/windows/icon.ico", ico(sizes, pngs))
}

func write(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	fmt.Println("wrote", path)
	return os.WriteFile(path, b, 0o644)
}

func svgDoc() string {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" width="256" height="256">` + "\n")
	b.WriteString("<title>Ternterm</title>\n")
	for _, s := range shapes {
		fmt.Fprintf(&b, `<path fill="%s" d="%s"/>`+"\n", s.fill, s.d)
	}
	b.WriteString("</svg>\n")
	return b.String()
}

// render draws all shapes at size x size pixels.
func render(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	scale := float32(size) / 64
	for _, s := range shapes {
		r := vector.NewRasterizer(size, size)
		if err := tracePath(r, s.d, scale); err != nil {
			log.Fatalf("bad path %q: %v", s.d, err)
		}
		src := image.NewUniform(hexColor(s.fill))
		r.Draw(img, img.Bounds(), src, image.Point{})
	}
	return img
}

// tracePath feeds SVG path data (M, L, Q, Z with absolute coordinates) to
// the rasterizer.
func tracePath(r *vector.Rasterizer, d string, scale float32) error {
	tok := strings.Fields(strings.NewReplacer("M", " M ", "L", " L ", "Q", " Q ", "Z", " Z ").Replace(d))
	num := func(i int) (float32, error) {
		if i >= len(tok) {
			return 0, fmt.Errorf("missing number")
		}
		v, err := strconv.ParseFloat(tok[i], 32)
		return float32(v) * scale, err
	}
	for i := 0; i < len(tok); {
		cmd := tok[i]
		i++
		switch cmd {
		case "M", "L":
			x, err := num(i)
			if err != nil {
				return err
			}
			y, err := num(i + 1)
			if err != nil {
				return err
			}
			i += 2
			if cmd == "M" {
				r.MoveTo(x, y)
			} else {
				r.LineTo(x, y)
			}
		case "Q":
			var v [4]float32
			for k := range v {
				n, err := num(i + k)
				if err != nil {
					return err
				}
				v[k] = n
			}
			i += 4
			r.QuadTo(v[0], v[1], v[2], v[3])
		case "Z":
			r.ClosePath()
		default:
			return fmt.Errorf("unsupported command %q", cmd)
		}
	}
	return nil
}

func hexColor(s string) color.RGBA {
	v, _ := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

func encodePNG(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	err := png.Encode(&b, img)
	return b.Bytes(), err
}

// ico packs PNG images into a .ico file (PNG entries are supported since
// Windows Vista). Layout: 6-byte header, one 16-byte entry per image, then
// the PNG data.
func ico(sizes []int, pngs [][]byte) []byte {
	var b bytes.Buffer
	le := binary.LittleEndian
	_ = binary.Write(&b, le, [3]uint16{0, 1, uint16(len(pngs))})
	offset := 6 + 16*len(pngs)
	for i, p := range pngs {
		dim := uint8(sizes[i])
		if sizes[i] >= 256 {
			dim = 0 // 0 means 256
		}
		b.Write([]byte{dim, dim, 0, 0})
		_ = binary.Write(&b, le, uint16(1))  // color planes
		_ = binary.Write(&b, le, uint16(32)) // bits per pixel
		_ = binary.Write(&b, le, uint32(len(p)))
		_ = binary.Write(&b, le, uint32(offset))
		offset += len(p)
	}
	for _, p := range pngs {
		b.Write(p)
	}
	return b.Bytes()
}

// preview writes one strip with the icon at several real sizes, on a light
// and a dark band, to check it still reads at taskbar sizes.
func preview(path string) error {
	sizes := []int{128, 64, 48, 32, 24, 16}
	w := 16
	for _, s := range sizes {
		w += s + 16
	}
	strip := image.NewRGBA(image.Rect(0, 0, w, 2*(128+32)))
	draw.Draw(strip, image.Rect(0, 0, w, 160), image.NewUniform(color.RGBA{0xf3, 0xf3, 0xf3, 255}), image.Point{}, draw.Src)
	draw.Draw(strip, image.Rect(0, 160, w, 320), image.NewUniform(color.RGBA{0x20, 0x20, 0x20, 255}), image.Point{}, draw.Src)
	x := 16
	for _, s := range sizes {
		icon := render(s)
		for _, y := range []int{16 + 128 - s, 176 + 128 - s} {
			draw.Draw(strip, image.Rect(x, y, x+s, y+s), icon, image.Point{}, draw.Over)
		}
		x += s + 16
	}
	b, err := encodePNG(strip)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
