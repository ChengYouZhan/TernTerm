// Command genicon draws the Ternterm icon and writes every file that needs it:
//
//	build/appicon.png            1024x1024, used by wails build
//	build/windows/icon.ico       16..256 px, the .exe and taskbar icon
//	docs/ternterm.svg            for the README
//	frontend/src/assets/logo.svg the menu bar logo
//
// The icon is a terminal prompt ">_" on a terminal tile, where the ">" is a
// tern (the "Tern" in Ternterm) gliding right: white body, pale blue wings,
// black cap and open beak. The bird says "fast", the tile and cursor say
// "terminal".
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
	rim     = "#2e4677"
	bg      = "#1b2a4b" // terminal background
	white   = "#ffffff"
	wing    = "#b9d7fb" // pale blue inside the near wing
	wingFar = "#8ec2f6"
	shade   = "#a8c3e6" // shadow under the belly
	cap     = "#0e1830" // black cap and beak
	cursor  = "#38bdf8"
)

var shapes = []shape{
	// A lighter rim keeps the tile visible on dark taskbars.
	{rim, roundRect(0.5, 0.5, 63, 63, 13)},
	{bg, roundRect(3, 3, 58, 58, 10.5)},
	// The cursor "_" of the prompt: the tern itself is the ">".
	{cursor, roundRect(34.25, 46.4, 20.9, 4.6, 0.6)},
	// The tern, drawn on a 512 grid (the size of the reference picture).
	// Far wing, behind the body.
	{wingFar, at512("M305 240 Q330 205 390 196 Q410 198 400 210 Q370 225 330 245 Z")},
	// Near wing: white outline, pale blue inside.
	{white, at512("M50 87 Q230 100 310 158 Q322 168 312 185 Q300 205 308 240 L232 268 Q225 195 190 160 Q140 118 50 87 Z")},
	{wing, at512("M90 100 Q230 118 298 168 Q290 200 298 236 L245 258 Q238 195 205 158 Q160 120 90 100 Z")},
	// Body, from the tail tip to the head.
	{white, at512("M50 327 Q140 296 230 268 Q300 238 345 237 Q385 238 394 258 Q390 272 370 285 Q330 305 260 308 Q200 306 160 300 Q100 312 50 327 Z")},
	{shade, at512("M150 302 Q240 312 330 298 Q300 313 240 313 Q190 313 150 302 Z")},
	// Black cap.
	{cap, at512("M326 244 Q355 232 389 245 Q396 253 388 259 Q362 255 340 253 Q330 250 326 244 Z")},
	// Open beak.
	{cap, at512("M391 254 L457 268 L393 263 Z")},
	{cap, at512("M391 266 L452 288 L387 272 Z")},
	// Eye: white ring so it shows on the black cap, dark pupil, highlight.
	{white, ellipse(46.5, 31.65, 1.15, 1.15)},
	{cap, ellipse(46.6, 31.65, 0.75, 0.75)},
	{white, ellipse(46.85, 31.4, 0.24, 0.24)},
}

// at512 rescales path data drawn on a 512x512 grid to the 64x64 grid.
func at512(d string) string {
	var out []string
	for _, t := range strings.Fields(d) {
		cmd := ""
		if t[0] >= 'A' && t[0] <= 'Z' {
			cmd, t = t[:1], t[1:]
		}
		if t == "" {
			out = append(out, cmd)
			continue
		}
		v, err := strconv.ParseFloat(t, 64)
		if err != nil {
			log.Fatalf("at512: bad number %q in %q", t, d)
		}
		out = append(out, cmd+strconv.FormatFloat(v/8, 'f', -1, 64))
	}
	return strings.Join(out, " ")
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

	if err := write("android/app/src/main/res/drawable/ic_launcher_foreground.xml", []byte(androidForeground())); err != nil {
		return err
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

// androidForeground is the picture without its tile: Android's launcher
// draws the background color and cuts the outline itself. Only the middle
// 66 of the 108 units are always visible.
func androidForeground() string {
	const scale = 1.05
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>
<!-- Generated by go run ./cmd/genicon -->
<vector xmlns:android="http://schemas.android.com/apk/res/android"
    android:width="108dp" android:height="108dp" android:viewportWidth="108" android:viewportHeight="108">
`)
	off := (108 - 64*scale) / 2
	fmt.Fprintf(&b, "    <group android:scaleX=\"%g\" android:scaleY=\"%g\" android:translateX=\"%g\" android:translateY=\"%g\">\n", scale, scale, off, off)
	for _, s := range shapes[2:] { // skip the rim and the background
		fmt.Fprintf(&b, "        <path android:fillColor=\"%s\" android:pathData=\"%s\" />\n", s.fill, s.d)
	}
	b.WriteString("    </group>\n</vector>\n")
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
