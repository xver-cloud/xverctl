package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xver", "config.yaml")
	c, err := LoadFile(path)
	if err != nil || len(c.Profiles) != 0 {
		t.Fatalf("empty: %v %v", c, err)
	}
	c.CurrentProfile = "work"
	c.Profile("work", true).ProjectID = "p1"
	c.Profile("work", true).CredentialRef = "keychain"
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("mode: %v %v", info, err)
	}
	c2, err := LoadFile(path)
	if err != nil || c2.CurrentProfile != "work" || c2.Profile("work", false).ProjectID != "p1" {
		t.Fatalf("reload: %+v %v", c2, err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "credential_ref: keychain") {
		t.Fatalf("file:\n%s", data)
	}
}

func TestDirIgnoresRelativeXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "relative/dir")
	dir, err := Dir()
	if err != nil || !filepath.IsAbs(dir) {
		t.Fatalf("%s %v", dir, err)
	}
}

func TestProfileNames(t *testing.T) {
	for _, ok := range []string{"default", "staging-1", "a.b_c"} {
		if ValidProfileName(ok) != nil {
			t.Errorf("%s", ok)
		}
	}
	for _, bad := range []string{"", "../x", "a/b", "-x", strings.Repeat("a", 65)} {
		if ValidProfileName(bad) == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}
