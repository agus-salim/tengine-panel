package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// Store wraps SQLite persistence for tengine-panel metadata.
type Store struct {
	db *sql.DB
}

// User represents a panel administrator account.
type User struct {
	ID           int64
	Username     string
	PasswordHash string
	Role         string
	CreatedAt    time.Time
}

// Site represents a virtual host managed by Tengine.
type Site struct {
	ID          int64     `json:"id"`
	Domain      string    `json:"domain"`
	Aliases     string    `json:"aliases"`
	RootPath    string    `json:"root_path"`
	SiteType    string    `json:"site_type"` // php, static, spa, proxy
	PHPVersion  string    `json:"php_version"`
	ProxyPass   string    `json:"proxy_pass"`
	SSLEnabled  bool      `json:"ssl_enabled"`
	ForceHTTPS  bool      `json:"force_https"`
	RewriteMode string    `json:"rewrite_mode"` // default, laravel, wordpress, spa, custom
	CustomRules   string    `json:"custom_rules"`
	FastCGICache  bool      `json:"fastcgi_cache"`
	ExpiresHeader string    `json:"expires_header"`
	Enabled       bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// BackupRecord represents a local or remote backup job result.
type BackupRecord struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Target      string    `json:"target"` // all, site:<domain>, db:<name>
	FilePath    string    `json:"file_path"`
	SizeBytes   int64     `json:"size_bytes"`
	GDriveID    string    `json:"gdrive_id"`
	Status      string    `json:"status"` // completed, failed
	Message     string    `json:"message"`
	CreatedAt   time.Time `json:"created_at"`
}

// Setting represents a key-value panel setting (e.g. GDrive config, backup schedule).
type Setting struct {
	Key       string
	Value     string
	UpdatedAt time.Time
}

// AuditLog records security-sensitive actions in the panel.
type AuditLog struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Status    string    `json:"status"`
	IPAddress string    `json:"ip_address"`
	CreatedAt time.Time `json:"created_at"`
}

