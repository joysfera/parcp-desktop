package config

import (
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	Connection ConnectionConfig `toml:"connection"`
	Download   DownloadConfig   `toml:"download"`
	Transfer   TransferConfig   `toml:"transfer"`
	Confirm    ConfirmConfig    `toml:"confirm"`
	UI         UIConfig         `toml:"ui"`
}

type ConnectionConfig struct {
	DefaultSerial string `toml:"default_serial"`
	AutoConnect   bool   `toml:"auto_connect"`
}

type DownloadConfig struct {
	DefaultFolder string `toml:"default_folder"`
	AlwaysAsk     bool   `toml:"always_ask"`
}

type TransferConfig struct {
	BlockSizeKB   uint32 `toml:"block_size_kb"`
	Checksum      bool   `toml:"checksum"`
	KeepTimestamp bool   `toml:"keep_timestamp"`
	KeepAttribs   bool   `toml:"keep_attribs"`
	OverOlder     byte   `toml:"over_older"`
	OverNewer     byte   `toml:"over_newer"`
}

type ConfirmConfig struct {
	Copy   bool `toml:"copy"`
	Move   bool `toml:"move"`
	Delete bool `toml:"delete"`
}

type UIConfig struct {
	ShowHidden bool `toml:"show_hidden"`
	ShowSize   bool `toml:"show_size"`
	ShowDate   bool `toml:"show_date"`
}

func Default() *Config {
	return &Config{
		Connection: ConnectionConfig{
			AutoConnect: false,
		},
		Download: DownloadConfig{
			DefaultFolder: "~/Downloads",
			AlwaysAsk:     true,
		},
		Transfer: TransferConfig{
			BlockSizeKB:   16,
			Checksum:      true,
			KeepTimestamp: false,
			KeepAttribs:   false,
			OverOlder:     'R',
			OverNewer:     'A',
		},
		Confirm: ConfirmConfig{
			Copy:   true,
			Move:   true,
			Delete: true,
		},
		UI: UIConfig{
			ShowHidden: false,
			ShowSize:   true,
			ShowDate:   true,
		},
	}
}

func Path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".config", "parcp-go")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

func Load() (*Config, error) {
	cfg := Default()
	path, err := Path()
	if err != nil {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, nil
	}
	if err := toml.Unmarshal(data, cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func Save(cfg *Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	data, err := toml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}
