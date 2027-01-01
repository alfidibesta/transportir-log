package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"transportir-log/internal/auth"
)

type Store struct {
	mu     sync.RWMutex
	db     *sql.DB
	dbPath string
}

func Open(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("gagal membuat folder database: %w", err)
	}
	conn, err := openSQLite(dbPath)
	if err != nil {
		return nil, err
	}
	s := &Store{db: conn, dbPath: dbPath}
	if err := s.migrate(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := s.seedIfEmpty(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_, _ = s.ExpireOldBlocks()
	return s, nil
}

func openSQLite(dbPath string) (*sql.DB, error) {
	dsn := dbPath + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("gagal membuka sqlite: %w", err)
	}
	conn.SetMaxOpenConns(1)
	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("gagal ping sqlite: %w", err)
	}
	return conn, nil
}

func (s *Store) DB() *sql.DB {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.db
}

func (s *Store) Path() string {
	return s.dbPath
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Store) Reopen() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		_ = s.db.Close()
	}
	conn, err := openSQLite(s.dbPath)
	if err != nil {
		return err
	}
	s.db = conn
	if err := s.migrate(); err != nil {
		return err
	}
	return s.flagDefaultPasswords()
}

func (s *Store) VacuumInto(destPath string) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	_ = os.Remove(destPath)
	escaped := strings.ReplaceAll(destPath, "'", "''")
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec("VACUUM INTO '" + escaped + "'")
	return err
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT UNIQUE NOT NULL,
  password_hash TEXT NOT NULL,
  full_name TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('OPERATOR', 'ADMIN')),
  is_active INTEGER NOT NULL DEFAULT 1,
  must_change_password INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS transporters (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  code TEXT UNIQUE,
  name TEXT NOT NULL,
  contact_person TEXT DEFAULT '',
  phone TEXT DEFAULT '',
  address TEXT DEFAULT '',
  is_active INTEGER NOT NULL DEFAULT 1,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS drivers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  id_type TEXT NOT NULL DEFAULT 'KTP',
  id_number TEXT UNIQUE NOT NULL,
  full_name TEXT NOT NULL,
  phone TEXT DEFAULT '',
  transporter_id INTEGER REFERENCES transporters(id) ON DELETE SET NULL,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS vehicles (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  plate_number TEXT UNIQUE NOT NULL,
  vehicle_type TEXT DEFAULT 'Truk',
  transporter_id INTEGER REFERENCES transporters(id) ON DELETE SET NULL,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS blocklist (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  full_name TEXT NOT NULL,
  id_type TEXT NOT NULL DEFAULT 'KTP',
  id_number TEXT DEFAULT '',
  plate_number TEXT DEFAULT '',
  transporter_name TEXT DEFAULT '',
  category TEXT NOT NULL,
  reason TEXT NOT NULL,
  severity TEXT NOT NULL CHECK (severity IN ('LOW', 'MEDIUM', 'HIGH', 'CRITICAL')),
  block_type TEXT NOT NULL CHECK (block_type IN ('PERMANENT', 'TEMPORARY')),
  start_date TEXT NOT NULL,
  end_date TEXT DEFAULT '',
  status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'LIFTED', 'EXPIRED')),
  evidence_note TEXT DEFAULT '',
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  lifted_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  lifted_at DATETIME,
  lifted_reason TEXT DEFAULT '',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS access_logs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  log_code TEXT UNIQUE NOT NULL,
  transporter_id INTEGER REFERENCES transporters(id) ON DELETE SET NULL,
  transporter_name TEXT NOT NULL,
  driver_id INTEGER REFERENCES drivers(id) ON DELETE SET NULL,
  driver_name TEXT NOT NULL,
  driver_id_number TEXT NOT NULL,
  helper_name TEXT DEFAULT '',
  plate_number TEXT NOT NULL,
  do_number TEXT DEFAULT '',
  cargo_type TEXT DEFAULT '',
  purpose TEXT DEFAULT '',
  gate_name TEXT DEFAULT 'Pos Gerbang Utama',
  check_in_at DATETIME NOT NULL,
  check_out_at DATETIME,
  status TEXT NOT NULL CHECK (status IN ('INSIDE', 'COMPLETED', 'DENIED_BLOCKED', 'OVERRIDE_ADMIN')),
  matched_blocklist_id INTEGER REFERENCES blocklist(id) ON DELETE SET NULL,
  override_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  override_reason TEXT DEFAULT '',
  notes TEXT DEFAULT '',
  operator_in_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
  operator_out_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS audit_trails (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
  username TEXT DEFAULT '',
  action TEXT NOT NULL,
  entity_type TEXT NOT NULL,
  entity_id INTEGER,
  old_value TEXT DEFAULT '',
  new_value TEXT DEFAULT '',
  note TEXT DEFAULT '',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_blocklist_id_number ON blocklist(id_number);
CREATE INDEX IF NOT EXISTS idx_blocklist_plate_number ON blocklist(plate_number);
CREATE INDEX IF NOT EXISTS idx_blocklist_full_name ON blocklist(full_name);
CREATE INDEX IF NOT EXISTS idx_blocklist_status ON blocklist(status);
CREATE INDEX IF NOT EXISTS idx_access_logs_check_in ON access_logs(check_in_at);
CREATE INDEX IF NOT EXISTS idx_access_logs_status ON access_logs(status);
CREATE INDEX IF NOT EXISTS idx_access_logs_plate ON access_logs(plate_number);
CREATE INDEX IF NOT EXISTS idx_access_logs_driver_id_num ON access_logs(driver_id_number);
`
	_, err := s.db.Exec(schema)
	if err != nil {
		return fmt.Errorf("gagal migrasi database: %w", err)
	}

	// Upgrade older databases that do not have the must_change_password column yet.
	hasColumn := false
	rows, err := s.db.Query(`PRAGMA table_info(users)`)
	if err != nil {
		return fmt.Errorf("gagal memeriksa skema users: %w", err)
	}
	for rows.Next() {
		var cid, notNull, pk int
		var name, colType string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err == nil && name == "must_change_password" {
			hasColumn = true
		}
	}
	_ = rows.Close()
	if !hasColumn {
		if _, err := s.db.Exec(`ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("gagal menambah kolom must_change_password: %w", err)
		}
	}
	return s.flagDefaultPasswords()
}

