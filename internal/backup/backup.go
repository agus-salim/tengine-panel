package backup

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/agus-salim/tengine-panel/internal/config"
	"github.com/agus-salim/tengine-panel/internal/store"
	"github.com/agus-salim/tengine-panel/internal/system"
)

type Manager struct {
	cfg   *config.Config
	store *store.Store
}

func NewManager(cfg *config.Config, st *store.Store) *Manager {
	m := &Manager{cfg: cfg, store: st}
	go m.schedulerLoop()
	return m
}

func (m *Manager) schedulerLoop() {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		sched, _ := m.store.GetSetting("backup_schedule")
		if sched != "daily" && sched != "weekly" {
			continue
		}
		lastRunStr, _ := m.store.GetSetting("backup_last_run")
		lastRun, _ := time.Parse(time.RFC3339, lastRunStr)
		interval := 24 * time.Hour
		if sched == "weekly" {
			interval = 7 * 24 * time.Hour
		}
		if time.Since(lastRun) >= interval {
			uploadDrive, _ := m.store.GetSetting("backup_auto_gdrive")
			_, _ = m.CreateBackup("all", uploadDrive == "true")
			_ = m.store.SetSetting("backup_last_run", time.Now().Format(time.RFC3339))
		}
	}
}

// CreateBackup creates a .tar.gz archive of Tengine configs, webroot, and DB dumps.
func (m *Manager) CreateBackup(target string, uploadToGDrive bool) (*store.BackupRecord, error) {
	if target == "" {
		target = "all"
	}
	if err := os.MkdirAll(m.cfg.BackupDir, 0o750); err != nil {
		return nil, err
	}

	ts := time.Now().Format("20060102-150405")
	safeTarget := strings.NewReplacer(":", "-", "/", "-", "\\", "-").Replace(target)
	filename := fmt.Sprintf("tengine-backup-%s-%s.tar.gz", safeTarget, ts)
	archivePath := filepath.Join(m.cfg.BackupDir, filename)

	tmpDir, err := os.MkdirTemp("", "tengine-bkp-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	// 1. Dump databases if requested
	if target == "all" || strings.HasPrefix(target, "db:") {
		dbDumpDir := filepath.Join(tmpDir, "databases")
		_ = os.MkdirAll(dbDumpDir, 0o750)
		m.dumpMariaDB(dbDumpDir)
		m.dumpPostgres(dbDumpDir)
	}

	// 2. Build tar.gz
	outFile, err := os.Create(archivePath)
	if err != nil {
		return nil, err
	}
	gw := gzip.NewWriter(outFile)
	tw := tar.NewWriter(gw)

	var sources []string
	if target == "all" {
		sources = append(sources, m.cfg.TengineSitesDir, m.cfg.WebRootBase, tmpDir)
	} else if strings.HasPrefix(target, "site:") {
		domain := strings.TrimPrefix(target, "site:")
		sources = append(sources,
			filepath.Join(m.cfg.TengineSitesDir, domain+".conf"),
			filepath.Join(m.cfg.WebRootBase, domain),
		)
	} else {
		sources = append(sources, tmpDir)
	}

	for _, src := range sources {
		if _, statErr := os.Stat(src); statErr != nil {
			continue
		}
		base := filepath.Dir(src)
		_ = filepath.Walk(src, func(path string, info os.FileInfo, wErr error) error {
			if wErr != nil {
				return nil
			}
			hdr, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(base, path)
			hdr.Name = filepath.ToSlash(rel)
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return nil
			}
			defer f.Close()
			_, _ = io.Copy(tw, f)
			return nil
		})
	}

	_ = tw.Close()
	_ = gw.Close()
	_ = outFile.Close()

	info, err := os.Stat(archivePath)
	var size int64
	if err == nil {
		size = info.Size()
	}

	rec := &store.BackupRecord{
		Name:      filename,
		Target:    target,
		FilePath:  archivePath,
		SizeBytes: size,
		Status:    "completed",
		Message:   "Backup lokal berhasil dibuat",
	}

	if uploadToGDrive {
		if gCfg, err := m.LoadGDriveConfig(); err == nil && gCfg.Enabled {
			if fileID, uErr := UploadToDrive(gCfg, archivePath); uErr == nil {
				rec.GDriveID = fileID
				rec.Message += " & diunggah ke Google Drive"
			} else {
				rec.Message += fmt.Sprintf(" (upload Google Drive gagal: %v)", uErr)
			}
		}
	}

	id, err := m.store.CreateBackupRecord(rec)
	if err != nil {
		return nil, err
	}
	rec.ID = id
	return rec, nil
}

func (m *Manager) DeleteBackup(id int64) error {
	rec, err := m.store.GetBackup(id)
	if err != nil {
		return err
	}
	if rec.FilePath != "" {
		_ = os.Remove(rec.FilePath)
	}
	return m.store.DeleteBackup(id)
}

func (m *Manager) dumpMariaDB(dir string) {
	bin := "mariadb-dump"
	if _, err := exec.LookPath(bin); err != nil {
		bin = "mysqldump"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return
	}
	out, err := system.RunCommand(60*time.Second, bin, "--all-databases", "--single-transaction", "--quick")
	if err == nil && out != "" {
		_ = os.WriteFile(filepath.Join(dir, "mariadb-all.sql"), []byte(out), 0o600)
	}
}

func (m *Manager) dumpPostgres(dir string) {
	if _, err := exec.LookPath("pg_dumpall"); err != nil {
		return
	}
	out, err := system.RunCommand(60*time.Second, "su", "-", "postgres", "-c", "pg_dumpall")
	if err == nil && out != "" {
		_ = os.WriteFile(filepath.Join(dir, "postgres-all.sql"), []byte(out), 0o600)
	}
}

func (m *Manager) SaveGDriveConfig(gCfg GDriveConfig) error {
	b, err := json.Marshal(gCfg)
	if err != nil {
		return err
	}
	return m.store.SetSetting("gdrive_config", string(b))
}

func (m *Manager) LoadGDriveConfig() (GDriveConfig, error) {
	var gCfg GDriveConfig
	raw, err := m.store.GetSetting("gdrive_config")
	if err != nil || raw == "" {
		return gCfg, err
	}
	err = json.Unmarshal([]byte(raw), &gCfg)
	return gCfg, err
}
