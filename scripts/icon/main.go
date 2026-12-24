// Command icon draws Gitbox's icon and writes it where it is needed: for the
// page, internal/web/assets/icon.svg, and for Windows, the resource that the
// Go linker puts into gitbox.exe. Run it from the repository's root after a
// change here:
//
//	go run ./scripts/icon
//
// The icon is the sign for "done" on a square of the page's main colour
// (docs/product-ux/DESIGN_SYSTEM.md, section 6.13).
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

const (
	svgFile = "internal/web/assets/icon.svg"
	resFile = "cmd/gitbox/rsrc_windows_amd64.syso"
)

// The drawing, on a square of 32.
const (
	side   = 32.0
	corner = 7.0
	line   = 3.6
)

var (
	ground = color.NRGBA{0x1b, 0x4d, 0x7e, 0xff} // --button-bg, light
	paper  = color.NRGBA{0xfa, 0xf9, 0xf7, 0xff}
	check  = [3][2]float64{{8.5, 17}, {13.8, 22.2}, {23.8, 10.6}}
	sizes  = []int{16, 20, 24, 32, 40, 48, 64, 256}
)

func hex(c color.NRGBA) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

func svg() []byte {
	return fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g"><rect width="%g" height="%g" rx="%g" fill="%s"/><path d="M%g %g %g %g %g %g" fill="none" stroke="%s" stroke-width="%g" stroke-linecap="round" stroke-linejoin="round"/></svg>`+"\n",
		side, side, side, side, corner, hex(ground), check[0][0], check[0][1], check[1][0], check[1][1], check[2][0], check[2][1], hex(paper), line)
}

// toLine is how far (x, y) is from the line from a to b.
func toLine(x, y float64, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	t := math.Max(0, math.Min(1, ((x-a[0])*dx+(y-a[1])*dy)/(dx*dx+dy*dy)))
	return math.Hypot(x-a[0]-t*dx, y-a[1]-t*dy)
}

// draw is the icon with n by n pixels.
func draw(n int) *image.NRGBA {
	const fine = 8 // looks at each pixel this many times in each direction
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	for py := range n {
		for px := range n {
			in, on := 0, 0
			for sy := range fine {
				for sx := range fine {
					x := (float64(px) + (float64(sx)+0.5)/fine) * side / float64(n)
					y := (float64(py) + (float64(sy)+0.5)/fine) * side / float64(n)
					qx := math.Max(math.Abs(x-side/2)-(side/2-corner), 0)
					qy := math.Max(math.Abs(y-side/2)-(side/2-corner), 0)
					if math.Hypot(qx, qy) > corner {
						continue
					}
					in++
					if math.Min(toLine(x, y, check[0], check[1]), toLine(x, y, check[1], check[2])) <= line/2 {
						on++
					}
				}
			}
			if in == 0 {
				continue
			}
			mix := func(a, b uint8) uint8 { return uint8((int(a)*(in-on) + int(b)*on + in/2) / in) }
			img.SetNRGBA(px, py, color.NRGBA{mix(ground.R, paper.R), mix(ground.G, paper.G), mix(ground.B, paper.B), uint8(in * 255 / (fine * fine))})
		}
	}
	return img
}

// resource is the icon as an object file with one section, .rsrc.
func resource() ([]byte, error) {
	const (
		typeIcon, typeGroup = 3, 14
		english             = 0x409
	)
	le := binary.LittleEndian
	type leaf struct {
		kind, id int
		data     []byte
	}
	var leaves []leaf
	group := le.AppendUint16(le.AppendUint16(le.AppendUint16(nil, 0), 1), uint16(len(sizes)))
	for i, n := range sizes {
		var b bytes.Buffer
		if err := png.Encode(&b, draw(n)); err != nil {
			return nil, err
		}
		leaves = append(leaves, leaf{typeIcon, i + 1, b.Bytes()})
		group = append(group, byte(n), byte(n), 0, 0) // 256 is 0
		group = le.AppendUint16(le.AppendUint16(group, 1), 32)
		group = le.AppendUint16(le.AppendUint32(group, uint32(b.Len())), uint16(i+1))
	}
	leaves = append(leaves, leaf{typeGroup, 1, group})

	// Three levels of folders: the kind, the number, the language. Then the
	// leaves, and then what they hold.
	const dirHead, dirEntry, leafSize, sub = 16, 8, 16, 1 << 31
	icons := len(sizes)
	kinds := dirHead + 2*dirEntry
	iconIDs, groupIDs := kinds, kinds+dirHead+icons*dirEntry
	langs := groupIDs + dirHead + dirEntry
	entries := langs + len(leaves)*(dirHead+dirEntry)
	data := entries + len(leaves)*leafSize
	var s []byte
	dir := func(ids int) { s = append(s, make([]byte, 14)...); s = le.AppendUint16(s, uint16(ids)) }
	entry := func(id, at int) { s = le.AppendUint32(le.AppendUint32(s, uint32(id)), uint32(at)) }
	dir(2)
	entry(typeIcon, iconIDs|sub)
	entry(typeGroup, groupIDs|sub)
	dir(icons)
	for i := range icons {
		entry(leaves[i].id, (langs+i*(dirHead+dirEntry))|sub)
	}
	dir(1)
	entry(1, (langs+icons*(dirHead+dirEntry))|sub)
	for i := range leaves {
		dir(1)
		entry(english, entries+i*leafSize)
	}
	var moves []int // where the linker adds the section's address
	at := data
	for _, l := range leaves {
		moves = append(moves, len(s))
		s = le.AppendUint32(le.AppendUint32(le.AppendUint64(s, uint64(at)|uint64(len(l.data))<<32), 0), 0)
		at += (len(l.data) + 7) &^ 7
	}
	for _, l := range leaves {
		s = append(s, l.data...)
		s = append(s, make([]byte, (8-len(s)%8)%8)...)
	}

	const fileHead, sectionHead, relocation = 20, 40, 10
	raw := fileHead + sectionHead
	relocs := raw + len(s)
	symbols := relocs + len(moves)*relocation
	var o []byte
	o = le.AppendUint16(le.AppendUint16(o, 0x8664), 1)
	o = le.AppendUint32(le.AppendUint32(le.AppendUint32(o, 0), uint32(symbols)), 1)
	o = le.AppendUint32(o, 0)
	o = append(o, ".rsrc\x00\x00\x00"...)
	for _, v := range []int{0, 0, len(s), raw, relocs, 0} {
		o = le.AppendUint32(o, uint32(v))
	}
	o = le.AppendUint16(le.AppendUint16(o, uint16(len(moves))), 0)
	o = le.AppendUint32(o, 0x40000040) // read, data
	o = append(o, s...)
	for _, m := range moves {
		o = le.AppendUint32(le.AppendUint32(o, uint32(m)), 0)
		o = le.AppendUint16(o, 3) // an address without the program's base
	}
	o = append(o, ".rsrc\x00\x00\x00"...)
	o = le.AppendUint32(o, 0)
	o = append(o, 1, 0, 0, 0, 3, 0)   // in section 1, only seen in this file
	return le.AppendUint32(o, 4), nil // no long names
}

func main() {
	res, err := resource()
	if err == nil {
		err = os.WriteFile(svgFile, svg(), 0o644)
	}
	if err == nil {
		err = os.WriteFile(resFile, res, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "icon:", err)
		os.Exit(1)
	}
}
