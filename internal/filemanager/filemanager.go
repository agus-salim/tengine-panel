package filemanager

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxEditableSize = 2 * 1024 * 1024 // 2 MB

type Entry struct {
	Name    string    `json:"name"`
	RelPath string    `json:"rel_path"`
	IsDir   bool      `json:"is_dir"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"mod_time"`
}

type Manager struct {
	root string
}

func NewManager(root string) (*Manager, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return &Manager{root: abs}, nil
}

func (m *Manager) Root() string {
	return m.root
}

// Resolve safely resolves a relative path inside the jailed root, blocking path traversal and symlink escapes.
func (m *Manager) Resolve(relPath string) (string, error) {
	clean := filepath.Clean("/" + strings.ReplaceAll(relPath, "\\", "/"))
	rel := strings.TrimPrefix(clean, "/")
	target := filepath.Join(m.root, rel)
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if abs != m.root && !strings.HasPrefix(abs, m.root+string(filepath.Separator)) {
		return "", errors.New("akses ditolak: path di luar batas root")
	}

	// Check existing path or parent directory for symlink escapes
	checkPath := abs
	if _, err := os.Lstat(abs); os.IsNotExist(err) {
		checkPath = filepath.Dir(abs)
	}
	if real, err := filepath.EvalSymlinks(checkPath); err == nil {
		if real != m.root && !strings.HasPrefix(real, m.root+string(filepath.Separator)) {
			return "", errors.New("akses ditolak: symlink keluar dari root")
		}
	}
	return abs, nil
}

