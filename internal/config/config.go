// Package config reads and writes ~/.config/xver/config.yaml. The file holds no secret: tokens are in
// the system keychain, or in a file of their own that only the user can read.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"

	"gopkg.in/yaml.v3"
)

// DefaultProfile is the name of the profile made by the first login.
const DefaultProfile = "default"

// Profile is one place to work: an API address, a token and a project.
type Profile struct {
	APIURL    string `yaml:"api_url,omitempty"`
	ProjectID string `yaml:"project_id,omitempty"`
	Output    string `yaml:"output,omitempty"`
	// CredentialRef says where the token is: "keychain" or "file". Never the token itself.
	CredentialRef string `yaml:"credential_ref,omitempty"`
}

// Config is the whole file.
type Config struct {
	CurrentProfile string              `yaml:"current_profile,omitempty"`
	Profiles       map[string]*Profile `yaml:"profiles,omitempty"`

	path string
}

var profileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidProfileName reports whether name can name a profile.
func ValidProfileName(name string) error {
	if !profileName.MatchString(name) {
		return fmt.Errorf("the profile name %q may only contain letters, digits, '.', '_' and '-' (at most 64)", name)
	}
	return nil
}

// Dir is the folder of the configuration: $XDG_CONFIG_HOME/xver, ~/.config/xver, or on Windows
// %AppData%\xver. The current folder is never read, so that a strange repository cannot change
// where the token goes.
func Dir() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" && filepath.IsAbs(dir) {
		return filepath.Join(dir, "xver"), nil
	}
	if runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "xver"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find the home folder: %w", err)
	}
	return filepath.Join(home, ".config", "xver"), nil
}

// Load reads the configuration. A missing file is an empty configuration.
func Load() (*Config, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	return LoadFile(filepath.Join(dir, "config.yaml"))
}

// LoadFile reads the configuration from path.
func LoadFile(path string) (*Config, error) {
	c := &Config{path: path, Profiles: map[string]*Profile{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("%s is not valid YAML: %w", path, err)
	}
	if c.Profiles == nil {
		c.Profiles = map[string]*Profile{}
	}
	for name, p := range c.Profiles {
		if p == nil {
			c.Profiles[name] = &Profile{}
		}
	}
	return c, nil
}

// Path is where the configuration is kept.
func (c *Config) Path() string { return c.path }

// Save writes the configuration, readable by the user only.
func (c *Config) Save() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return WriteFileAtomic(c.path, data, 0o600)
}

// Profile returns the named profile, making it when create is true.
func (c *Config) Profile(name string, create bool) *Profile {
	p := c.Profiles[name]
	if p == nil && create {
		p = &Profile{}
		c.Profiles[name] = p
	}
	return p
}

// Names lists the profiles in order.
func (c *Config) Names() []string {
	names := make([]string, 0, len(c.Profiles))
	for name := range c.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// WriteFileAtomic writes a file through a temporary file in the same folder, so that a crash never
// leaves half a file, and sets its permissions before any byte is written.
func WriteFileAtomic(path string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil && runtime.GOOS != "windows" {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
