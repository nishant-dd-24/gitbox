package recovery

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

// Names that are not UTF-8. The first two are the same once every bad
// byte is replaced with U+FFFD, and the third is what they would become.
var oddNames = []string{"caf\xe9.txt", "caf\xe8.txt", "caf\uFFFD.txt", "d\xff/in\xc3side.txt", "caf\u00e9.txt"}

func TestNameJSON(t *testing.T) {
	for _, s := range append([]string{"", "a.txt", "<&>\u2028", "\x01\x7f\\\"", "\xff"}, oddNames...) {
		b, err := json.Marshal(jsonName(s))
		if err != nil {
			t.Fatal(err)
		}
		var got jsonName
		if err := json.Unmarshal(b, &got); err != nil || string(got) != s {
			t.Errorf("%q came back as %q from %s (%v)", s, got, b, err)
		}
	}
	// An ordinary name is a plain string, as in every manifest so far.
	if b, _ := json.Marshal(jsonName("a.txt")); string(b) != `"a.txt"` {
		t.Errorf("a.txt is written as %s", b)
	}
	for _, bad := range []string{
		`{"base64":"` + base64.StdEncoding.EncodeToString([]byte("a.txt")) + `"}`, // text has one form only
		`{"base64":"not base64"}`, `{"base64":""}`, `{}`, `{"base64":"/w==","x":1}`, `["a"]`, `1`,
	} {
		var n jsonName
		if err := json.Unmarshal([]byte(bad), &n); err == nil {
			t.Errorf("%s accepted as %q", bad, n)
		}
	}
}
