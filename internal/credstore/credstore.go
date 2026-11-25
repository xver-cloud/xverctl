// Package credstore keeps tokens: in the system keychain (macOS Keychain, Windows Credential Manager,
// the Secret Service on Linux), or when the user agrees, in a file only they can read.
package credstore

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/zalando/go-keyring"

	"github.com/xver-cloud/xverctl/internal/config"
)

// Service is the name the tokens are kept under in the keychain.
var Service = "xverctl"

// Kinds of store, as written in credential_ref.
const (
	Keychain = "keychain"
	File     = "file"
)

// ErrNotFound means no token is kept for the profile.
var ErrNotFound = errors.New("no token is stored")

// Store keeps one token per profile.
type Store interface {
	Kind() string
	Get(profile string) (string, error)
	Set(profile, token string) error
	Delete(profile string) error
}

// KeychainStore uses the system keychain.
type KeychainStore struct{}

func (KeychainStore) Kind() string { return Keychain }

func (KeychainStore) Get(profile string) (string, error) {
	tok, err := keyring.Get(Service, profile)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("cannot read the system keychain: %w", err)
	}
	return tok, nil
}

func (KeychainStore) Set(profile, token string) error {
	if err := keyring.Set(Service, profile, token); err != nil {
		return fmt.Errorf("cannot write to the system keychain: %w", err)
	}
	return nil
}

func (KeychainStore) Delete(profile string) error {
	err := keyring.Delete(Service, profile)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("cannot remove the token from the system keychain: %w", err)
	}
	return nil
}

// FileStore keeps each token in <config dir>/credentials/<profile>, mode 0600.
type FileStore struct{ Dir string }

// NewFileStore uses the folder of the configuration.
func NewFileStore() (*FileStore, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	return &FileStore{Dir: filepath.Join(dir, "credentials")}, nil
}

func (FileStore) Kind() string { return File }

// Path is the file of a profile.
func (s FileStore) Path(profile string) string { return filepath.Join(s.Dir, profile) }

func (s FileStore) Get(profile string) (string, error) {
	data, err := os.ReadFile(s.Path(profile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func (s FileStore) Set(profile, token string) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(s.Path(profile), []byte(token+"\n"), 0o600)
}

func (s FileStore) Delete(profile string) error {
	err := os.Remove(s.Path(profile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// ByKind is the store named by a credential_ref.
func ByKind(kind string) (Store, error) {
	switch kind {
	case Keychain:
		return KeychainStore{}, nil
	case File:
		return NewFileStore()
	}
	return nil, fmt.Errorf("unknown credential store %q", kind)
}
