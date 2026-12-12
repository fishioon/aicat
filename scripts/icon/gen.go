package main

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
)

type mark struct {
	rings [][][2]float64
	fill  color.NRGBA
}

func main() {
	switch {
	case (len(os.Args) == 4 || len(os.Args) == 5) && os.Args[1] == "tray-motion":
		frames := ""
		if len(os.Args) == 5 {
			frames = os.Args[4]
		}
		if err := trayMotion(os.Args[2], os.Args[3], frames); err != nil {
			fail(err)
		}
	case len(os.Args) == 4 && (os.Args[1] == "tray" || os.Args[1] == "window"):
		render := tray
		if os.Args[1] == "window" {
			render = windowIcon
		}
		picture, err := render(os.Args[2])
		if err != nil {
			fail(err)
		}
		if err := write(os.Args[3], picture); err != nil {
			fail(err)
		}
	default:
		fmt.Fprintln(os.Stderr, "usage: gen tray-motion <logo.svg> <out-dir> | gen tray|window <logo.svg> <out.png>")
		os.Exit(2)
	}
}

// The taskbar does not tint window icons. Give the navy mark a light backing
// on dark taskbars and a fine outline so the tile stays visible on light ones.
func windowIcon(svgPath string) (image.Image, error) {
	marks, err := read(svgPath)
	if err != nil {
		return nil, err
	}
	const size, radius = 256, 54
	tile := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			dx := max(0, radius-min(x, size-1-x))
			dy := max(0, radius-min(y, size-1-y))
			edge := radius + 0.5 - math.Hypot(float64(dx), float64(dy))
			c := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			if edge < 4 {
				c = color.NRGBA{R: 198, G: 210, B: 224, A: channel(edge * 255)}
			}
			tile.SetNRGBA(x, y, c)
		}
	}
	k, ox, oy := fit(box(marks), size, 208)
	mask := image.NewAlpha(tile.Bounds())
	for _, m := range marks {
		for i, a := range coverage([]mark{m}, size, 8, k, ox, oy) {
			mask.Pix[i] = channel(a * 255)
		}
		draw.DrawMask(tile, tile.Bounds(), image.NewUniform(m.fill), image.Point{}, mask, image.Point{}, draw.Over)
	}
	return tile, nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "gen:", err)
	os.Exit(1)
}