// Open initializes the SQLite database with WAL mode and runs schema migrations.
func Open(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite single-writer safety

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT 'admin',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sites (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	domain TEXT NOT NULL UNIQUE,
	aliases TEXT NOT NULL DEFAULT '',
	root_path TEXT NOT NULL,
	site_type TEXT NOT NULL DEFAULT 'php',
	php_version TEXT NOT NULL DEFAULT '',
	proxy_pass TEXT NOT NULL DEFAULT '',
	ssl_enabled INTEGER NOT NULL DEFAULT 0,
	force_https INTEGER NOT NULL DEFAULT 0,
	rewrite_mode TEXT NOT NULL DEFAULT 'default',
	custom_rules TEXT NOT NULL DEFAULT '',
	fastcgi_cache INTEGER NOT NULL DEFAULT 0,
	expires_header TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS backups (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	target TEXT NOT NULL,
	file_path TEXT NOT NULL,
	size_bytes INTEGER NOT NULL DEFAULT 0,
	gdrive_id TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'completed',
	message TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS audit_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL,
	action TEXT NOT NULL,
	target TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'ok',
	ip_address TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS site_databases (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	domain TEXT NOT NULL,
	engine TEXT NOT NULL,
	db_name TEXT NOT NULL,
	db_user TEXT NOT NULL DEFAULT '',
	db_pass TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(engine, db_name)
);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	_, _ = s.db.Exec(`ALTER TABLE site_databases ADD COLUMN db_pass TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE sites ADD COLUMN fastcgi_cache INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE sites ADD COLUMN expires_header TEXT NOT NULL DEFAULT ''`)
	return nil
}

// --- Users ---

func (s *Store) CountUsers() (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}

func (s *Store) CreateUser(username, passwordHash, role string) error {
	_, err := s.db.Exec(
		`INSERT INTO users (username, password_hash, role) VALUES (?, ?, ?)`,
		username, passwordHash, role,
	)
	return err
}

func (s *Store) GetUserByUsername(username string) (*User, error) {
	u := &User{}
	err := s.db.QueryRow(
		`SELECT id, username, password_hash, role, created_at FROM users WHERE username = ?`,
		username,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Store) UpdateUserPassword(username, passwordHash string) error {
	_, err := s.db.Exec(
		`UPDATE users SET password_hash = ? WHERE username = ?`,
		passwordHash, username,
	)
	return err
}

// --- Sites ---

func (s *Store) ListSites() ([]Site, error) {
	rows, err := s.db.Query(`
		SELECT id, domain, aliases, root_path, site_type, php_version, proxy_pass,
		       ssl_enabled, force_https, rewrite_mode, custom_rules, fastcgi_cache, expires_header, enabled, created_at, updated_at
		FROM sites ORDER BY domain ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sites []Site
	for rows.Next() {
		var st Site
		var ssl, force, fc, en int
		if err := rows.Scan(
			&st.ID, &st.Domain, &st.Aliases, &st.RootPath, &st.SiteType, &st.PHPVersion,
			&st.ProxyPass, &ssl, &force, &st.RewriteMode, &st.CustomRules, &fc, &st.ExpiresHeader, &en,
			&st.CreatedAt, &st.UpdatedAt,
		); err != nil {
			return nil, err
		}
		st.SSLEnabled = ssl == 1
		st.ForceHTTPS = force == 1
		st.FastCGICache = fc == 1
		st.Enabled = en == 1
		sites = append(sites, st)
	}
	return sites, rows.Err()
}

func (s *Store) GetSiteByDomain(domain string) (*Site, error) {
	st := &Site{}
	var ssl, force, fc, en int
	err := s.db.QueryRow(`
		SELECT id, domain, aliases, root_path, site_type, php_version, proxy_pass,
		       ssl_enabled, force_https, rewrite_mode, custom_rules, fastcgi_cache, expires_header, enabled, created_at, updated_at
		FROM sites WHERE domain = ?`, domain,
	).Scan(
		&st.ID, &st.Domain, &st.Aliases, &st.RootPath, &st.SiteType, &st.PHPVersion,
		&st.ProxyPass, &ssl, &force, &st.RewriteMode, &st.CustomRules, &fc, &st.ExpiresHeader, &en,
		&st.CreatedAt, &st.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	st.SSLEnabled = ssl == 1
	st.ForceHTTPS = force == 1
	st.FastCGICache = fc == 1
	st.Enabled = en == 1
	return st, nil
}

func (s *Store) UpsertSite(st *Site) error {
	ssl, force, fc, en := 0, 0, 0, 0
	if st.SSLEnabled {
		ssl = 1
	}
	if st.ForceHTTPS {
		force = 1
	}
	if st.FastCGICache {
		fc = 1
	}
	if st.Enabled {
		en = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO sites (domain, aliases, root_path, site_type, php_version, proxy_pass,
		                   ssl_enabled, force_https, rewrite_mode, custom_rules, fastcgi_cache, expires_header, enabled, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(domain) DO UPDATE SET
			aliases = excluded.aliases,
			root_path = excluded.root_path,
			site_type = excluded.site_type,
			php_version = excluded.php_version,
			proxy_pass = excluded.proxy_pass,
			ssl_enabled = excluded.ssl_enabled,
			force_https = excluded.force_https,
			rewrite_mode = excluded.rewrite_mode,
			custom_rules = excluded.custom_rules,
			fastcgi_cache = excluded.fastcgi_cache,
			expires_header = excluded.expires_header,
			enabled = excluded.enabled,
			updated_at = CURRENT_TIMESTAMP`,
		st.Domain, st.Aliases, st.RootPath, st.SiteType, st.PHPVersion, st.ProxyPass,
		ssl, force, st.RewriteMode, st.CustomRules, fc, st.ExpiresHeader, en,
	)
	return err
}

func (s *Store) DeleteSite(domain string) error {
	_, err := s.db.Exec(`DELETE FROM sites WHERE domain = ?`, domain)
	return err
}

// --- Backups ---

func (s *Store) CreateBackupRecord(b *BackupRecord) (int64, error) {
	res, err := s.db.Exec(`
		INSERT INTO backups (name, target, file_path, size_bytes, gdrive_id, status, message)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		b.Name, b.Target, b.FilePath, b.SizeBytes, b.GDriveID, b.Status, b.Message,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateBackupGDriveID(id int64, gdriveID string) error {
	_, err := s.db.Exec(`UPDATE backups SET gdrive_id = ? WHERE id = ?`, gdriveID, id)
	return err
}

func (s *Store) ListBackups() ([]BackupRecord, error) {
	rows, err := s.db.Query(`
		SELECT id, name, target, file_path, size_bytes, gdrive_id, status, message, created_at
		FROM backups ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []BackupRecord
	for rows.Next() {
		var b BackupRecord
		if err := rows.Scan(
			&b.ID, &b.Name, &b.Target, &b.FilePath, &b.SizeBytes,
			&b.GDriveID, &b.Status, &b.Message, &b.CreatedAt,
		); err != nil {
			return nil, err
		}
		list = append(list, b)
	}
	return list, rows.Err()
}

func (s *Store) GetBackup(id int64) (*BackupRecord, error) {
	b := &BackupRecord{}
	err := s.db.QueryRow(`
		SELECT id, name, target, file_path, size_bytes, gdrive_id, status, message, created_at
		FROM backups WHERE id = ?`, id,
	).Scan(
		&b.ID, &b.Name, &b.Target, &b.FilePath, &b.SizeBytes,
		&b.GDriveID, &b.Status, &b.Message, &b.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (s *Store) DeleteBackup(id int64) error {
	_, err := s.db.Exec(`DELETE FROM backups WHERE id = ?`, id)
	return err
}

// --- Settings ---

func (s *Store) GetSetting(key string) (string, error) {
	var val string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return val, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`
		INSERT INTO settings (key, value, updated_at)
		VALUES (?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
		key, value,
	)
	return err
}

// --- Audit Logs ---

func (s *Store) AddAuditLog(username, action, target, status, ip string) {
	_, _ = s.db.Exec(`
		INSERT INTO audit_logs (username, action, target, status, ip_address)
		VALUES (?, ?, ?, ?, ?)`,
		username, action, target, status, ip,
	)
}

func (s *Store) ListAuditLogs(limit int) ([]AuditLog, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`
		SELECT id, username, action, target, status, ip_address, created_at
		FROM audit_logs ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var logs []AuditLog
	for rows.Next() {
		var l AuditLog
		if err := rows.Scan(&l.ID, &l.Username, &l.Action, &l.Target, &l.Status, &l.IPAddress, &l.CreatedAt); err != nil {
			return nil, err
		}
		logs = append(logs, l)
	}
	return logs, rows.Err()
}

// --- Site Databases ---

type SiteDatabase struct {
	ID        int64     `json:"id"`
	Domain    string    `json:"domain"`
	Engine    string    `json:"engine"`
	DBName    string    `json:"db_name"`
	DBUser    string    `json:"db_user"`
	DBPass    string    `json:"db_pass"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) AddSiteDatabase(domain, engine, dbName, dbUser, dbPass string) error {
	_, err := s.db.Exec(`
		INSERT INTO site_databases (domain, engine, db_name, db_user, db_pass)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(engine, db_name) DO UPDATE SET domain = excluded.domain, db_user = excluded.db_user, db_pass = excluded.db_pass`,
		domain, engine, dbName, dbUser, dbPass,
	)
	return err
}

func (s *Store) UpdateSiteDatabasePassword(engine, dbUser, newPass string) error {
	_, err := s.db.Exec(`UPDATE site_databases SET db_pass = ? WHERE engine = ? AND db_user = ?`, newPass, engine, dbUser)
	return err
}

func (s *Store) GetSiteDatabase(engine, dbName string) (*SiteDatabase, error) {
	d := &SiteDatabase{}
	err := s.db.QueryRow(`
		SELECT id, domain, engine, db_name, db_user, db_pass, created_at
		FROM site_databases WHERE engine = ? AND db_name = ?`, engine, dbName,
	).Scan(&d.ID, &d.Domain, &d.Engine, &d.DBName, &d.DBUser, &d.DBPass, &d.CreatedAt)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Store) ListSiteDatabases(domain string) ([]SiteDatabase, error) {
	var rows *sql.Rows
	var err error
	if domain != "" {
		rows, err = s.db.Query(`
			SELECT id, domain, engine, db_name, db_user, db_pass, created_at
			FROM site_databases WHERE domain = ? ORDER BY created_at DESC`, domain)
	} else {
		rows, err = s.db.Query(`
			SELECT id, domain, engine, db_name, db_user, db_pass, created_at
			FROM site_databases ORDER BY created_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []SiteDatabase
	for rows.Next() {
		var d SiteDatabase
		if err := rows.Scan(&d.ID, &d.Domain, &d.Engine, &d.DBName, &d.DBUser, &d.DBPass, &d.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

func (s *Store) DeleteSiteDatabase(engine, dbName string) error {
	_, err := s.db.Exec(`DELETE FROM site_databases WHERE engine = ? AND db_name = ?`, engine, dbName)
	return err
}
