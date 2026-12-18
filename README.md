# Tengine Panel (`tengine-panel`)

Control panel VPS/Hosting ringan dan mandiri berbasis **Go (Golang)** untuk **Debian** dan **Ubuntu** dengan **Tengine** sebagai web server utama. Dikompilasi menjadi satu file binary (`CGO_ENABLED=0`) lengkap dengan asset UI offline-first (**Fira Sans** + CSS utility ringan) dan **SQLite** (`modernc.org/sqlite`).

## Fitur Utama
1. **Dashboard & Monitoring Server:** Info OS, uptime, load CPU, RAM, disk, kontrol service `systemd` (Tengine, PHP-FPM, MariaDB, PostgreSQL), serta viewer log error/access Tengine.
2. **Manajemen Situs (Virtual Host):** Tambah/edit/hapus domain, pembuatan webroot (`/var/www/<domain>/public`), permission `www-data`, rewrite rules (`default`, `laravel`, `wordpress`, `spa`, `proxy`), dan uji sintaks otomatis (`tengine -t` / `nginx -t`) dengan rollback jika gagal.
3. **Multi PHP-FPM:** Deteksi otomatis PHP 8.1–8.4, restart per versi, dan editor limit `php.ini` (`memory_limit`, `upload_max_filesize`, `post_max_size`, `max_execution_time`).
4. **Manajemen Database:** Deteksi & kelola MariaDB/MySQL serta PostgreSQL (buat DB, buat user dengan password acak/kustom, grant privileges, hapus DB/user).
5. **SSL Let's Encrypt:** Integrasi Certbot webroot untuk terbit, renew, revoke sertifikat, serta force redirect HTTP → HTTPS.
6. **File Manager Lengkap:** Path-jailed browser di `/var/www`, buat file/folder, rename, hapus, editor teks/kode inline, upload/download, serta kompres & ekstrak `.zip` / `.tar.gz` (dengan proteksi ZipSlip).
7. **Backup Lokal & Google Drive:** Arsip `.tar.gz` (konfigurasi Tengine + webroot + dump MariaDB/PostgreSQL), riwayat backup, serta upload ke Google Drive (Service Account JSON atau OAuth2 Refresh Token) dan jadwal otomatis harian/mingguan.

## Penyimpanan Data & Keamanan
- **Mengapa SQLite (`modernc.org/sqlite`)?**
  - Pure Go (`CGO_ENABLED=0`), sehingga binary tetap tunggal tanpa ketergantungan `libc`/`libsqlite3` lintas versi Debian/Ubuntu.
  - Mode WAL + `busy_timeout(5000)` + `SetMaxOpenConns(1)` mencegah *race condition* dan korupsi data.
- **Skema Tabel SQLite:**
  - `users` (`id`, `username`, `password_hash`, `role`, `created_at`)
  - `sites` (`id`, `domain`, `aliases`, `root_path`, `site_type`, `php_version`, `proxy_pass`, `ssl_enabled`, `force_https`, `rewrite_mode`, `custom_rules`, `enabled`, `created_at`, `updated_at`)
  - `backups` (`id`, `name`, `target`, `file_path`, `size_bytes`, `gdrive_id`, `status`, `message`, `created_at`)
  - `settings` (`key`, `value`, `updated_at`)
  - `audit_logs` (`id`, `username`, `action`, `target`, `status`, `ip_address`, `created_at`)
- **Keamanan Panel:** Bcrypt password hashing, session cookie `HttpOnly` + `SameSite=Lax`, proteksi CSRF (`X-CSRF-Token` / form token), rate limiting login (5x gagal → blokir 5 menit), validasi ketat domain/identifier/path untuk mencegah command injection & path traversal.

## Build Binary
```bash
make release VERSION=1.0.0
# Output:
#   dist/tengine-panel-linux-amd64
#   dist/tengine-panel-linux-arm64
#   dist/checksums.txt
```

## Instalasi di Debian / Ubuntu
```bash
curl -fsSL https://raw.githubusercontent.com/agus-salim/tengine-panel/main/deploy/install.sh | sudo bash
```
Atau jalankan manual:
```bash
sudo ./tengine-panel-linux-amd64 --listen 0.0.0.0:8443
```
Reset password admin kapan saja:
```bash
sudo tengine-panel --reset-password "PasswordBaruYangKuat"
```

## Upload Source Code & Release Binary ke GitHub
```bash
git init
git add .
git commit -m "feat: initial release of tengine-panel"
git branch -M main
git remote add origin https://github.com/agus-salim/tengine-panel.git
git push -u origin main

# Buat tag rilis agar GitHub Actions otomatis build & publish binary:
git tag v1.0.0
git push origin v1.0.0
```
