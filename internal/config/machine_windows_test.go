package config

import (
	"os"
	"path/filepath"
	"testing"
)

// The administrator's file holds for everybody, but for what a user's own
// says, and only where nobody else can have written it.
func TestMachineFile(t *testing.T) {
	// Not beside the test itself: two users can run it at the same time.
	self := filepath.Join(t.TempDir(), "gitbox.exe")
	keepDir, keepSelf := installedIn, program
	defer func() { installedIn, program = keepDir, keepSelf }()
	program = func() (string, error) { return self, nil }
	if name := machineFile(); name != "" {
		t.Errorf("not installed: %q", name)
	}
	installedIn = func() (string, error) { return filepath.Dir(self), nil }
	name := machineFile()
	if name != filepath.Join(filepath.Dir(self), "config.json") {
		t.Fatalf("installed: %q", name)
	}
	none := filepath.Join(t.TempDir(), "config.json")
	if c, err := Load(none, false); err != nil || c.Auth.ClientID != "" {
		t.Errorf("no file yet: %v", err)
	}
	os.WriteFile(name, []byte(`{"auth":{"client_id":"Iv1.lab","idle_sign_out":"5m"}}`), 0o600)
	if c, err := Load(none, false); err != nil || c.Auth.ClientID != "Iv1.lab" || c.Auth.Idle() != 5*60e9 {
		t.Errorf("the administrator's: %+v %v", c, err)
	}
	own := write(t, `{"auth":{"idle_sign_out":"10m"},"ui":{"experience":"expert"}}`, 0o600)
	if c, err := Load(own, false); err != nil || c.Auth.ClientID != "Iv1.lab" || c.Auth.Idle() != 10*60e9 || c.UI.Level() != Expert {
		t.Errorf("both: %+v %v", c, err)
	}
	os.WriteFile(name, []byte(`{"auth":{"token":"x"}}`), 0o600)
	if _, err := Load(none, false); err == nil {
		t.Error("a damaged one is passed over")
	}
}