func (m *Manager) List(relPath string) ([]Entry, error) {
	dir, err := m.Resolve(relPath)
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, it := range items {
		info, err := it.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(dir, it.Name())
		rel, _ := filepath.Rel(m.root, full)
		entries = append(entries, Entry{
			Name:    it.Name(),
			RelPath: filepath.ToSlash(rel),
			IsDir:   it.IsDir(),
			Size:    info.Size(),
			Mode:    info.Mode().String(),
			ModTime: info.ModTime(),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

func (m *Manager) ReadText(relPath string) (string, error) {
	target, err := m.Resolve(relPath)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", errors.New("tidak dapat mengedit direktori")
	}
	if info.Size() > maxEditableSize {
		return "", fmt.Errorf("ukuran file melebihi batas editor (%d MB)", maxEditableSize/(1024*1024))
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (m *Manager) WriteText(relPath, content string) error {
	target, err := m.Resolve(relPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		return err
	}
	chownWebData(target)
	return nil
}

func (m *Manager) CreateDir(relPath string) error {
	target, err := m.Resolve(relPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	chownWebData(target)
	return nil
}

func (m *Manager) CreateFile(relPath string) error {
	target, err := m.Resolve(relPath)
	if err != nil {
		return err
	}
	if _, err := os.Stat(target); err == nil {
		return errors.New("file sudah ada")
	}
	if err := os.WriteFile(target, []byte(""), 0o644); err != nil {
		return err
	}
	chownWebData(target)
	return nil
}

func (m *Manager) Rename(oldRel, newRel string) error {
	src, err := m.Resolve(oldRel)
	if err != nil {
		return err
	}
	dst, err := m.Resolve(newRel)
	if err != nil {
		return err
	}
	if src == m.root || dst == m.root {
		return errors.New("tidak dapat memindahkan root")
	}
	return os.Rename(src, dst)
}

// Move moves one or more files/folders into destDirRel.
func (m *Manager) Move(relPaths []string, destDirRel string) error {
	if len(relPaths) == 0 {
		return errors.New("pilih minimal satu file atau folder")
	}
	dstDir, err := m.Resolve(destDirRel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	chownWebData(dstDir)

	for _, rp := range relPaths {
		src, err := m.Resolve(rp)
		if err != nil {
			return err
		}
		if src == m.root {
			return errors.New("tidak dapat memindahkan root")
		}
		if dstDir == src || strings.HasPrefix(dstDir, src+string(filepath.Separator)) {
			return errors.New("tidak dapat memindahkan folder ke dalam dirinya sendiri")
		}
		dst := filepath.Join(dstDir, filepath.Base(src))
		if src == dst {
			continue
		}
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) Copy(srcRel, dstRel string) error {
	src, err := m.Resolve(srcRel)
	if err != nil {
		return err
	}
	dst, err := m.Resolve(dstRel)
	if err != nil {
		return err
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return copyDir(src, dst)
	}
	return copyFile(src, dst, info.Mode())
}

func (m *Manager) Delete(relPath string) error {
	target, err := m.Resolve(relPath)
	if err != nil {
		return err
	}
	if target == m.root {
		return errors.New("tidak dapat menghapus direktori root")
	}
	return os.RemoveAll(target)
}

func (m *Manager) SaveUpload(dirRel, filename string, r io.Reader) error {
	base := filepath.Base(filename)
	if base == "." || base == "/" || base == ".." {
		return errors.New("nama file tidak valid")
	}
	target, err := m.Resolve(filepath.Join(dirRel, base))
	if err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, r)
	_ = f.Close()
	if copyErr != nil {
		return copyErr
	}
	chownWebData(target)
	return nil
}

// Compress creates a .zip or .tar.gz archive from one or more relative paths.
func (m *Manager) Compress(relPaths []string, destArchiveRel, format string) error {
	if len(relPaths) == 0 {
		return errors.New("pilih minimal satu file atau folder")
	}
	dst, err := m.Resolve(destArchiveRel)
	if err != nil {
		return err
	}
	switch format {
	case "zip":
		return m.compressZip(relPaths, dst)
	case "tar.gz":
		return m.compressTarGz(relPaths, dst)
	default:
		return errors.New("format arsip harus zip atau tar.gz")
	}
}

func (m *Manager) compressZip(relPaths []string, dst string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	defer zw.Close()

	for _, rp := range relPaths {
		src, err := m.Resolve(rp)
		if err != nil {
			return err
		}
		baseDir := filepath.Dir(src)
		err = filepath.Walk(src, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, _ := filepath.Rel(baseDir, path)
			rel = filepath.ToSlash(rel)
			if info.IsDir() {
				_, err := zw.Create(rel + "/")
				return err
			}
			w, err := zw.Create(rel)
			if err != nil {
				return err
			}
			rf, err := os.Open(path)
			if err != nil {
				return err
			}
			defer rf.Close()
			_, err = io.Copy(w, rf)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) compressTarGz(relPaths []string, dst string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	gw := gzip.NewWriter(f)
	defer gw.Close()
	tw := tar.NewWriter(gw)
	defer tw.Close()

	for _, rp := range relPaths {
		src, err := m.Resolve(rp)
		if err != nil {
			return err
		}
		baseDir := filepath.Dir(src)
		err = filepath.Walk(src, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			hdr, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(baseDir, path)
			hdr.Name = filepath.ToSlash(rel)
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			rf, err := os.Open(path)
			if err != nil {
				return err
			}
			defer rf.Close()
			_, err = io.Copy(tw, rf)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Extract unpacks a .zip or .tar.gz archive into destDirRel with ZipSlip protection.
func (m *Manager) Extract(archiveRel, destDirRel string) error {
	src, err := m.Resolve(archiveRel)
	if err != nil {
		return err
	}
	dst, err := m.Resolve(destDirRel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}

	lower := strings.ToLower(src)
	var exErr error
	if strings.HasSuffix(lower, ".zip") {
		exErr = extractZip(src, dst)
	} else if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		exErr = extractTarGz(src, dst)
	} else {
		return errors.New("format arsip tidak didukung (gunakan .zip atau .tar.gz)")
	}
	if exErr != nil {
		return exErr
	}
	_ = m.FixPermissions(destDirRel)
	return nil
}

// FixPermissions recursively sets www-data:www-data ownership and standard 0755/0644 modes.
func (m *Manager) FixPermissions(relPath string) error {
	target, err := m.Resolve(relPath)
	if err != nil {
		return err
	}
	uid, gid, ok := lookupWebDataIDs()
	return filepath.Walk(target, func(path string, info os.FileInfo, wErr error) error {
		if wErr != nil {
			return nil
		}
		if info.IsDir() {
			_ = os.Chmod(path, 0o755)
		} else {
			_ = os.Chmod(path, 0o644)
		}
		if ok {
			_ = os.Chown(path, uid, gid)
		}
		return nil
	})
}

// Chmod updates Unix permissions (octal e.g. "0755" or "644") on one or more jailed paths.
func (m *Manager) Chmod(relPaths []string, modeStr string, recursive bool) error {
	if len(relPaths) == 0 {
		return errors.New("pilih minimal satu file atau folder")
	}
	modeStr = strings.TrimSpace(modeStr)
	if len(modeStr) < 3 || len(modeStr) > 4 {
		return errors.New("format permission harus 3 atau 4 digit oktal (misal 755 atau 0644)")
	}
	val, err := strconv.ParseUint(modeStr, 8, 32)
	if err != nil {
		return errors.New("nilai permission oktal tidak valid")
	}
	mode := os.FileMode(val)

	for _, rp := range relPaths {
		target, err := m.Resolve(rp)
		if err != nil {
			return err
		}
		if target == m.root {
			return errors.New("tidak dapat mengubah permission root")
		}
		if recursive {
			if err := filepath.Walk(target, func(path string, info os.FileInfo, wErr error) error {
				if wErr != nil {
					return wErr
				}
				return os.Chmod(path, mode)
			}); err != nil {
				return err
			}
		} else {
			if err := os.Chmod(target, mode); err != nil {
				return err
			}
		}
	}
	return nil
}

func lookupWebDataIDs() (int, int, bool) {
	u, err := user.Lookup("www-data")
	if err != nil {
		return 0, 0, false
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return uid, gid, true
}

func chownWebData(path string) {
	if uid, gid, ok := lookupWebDataIDs(); ok {
		_ = os.Chown(path, uid, gid)
	}
}

func extractZip(src, dst string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {
		target := filepath.Join(dst, f.Name)
		if !strings.HasPrefix(filepath.Clean(target), filepath.Clean(dst)+string(filepath.Separator)) && filepath.Clean(target) != filepath.Clean(dst) {
			return errors.New("zip entry tidak aman (path traversal)")
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		wf, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode())
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(wf, rc)
		_ = wf.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

func extractTarGz(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dst, hdr.Name)
		if !strings.HasPrefix(filepath.Clean(target), filepath.Clean(dst)+string(filepath.Separator)) && filepath.Clean(target) != filepath.Clean(dst) {
			return errors.New("tar entry tidak aman (path traversal)")
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			wf, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode))
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(wf, tr)
			_ = wf.Close()
			if copyErr != nil {
				return copyErr
			}
		}
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		return copyFile(path, target, info.Mode())
	})
}
