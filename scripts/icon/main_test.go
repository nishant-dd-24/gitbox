package main

import (
	"bytes"
	"image/png"
	"os"
	"testing"
)

// The files in the repository are what this program draws.
func TestFilesAreDrawn(t *testing.T) {
	got, err := os.ReadFile("../../" + svgFile)
	if err != nil || !bytes.Equal(got, svg()) {
		t.Errorf("%s is not what is drawn here (%v): run go run ./scripts/icon", svgFile, err)
	}
	res, err := os.ReadFile("../../" + resFile)
	if err != nil {
		t.Fatal(err)
	}
	// Another Go may press the pictures differently, so their dots count.
	rest := res
	for _, n := range sizes {
		i := bytes.Index(rest, []byte("\x89PNG\r\n"))
		if i < 0 {
			t.Fatalf("%s has no picture of %d", resFile, n)
		}
		rest = rest[i:]
		img, err := png.Decode(bytes.NewReader(rest))
		if err != nil || img.Bounds().Dx() != n {
			t.Fatalf("%s, %d: %v, %v", resFile, n, img, err)
		}
		want := draw(n)
		for y := range n {
			for x := range n {
				if r, g, b, a := img.At(x, y).RGBA(); [4]uint32{r, g, b, a} != rgba(want.At(x, y).RGBA()) {
					t.Fatalf("%s, %d: another picture at %d,%d: run go run ./scripts/icon", resFile, n, x, y)
				}
			}
		}
		rest = rest[8:]
	}
}

func rgba(r, g, b, a uint32) [4]uint32 { return [4]uint32{r, g, b, a} }
