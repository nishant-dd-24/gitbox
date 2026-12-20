package recovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// jsonName is a file name or link target in a JSON file. Linux allows any
// byte but NUL in them (and "/" in a name), while a JSON string holds only
// Unicode: encoding/json replaces every other byte with U+FFFD, which
// would lose the name. One that is valid UTF-8 is written as a string; any
// other as {"base64": "..."}. Each name has exactly one accepted form.
type jsonName string

type rawName struct {
	Base64 []byte `json:"base64"`
}

func (n jsonName) MarshalJSON() ([]byte, error) {
	if utf8.ValidString(string(n)) {
		return json.Marshal(string(n))
	}
	return json.Marshal(rawName{[]byte(n)})
}

func (n *jsonName) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '{' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*n = jsonName(s)
		return nil
	}
	var r rawName
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return err
	}
	if utf8.Valid(r.Base64) {
		return errors.New("a name in base64 that could have been text")
	}
	*n = jsonName(r.Base64)
	return nil
}

// manifestJSON is a Manifest as manifest.json holds it: the same fields,
// with the names a restore needs exactly as they are kept as jsonName.
// The fields here take the place of the embedded ones of the same name.
// Skipped is not among them: it is only shown.
type manifestJSON struct {
	Manifest
	Files    []entryJSON `json:"files"`
	Changing []jsonName  `json:"changed_while_copying,omitempty"`
}

type entryJSON struct {
	Entry
	Path jsonName `json:"path"`
	Link jsonName `json:"target,omitempty"`
}

func encodeManifest(m *Manifest) ([]byte, error) {
	j := manifestJSON{Manifest: *m, Files: make([]entryJSON, len(m.Files))}
	for i, e := range m.Files {
		j.Files[i] = entryJSON{Entry: e, Path: jsonName(e.Path), Link: jsonName(e.Link)}
	}
	for _, p := range m.Changing {
		j.Changing = append(j.Changing, jsonName(p))
	}
	return json.MarshalIndent(j, "", " ")
}

// decodeManifest parses b strictly. It does not check what it holds;
// validate does.
func decodeManifest(b []byte) (*Manifest, error) {
	var j manifestJSON
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&j); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("data after the manifest")
	}
	m := j.Manifest
	m.Files = make([]Entry, len(j.Files))
	for i, e := range j.Files {
		m.Files[i] = e.Entry
		m.Files[i].Path, m.Files[i].Link = string(e.Path), string(e.Link)
	}
	for _, p := range j.Changing {
		m.Changing = append(m.Changing, string(p))
	}
	return &m, nil
}
