package backup

import (
	"database/sql"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"transportir-log/internal/db"
)

type BackupInfo struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	SizeBytes int64     `json:"size_bytes"`
	ModTime   time.Time `json:"mod_time"`
}

type Status struct {
	Enabled         bool         `json:"enabled"`
	IntervalMinutes int          `json:"interval_minutes"`
	RetentionCount  int          `json:"retention_count"`
	BackupDir       string       `json:"backup_dir"`
	LastBackupAt    string       `json:"last_backup_at"`
	LastBackupFile  string       `json:"last_backup_file"`
	Files           []BackupInfo `json:"files"`
}

type Manager struct {
	store     *db.Store
	mu        sync.Mutex
	stopCh    chan struct{}
	resetCh   chan struct{}
	defaultDir string
}

func NewManager(store *db.Store, defaultDir string) *Manager {
	return &Manager{
		store:      store,
		stopCh:     make(chan struct{}),
		resetCh:    make(chan struct{}, 1),
		defaultDir: defaultDir,
	}
}

func (m *Manager) BackupDir() string {
	dir := strings.TrimSpace(m.store.GetSetting("backup_dir", m.defaultDir))
	if dir == "" {
		dir = m.defaultDir
	}
	return dir
}

func (m *Manager) Enabled() bool {
	return strings.EqualFold(m.store.GetSetting("auto_backup_enabled", "true"), "true")
}

func (m *Manager) IntervalMinutes() int {
	v, err := strconv.Atoi(m.store.GetSetting("backup_interval_minutes", "60"))
	if err != nil || v < 5 {
		return 60
	}
	return v
}

func (m *Manager) RetentionCount() int {
	v, err := strconv.Atoi(m.store.GetSetting("backup_retention_count", "30"))
	if err != nil || v < 1 {
		return 30
	}
	return v
}

func (m *Manager) Start() {
	go func() {
		// Backup otomatis saat aplikasi mulai (jika diaktifkan)
		if m.Enabled() {
			if _, err := m.RunBackup("AUTO_STARTUP"); err != nil {
				log.Printf("[backup] gagal auto backup startup: %v", err)
			}
		}

		for {
			interval := time.Duration(m.IntervalMinutes()) * time.Minute
			timer := time.NewTimer(interval)
			select {
			case <-timer.C:
				if m.Enabled() {
					if _, err := m.RunBackup("AUTO_SCHEDULED"); err != nil {
						log.Printf("[backup] gagal auto backup terjadwal: %v", err)
					}
				}
			case <-m.resetCh:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			case <-m.stopCh:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return
			}
		}
	}()
}

func (m *Manager) Stop() {
	close(m.stopCh)
}

func (m *Manager) NotifyConfigChanged() {
	select {
	case m.resetCh <- struct{}{}:
	default:
	}
}

func (m *Manager) RunBackup(prefix string) (*BackupInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	dir := m.BackupDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("gagal membuat folder backup (%s): %w", dir, err)
	}

	tag := "backup"
	switch strings.ToUpper(prefix) {
	case "AUTO_STARTUP":
		tag = "auto-startup"
	case "AUTO_SCHEDULED":
		tag = "auto"
	case "MANUAL":
		tag = "manual"
	case "PRE_RESTORE":
		tag = "pre-restore"
	}

	filename := fmt.Sprintf("transportir-%s-%s.db", tag, time.Now().Format("2006-01-02_15-04-05"))
	destPath := filepath.Join(dir, filename)
	if err := m.store.VacuumInto(destPath); err != nil {
		return nil, fmt.Errorf("gagal membuat snapshot backup: %w", err)
	}

	fi, err := os.Stat(destPath)
	if err != nil {
		return nil, err
	}

	nowStr := time.Now().Format("2006-01-02 15:04:05")
	_ = m.store.SetSetting("last_backup_at", nowStr)
	_ = m.store.SetSetting("last_backup_file", filename)

	// Retention cleanup (jangan hapus file pre-restore segera jika masih sedikit)
	m.pruneOldLocked(dir, m.RetentionCount())

	return &BackupInfo{
		Name:      filename,
		Path:      destPath,
		SizeBytes: fi.Size(),
		ModTime:   fi.ModTime(),
	}, nil
}

func (m *Manager) pruneOldLocked(dir string, keep int) {
	files, err := listBackupFiles(dir)
	if err != nil || len(files) <= keep {
		return
	}
	for _, f := range files[keep:] {
		_ = os.Remove(f.Path)
	}
}

func listBackupFiles(dir string) ([]BackupInfo, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}
	out := make([]BackupInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".db") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupInfo{
			Name:      name,
			Path:      filepath.Join(dir, name),
			SizeBytes: fi.Size(),
			ModTime:   fi.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ModTime.After(out[j].ModTime)
	})
	return out, nil
}

func (m *Manager) Status() Status {
	files, _ := listBackupFiles(m.BackupDir())
	return Status{
		Enabled:         m.Enabled(),
		IntervalMinutes: m.IntervalMinutes(),
		RetentionCount:  m.RetentionCount(),
		BackupDir:       m.BackupDir(),
		LastBackupAt:    m.store.GetSetting("last_backup_at", ""),
		LastBackupFile:  m.store.GetSetting("last_backup_file", ""),
		Files:           files,
	}
}

func (m *Manager) ResolveSafeBackupPath(name string) (string, error) {
	base := filepath.Base(name)
	if base != name || !strings.HasSuffix(strings.ToLower(base), ".db") {
		return "", fmt.Errorf("nama file backup tidak valid")
	}
	p := filepath.Join(m.BackupDir(), base)
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("file backup tidak ditemukan")
	}
	return p, nil
}

func (m *Manager) RestoreFromFile(srcPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// 1. Validasi file SQLite sumber
	if err := validateSQLiteBackup(srcPath); err != nil {
		return fmt.Errorf("file backup tidak valid: %w", err)
	}

	// 2. Buat backup pengaman dari database aktif sebelum ditimpa
	dir := m.BackupDir()
	_ = os.MkdirAll(dir, 0o755)
	safetyPath := filepath.Join(dir, fmt.Sprintf("transportir-pre-restore-%s.db", time.Now().Format("2006-01-02_15-04-05")))
	_ = m.store.VacuumInto(safetyPath)

	// 3. Tutup koneksi aktif dan hapus WAL/SHM lama agar bersih
	targetPath := m.store.Path()
	if err := m.store.Close(); err != nil {
		return err
	}
	_ = os.Remove(targetPath + "-wal")
	_ = os.Remove(targetPath + "-shm")

	// 4. Salin file backup ke target database
	if err := copyFile(srcPath, targetPath); err != nil {
		_ = m.store.Reopen()
		return fmt.Errorf("gagal menyalin file restore: %w", err)
	}

	// 5. Buka kembali koneksi database
	if err := m.store.Reopen(); err != nil {
		return fmt.Errorf("gagal membuka ulang database setelah restore: %w", err)
	}
	_, _ = m.store.ExpireOldBlocks()
	return nil
}

func validateSQLiteBackup(path string) error {
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer conn.Close()

	var ok string
	if err := conn.QueryRow("PRAGMA quick_check").Scan(&ok); err != nil {
		return err
	}
	if !strings.EqualFold(ok, "ok") {
		return fmt.Errorf("integritas database gagal: %s", ok)
	}

	required := []string{"users", "access_logs", "blocklist"}
	for _, tbl := range required {
		var name string
		if err := conn.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", tbl).Scan(&name); err != nil {
			return fmt.Errorf("tabel wajib '%s' tidak ditemukan", tbl)
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".restoring"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
