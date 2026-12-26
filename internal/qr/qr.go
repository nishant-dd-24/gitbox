// Package qr draws QR pictures of short addresses, so that a page of GitHub
// can be opened on a phone. It does what these need and no more: bytes, level
// M (a seventh of the picture may be damaged) and versions 1 to 6, which hold
// up to 106 bytes. The standard is ISO/IEC 18004.
package qr

import (
	"fmt"
	"strings"
)

// Code is a picture of Size by Size modules, row by row, without the light
// border of four modules that has to be around it.
type Code struct {
	Size int
	Dark []bool
}

// versions are the codewords in all, those for correction in one block, and
// the number of blocks. All blocks of a version are of the same length.
var versions = [...]struct{ all, correction, blocks int }{
	{26, 10, 1}, {44, 16, 1}, {70, 26, 1}, {100, 18, 2}, {134, 24, 2}, {172, 16, 4},
}

// Encode draws text, with the mask that the standard's rules prefer.
func Encode(text string) (*Code, error) {
	var best *Code
	least := 0
	for mask := range masks {
		c, err := encode(text, mask)
		if err != nil {
			return nil, err
		}
		if p := c.penalty(); best == nil || p < least {
			best, least = c, p
		}
	}
	return best, nil
}

// Path is the dark modules as an SVG path, in a view box that begins at 0 and
// is Size+8 wide: the light border is in it.
func (c *Code) Path() string {
	var b strings.Builder
	for y := range c.Size {
		for x := 0; x < c.Size; x++ {
			n := 0
			for x+n < c.Size && c.Dark[y*c.Size+x+n] {
				n++
			}
			if n > 0 {
				fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", x+4, y+4, n, n)
				x += n
			}
		}
	}
	return b.String()
}

func encode(text string, mask int) (*Code, error) {
	if text == "" {
		return nil, fmt.Errorf("no text for a QR picture")
	}
	for i, v := range versions {
		if room := v.all - v.correction*v.blocks; len(text) <= room-2 {
			c := draw(codewords(text, room, v.correction, v.blocks), i+1, mask)
			return c, nil
		}
	}
	return nil, fmt.Errorf("%d bytes are too many for a QR picture", len(text))
}

// codewords are the text and its correction, in the order in which they are
// drawn: the first of every block, then the second of every block, and so on.
func codewords(text string, room, correction, blocks int) []byte {
	// Four bits say "bytes", eight how many, and four zeros are the end.
	data := make([]byte, 0, room)
	last := byte(4)
	for _, b := range append([]byte{byte(len(text))}, text...) {
		data = append(data, last<<4|b>>4)
		last = b & 15
	}
	data = append(data, last<<4)
	for fill := byte(236); len(data) < room; fill ^= 236 ^ 17 {
		data = append(data, fill)
	}
	per := room / blocks
	out := make([]byte, room+correction*blocks)
	for b := range blocks {
		block := data[b*per : (b+1)*per]
		for i, w := range block {
			out[i*blocks+b] = w
		}
		for i, w := range correct(block, correction) {
			out[room+i*blocks+b] = w
		}
	}
	return out
}

// correct is the Reed-Solomon remainder: n codewords for a block.
func correct(block []byte, n int) []byte {
	// The generator (x-1)(x-2)(x-4)… without its first 1, highest power first.
	gen := make([]byte, n)
	gen[n-1] = 1
	root := byte(1)
	for range n {
		for i := range gen {
			gen[i] = multiply(gen[i], root)
			if i+1 < n {
				gen[i] ^= gen[i+1]
			}
		}
		root = multiply(root, 2)
	}
	rest := make([]byte, n)
	for _, w := range block {
		by := w ^ rest[0]
		copy(rest, rest[1:])
		rest[n-1] = 0
		for i := range rest {
			rest[i] ^= multiply(gen[i], by)
		}
	}
	return rest
}

// multiply is in the field of 256 elements that QR codes use.
func multiply(a, b byte) byte {
	var out byte
	for ; b != 0; b >>= 1 {
		if b&1 == 1 {
			out ^= a
		}
		high := a >> 7
		a = a<<1 ^ high*0x1d
	}
	return out
}