// tray is the menu bar glyph: the mark's own outline in black, which the bar
// tints. The final canvas follows the artwork's aspect ratio: MyGo fits the
// whole canvas to 18pt high, so square padding makes this wide mark look tiny.
func tray(svgPath string) (image.Image, error) {
	const (
		size   = 44
		margin = 4
	)
	marks, err := read(svgPath)
	if err != nil {
		return nil, err
	}
	k, ox, oy := fit(box(marks), size, size-2*margin)
	glyph := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i, cover := range coverage(marks, size, 8, k, ox, oy) {
		glyph.SetNRGBA(i%size, i/size, color.NRGBA{A: channel(cover * 255)})
	}
	ink := image.Rectangle{}
	for y := range size {
		for x := range size {
			if glyph.NRGBAAt(x, y).A != 0 {
				ink = ink.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if ink.Empty() {
		return nil, errors.New("the tray mark is empty")
	}
	// Two pixels of breathing room keep the visible mark near 15.5pt when
	// MyGo fits the canvas to 18pt, a little quieter than the tight 1px crop.
	return glyph.SubImage(ink.Inset(-2).Intersect(glyph.Bounds())), nil
}

func read(svgPath string) ([]mark, error) {
	svg, err := os.ReadFile(svgPath)
	if err != nil {
		return nil, err
	}
	var marks []mark
	for rest := string(svg); ; {
		at := strings.Index(rest, "<path")
		if at < 0 {
			break
		}
		rest = rest[at+len("<path"):]
		end := strings.IndexByte(rest, '>')
		if end < 0 {
			return nil, errors.New("a <path> is not closed")
		}
		element := rest[:end]
		rest = rest[end+1:]
		rings, err := rings(attribute(element, "d"))
		if err != nil {
			return nil, err
		}
		colour, err := fill(attribute(element, "fill"))
		if err != nil {
			return nil, err
		}
		marks = append(marks, mark{rings: rings, fill: colour})
	}
	if len(marks) == 0 {
		return nil, errors.New("the logo has no <path>")
	}
	return marks, nil
}

func attribute(element, name string) string {
	at := strings.Index(element, name+`="`)
	if at < 0 {
		return ""
	}
	value := element[at+len(name)+2:]
	end := strings.IndexByte(value, '"')
	if end < 0 {
		return ""
	}
	return value[:end]
}

func rings(d string) ([][][2]float64, error) {
	if strings.TrimSpace(d) == "" {
		return nil, errors.New("a <path> has no d")
	}
	// A command may sit against its numbers (M134), so give every letter a
	// field of its own.
	fields := strings.Fields(strings.NewReplacer(
		"M", " M ", "L", " L ", "H", " H ", "V", " V ", "C", " C ", "Z", " Z ",
	).Replace(d))
	var (
		rings  [][][2]float64
		points [][2]float64
		at     [2]float64
		cmd    byte
	)
	number := func(i int) (float64, error) {
		if i >= len(fields) {
			return 0, fmt.Errorf("%q: %c wants more numbers", d, cmd)
		}
		n, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return 0, fmt.Errorf("%q: %w", d, err)
		}
		return n, nil
	}
	for i := 0; i < len(fields); {
		if f := fields[i]; len(f) == 1 && strings.ContainsAny(f, "MLHVCZ") {
			cmd = f[0]
			i++
			if cmd == 'Z' && len(points) > 0 {
				rings, points = append(rings, points), nil
			}
			continue
		}
		switch cmd {
		case 'M', 'L':
			if cmd == 'M' && len(points) > 0 {
				rings, points = append(rings, points), nil
			}
			x, err := number(i)
			if err != nil {
				return nil, err
			}
			y, err := number(i + 1)
			if err != nil {
				return nil, err
			}
			at = [2]float64{x, y}
			points, i, cmd = append(points, at), i+2, 'L'
		case 'H':
			x, err := number(i)
			if err != nil {
				return nil, err
			}
			at[0] = x
			points, i = append(points, at), i+1
		case 'V':
			y, err := number(i)
			if err != nil {
				return nil, err
			}
			at[1] = y
			points, i = append(points, at), i+1
		case 'C':
			from := at
			var control [6]float64
			for c := range control {
				n, err := number(i + c)
				if err != nil {
					return nil, err
				}
				control[c] = n
			}
			for s := 1; s <= 8; s++ {
				points = append(points, cubic(from, control, float64(s)/8))
			}
			at = [2]float64{control[4], control[5]}
			i += 6
		default:
			return nil, fmt.Errorf("%q: %q, want an absolute M, L, H, V, C or Z",
				d, fields[i])
		}
	}
	if len(points) > 0 {
		rings = append(rings, points)
	}
	return rings, nil
}

func cubic(p0 [2]float64, c [6]float64, t float64) [2]float64 {
	m := 1 - t
	return [2]float64{
		m*m*m*p0[0] + 3*m*m*t*c[0] + 3*m*t*t*c[2] + t*t*t*c[4],
		m*m*m*p0[1] + 3*m*m*t*c[1] + 3*m*t*t*c[3] + t*t*t*c[5],
	}
}

// fill reads a path's fill="#rrggbb"; a path without one is black, as SVG's
// own default is.
func fill(value string) (color.NRGBA, error) {
	if value == "" {
		return color.NRGBA{A: 0xff}, nil
	}
	hex := strings.TrimPrefix(value, "#")
	if len(hex) == len(value) {
		return color.NRGBA{}, fmt.Errorf("fill %q is not #rgb or #rrggbb", value)
	}
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	shade, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("fill %q is not #rgb or #rrggbb", value)
	}
	return color.NRGBA{
		R: uint8(shade >> 16), G: uint8(shade >> 8), B: uint8(shade), A: 0xff,
	}, nil
}

func box(marks []mark) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, m := range marks {
		for _, r := range m.rings {
			for _, p := range r {
				b[0], b[1] = math.Min(b[0], p[0]), math.Min(b[1], p[1])
				b[2], b[3] = math.Max(b[2], p[0]), math.Max(b[3], p[1])
			}
		}
	}
	return b
}

func fit(b [4]float64, size, extent float64) (k, ox, oy float64) {
	k = extent / math.Max(b[2]-b[0], b[3]-b[1])
	ox = (size-(b[2]-b[0])*k)/2 - b[0]*k
	oy = (size-(b[3]-b[1])*k)/2 - b[1]*k
	return k, ox, oy
}

func coverage(marks []mark, size, samples int, k, ox, oy float64) []float64 {
	cover := make([]float64, size*size)
	union, one := make([]float64, size), make([]float64, size)
	per := 1 / float64(samples*samples)
	var crossings []float64
	for y := range size * samples {
		v := (float64(y)/float64(samples) + 0.5 - oy) / k
		icon := (y / samples) * size
		for i := range union {
			union[i] = 0
		}
		for _, m := range marks {
			for i := range one {
				one[i] = 0
			}
			crossings = crossings[:0]
			for _, r := range m.rings {
				for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
					a, b := r[j], r[i]
					if (a[1] > v) != (b[1] > v) {
						crossings = append(crossings,
							(a[0]+(v-a[1])*(b[0]-a[0])/(b[1]-a[1]))*k+ox)
					}
				}
			}
			sort.Float64s(crossings)
			for i := 0; i+1 < len(crossings); i += 2 {
				lo := int(math.Max(0, math.Ceil(crossings[i]*float64(samples)-0.5)))
				hi := int(math.Min(float64(size*samples),
					math.Ceil(crossings[i+1]*float64(samples)-0.5)))
				for x := lo; x < hi; x++ {
					one[x/samples] += per
				}
			}
			for i, c := range one {
				union[i] = math.Max(union[i], c)
			}
		}
		for i, c := range union {
			cover[icon+i] += c
		}
	}
	return cover
}

func write(path string, picture image.Image) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(file, picture); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func channel(value float64) uint8 {
	switch {
	case value <= 0:
		return 0
	case value >= 255:
		return 255
	}
	return uint8(math.Round(value))
}
