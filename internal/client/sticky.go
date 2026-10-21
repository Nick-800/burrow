package client

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/pelletier/go-toml/v2"

	"github.com/Nick-800/burrow/internal/config"
)

// StickyNames remembers the random subdomain each local port got, so a
// restart asks for the same one and webhook URLs keep working.
type StickyNames struct {
	path  string
	names map[string]string
}

// DefaultStickyPath is $XDG_STATE_HOME/burrow/names.toml, falling back to
// ~/.local/state/burrow/names.toml.
func DefaultStickyPath() string {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "burrow", "names.toml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "burrow", "names.toml")
}

// LoadSticky reads path; a missing file is empty.
func LoadSticky(path string) (*StickyNames, error) {
	s := &StickyNames{path: path, names: map[string]string{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := toml.Unmarshal(b, &s.names); err != nil {
		return &StickyNames{path: path, names: map[string]string{}}, nil // corrupt state: start over
	}
	return s, nil
}

// Get returns the remembered name for port, or "".
func (s *StickyNames) Get(port int) string { return s.names[strconv.Itoa(port)] }

// Set remembers name for port and saves the file.
func (s *StickyNames) Set(port int, name string) error {
	s.names[strconv.Itoa(port)] = name
	b, err := toml.Marshal(s.names)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(s.path, b)
}
