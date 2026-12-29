package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/ini.v1"
)

type Config struct {
	Connection ConnectionConfig
	Download   DownloadConfig
	Transfer   TransferConfig
	Confirm    ConfirmConfig
	UI         UIConfig
	External   ExternalConfig
}

type ConnectionConfig struct {
	DefaultSerial string
	AutoConnect   bool
}

type DownloadConfig struct {
	DefaultFolder string
	AlwaysAsk     bool
}

type TransferConfig struct {
	BlockSizeKB   uint32
	DirbufLines   uint16
	Checksum      bool
	KeepTimestamp bool
	KeepAttribs   bool
	CaseSensitive bool
	ArchiveMode   bool
	CheckInfo     bool
	OverOlder     byte
	OverNewer     byte
	SendSubdir    bool
}

type ExternalConfig struct {
	ViewerPath string
	EditorPath string
	TempPath   string
}

type ConfirmConfig struct {
	Copy   bool
	Move   bool
	Delete bool
}

type UIConfig struct {
	ShowHidden   bool
	ShowSize     bool
	ShowDate     bool
	ShowTime     bool
	PreserveCase bool
	SortMode     string
	SortReverse  bool
	SortCase     bool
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
			DirbufLines:   256,
			Checksum:      true,
			KeepTimestamp: false,
			KeepAttribs:   false,
			CaseSensitive: false,
			ArchiveMode:   false,
			CheckInfo:     false,
			OverOlder:     'R',
			OverNewer:     'A',
			SendSubdir:    true,
		},
		Confirm: ConfirmConfig{
			Copy:   true,
			Move:   true,
			Delete: true,
		},
		UI: UIConfig{
			ShowHidden:   false,
			ShowSize:     true,
			ShowDate:     true,
			ShowTime:     false,
			PreserveCase: true,
			SortMode:     "name",
			SortReverse:  false,
			SortCase:     false,
		},
		External: ExternalConfig{},
	}
}

func legacyPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "parcp.cfg"
	}
	dir := filepath.Join(home, ".config", "parcp-desktop")
	os.MkdirAll(dir, 0755)
	return filepath.Join(dir, "parcp.cfg")
}

func Load() (*Config, error) {
	cfg := Default()
	p := legacyPath()
	f, err := ini.Load(p)
	if err != nil {
		f, err = ini.Load("parcp.cfg")
	}
	if err != nil {
		return cfg, nil
	}
	readPARCP(f, cfg)
	readSHELL(f, cfg)
	return cfg, nil
}

func Save(cfg *Config) error {
	f := ini.Empty()
	writePARCP(f, cfg)
	writeSHELL(f, cfg)
	return f.SaveTo(legacyPath())
}

// --- [PARCP] section ---

func readPARCP(f *ini.File, cfg *Config) {
	sec, err := f.GetSection("PARCP")
	if err != nil {
		return
	}
	cfg.Transfer.CaseSensitive = sec.Key("CaseSensitive").MustBool(cfg.Transfer.CaseSensitive)
	cfg.UI.ShowHidden = sec.Key("ShowHidden").MustBool(cfg.UI.ShowHidden)
	cfg.UI.PreserveCase = sec.Key("PreserveCase").MustBool(cfg.UI.PreserveCase)
	cfg.Transfer.OverOlder = cchar(sec.Key("OverOlder"), cfg.Transfer.OverOlder)
	cfg.Transfer.OverNewer = cchar(sec.Key("OverNewer"), cfg.Transfer.OverNewer)
	cfg.Transfer.KeepTimestamp = sec.Key("KeepTimeStamp").MustBool(cfg.Transfer.KeepTimestamp)
	cfg.Transfer.KeepAttribs = sec.Key("KeepAttribs").MustBool(cfg.Transfer.KeepAttribs)
	cfg.Transfer.Checksum = sec.Key("CRC").MustBool(cfg.Transfer.Checksum)
	cfg.Transfer.BlockSizeKB = uint32(sec.Key("BlockSize").MustUint64(uint64(cfg.Transfer.BlockSizeKB)))
	cfg.Transfer.DirbufLines = uint16(sec.Key("DirectoryLines").MustUint64(uint64(cfg.Transfer.DirbufLines)))
	cfg.Transfer.ArchiveMode = sec.Key("ArchiveMode").MustBool(cfg.Transfer.ArchiveMode)
	cfg.Transfer.CheckInfo = sec.Key("CollectInfo").MustBool(cfg.Transfer.CheckInfo)
	cfg.Connection.DefaultSerial = sec.Key("UsbSerial").String()
	cfg.Transfer.SendSubdir = sec.Key("ProcessSubDir").MustBool(cfg.Transfer.SendSubdir)
	cfg.UI.SortCase = sec.Key("SortCase").MustBool(cfg.UI.SortCase)
	if v := sec.Key("DirSort").String(); v != "" {
		cfg.UI.SortMode, cfg.UI.SortReverse = sortModeFromC(byte(v[0]))
	}
}

