package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Config holds the global configuration for tengine-panel.
type Config struct {
	mu sync.RWMutex `json:"-"`

	ListenAddr       string `json:"listen_addr"`
	DataDir          string `json:"data_dir"`
	DBPath           string `json:"db_path"`
	WebRootBase      string `json:"web_root_base"`
	TengineBin       string `json:"tengine_bin"`
	TengineSitesDir  string `json:"tengine_sites_dir"`
	TengineSitesEn   string `json:"tengine_sites_enabled"`
	TengineLogDir    string `json:"tengine_log_dir"`
	BackupDir        string `json:"backup_dir"`
	FileManagerRoot  string `json:"file_manager_root"`
	CertbotBin       string `json:"certbot_bin"`
	CertbotEmail     string `json:"certbot_email"`
	SessionSecret    string `json:"session_secret"`
	AllowInsecureDev bool   `json:"allow_insecure_dev"`
}

// DefaultConfig returns sensible defaults for Debian/Ubuntu servers.
func DefaultConfig() *Config {
	return &Config{
		ListenAddr:      "0.0.0.0:8443",
		DataDir:         "/var/lib/tengine-panel",
		DBPath:          "/var/lib/tengine-panel/panel.db",
		WebRootBase:     "/var/www",
		TengineBin:      "tengine",
		TengineSitesDir: "/etc/tengine/sites-available",
		TengineSitesEn:  "/etc/tengine/sites-enabled",
		TengineLogDir:   "/var/log/tengine",
		BackupDir:       "/var/backups/tengine-panel",
		FileManagerRoot: "/var/www",
		CertbotBin:      "certbot",
		CertbotEmail:    "",
	}
}

// Load reads configuration from a JSON file, creating defaults if missing.
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, err
	}

	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, err
	}
	if cfg.DBPath == "" {
		cfg.DBPath = filepath.Join(cfg.DataDir, "panel.db")
	}
	return cfg, nil
}

// Save writes the configuration atomically to disk.
func (c *Config) Save(path string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
