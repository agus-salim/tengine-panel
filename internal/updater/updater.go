package updater

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const repo = "agus-salim/tengine-panel"

type ReleaseInfo struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	HasUpdate      bool   `json:"has_update"`
	DownloadURL    string `json:"download_url"`
}

func CheckLatest(currentVersion string) (*ReleaseInfo, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo), nil)
	req.Header.Set("User-Agent", "tengine-panel-updater")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("gagal memeriksa rilis GitHub (HTTP %d)", resp.StatusCode)
	}
	var rel struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}

	latest := strings.TrimPrefix(rel.TagName, "v")
	cur := strings.TrimPrefix(currentVersion, "v")
	binName := fmt.Sprintf("tengine-panel-%s-%s", runtime.GOOS, runtime.GOARCH)
	dlURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, rel.TagName, binName)

	return &ReleaseInfo{
		CurrentVersion: cur,
		LatestVersion:  latest,
		HasUpdate:      latest != "" && latest != cur,
		DownloadURL:    dlURL,
	}, nil
}

// SelfUpdate downloads the latest release binary and atomically replaces the current executable.
func SelfUpdate(currentVersion string) (*ReleaseInfo, error) {
	info, err := CheckLatest(currentVersion)
	if err != nil {
		return nil, err
	}
	if !info.HasUpdate {
		return info, nil
	}

	exePath, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = real
	}

	client := &http.Client{Timeout: 3 * time.Minute}
	resp, err := client.Get(info.DownloadURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("gagal mengunduh binary %s (HTTP %d)", info.DownloadURL, resp.StatusCode)
	}

	tmpPath := exePath + ".new"
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}
	_ = out.Close()

	if err := os.Rename(tmpPath, exePath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	return info, nil
}