func writePARCP(f *ini.File, cfg *Config) {
	sec, _ := f.NewSection("PARCP")
	b := func(v bool) string {
		if v { return "Yes" }
		return "No"
	}
	sec.NewKey("FastRoutines", b(true))
	sec.NewKey("ProcessSubDir", b(cfg.Transfer.SendSubdir))
	sec.NewKey("CaseSensitive", b(cfg.Transfer.CaseSensitive))
	sec.NewKey("PreserveCase", b(cfg.UI.PreserveCase))
	sec.NewKey("ShowHidden", b(cfg.UI.ShowHidden))
	sec.NewKey("OverOlder", string([]byte{cfg.Transfer.OverOlder}))
	sec.NewKey("OverNewer", string([]byte{cfg.Transfer.OverNewer}))
	sec.NewKey("KeepTimeStamp", b(cfg.Transfer.KeepTimestamp))
	sec.NewKey("KeepAttribs", b(cfg.Transfer.KeepAttribs))
	sec.NewKey("HashMark", b(true))
	sec.NewKey("QuitAfterDrop", b(true))
	sec.NewKey("CRC", b(cfg.Transfer.Checksum))
	sec.NewKey("BlockSize", fmt.Sprint(cfg.Transfer.BlockSizeKB))
	sec.NewKey("DirectoryLines", fmt.Sprint(cfg.Transfer.DirbufLines))
	sec.NewKey("FileBuffers", "1")
	sec.NewKey("Timeout", "60")
	sec.NewKey("DirSort", string([]byte{sortModeToC(cfg.UI.SortMode, cfg.UI.SortReverse)}))
	sec.NewKey("SortCase", b(cfg.UI.SortCase))
	sec.NewKey("ArchiveMode", b(cfg.Transfer.ArchiveMode))
	sec.NewKey("CollectInfo", b(cfg.Transfer.CheckInfo))
	if cfg.Connection.DefaultSerial != "" {
		sec.NewKey("UsbSerial", cfg.Connection.DefaultSerial)
	}
}

// --- [PARSHELL] section ---

func readSHELL(f *ini.File, cfg *Config) {
	sec, err := f.GetSection("PARSHELL")
	if err != nil {
		return
	}
	cfg.UI.ShowSize = sec.Key("ShowSize").MustBool(cfg.UI.ShowSize)
	cfg.UI.ShowDate = sec.Key("ShowDate").MustBool(cfg.UI.ShowDate)
	cfg.UI.ShowTime = sec.Key("ShowTime").MustBool(cfg.UI.ShowTime)
	cfg.Confirm.Copy = sec.Key("ConfirmCopy").MustBool(cfg.Confirm.Copy)
	cfg.Confirm.Move = sec.Key("ConfirmMove").MustBool(cfg.Confirm.Move)
	cfg.Confirm.Delete = sec.Key("ConfirmDelete").MustBool(cfg.Confirm.Delete)
	cfg.External.ViewerPath = sec.Key("Viewer").String()
	cfg.External.EditorPath = sec.Key("Editor").String()
	cfg.External.TempPath = sec.Key("TempDir").String()
}

func writeSHELL(f *ini.File, cfg *Config) {
	sec, _ := f.NewSection("PARSHELL")
	b := func(v bool) string {
		if v { return "Yes" }
		return "No"
	}
	sec.NewKey("ShowSize", b(cfg.UI.ShowSize))
	sec.NewKey("ShowDate", b(cfg.UI.ShowDate))
	sec.NewKey("ShowTime", b(cfg.UI.ShowTime))
	sec.NewKey("ConfirmCopy", b(cfg.Confirm.Copy))
	sec.NewKey("ConfirmMove", b(cfg.Confirm.Move))
	sec.NewKey("ConfirmDelete", b(cfg.Confirm.Delete))
	if cfg.External.ViewerPath != "" {
		sec.NewKey("Viewer", cfg.External.ViewerPath)
	}
	if cfg.External.EditorPath != "" {
		sec.NewKey("Editor", cfg.External.EditorPath)
	}
	if cfg.External.TempPath != "" {
		sec.NewKey("TempDir", cfg.External.TempPath)
	}
}

// --- helpers ---

func cchar(k *ini.Key, def byte) byte {
	s := k.String()
	if s == "" {
		return def
	}
	return s[0]
}

func sortModeFromC(c byte) (mode string, reverse bool) {
	switch {
	case c == 'N' || c == 'n':
		mode = "name"
	case c == 'E' || c == 'e':
		mode = "ext"
	case c == 'S' || c == 's':
		mode = "size"
	case c == 'D' || c == 'd':
		mode = "date"
	default:
		return "name", false
	}
	if c >= 'a' && c <= 'z' {
		reverse = true
	}
	return
}

func sortModeToC(mode string, reverse bool) byte {
	var c byte
	switch mode {
	case "ext":
		c = 'E'
	case "size":
		c = 'S'
	case "date":
		c = 'D'
	case "unsorted":
		return 'U'
	default:
		c = 'N'
	}
	if reverse {
		c += 'a' - 'A'
	}
	return c
}
