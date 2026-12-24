package uistate

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// Two people on one Windows account do not change each other's page, and
// the file has their account's number and their choices, nothing else.
func TestPeople(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0o700)
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, known := s.Of("101"); known {
		t.Error("somebody new is known")
	}
	asha, rohan := Prefs{Level: "expert", Theme: "dark", Hints: []string{"start", "checkpoint"}}, Prefs{Hints: []string{"start"}}
	if err := s.Set("101", asha); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("202", rohan); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, s); err != nil {
		t.Fatal(err)
	}
	if s, err = Load(dir); err != nil {
		t.Fatal(err)
	}
	for who, want := range map[string]Prefs{"101": asha, "202": rohan} {
		if got, known := s.Of(who); !known || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, not %+v", who, got, want)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, FileName))
	if left := strings.NewReplacer("people", "", "101", "", "202", "", "level", "", "expert", "", "theme", "", "dark", "", "hints", "", "start", "", "checkpoint", "").Replace(string(b)); strings.ContainsAny(left, "abcdefghijklmnopqrstuvwxyz0123456789") {
		t.Errorf("the file has more than numbers and choices: %s", b)
	}
	for who, p := range map[string]Prefs{"asha-k": {}, "": {}, "7": {Level: "root"}, "8": {Theme: "url(x)"}, "9": {Hints: []string{"../x"}}} {
		if s.Set(who, p) == nil {
			t.Errorf("%q %+v was kept", who, p)
		}
	}
}

// What cannot be used is left out, and the rest stays.
func TestPeopleDamaged(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0o700)
	os.WriteFile(filepath.Join(dir, FileName), []byte(`{"people":{"1":{"theme":"dark"},"2":{"theme":"pink"},"asha":{},"3":null}}`), 0o600)
	s, err := Load(dir)
	if err != nil || len(s.People) != 1 || s.People["1"].Theme != "dark" {
		t.Errorf("%+v %v", s, err)
	}
	s = &State{}
	for i := range maxPeople {
		if err := s.Set(strconv.Itoa(300000000+i), Prefs{Level: "beginner", Theme: "light", Hints: []string{"start", "checkpoint", "backup", "git"}}); err != nil || len(s.People) > maxPeople {
			t.Fatalf("%d people, %v", len(s.People), err)
		}
	}
	// A full file can be read again.
	if err := Save(dir, s); err != nil {
		t.Fatal(err)
	}
	if s, err = Load(dir); err != nil || len(s.People) != maxPeople {
		t.Errorf("%d people, %v", len(s.People), err)
	}
}