// defaultPasswords lists the seeded accounts that still use their built-in password.
var defaultPasswords = []struct {
	Username string
	Password string
}{
	{"admin", "admin123"},
	{"operator", "operator123"},
}

// flagDefaultPasswords marks any default account that still uses its built-in password
// so the user must change it before using the app.
func (s *Store) flagDefaultPasswords() error {
	for _, d := range defaultPasswords {
		var id int64
		var hash string
		err := s.db.QueryRow(`SELECT id, password_hash FROM users WHERE username = ?`, d.Username).Scan(&id, &hash)
		if err != nil {
			continue
		}
		if auth.CheckPassword(hash, d.Password) {
			if _, err := s.db.Exec(`UPDATE users SET must_change_password = 1 WHERE id = ?`, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) seedIfEmpty() error {
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	adminHash, err := auth.HashPassword("admin123")
	if err != nil {
		return err
	}
	opHash, err := auth.HashPassword("operator123")
	if err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	resAdmin, err := tx.Exec(
		`INSERT INTO users (username, password_hash, full_name, role, is_active, must_change_password) VALUES (?, ?, ?, 'ADMIN', 1, 1)`,
		"admin", adminHash, "Administrator",
	)
	if err != nil {
		return err
	}
	adminID, _ := resAdmin.LastInsertId()

	resOp, err := tx.Exec(
		`INSERT INTO users (username, password_hash, full_name, role, is_active, must_change_password) VALUES (?, ?, ?, 'OPERATOR', 1, 1)`,
		"operator", opHash, "Petugas Pos Gate 1",
	)
	if err != nil {
		return err
	}
	opID, _ := resOp.LastInsertId()

	// Seed default settings
	defaults := map[string]string{
		"company_name":            "PT Contoh Operasional Logistik",
		"gate_name":               "Pos Gerbang Utama",
		"overstay_hours":          "6",
		"auto_backup_enabled":     "true",
		"backup_interval_minutes": "60",
		"backup_retention_count":  "30",
		"backup_dir":              filepath.Join(filepath.Dir(filepath.Dir(s.dbPath)), "backups"),
		"last_backup_at":          "",
		"last_backup_file":        "",
	}
	for k, v := range defaults {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO settings (key, value) VALUES (?, ?)`, k, v); err != nil {
			return err
		}
	}

	// Seed sample transporters
	tRes1, _ := tx.Exec(`INSERT INTO transporters (code, name, contact_person, phone, address) VALUES ('TRP-001', 'PT Sinar Logistik Nusantara', 'Budi Santoso', '081234567890', 'Jl. Raya Industri No. 12, Bekasi')`)
	tID1, _ := tRes1.LastInsertId()
	tRes2, _ := tx.Exec(`INSERT INTO transporters (code, name, contact_person, phone, address) VALUES ('TRP-002', 'CV Armada Jaya Trans', 'Andi Wijaya', '081398765432', 'Jl. Ahmad Yani No. 45, Surabaya')`)
	tID2, _ := tRes2.LastInsertId()
	_, _ = tx.Exec(`INSERT INTO transporters (code, name, contact_person, phone, address) VALUES ('TRP-003', 'PT Bintang Kargo Express', 'Dina Permata', '081511223344', 'Kawasan MM2100 Blok C, Cikarang')`)

	// Seed sample drivers
	dRes1, _ := tx.Exec(`INSERT INTO drivers (id_type, id_number, full_name, phone, transporter_id) VALUES ('KTP', '3275011203880001', 'Hendra Gunawan', '081211112222', ?)`, tID1)
	dID1, _ := dRes1.LastInsertId()
	dRes2, _ := tx.Exec(`INSERT INTO drivers (id_type, id_number, full_name, phone, transporter_id) VALUES ('KTP', '3578020504900002', 'Slamet Riyadi', '081322223333', ?)`, tID2)
	dID2, _ := dRes2.LastInsertId()

	// Seed sample vehicles
	_, _ = tx.Exec(`INSERT INTO vehicles (plate_number, vehicle_type, transporter_id) VALUES ('B9123UYT', 'Wingbox', ?)`, tID1)
	_, _ = tx.Exec(`INSERT INTO vehicles (plate_number, vehicle_type, transporter_id) VALUES ('L8844KLP', 'CDD Box', ?)`, tID2)
	_, _ = tx.Exec(`INSERT INTO vehicles (plate_number, vehicle_type, transporter_id) VALUES ('B9900XYZ', 'Trailer 40ft', ?)`, tID1)

	// Seed sample blocklist
	today := time.Now().Format("2006-01-02")
	nextMonth := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	_, _ = tx.Exec(`
		INSERT INTO blocklist (full_name, id_type, id_number, plate_number, transporter_name, category, reason, severity, block_type, start_date, end_date, status, evidence_note, created_by)
		VALUES ('Rudi Hartono', 'KTP', '3201019901850099', 'B9999ZZZ', 'PT Sinar Logistik Nusantara', 'Pelanggaran K3', 'Tidak menggunakan APD dan menerobos palang gerbang tanpa izin.', 'CRITICAL', 'PERMANENT', ?, '', 'ACTIVE', 'Berita acara #BA-2026-014', ?)
	`, today, adminID)

	_, _ = tx.Exec(`
		INSERT INTO blocklist (full_name, id_type, id_number, plate_number, transporter_name, category, reason, severity, block_type, start_date, end_date, status, evidence_note, created_by)
		VALUES ('Agus Setiawan', 'SIM', '880412345678', '', 'CV Armada Jaya Trans', 'Dokumen Palsu', 'Surat jalan tidak sesuai dengan muatan aktual saat inspeksi pos.', 'HIGH', 'TEMPORARY', ?, ?, 'ACTIVE', 'Suspend 1 bulan menunggu klarifikasi manajemen.', ?)
	`, today, nextMonth, adminID)

	// Seed sample access logs
	now := time.Now()
	in1 := now.Add(-2 * time.Hour).Format("2006-01-02 15:04:05")
	in2 := now.Add(-5 * time.Hour).Format("2006-01-02 15:04:05")
	out2 := now.Add(-3 * time.Hour).Format("2006-01-02 15:04:05")

	_, _ = tx.Exec(`
		INSERT INTO access_logs (log_code, transporter_id, transporter_name, driver_id, driver_name, driver_id_number, helper_name, plate_number, do_number, cargo_type, purpose, gate_name, check_in_at, status, notes, operator_in_id)
		VALUES ('LOG-DEMO-001', ?, 'PT Sinar Logistik Nusantara', ?, 'Hendra Gunawan', '3275011203880001', 'Yanto', 'B9123UYT', 'DO-2026-1001', 'Bahan Baku', 'Bongkar Muat Gudang A', 'Pos Gerbang Utama', ?, 'INSIDE', 'Dokumen lengkap', ?)
	`, tID1, dID1, in1, opID)

	_, _ = tx.Exec(`
		INSERT INTO access_logs (log_code, transporter_id, transporter_name, driver_id, driver_name, driver_id_number, helper_name, plate_number, do_number, cargo_type, purpose, gate_name, check_in_at, check_out_at, status, notes, operator_in_id, operator_out_id)
		VALUES ('LOG-DEMO-002', ?, 'CV Armada Jaya Trans', ?, 'Slamet Riyadi', '3578020504900002', '', 'L8844KLP', 'DO-2026-0998', 'Produk Jadi', 'Pengiriman Reguler', 'Pos Gerbang Utama', ?, ?, 'COMPLETED', 'Keluar dengan segel utuh', ?, ?)
	`, tID2, dID2, in2, out2, opID, opID)

	_, _ = tx.Exec(`
		INSERT INTO audit_trails (user_id, username, action, entity_type, entity_id, note)
		VALUES (?, 'admin', 'SEED_INIT', 'SYSTEM', 1, 'Inisialisasi awal database dan data contoh.')
	`, adminID)

	return tx.Commit()
}

func (s *Store) ExpireOldBlocks() (int64, error) {
	today := time.Now().Format("2006-01-02")
	res, err := s.DB().Exec(`
		UPDATE blocklist
		SET status = 'EXPIRED', updated_at = CURRENT_TIMESTAMP
		WHERE status = 'ACTIVE'
		  AND block_type = 'TEMPORARY'
		  AND end_date IS NOT NULL
		  AND end_date != ''
		  AND end_date < ?
	`, today)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) GetSetting(key, fallback string) string {
	var val string
	err := s.DB().QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if err != nil || val == "" {
		return fallback
	}
	return val
}

func (s *Store) GetAllSettings() (map[string]string, error) {
	rows, err := s.DB().Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.DB().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, key, value)
	return err
}

func (s *Store) WriteAudit(userID int64, username, action, entityType string, entityID int64, oldVal, newVal any, note string) {
	oldStr := ""
	newStr := ""
	if oldVal != nil {
		if b, err := json.Marshal(oldVal); err == nil {
			oldStr = string(b)
		}
	}
	if newVal != nil {
		if b, err := json.Marshal(newVal); err == nil {
			newStr = string(b)
		}
	}
	var uid any = userID
	if userID <= 0 {
		uid = nil
	}
	var eid any = entityID
	if entityID <= 0 {
		eid = nil
	}
	_, _ = s.DB().Exec(`
		INSERT INTO audit_trails (user_id, username, action, entity_type, entity_id, old_value, new_value, note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, uid, username, action, entityType, eid, oldStr, newStr, note)
}

// normalizeIdentifier uppercases the value and removes spaces, dots, and hyphens.
func normalizeIdentifier(v string) string {
	v = strings.ToUpper(strings.TrimSpace(v))
	var b strings.Builder
	for _, r := range v {
		switch r {
		case ' ', '\t', '\n', '\r', '\u00a0', '.', '-':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func NormalizePlate(plate string) string {
	return normalizeIdentifier(plate)
}

func NormalizeID(id string) string {
	return normalizeIdentifier(id)
}
