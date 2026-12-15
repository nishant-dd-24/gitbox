package theme

import (
	"image/color"
	"math"
)

var cubeLevels = [6]uint8{0, 95, 135, 175, 215, 255}

// Color256 is the colour of index i (16 to 255) in the standard 256-colour
// palette. Indexes 0 to 15 are the terminal's own theme and are never
// used for a token.
func Color256(i int) color.RGBA {
	if i >= 232 {
		v := uint8(8 + 10*(i-232))
		return rgb(v, v, v)
	}
	i -= 16
	return rgb(cubeLevels[i/36], cubeLevels[i/6%6], cubeLevels[i%6])
}

// Index256 is the 256-colour index nearest to c, by distance in linear
// light: the colour cube and grey ramp only (16 to 255).
func Index256(c color.RGBA) int {
	best, bestD := 16, math.Inf(1)
	for i := 16; i < 256; i++ {
		p := Color256(i)
		d := 0.0
		for _, pair := range [3][2]uint8{{c.R, p.R}, {c.G, p.G}, {c.B, p.B}} {
			x := linear(pair[0]) - linear(pair[1])
			d += x * x
		}
		if d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

func linear(v uint8) float64 {
	c := float64(v) / 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// Luminance is the WCAG relative luminance of c.
func Luminance(c color.RGBA) float64 {
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}

// Contrast is the WCAG contrast ratio of two colours.
func Contrast(a, b color.RGBA) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}
