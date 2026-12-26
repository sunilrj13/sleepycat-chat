package config

import (
	"encoding/json"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

const identityFileName = "identity.json"

// Settings stores local peer identity and user preferences.
type Settings struct {
	PeerID            string `json:"peer_id"`
	DisplayName       string `json:"display_name"`
	ListenPort        int    `json:"listen_port"`
	DiscoveryPort     int    `json:"discovery_port"`
	DownloadDir       string `json:"download_dir"`
	Theme             string `json:"theme"`
	ReadReceipts      bool   `json:"read_receipts"`
	NotifySound       bool   `json:"notify_sound"`
	NotifySoundPath   string `json:"notify_sound_path,omitempty"`
	NotifyOnRead      bool   `json:"notify_on_read"`
	MaxAutoDownloadMB int    `json:"max_auto_download_mb"`
	StatusText        string `json:"status_text"`
	LaunchAtLogin     bool   `json:"launch_at_login"`
}

// DefaultDataDir returns the OS-appropriate application data directory for LANMsg.
func DefaultDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "LANMsg"), nil
}

// DefaultDownloadDir returns the default Downloads/LANMsg path for received files.
func DefaultDownloadDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Downloads", "LANMsg"), nil
}

func defaultDisplayName() string {
	if u, err := user.Current(); err == nil && strings.TrimSpace(u.Username) != "" {
		name := u.Username
		if idx := strings.LastIndex(name, `\`); idx >= 0 {
			name = name[idx+1:]
		}
		if strings.TrimSpace(name) != "" {
			return name
		}
	}
	if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
		return host
	}
	return "LAN User"
}

func defaultSettings() Settings {
	dlDir, err := DefaultDownloadDir()
	if err != nil {
		dlDir = "LANMsgDownloads"
	}
	return Settings{
		PeerID:            uuid.NewString(),
		DisplayName:       defaultDisplayName(),
		ListenPort:        24261,
		DiscoveryPort:     24260,
		DownloadDir:       dlDir,
		Theme:             "light",
		ReadReceipts:      true,
		NotifySound:       true,
		NotifyOnRead:      false,
		MaxAutoDownloadMB: 500,
		StatusText:        "Available",
	}
}

// LoadOrInit loads settings from dataDir/identity.json or initializes defaults on first run.
func LoadOrInit(dataDir string) (Settings, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return Settings{}, err
	}
	path := filepath.Join(dataDir, identityFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return Settings{}, err
		}
		s := defaultSettings()
		if err := Save(dataDir, s); err != nil {
			return Settings{}, err
		}
		return s, nil
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return Settings{}, err
	}
	def := defaultSettings()
	if strings.TrimSpace(s.PeerID) == "" {
		s.PeerID = def.PeerID
	}
	if strings.TrimSpace(s.DisplayName) == "" {
		s.DisplayName = def.DisplayName
	}
	if s.ListenPort <= 0 {
		s.ListenPort = def.ListenPort
	}
	if s.DiscoveryPort <= 0 {
		s.DiscoveryPort = def.DiscoveryPort
	}
	if strings.TrimSpace(s.DownloadDir) == "" {
		s.DownloadDir = def.DownloadDir
	}
	if s.Theme != "dark" && s.Theme != "light" && s.Theme != "system" {
		s.Theme = def.Theme
	}
	if strings.TrimSpace(s.StatusText) == "" {
		s.StatusText = def.StatusText
	}
	return s, nil
}

// Save writes settings to dataDir/identity.json.
func Save(dataDir string, s Settings) error {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dataDir, identityFileName)
	return os.WriteFile(path, data, 0o600)
}
