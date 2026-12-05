package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"strings"
)

type pt struct{ x, y float64 }

type orbit struct{ rx, ry, alpha, width float64 }

const (
	cx, cy = 128.0, 128.0
	tilt   = -24.0
	radius = 27.0
	phase  = 200.0
)

var orbits = []orbit{{66, 26, 0.62, 5.2}, {86, 40, 0.38, 4.4}}

func onOrbit(o orbit, deg float64) (pt, float64) {
	a := deg * math.Pi / 180
	x, y := o.rx*math.Cos(a), o.ry*math.Sin(a)
	s, c := math.Sincos(tilt * math.Pi / 180)
	return pt{cx + x*c - y*s, cy + x*s + y*c}, math.Sin(a)
}

func stars() []pt {
	a, _ := onOrbit(orbits[0], phase)
	b, _ := onOrbit(orbits[0], phase+180)
	return []pt{a, b}
}

type seg struct {
	a, b         pt
	alpha, width float64
	front        bool
}

func segments() []seg {
	var out []seg
	for _, o := range orbits {
		const n = 160
		for i := 0; i < n; i++ {
			p, d := onOrbit(o, float64(i)*360/n)
			q, _ := onOrbit(o, float64(i+1)*360/n)
			depth := (d + 1) / 2
			out = append(out, seg{p, q, o.alpha * (0.45 + 0.55*depth), o.width * (0.75 + 0.35*depth), d > 0})
		}
	}
	return out
}

func segDist(p, a, b pt) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	t := math.Max(0, math.Min(1, ((p.x-a.x)*dx+(p.y-a.y)*dy)/(dx*dx+dy*dy)))
	return math.Hypot(p.x-a.x-t*dx, p.y-a.y-t*dy)
}

func onEllipse(p, c pt, rx, ry, rot, w float64) bool {
	s, co := math.Sincos(-rot * math.Pi / 180)
	dx, dy := p.x-c.x, p.y-c.y
	u, v := dx*co-dy*s, dx*s+dy*co
	k := math.Sqrt(u*u/(rx*rx) + v*v/(ry*ry))
	if k == 0 {
		return false
	}
	g := math.Hypot(u/(rx*rx), v/(ry*ry)) * k
	return math.Abs(k-1)/g*k <= w/2
}

func background(p pt) float64 {
	t := math.Min(1, math.Hypot((p.x-128)/256, (p.y-89.6)/256)/0.75)
	return (28*(1-t) + 5*t) / 255
}

func over(v, gray, a float64) float64 { return v*(1-a) + gray*a }

func shade(p pt, segs []seg) float64 {
	v := background(p)
	if p.x < 3.072 || p.y < 3.072 || p.x > 252.928 || p.y > 252.928 {
		v = over(v, 1, 0.12)
	}
	ring := func(front bool) {
		for _, s := range segs {
			if s.front == front && segDist(p, s.a, s.b) <= s.width/2 {
				v = over(v, 1, s.alpha)
				return
			}
		}
	}
	ring(false)
	for i, c := range stars() {
		d := math.Hypot(p.x-c.x, p.y-c.y)
		if d <= radius+8 {
			v = over(v, 1, 0.08)
		}
		if d <= radius {
			v = 1
			rot := tilt + float64(i)*34 - 10
			if onEllipse(p, c, radius*0.42, radius-1, rot, 2.4) || onEllipse(p, c, radius-1, radius*0.34, rot, 2.4) {
				v = over(v, 0, 0.32)
			}
		}
	}
	ring(true)
	return v
}

func render(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	segs := segments()
	const ss = 5
	scale := 256 / float64(size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var g float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					g += shade(pt{(float64(x) + (float64(sx)+0.5)/ss) * scale, (float64(y) + (float64(sy)+0.5)/ss) * scale}, segs)
				}
			}
			c := uint8(math.Round(g / (ss * ss) * 255))
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = c, c, c, 255
		}
	}
	return img
}

