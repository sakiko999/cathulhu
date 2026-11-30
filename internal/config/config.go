package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// TierConfig defines a user-customizable capability tier (smart / flash).
// Any provider registered in the runtime can be bound here.
type TierConfig struct {
	Provider string `json:"provider"` // e.g. "codex", future: "claude-code", "acp"
	Model    string `json:"model"`    // e.g. "gpt-5.3-codex", "o4-mini"
	Effort   string `json:"effort"`   // e.g. "high", "medium", "low"
	Binary   string `json:"binary,omitempty"`
}

// Config is the root Cathulhu user configuration.
type Config struct {
	Tiers              map[string]TierConfig `json:"tiers"`
	DefaultCoordinator string                `json:"default_coordinator_tier"`
	MaxParallelWorkers int                   `json:"max_parallel_workers"`
	DataDir            string                `json:"data_dir,omitempty"`
}

// DefaultConfig returns sensible defaults with smart and flash tiers bound to Codex.
func DefaultConfig() Config {
	return Config{
		Tiers: map[string]TierConfig{
			"smart": {
				Provider: "codex",
				Model:    "gpt-5.3-codex",
				Effort:   "high",
			},
			"flash": {
				Provider: "codex",
				Model:    "gpt-5.3-codex-mini",
				Effort:   "low",
			},
		},
		DefaultCoordinator: "smart",
		MaxParallelWorkers: 4,
	}
}

// DefaultDataDir resolves an OS-standard user config directory without hardcoding platform paths.
func DefaultDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "cathulhu")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// Load reads cathulhu.json from dataDir, creating it with defaults if absent.
func Load(dataDir string) (Config, error) {
	cfg := DefaultConfig()
	if dataDir == "" {
		var err error
		dataDir, err = DefaultDataDir()
		if err != nil {
			return cfg, err
		}
	}
	cfg.DataDir = dataDir
	path := filepath.Join(dataDir, "cathulhu.json")
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		_ = Save(cfg)
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, err
	}
	if cfg.Tiers == nil {
		cfg.Tiers = DefaultConfig().Tiers
	}
	if cfg.DefaultCoordinator == "" {
		cfg.DefaultCoordinator = "smart"
	}
	if cfg.MaxParallelWorkers <= 0 {
		cfg.MaxParallelWorkers = 4
	}
	cfg.DataDir = dataDir
	return cfg, nil
}

// Save writes cathulhu.json atomically to cfg.DataDir.
func Save(cfg Config) error {
	if cfg.DataDir == "" {
		dir, err := DefaultDataDir()
		if err != nil {
			return err
		}
		cfg.DataDir = dir
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(cfg.DataDir, "cathulhu.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
