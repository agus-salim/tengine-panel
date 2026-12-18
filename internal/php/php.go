package php

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/agus-salim/tengine-panel/internal/system"
)

var phpVersionRe = regexp.MustCompile(`^8\.[0-9]$`)

// VersionInfo describes an installed PHP-FPM version on Debian/Ubuntu.
type VersionInfo struct {
	Version    string            `json:"version"`
	Service    string            `json:"service"`
	Active     bool              `json:"active"`
	State      string            `json:"state"`
	SocketPath string            `json:"socket_path"`
	IniPath    string            `json:"ini_path"`
	Limits     map[string]string `json:"limits"`
}

// DetectVersions scans /etc/php/ for installed PHP-FPM versions.
func DetectVersions() []VersionInfo {
	entries, err := os.ReadDir("/etc/php")
	if err != nil {
		return nil
	}
	var list []VersionInfo
	for _, e := range entries {
		if !e.IsDir() || !phpVersionRe.MatchString(e.Name()) {
			continue
		}
		ver := e.Name()
		fpmDir := filepath.Join("/etc/php", ver, "fpm")
		if _, err := os.Stat(fpmDir); err != nil {
			continue
		}
		svc := fmt.Sprintf("php%s-fpm", ver)
		st := system.CheckService(svc)
		iniPath := filepath.Join(fpmDir, "php.ini")
		list = append(list, VersionInfo{
			Version:    ver,
			Service:    svc,
			Active:     st.Active,
			State:      st.State,
			SocketPath: fmt.Sprintf("/run/php/php%s-fpm.sock", ver),
			IniPath:    iniPath,
			Limits:     ReadLimits(iniPath),
		})
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Version < list[j].Version
	})
	return list
}

var trackedKeys = []string{
	"memory_limit",
	"upload_max_filesize",
	"post_max_size",
	"max_execution_time",
}

// ReadLimits extracts key PHP-FPM resource limits from php.ini.
func ReadLimits(iniPath string) map[string]string {
	limits := map[string]string{
		"memory_limit":        "128M",
		"upload_max_filesize": "2M",
		"post_max_size":       "8M",
		"max_execution_time":  "30",
	}
	data, err := os.ReadFile(iniPath)
	if err != nil {
		return limits
	}
	for _, line := range strings.Split(string(data), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, ";") {
			continue
		}
		parts := strings.SplitN(trim, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.TrimSpace(parts[1])
		for _, tk := range trackedKeys {
			if k == tk {
				limits[tk] = v
			}
		}
	}
	return limits
}

var safeIniValRe = regexp.MustCompile(`^[0-9]+[KMGkmg]?$`)

// UpdateLimits updates basic PHP limits in /etc/php/<ver>/fpm/php.ini and reloads PHP-FPM.
func UpdateLimits(version string, updates map[string]string) error {
	if !phpVersionRe.MatchString(version) {
		return fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	iniPath := filepath.Join("/etc/php", version, "fpm", "php.ini")
	data, err := os.ReadFile(iniPath)
	if err != nil {
		return fmt.Errorf("gagal membaca %s: %w", iniPath, err)
	}

	cleanUpdates := make(map[string]string)
	for _, k := range trackedKeys {
		if v, ok := updates[k]; ok && strings.TrimSpace(v) != "" {
			v = strings.TrimSpace(v)
			if !safeIniValRe.MatchString(v) {
				return fmt.Errorf("nilai %s tidak valid: %q", k, v)
			}
			cleanUpdates[k] = v
		}
	}

	lines := strings.Split(string(data), "\n")
	applied := make(map[string]bool)
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, ";") {
			continue
		}
		parts := strings.SplitN(trim, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		if newVal, ok := cleanUpdates[k]; ok {
			lines[i] = fmt.Sprintf("%s = %s", k, newVal)
			applied[k] = true
		}
	}
	for k, v := range cleanUpdates {
		if !applied[k] {
			lines = append(lines, fmt.Sprintf("%s = %s", k, v))
		}
	}

	if err := os.WriteFile(iniPath, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		return err
	}
	return RestartVersion(version)
}

func RestartVersion(version string) error {
	if !phpVersionRe.MatchString(version) {
		return fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	svc := fmt.Sprintf("php%s-fpm", version)
	return system.ControlService(svc, "restart")
}

// PoolStatus returns a summary of the systemd service status for a PHP-FPM version.
func PoolStatus(version string) (string, error) {
	if !phpVersionRe.MatchString(version) {
		return "", fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	svc := fmt.Sprintf("php%s-fpm", version)
	return system.RunCommand(5*time.Second, "systemctl", "status", svc, "--no-pager", "-n", "15")
}
