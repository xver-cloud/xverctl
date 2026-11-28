package credstore

import (
	"errors"
	"os"
	"runtime"
	"testing"
)

func TestFileStore(t *testing.T) {
	s := FileStore{Dir: t.TempDir() + "/credentials"}
	if _, err := s.Get("default"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty: %v", err)
	}
	if err := s.Set("default", "xver_pat_x"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(s.Path("default"))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("mode %v %v", info, err)
	}
	dir, err := os.Stat(s.Dir)
	if err != nil || (runtime.GOOS != "windows" && dir.Mode().Perm() != 0o700) {
		t.Fatalf("dir mode %v %v", dir, err)
	}
	if tok, err := s.Get("default"); err != nil || tok != "xver_pat_x" {
		t.Fatalf("get %q %v", tok, err)
	}
	if err := s.Delete("default"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("default"); err != nil {
		t.Fatalf("second delete: %v", err)
	}
}

// TestRealKeychain writes, reads and removes one item in the system keychain. It touches the real
// keychain, so it runs only with XVER_TEST_KEYCHAIN=1; the item is named xverctl-test.
func TestRealKeychain(t *testing.T) {
	if os.Getenv("XVER_TEST_KEYCHAIN") != "1" {
		t.Skip("set XVER_TEST_KEYCHAIN=1 to use the real keychain")
	}
	prev := Service
	Service = "xverctl-test"
	t.Cleanup(func() { Service = prev })
	s := KeychainStore{}
	const profile = "xverctl-test"
	t.Cleanup(func() { s.Delete(profile) })
	if err := s.Set(profile, "xver_pat_not-a-real-token"); err != nil {
		t.Fatal(err)
	}
	if tok, err := s.Get(profile); err != nil || tok != "xver_pat_not-a-real-token" {
		t.Fatalf("get %q %v", tok, err)
	}
	if err := s.Delete(profile); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(profile); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}