func f(v float64) string { return fmt.Sprintf("%.2f", v) }

func svg() string {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256" width="256" height="256" shape-rendering="geometricPrecision">` + "\n")
	b.WriteString(`<defs><radialGradient id="g" cx="50%" cy="35%" r="75%"><stop offset="0" stop-color="#1c1c1c"/><stop offset="1" stop-color="#050505"/></radialGradient>` + "\n")
	b.WriteString(`<clipPath id="c"><rect x="1.536" y="1.536" width="252.928" height="252.928"/></clipPath></defs>` + "\n")
	b.WriteString(`<rect width="256" height="256" fill="url(#g)"/>` + "\n")
	b.WriteString(`<rect x="1.536" y="1.536" width="252.928" height="252.928" fill="none" stroke="#fff" stroke-opacity="0.12" stroke-width="3.072"/>` + "\n")
	b.WriteString(`<g clip-path="url(#c)">` + "\n")
	segs := segments()
	ring := func(front bool) {
		b.WriteString(`<g fill="none" stroke="#fff" stroke-linecap="round">`)
		for _, s := range segs {
			if s.front == front {
				fmt.Fprintf(&b, `<path d="M%s %s L%s %s" stroke-opacity="%s" stroke-width="%s"/>`, f(s.a.x), f(s.a.y), f(s.b.x), f(s.b.y), f(s.alpha), f(s.width))
			}
		}
		b.WriteString("</g>\n")
	}
	ring(false)
	for i, c := range stars() {
		rot := tilt + float64(i)*34 - 10
		fmt.Fprintf(&b, `<circle cx="%s" cy="%s" r="%s" fill="#fff" fill-opacity="0.08"/><circle cx="%[1]s" cy="%[2]s" r="%[4]s" fill="#fff"/>`, f(c.x), f(c.y), f(radius+8), f(radius))
		fmt.Fprintf(&b, `<g fill="none" stroke="#000" stroke-opacity="0.32" stroke-width="2.4"><ellipse cx="%[1]s" cy="%[2]s" rx="%[3]s" ry="%[4]s" transform="rotate(%[5]s %[1]s %[2]s)"/><ellipse cx="%[1]s" cy="%[2]s" rx="%[4]s" ry="%[6]s" transform="rotate(%[5]s %[1]s %[2]s)"/></g>`+"\n",
			f(c.x), f(c.y), f(radius*0.42), f(radius-1), f(rot), f(radius*0.34))
	}
	ring(true)
	b.WriteString("</g></svg>\n")
	return b.String()
}

func pngBytes(img image.Image) []byte {
	var b bytes.Buffer
	(&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, img)
	return b.Bytes()
}

func ico(sizes []int) []byte {
	var head, body bytes.Buffer
	binary.Write(&head, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))})
	off := 6 + 16*len(sizes)
	for _, s := range sizes {
		data := pngBytes(render(s))
		dim := uint8(s)
		if s >= 256 {
			dim = 0
		}
		head.Write([]byte{dim, dim, 0, 0})
		binary.Write(&head, binary.LittleEndian, []uint16{1, 32})
		binary.Write(&head, binary.LittleEndian, []uint32{uint32(len(data)), uint32(off)})
		off += len(data)
		body.Write(data)
	}
	return append(head.Bytes(), body.Bytes()...)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func main() {
	must(os.WriteFile("assets/icon.svg", []byte(svg()), 0o644))
	must(os.WriteFile("assets/nemesis.ico", ico([]int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}), 0o644))
	must(os.WriteFile("web/img/favicon.ico", ico([]int{16, 24, 32, 48, 64}), 0o644))
	for _, s := range []int{16, 32, 48, 96, 256} {
		must(os.WriteFile(fmt.Sprintf("web/img/icon-%d.png", s), pngBytes(render(s)), 0o644))
	}
	fmt.Println("icon: assets/icon.svg, assets/nemesis.ico, web/img")
}
