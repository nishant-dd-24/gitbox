package qr

import (
	"errors"
	"fmt"
	"math/bits"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const device = "https://github.com/login/device"

// drawn is a code from an SVG path of rectangles; it begins at (off, off).
func drawn(t *testing.T, path string, size, off int) []bool {
	t.Helper()
	dark := make([]bool, size*size)
	rect := regexp.MustCompile(`M(\d+) (\d+)h(\d+)v1h-(\d+)z`)
	if rest := rect.ReplaceAllString(path, ""); rest != "" {
		t.Fatalf("the path has %q too", rest)
	}
	for _, m := range rect.FindAllStringSubmatch(path, -1) {
		x, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[2])
		n, _ := strconv.Atoi(m[3])
		if m[3] != m[4] {
			t.Fatalf("not a rectangle: %s", m[0])
		}
		for i := range n {
			dark[(y-off)*size+x-off+i] = true
		}
	}
	return dark
}

// The picture of GitHub's sign-in page was made by another program: whoever
// reads that one reads these.
func TestKnown(t *testing.T) {
	b, err := os.ReadFile("../web/assets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	_, svg, ok := strings.Cut(string(b), `<template id="qr">`)
	if !ok {
		t.Fatal("no picture")
	}
	_, svg, _ = strings.Cut(svg, ` d="`)
	path, _, _ := strings.Cut(svg, `"`)
	want := drawn(t, path, 29, 4)
	level, mask, err := formatOf(want, 29)
	if err != nil {
		t.Fatal(err)
	}
	if level != levelM {
		t.Fatalf("the picture has another level: %d", level)
	}
	c, err := encode(device, mask)
	if err != nil {
		t.Fatal(err)
	}
	if c.Size != 29 || !slices.Equal(c.Dark, want) {
		t.Errorf("with mask %d it is not the picture:\n%s", mask, show(c))
	}
	if c, err = Encode(device); err != nil || c.Size != 29 {
		t.Fatalf("%v %v", c, err)
	}
	if !slices.Equal(drawn(t, c.Path(), 29, 4), c.Dark) {
		t.Error("the path is not the code")
	}
	if got, err := read(c); err != nil || got != device {
		t.Errorf("%q %v", got, err)
	}
}

func TestReadBack(t *testing.T) {
	sizes := map[int]int{1: 21, 14: 21, 15: 25, 26: 25, 30: 29, 42: 29, 43: 33, 62: 33, 63: 37, 84: 37, 85: 41, 106: 41}
	for n, size := range sizes {
		text := strings.Repeat("https://github.com/new?name=Abc-1_.&description=x%20y", 3)[:n]
		c, err := Encode(text)
		if err != nil {
			t.Fatal(err)
		}
		if c.Size != size || len(c.Dark) != size*size {
			t.Errorf("%d bytes have the size %d", n, c.Size)
		}
		if got, err := read(c); err != nil || got != text {
			t.Errorf("%d bytes: %q %v", n, got, err)
		}
		for mask := range 8 {
			c, err := encode(text, mask)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := read(c); err != nil || got != text {
				t.Errorf("%d bytes, mask %d: %q %v", n, mask, got, err)
			}
		}
	}
}

func TestTooLong(t *testing.T) {
	if c, err := Encode(strings.Repeat("a", 107)); err == nil {
		t.Errorf("%+v", c)
	}
	if c, err := Encode(""); err == nil {
		t.Errorf("%+v", c)
	}
}

// The standard's four rules, on small pictures that are counted by hand.
func TestPenalty(t *testing.T) {
	light := &Code{Size: 21, Dark: make([]bool, 21*21)}
	// 42 lines of 21: 3+16 each; 400 blocks: 3 each; no dark ones: 10 steps.
	if got, want := light.penalty(), 42*19+400*3+100; got != want {
		t.Errorf("all light: %d, not %d", got, want)
	}
	board := &Code{Size: 21, Dark: make([]bool, 21*21)}
	for i := range board.Dark {
		board.Dark[i] = i%2 == 0 // 21 is odd, so the lines alternate
	}
	if got := board.penalty(); got != 0 {
		t.Errorf("a chess board: %d", got)
	}
	// The row 4 light, 1011101, light: once in a row, never in a column.
	for i, d := range []bool{false, false, false, false, true, false, true, true, true, false, true} {
		board.Dark[10*21+i] = d
	}
	if got := finders(board.Dark[10*21 : 11*21]); got != 1 {
		t.Errorf("%d finders", got)
	}
}

func show(c *Code) string {
	var b strings.Builder
	for y := range c.Size {
		for x := range c.Size {
			if c.Dark[y*c.Size+x] {
				b.WriteString("##")
			} else {
				b.WriteString("  ")
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// ---- A reader, which shares nothing with the encoder. ----

const levelM = 0

// formatOf reads both copies of the 15 format bits.
func formatOf(dark []bool, size int) (level, mask int, err error) {
	at := func(x, y int) int {
		if dark[y*size+x] {
			return 1
		}
		return 0
	}
	one, two := 0, 0
	for _, p := range [][2]int{{0, 8}, {1, 8}, {2, 8}, {3, 8}, {4, 8}, {5, 8}, {7, 8}, {8, 8}, {8, 7}, {8, 5}, {8, 4}, {8, 3}, {8, 2}, {8, 1}, {8, 0}} {
		one = one<<1 | at(p[0], p[1])
	}
	for i := range 7 {
		two = two<<1 | at(8, size-1-i)
	}
	for i := range 8 {
		two = two<<1 | at(size-8+i, 8)
	}
	if one != two {
		return 0, 0, fmt.Errorf("the format is there as %015b and %015b", one, two)
	}
	if at(8, size-8) != 1 {
		return 0, 0, errors.New("the dark module is light")
	}
	v := one ^ 0b101010000010010
	for r, i := v, 14; ; i-- { // the remainder has to be 0
		if i < 10 {
			if r != 0 {
				return 0, 0, errors.New("the format has an error")
			}
			break
		}
		if r>>i&1 == 1 {
			r ^= 0b10100110111 << (i - 10)
		}
	}
	return v >> 13, v >> 10 & 7, nil
}

func read(c *Code) (string, error) {
	n := c.Size
	version := (n - 17) / 4
	level, mask, err := formatOf(c.Dark, n)
	if err != nil {
		return "", err
	}
	if level != levelM {
		return "", fmt.Errorf("level %d", level)
	}
	dark := func(x, y int) bool { return c.Dark[y*n+x] }
	// The three finders with their light border, the timing and the alignment.
	for _, f := range [][2]int{{3, 3}, {n - 4, 3}, {3, n - 4}} {
		for y := max(0, f[1]-4); y <= min(n-1, f[1]+4); y++ {
			for x := max(0, f[0]-4); x <= min(n-1, f[0]+4); x++ {
				d := max(x-f[0], f[0]-x, y-f[1], f[1]-y)
				if dark(x, y) != (d != 2 && d != 4) {
					return "", fmt.Errorf("the finder at %v is wrong", f)
				}
			}
		}
	}
	for i := 8; i < n-8; i++ {
		if dark(i, 6) != (i%2 == 0) || dark(6, i) != (i%2 == 0) {
			return "", errors.New("the timing is wrong")
		}
	}
	near := func(x, y int) bool { return version > 1 && x >= n-9 && x <= n-5 && y >= n-9 && y <= n-5 }
	if version > 1 {
		for y := n - 9; y <= n-5; y++ {
			for x := n - 9; x <= n-5; x++ {
				d := max(x-(n-7), n-7-x, y-(n-7), n-7-y)
				if dark(x, y) != (d != 1) {
					return "", errors.New("the alignment is wrong")
				}
			}
		}
	}
	fixed := func(x, y int) bool {
		return x == 6 || y == 6 || x < 9 && y < 9 || x < 9 && y >= n-8 || x >= n-8 && y < 9 || near(x, y)
	}
	masks := []func(i, j int) bool{ // as the standard has them: i is the row
		func(i, j int) bool { return (i+j)%2 == 0 },
		func(i, j int) bool { return i%2 == 0 },
		func(i, j int) bool { return j%3 == 0 },
		func(i, j int) bool { return (i+j)%3 == 0 },
		func(i, j int) bool { return (i/2+j/3)%2 == 0 },
		func(i, j int) bool { return i*j%2+i*j%3 == 0 },
		func(i, j int) bool { return (i*j%2+i*j%3)%2 == 0 },
		func(i, j int) bool { return ((i+j)%2+i*j%3)%2 == 0 },
	}
	var stream []byte
	have, cur := 0, byte(0)
	up := true
	for right := n - 1; right > 0; right -= 2 {
		if right == 6 {
			right--
		}
		for k := range n {
			y := k
			if up {
				y = n - 1 - k
			}
			for _, x := range []int{right, right - 1} {
				if fixed(x, y) {
					continue
				}
				cur <<= 1
				if dark(x, y) != masks[mask](y, x) {
					cur |= 1
				}
				if have++; have == 8 {
					stream, have, cur = append(stream, cur), 0, 0
				}
			}
		}
		up = !up
	}
	// Codewords in all, for correction in a block, and blocks (table 9).
	t := [][3]int{{26, 10, 1}, {44, 16, 1}, {70, 26, 1}, {100, 18, 2}, {134, 24, 2}, {172, 16, 4}}[version-1]
	if len(stream) != t[0] {
		return "", fmt.Errorf("%d codewords, not %d", len(stream), t[0])
	}
	var data []byte
	per := t[0] / t[2]
	for b := range t[2] {
		var block []byte
		for i := range per {
			block = append(block, stream[i*t[2]+b])
		}
		for e := range t[1] { // the block as a polynomial is 0 at 2^e
			sum := byte(0)
			for _, w := range block {
				sum = times(sum, power(e)) ^ w
			}
			if sum != 0 {
				return "", fmt.Errorf("block %d has an error", b)
			}
		}
		data = append(data, block[:per-t[1]]...)
	}
	if data[0]>>4 != 4 {
		return "", errors.New("not byte mode")
	}
	count := int(data[0]&15)<<4 | int(data[1]>>4)
	var out []byte
	for i := range count {
		out = append(out, data[1+i]<<4|data[2+i]>>4)
	}
	// What is left is 0, then 236 and 17 in turn.
	if rest := data[1+count:]; len(rest) > 0 {
		if rest[0]&15 != 0 {
			return "", errors.New("no end")
		}
		for i, b := range rest[1:] {
			if b != []byte{236, 17}[i%2] {
				return "", fmt.Errorf("filled with %d", b)
			}
		}
	}
	return string(out), nil
}

func power(e int) byte {
	v := byte(1)
	for range e {
		v = times(v, 2)
	}
	return v
}

// times is in the field of 256 elements with x^8+x^4+x^3+x^2+1.
func times(a, b byte) byte {
	r := 0
	for i := range 8 {
		if b>>i&1 == 1 {
			r ^= int(a) << i
		}
	}
	for bits.Len(uint(r)) > 8 {
		r ^= 0x11d << (bits.Len(uint(r)) - 9)
	}
	return byte(r)
}