// masks say for a column and a row whether the module there is turned over.
var masks = [8]func(x, y int) bool{
	func(x, y int) bool { return (x+y)%2 == 0 },
	func(_, y int) bool { return y%2 == 0 },
	func(x, _ int) bool { return x%3 == 0 },
	func(x, y int) bool { return (x+y)%3 == 0 },
	func(x, y int) bool { return (x/3+y/2)%2 == 0 },
	func(x, y int) bool { return x*y%2+x*y%3 == 0 },
	func(x, y int) bool { return (x*y%2+x*y%3)%2 == 0 },
	func(x, y int) bool { return ((x+y)%2+x*y%3)%2 == 0 },
}

func draw(words []byte, version, mask int) *Code {
	n := 17 + 4*version
	c := &Code{Size: n, Dark: make([]bool, n*n)}
	fixed := make([]bool, n*n) // what is not data
	set := func(x, y int, dark bool) {
		if x >= 0 && x < n && y >= 0 && y < n {
			c.Dark[y*n+x], fixed[y*n+x] = dark, true
		}
	}
	for i := range n {
		set(i, 6, i%2 == 0)
		set(6, i, i%2 == 0)
	}
	// Squares in squares: a finder with its light border in three corners, and
	// the small one near the fourth, which version 1 does not have.
	square := func(x, y, r int, light ...int) {
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				ring, dark := max(dx, -dx, dy, -dy), true
				for _, l := range light {
					dark = dark && ring != l
				}
				set(x+dx, y+dy, dark)
			}
		}
	}
	square(3, 3, 4, 2, 4)
	square(n-4, 3, 4, 2, 4)
	square(3, n-4, 4, 2, 4)
	if version > 1 {
		square(n-7, n-7, 2, 1)
	}
	format(set, n, mask)

	bit := 0
	for right, up := n-1, true; right > 0; right, up = right-2, !up {
		if right == 6 { // the column of the timing is skipped
			right--
		}
		for i := range n {
			y := i
			if up {
				y = n - 1 - i
			}
			for _, x := range [2]int{right, right - 1} {
				if fixed[y*n+x] {
					continue
				}
				// A few modules at the end have no codeword: they are zeros.
				dark := bit < 8*len(words) && words[bit/8]>>(7-bit%8)&1 == 1
				c.Dark[y*n+x] = dark != masks[mask](x, y)
				bit++
			}
		}
	}
	return c
}

// format draws the level and the mask, twice, and the module that is always
// dark. Level M is 00.
func format(set func(x, y int, dark bool), n, mask int) {
	rest := mask << 10
	for i := 12; i >= 10; i-- {
		if rest>>i&1 == 1 {
			rest ^= 0x537 << (i - 10)
		}
	}
	v := (mask<<10 | rest) ^ 0x5412
	for i := range 15 { // from the lowest bit
		dark := v>>i&1 == 1
		switch {
		case i < 6:
			set(8, i, dark)
		case i < 8:
			set(8, i+1, dark)
		case i == 8:
			set(7, 8, dark)
		default:
			set(14-i, 8, dark)
		}
		if i < 8 {
			set(n-1-i, 8, dark)
		} else {
			set(8, n-15+i, dark)
		}
	}
	set(8, n-8, true)
}

// penalty is the standard's measure of how hard a picture is to read.
func (c *Code) penalty() int {
	n, sum, dark := c.Size, 0, 0
	column := make([]bool, n)
	for i := range n {
		row := c.Dark[i*n : (i+1)*n]
		for y := range n {
			column[y] = c.Dark[y*n+i]
		}
		sum += runs(row) + runs(column) + 40*(finders(row)+finders(column))
		for x, d := range row {
			if d {
				dark++
			}
			if i > 0 && x > 0 && d == row[x-1] && d == c.Dark[(i-1)*n+x] && d == c.Dark[(i-1)*n+x-1] {
				sum += 3
			}
		}
	}
	// Ten for every full 5 % between the dark part and a half.
	off := 100*dark - 50*n*n
	return sum + max(off, -off)/(5*n*n)*10
}

// runs counts five or more of one kind in a row: 3, and 1 for each after five.
func runs(line []bool) int {
	sum, run := 0, 0
	for i, d := range line {
		if i > 0 && d == line[i-1] {
			run++
		} else {
			run = 1
		}
		if run == 5 {
			sum += 3
		} else if run > 5 {
			sum++
		}
	}
	return sum
}

// finders counts what looks like the middle of a finder, with four light
// modules before or after it.
func finders(line []bool) int {
	count, last := 0, 0
	for i, d := range line {
		last = last << 1 & 0x7ff
		if d {
			last |= 1
		}
		if i >= 10 && (last == 0b00001011101 || last == 0b10111010000) {
			count++
		}
	}
	return count
}
