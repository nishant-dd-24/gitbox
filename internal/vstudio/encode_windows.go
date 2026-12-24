package vstudio

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

var (
	markUTF8    = []byte{0xEF, 0xBB, 0xBF}
	markUTF16LE = []byte{0xFF, 0xFE}
	markUTF16BE = []byte{0xFE, 0xFF}
)

// Encode writes an editor's text as the bytes of a file, as Visual Studio
// does when it saves: in the way that the file on the disk is written
// now. disk is that file, or nil. A file that has only plain letters so
// far becomes UTF-8 in version 18 (2026), and counts as one in the PC's
// old code page before. What the file's way of writing cannot hold becomes
// UTF-8 with its mark.
// fits is false then: Visual Studio asks its user about it, but told by
// another program to save, it writes question marks (WINDOWS.md F-W29).
func Encode(text string, disk []byte, version string) (b []byte, fits bool) {
	marked := append(append([]byte(nil), markUTF8...), text...)
	switch {
	case bytes.HasPrefix(disk, markUTF8), disk == nil:
		return marked, true
	case bytes.HasPrefix(disk, markUTF16LE):
		return wide(markUTF16LE, binary.LittleEndian, text), true
	case bytes.HasPrefix(disk, markUTF16BE):
		return wide(markUTF16BE, binary.BigEndian, text), true
	case plain(text), utf8.Valid(disk) && !plain(string(disk)):
		return []byte(text), true
	}
	if major, _, _ := strings.Cut(version, "."); plain(string(disk)) {
		if n, err := strconv.Atoi(major); err == nil && n >= 18 {
			return []byte(text), true
		}
	}
	if b, ok := winsys.ToANSI(text); ok {
		return b, true
	}
	return marked, false
}

func plain(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func wide(mark []byte, order binary.AppendByteOrder, text string) []byte {
	out := append([]byte(nil), mark...)
	for _, u := range utf16.Encode([]rune(text)) {
		out = order.AppendUint16(out, u)
	}
	return out
}
