package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// Config holds persistent user preferences stored in ~/.config/hummingbird/config.toml.
type Config struct {
	ShowHidden   bool     `toml:"show_hidden"`
	ShowHints    bool     `toml:"show_hints"`
	FoldersFirst bool     `toml:"folders_first"`
	SortBy       string   `toml:"sort_by"`
	SortDesc     bool     `toml:"sort_desc"`
	Icons        string   `toml:"icons"`
	Editor       string   `toml:"editor,omitempty"`
	AgentBin     string   `toml:"agent_bin,omitempty"`
	AgentModel   string   `toml:"agent_model,omitempty"`
	AgentMode    string   `toml:"agent_mode,omitempty"`
	AgentEffort  string   `toml:"agent_effort,omitempty"`
	PreviewPane  bool     `toml:"preview_pane"`
	Bookmarks    []string `toml:"bookmarks,omitempty"`
}

// DefaultConfig returns the default Hummingbird configuration.
func DefaultConfig() Config {
	return Config{
		ShowHidden:   false,
		ShowHints:    true,
		FoldersFirst: true,
		SortBy:       "name",
		SortDesc:     false,
		Icons:        "off",
		Editor:       "",
		PreviewPane:  false,
	}
}

// DefaultConfigPath returns $XDG_CONFIG_HOME/hummingbird/config.toml,
// or ~/.config/hummingbird/config.toml if XDG_CONFIG_HOME is unset.
func DefaultConfigPath() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "hummingbird", "config.toml")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "hummingbird", "config.toml")
}

// LoadConfig reads a TOML config file from path, falling back to DefaultConfig
// if the file does not exist.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}

	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return DefaultConfig(), err
	}

	cfg.SortBy = ParseSortField(cfg.SortBy).ConfigValue()
	cfg.Icons = ParseIconMode(cfg.Icons).ConfigValue()
	return cfg, nil
}

// SaveConfig atomically writes cfg to path in TOML format, creating parent directories if needed.
func SaveConfig(path string, cfg Config) error {
	if path == "" {
		return fmt.Errorf("config path is empty")
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	var buf bytes.Buffer
	buf.WriteString("# Hummingbird configuration\n\n")
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".config-*.toml.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ParseSortField converts a config string into a SortField.
func ParseSortField(s string) SortField {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "modified", "mod":
		return sortModified
	case "size":
		return sortSize
	case "kind", "ext", "type":
		return sortKind
	default:
		return sortName
	}
}

// ConfigValue returns the canonical TOML string for SortField.
func (sf SortField) ConfigValue() string {
	switch sf {
	case sortModified:
		return "modified"
	case sortSize:
		return "size"
	case sortKind:
		return "kind"
	default:
		return "name"
	}
}

// ParseIconMode converts a config string into an IconMode.
func ParseIconMode(s string) IconMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ascii":
		return iconsASCII
	case "nerd":
		return iconsNerd
	default:
		return iconsNone
	}
}

// ConfigValue returns the canonical TOML string for IconMode.
func (im IconMode) ConfigValue() string {
	switch im {
	case iconsASCII:
		return "ascii"
	case iconsNerd:
		return "nerd"
	default:
		return "off"
	}
}
