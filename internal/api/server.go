package api

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"transportir-log/internal/auth"
	"transportir-log/internal/backup"
	"transportir-log/internal/db"
)

const sessionCookieName = "transportir_session"

type Server struct {
	store     *db.Store
	authMgr   *auth.Manager
	backupMgr *backup.Manager
	staticFS  fs.FS
	mux       *http.ServeMux
}

func NewServer(store *db.Store, authMgr *auth.Manager, backupMgr *backup.Manager, staticFS fs.FS) *Server {
	s := &Server{
		store:     store,
		authMgr:   authMgr,
		backupMgr: backupMgr,
		staticFS:  staticFS,
		mux:       http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	// Auth
	s.mux.HandleFunc("POST /api/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/me", s.requireAuth(s.handleMe))
	s.mux.HandleFunc("POST /api/me/password", s.requireAuth(s.handleChangePassword))

	// Dashboard
	s.mux.HandleFunc("GET /api/dashboard", s.requireAuth(s.handleDashboard))

	// Blocklist
	s.mux.HandleFunc("POST /api/blocklist/check", s.requireAuth(s.handleBlocklistCheck))
	s.mux.HandleFunc("GET /api/blocklist", s.requireAuth(s.handleListBlocklist))
	s.mux.HandleFunc("GET /api/blocklist/export/csv", s.requireAuth(s.handleExportBlocklistCSV))
	s.mux.HandleFunc("GET /api/blocklist/template/csv", s.requireAdmin(s.handleTemplateBlocklistCSV))
	s.mux.HandleFunc("POST /api/blocklist/import/csv", s.requireAdmin(s.handleImportBlocklistCSV))
	s.mux.HandleFunc("POST /api/blocklist", s.requireAdmin(s.handleCreateBlocklist))
	s.mux.HandleFunc("PUT /api/blocklist/{id}", s.requireAdmin(s.handleUpdateBlocklist))
	s.mux.HandleFunc("POST /api/blocklist/{id}/lift", s.requireAdmin(s.handleLiftBlocklist))

	// Logs
	s.mux.HandleFunc("GET /api/logs", s.requireAuth(s.handleListLogs))
	s.mux.HandleFunc("GET /api/logs/export/csv", s.requireAuth(s.handleExportLogsCSV))
	s.mux.HandleFunc("POST /api/logs/checkin", s.requireAuth(s.handleCheckIn))
	s.mux.HandleFunc("POST /api/logs/{id}/checkout", s.requireAuth(s.handleCheckOut))
	s.mux.HandleFunc("PUT /api/logs/{id}/notes", s.requireAuth(s.handleUpdateLogNotes))

	// Master Data
	s.mux.HandleFunc("GET /api/transporters", s.requireAuth(s.handleListTransporters))
	s.mux.HandleFunc("GET /api/transporters/template/csv", s.requireAdmin(s.handleTemplateTransportersCSV))
	s.mux.HandleFunc("POST /api/transporters/import/csv", s.requireAdmin(s.handleImportTransportersCSV))
	s.mux.HandleFunc("POST /api/transporters", s.requireAdmin(s.handleCreateTransporter))
	s.mux.HandleFunc("PUT /api/transporters/{id}", s.requireAdmin(s.handleUpdateTransporter))
	s.mux.HandleFunc("DELETE /api/transporters/{id}", s.requireAdmin(s.handleDeleteTransporter))
	s.mux.HandleFunc("GET /api/drivers", s.requireAuth(s.handleListDrivers))
	s.mux.HandleFunc("PUT /api/drivers/{id}", s.requireAdmin(s.handleUpdateDriver))
	s.mux.HandleFunc("GET /api/vehicles", s.requireAuth(s.handleListVehicles))
	s.mux.HandleFunc("PUT /api/vehicles/{id}", s.requireAdmin(s.handleUpdateVehicle))

	// Users (Admin only)
	s.mux.HandleFunc("GET /api/users", s.requireAdmin(s.handleListUsers))
	s.mux.HandleFunc("POST /api/users", s.requireAdmin(s.handleCreateUser))
	s.mux.HandleFunc("PUT /api/users/{id}", s.requireAdmin(s.handleUpdateUser))
	s.mux.HandleFunc("DELETE /api/users/{id}", s.requireAdmin(s.handleDeleteUser))

	// Audit Trail
	s.mux.HandleFunc("GET /api/audit", s.requireAdmin(s.handleListAudit))

	// Settings & Backup
	s.mux.HandleFunc("GET /api/settings", s.requireAuth(s.handleGetSettings))
	s.mux.HandleFunc("PUT /api/settings", s.requireAdmin(s.handleUpdateSettings))
	s.mux.HandleFunc("GET /api/backup/status", s.requireAuth(s.handleBackupStatus))
	s.mux.HandleFunc("POST /api/backup/run", s.requireAdmin(s.handleBackupRun))
	s.mux.HandleFunc("GET /api/backup/download/{name}", s.requireAdmin(s.handleBackupDownload))
	s.mux.HandleFunc("POST /api/backup/restore", s.requireAdmin(s.handleBackupRestore))

	// Static UI
	fileServer := http.FileServer(http.FS(s.staticFS))
	s.mux.Handle("/", fileServer)
}

func (s *Server) currentSession(r *http.Request) (*auth.Session, bool) {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		return s.authMgr.GetSession(c.Value)
	}
	return nil, false
}

func (s *Server) requireAuth(next func(http.ResponseWriter, *http.Request, *auth.Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := s.currentSession(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Silakan login terlebih dahulu."})
			return
		}
		if sess.MustChangePassword && !isPasswordChangeAllowed(r) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "Anda wajib mengganti password bawaan terlebih dahulu.",
				"code":  "PASSWORD_CHANGE_REQUIRED",
			})
			return
		}
		next(w, r, sess)
	}
}

// isPasswordChangeAllowed lists the only endpoints a user with the
// must_change_password flag may call.
func isPasswordChangeAllowed(r *http.Request) bool {
	if r.Method == "GET" && r.URL.Path == "/api/me" {
		return true
	}
	if r.Method == "POST" && (r.URL.Path == "/api/me/password" || r.URL.Path == "/api/logout") {
		return true
	}
	return false
}

func (s *Server) requireAdmin(next func(http.ResponseWriter, *http.Request, *auth.Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := s.currentSession(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Silakan login terlebih dahulu."})
			return
		}
		if sess.Role != "ADMIN" {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "Akses khusus Administrator."})
			return
		}
		next(w, r, sess)
	}
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	return dec.Decode(dst)
}

// --- AUTH ---

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Format permintaan tidak valid."})
		return
	}
	username := strings.TrimSpace(req.Username)
	var id int64
	var hash, fullName, role string
	var active, mustChange int
	err := s.store.DB().QueryRow(
		`SELECT id, password_hash, full_name, role, is_active, must_change_password FROM users WHERE username = ?`, username,
	).Scan(&id, &hash, &fullName, &role, &active, &mustChange)
	if err != nil || active == 0 || !auth.CheckPassword(hash, req.Password) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Username atau password salah."})
		return
	}

	sess, err := s.authMgr.CreateSession(id, username, fullName, role, mustChange == 1)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Gagal membuat sesi login."})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sess.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  sess.ExpiresAt,
	})
	s.store.WriteAudit(id, username, "LOGIN", "USER", id, nil, nil, "Login ke aplikasi")
	writeJSON(w, http.StatusOK, map[string]any{"user": sess})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		if sess, ok := s.authMgr.GetSession(c.Value); ok {
			s.store.WriteAudit(sess.UserID, sess.Username, "LOGOUT", "USER", sess.UserID, nil, nil, "Logout dari aplikasi")
		}
		s.authMgr.DeleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	writeJSON(w, http.StatusOK, map[string]any{
		"user":         sess,
		"company_name": s.store.GetSetting("company_name", "PT Contoh Operasional Logistik"),
		"gate_name":    s.store.GetSetting("gate_name", "Pos Gerbang Utama"),
	})
}

// --- CHANGE OWN PASSWORD ---

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Format data tidak valid."})
		return
	}
	newPassword := req.NewPassword
	if len(newPassword) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Password baru minimal 8 karakter."})
		return
	}
	if newPassword == req.CurrentPassword {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Password baru tidak boleh sama dengan password saat ini."})
		return
	}

	var hash string
	if err := s.store.DB().QueryRow(`SELECT password_hash FROM users WHERE id = ?`, sess.UserID).Scan(&hash); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Akun tidak ditemukan."})
		return
	}
	if !auth.CheckPassword(hash, req.CurrentPassword) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Password saat ini salah."})
		return
	}
	for _, d := range []string{"admin123", "operator123"} {
		if newPassword == d {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Password baru tidak boleh memakai password bawaan."})
			return
		}
	}

	newHash, err := auth.HashPassword(newPassword)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if _, err := s.store.DB().Exec(`UPDATE users SET password_hash = ?, must_change_password = 0 WHERE id = ?`, newHash, sess.UserID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if c, err := r.Cookie(sessionCookieName); err == nil {
		s.authMgr.SetMustChangePassword(c.Value, false)
	}
	sess.MustChangePassword = false
	s.store.WriteAudit(sess.UserID, sess.Username, "CHANGE_PASSWORD", "USER", sess.UserID, nil, nil, "Mengganti password sendiri")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- DASHBOARD ---

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	_, _ = s.store.ExpireOldBlocks()
	today := time.Now().Format("2006-01-02")
	overstayHours, _ := strconv.Atoi(s.store.GetSetting("overstay_hours", "6"))
	if overstayHours <= 0 {
		overstayHours = 6
	}

	var enteredToday, completedToday, deniedToday, overrideToday, insideNow, activeBlocklist int
	_ = s.store.DB().QueryRow(`SELECT COUNT(*) FROM access_logs WHERE date(check_in_at) = ? AND status IN ('INSIDE', 'COMPLETED', 'OVERRIDE_ADMIN')`, today).Scan(&enteredToday)
	_ = s.store.DB().QueryRow(`SELECT COUNT(*) FROM access_logs WHERE date(check_out_at) = ? AND status = 'COMPLETED'`, today).Scan(&completedToday)
	_ = s.store.DB().QueryRow(`SELECT COUNT(*) FROM access_logs WHERE date(check_in_at) = ? AND status = 'DENIED_BLOCKED'`, today).Scan(&deniedToday)
	_ = s.store.DB().QueryRow(`SELECT COUNT(*) FROM access_logs WHERE date(check_in_at) = ? AND status = 'OVERRIDE_ADMIN'`, today).Scan(&overrideToday)
	_ = s.store.DB().QueryRow(`SELECT COUNT(*) FROM access_logs WHERE status IN ('INSIDE', 'OVERRIDE_ADMIN') AND check_out_at IS NULL`).Scan(&insideNow)
	_ = s.store.DB().QueryRow(`SELECT COUNT(*) FROM blocklist WHERE status = 'ACTIVE'`).Scan(&activeBlocklist)

	recent, _ := s.queryLogs("", "", "", "", 10)
	insideList, _ := s.queryLogs("ACTIVE_INSIDE", "", "", "", 50)

	overstay := make([]LogEntry, 0)
	cutoff := time.Now().Add(-time.Duration(overstayHours) * time.Hour)
	for _, item := range insideList {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", item.CheckInAt, time.Local); err == nil {
			if t.Before(cutoff) {
				overstay = append(overstay, item)
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"stats": map[string]int{
			"entered_today":    enteredToday,
			"completed_today":  completedToday,
			"inside_now":       insideNow,
			"denied_today":     deniedToday,
			"override_today":   overrideToday,
			"active_blocklist": activeBlocklist,
			"overstay_count":   len(overstay),
		},
		"overstay_hours": overstayHours,
		"overstay_list":  overstay,
		"recent_logs":    recent,
		"backup": map[string]any{
			"enabled":          s.backupMgr.Enabled(),
			"interval_minutes": s.backupMgr.IntervalMinutes(),
			"last_backup_at":   s.store.GetSetting("last_backup_at", ""),
			"last_backup_file": s.store.GetSetting("last_backup_file", ""),
		},
	})
}

// --- BLOCKLIST ---

type BlocklistEntry struct {
	ID              int64   `json:"id"`
	FullName        string  `json:"full_name"`
	IDType          string  `json:"id_type"`
	IDNumber        string  `json:"id_number"`
	PlateNumber     string  `json:"plate_number"`
	TransporterName string  `json:"transporter_name"`
	Category        string  `json:"category"`
	Reason          string  `json:"reason"`
	Severity        string  `json:"severity"`
	BlockType       string  `json:"block_type"`
	StartDate       string  `json:"start_date"`
	EndDate         string  `json:"end_date"`
	Status          string  `json:"status"`
	EvidenceNote    string  `json:"evidence_note"`
	CreatedByName   string  `json:"created_by_name"`
	LiftedByName    string  `json:"lifted_by_name"`
	LiftedAt        *string `json:"lifted_at"`
	LiftedReason    string  `json:"lifted_reason"`
	CreatedAt       string  `json:"created_at"`
	MatchType       string  `json:"match_type,omitempty"`
}

func (s *Server) findBlockMatches(fullName, idNumber, plateNumber string) ([]BlocklistEntry, error) {
	_, _ = s.store.ExpireOldBlocks()
	normID := db.NormalizeID(idNumber)
	normPlate := db.NormalizePlate(plateNumber)
	normName := strings.ToLower(strings.TrimSpace(fullName))

	if normID == "" && normPlate == "" && len(normName) < 3 {
		return []BlocklistEntry{}, nil
	}

	rows, err := s.store.DB().Query(`
		SELECT b.id, b.full_name, b.id_type, b.id_number, b.plate_number, b.transporter_name,
		       b.category, b.reason, b.severity, b.block_type, b.start_date, b.end_date,
		       b.status, b.evidence_note, COALESCE(u1.full_name, ''), COALESCE(u2.full_name, ''),
		       b.lifted_at, b.lifted_reason, b.created_at
		FROM blocklist b
		LEFT JOIN users u1 ON u1.id = b.created_by
		LEFT JOIN users u2 ON u2.id = b.lifted_by
		WHERE b.status = 'ACTIVE'
		ORDER BY CASE b.severity WHEN 'CRITICAL' THEN 1 WHEN 'HIGH' THEN 2 WHEN 'MEDIUM' THEN 3 ELSE 4 END, b.id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	matches := make([]BlocklistEntry, 0)
	for rows.Next() {
		var e BlocklistEntry
		var liftedAt sql.NullString
		if err := rows.Scan(
			&e.ID, &e.FullName, &e.IDType, &e.IDNumber, &e.PlateNumber, &e.TransporterName,
			&e.Category, &e.Reason, &e.Severity, &e.BlockType, &e.StartDate, &e.EndDate,
			&e.Status, &e.EvidenceNote, &e.CreatedByName, &e.LiftedByName,
			&liftedAt, &e.LiftedReason, &e.CreatedAt,
		); err != nil {
			return nil, err
		}
		if liftedAt.Valid {
			e.LiftedAt = &liftedAt.String
		}

		var reasons []string
		eID := db.NormalizeID(e.IDNumber)
		ePlate := db.NormalizePlate(e.PlateNumber)
		eName := strings.ToLower(strings.TrimSpace(e.FullName))

		if normID != "" && eID != "" && normID == eID {
			reasons = append(reasons, "EXACT_ID")
		}
		if normPlate != "" && ePlate != "" && normPlate == ePlate {
			reasons = append(reasons, "EXACT_PLATE")
		}
		if len(reasons) == 0 && len(normName) >= 3 && eName != "" {
			if strings.Contains(eName, normName) || strings.Contains(normName, eName) {
				reasons = append(reasons, "NAME_SIMILAR")
			}
		}

		if len(reasons) > 0 {
			e.MatchType = strings.Join(reasons, "+")
			matches = append(matches, e)
		}
	}
	return matches, rows.Err()
}

func (s *Server) handleBlocklistCheck(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		FullName    string `json:"full_name"`
		IDNumber    string `json:"id_number"`
		PlateNumber string `json:"plate_number"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Input tidak valid."})
		return
	}
	matches, err := s.findBlockMatches(req.FullName, req.IDNumber, req.PlateNumber)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	hasExact := false
	for _, m := range matches {
		if strings.Contains(m.MatchType, "EXACT_") {
			hasExact = true
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"blocked":   len(matches) > 0,
		"has_exact": hasExact,
		"matches":   matches,
	})
}

func (s *Server) handleListBlocklist(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	_, _ = s.store.ExpireOldBlocks()
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	severity := strings.TrimSpace(r.URL.Query().Get("severity"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))

	query := `
		SELECT b.id, b.full_name, b.id_type, b.id_number, b.plate_number, b.transporter_name,
		       b.category, b.reason, b.severity, b.block_type, b.start_date, b.end_date,
		       b.status, b.evidence_note, COALESCE(u1.full_name, ''), COALESCE(u2.full_name, ''),
		       b.lifted_at, b.lifted_reason, b.created_at
		FROM blocklist b
		LEFT JOIN users u1 ON u1.id = b.created_by
		LEFT JOIN users u2 ON u2.id = b.lifted_by
		WHERE 1=1
	`
	args := []any{}
	if status != "" && status != "ALL" {
		query += " AND b.status = ?"
		args = append(args, status)
	}
	if severity != "" && severity != "ALL" {
		query += " AND b.severity = ?"
		args = append(args, severity)
	}
	if q != "" {
		like := "%" + q + "%"
		query += " AND (b.full_name LIKE ? OR b.id_number LIKE ? OR b.plate_number LIKE ? OR b.transporter_name LIKE ? OR b.reason LIKE ?)"
		args = append(args, like, like, like, like, like)
	}
	query += " ORDER BY CASE b.status WHEN 'ACTIVE' THEN 1 WHEN 'EXPIRED' THEN 2 ELSE 3 END, b.id DESC"

	rows, err := s.store.DB().Query(query, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer rows.Close()

	list := make([]BlocklistEntry, 0)
	for rows.Next() {
		var e BlocklistEntry
		var liftedAt sql.NullString
		if err := rows.Scan(
			&e.ID, &e.FullName, &e.IDType, &e.IDNumber, &e.PlateNumber, &e.TransporterName,
			&e.Category, &e.Reason, &e.Severity, &e.BlockType, &e.StartDate, &e.EndDate,
			&e.Status, &e.EvidenceNote, &e.CreatedByName, &e.LiftedByName,
			&liftedAt, &e.LiftedReason, &e.CreatedAt,
		); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if liftedAt.Valid {
			e.LiftedAt = &liftedAt.String
		}
		list = append(list, e)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

// blocklistActiveKeys loads normalized ID, plate, and name duplicate keys from active
// entries. Rows with id equal to excludeID are skipped when excludeID > 0.
func (s *Server) blocklistActiveKeys(excludeID int64) (seenIDs, seenPlates, seenNames map[string]bool) {
	seenIDs = make(map[string]bool)
	seenPlates = make(map[string]bool)
	seenNames = make(map[string]bool)
	query := `SELECT full_name, id_number, plate_number, category FROM blocklist WHERE status = 'ACTIVE'`
	args := []any{}
	if excludeID > 0 {
		query += ` AND id != ?`
		args = append(args, excludeID)
	}
	existing, err := s.store.DB().Query(query, args...)
	if err != nil {
		return
	}
	defer existing.Close()
	for existing.Next() {
		var fn, idNum, plate, cat string
		if existing.Scan(&fn, &idNum, &plate, &cat) != nil {
			continue
		}
		if v := db.NormalizeID(idNum); v != "" {
			seenIDs[v] = true
		}
		if v := db.NormalizePlate(plate); v != "" {
			seenPlates[v] = true
		}
		if db.NormalizeID(idNum) == "" && db.NormalizePlate(plate) == "" {
			seenNames[blocklistNameKey(fn, cat)] = true
		}
	}
	return
}

func (s *Server) handleCreateBlocklist(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req BlocklistEntry
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Format data tidak valid."})
		return
	}
	req.FullName = strings.TrimSpace(req.FullName)
	req.IDNumber = db.NormalizeID(req.IDNumber)
	req.PlateNumber = db.NormalizePlate(req.PlateNumber)
	req.Category = strings.TrimSpace(req.Category)
	req.Reason = strings.TrimSpace(req.Reason)
	if req.IDType == "" {
		req.IDType = "KTP"
	}
	if req.Severity == "" {
		req.Severity = "HIGH"
	}
	if req.BlockType == "" {
		req.BlockType = "PERMANENT"
	}
	if req.StartDate == "" {
		req.StartDate = time.Now().Format("2006-01-02")
	}
	if req.FullName == "" || req.Category == "" || req.Reason == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Nama, kategori, dan alasan blokir wajib diisi."})
		return
	}
	if req.BlockType == "TEMPORARY" && req.EndDate == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Tanggal berakhir wajib diisi untuk blokir sementara."})
		return
	}

	// Mark expired temporary blocks first so they do not count as duplicates.
	_, _ = s.store.ExpireOldBlocks()
	seenIDs, seenPlates, seenNames := s.blocklistActiveKeys(0)
	if (req.IDNumber != "" && seenIDs[req.IDNumber]) ||
		(req.PlateNumber != "" && seenPlates[req.PlateNumber]) ||
		(req.IDNumber == "" && req.PlateNumber == "" && seenNames[blocklistNameKey(req.FullName, req.Category)]) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Data blocklist aktif dengan No. Identitas, No. Polisi, atau Nama dan kategori yang sama sudah terdaftar."})
		return
	}

	res, err := s.store.DB().Exec(`
		INSERT INTO blocklist (full_name, id_type, id_number, plate_number, transporter_name, category, reason, severity, block_type, start_date, end_date, status, evidence_note, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'ACTIVE', ?, ?)
	`, req.FullName, req.IDType, req.IDNumber, req.PlateNumber, strings.TrimSpace(req.TransporterName),
		req.Category, req.Reason, req.Severity, req.BlockType, req.StartDate, req.EndDate,
		strings.TrimSpace(req.EvidenceNote), sess.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	id, _ := res.LastInsertId()
	req.ID = id
	s.store.WriteAudit(sess.UserID, sess.Username, "CREATE_BLOCKLIST", "BLOCKLIST", id, nil, req, fmt.Sprintf("Menambah blocklist: %s (%s)", req.FullName, req.Reason))
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "ok": true})
}

func (s *Server) handleUpdateBlocklist(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	var req BlocklistEntry
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Format data tidak valid."})
		return
	}
	req.FullName = strings.TrimSpace(req.FullName)
	req.IDNumber = db.NormalizeID(req.IDNumber)
	req.PlateNumber = db.NormalizePlate(req.PlateNumber)
	if req.IDType == "" {
		req.IDType = "KTP"
	}
	if req.Severity == "" {
		req.Severity = "HIGH"
	}
	if req.BlockType == "" {
		req.BlockType = "PERMANENT"
	}
	if req.FullName == "" || strings.TrimSpace(req.Category) == "" || strings.TrimSpace(req.Reason) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Nama, kategori, dan alasan wajib diisi."})
		return
	}
	if req.BlockType == "TEMPORARY" && strings.TrimSpace(req.EndDate) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Tanggal berakhir wajib diisi untuk blokir sementara."})
		return
	}
	status := "ACTIVE"
	if req.BlockType == "TEMPORARY" && req.EndDate < time.Now().Format("2006-01-02") {
		status = "EXPIRED"
	}

	// Reject duplicates against other active entries, but skip the row being edited.
	_, _ = s.store.ExpireOldBlocks()
	seenIDs, seenPlates, seenNames := s.blocklistActiveKeys(id)
	if (req.IDNumber != "" && seenIDs[req.IDNumber]) ||
		(req.PlateNumber != "" && seenPlates[req.PlateNumber]) ||
		(req.IDNumber == "" && req.PlateNumber == "" && seenNames[blocklistNameKey(req.FullName, req.Category)]) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Data blocklist aktif dengan No. Identitas, No. Polisi, atau Nama dan kategori yang sama sudah terdaftar."})
		return
	}
	_, err = s.store.DB().Exec(`
		UPDATE blocklist
		SET full_name=?, id_type=?, id_number=?, plate_number=?, transporter_name=?,
		    category=?, reason=?, severity=?, block_type=?, start_date=?, end_date=?,
		    status=CASE WHEN status='LIFTED' THEN 'LIFTED' ELSE ? END,
		    evidence_note=?, updated_at=CURRENT_TIMESTAMP
		WHERE id=?
	`, req.FullName, req.IDType, req.IDNumber, req.PlateNumber, strings.TrimSpace(req.TransporterName),
		strings.TrimSpace(req.Category), strings.TrimSpace(req.Reason), req.Severity, req.BlockType,
		req.StartDate, req.EndDate, status, strings.TrimSpace(req.EvidenceNote), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "UPDATE_BLOCKLIST", "BLOCKLIST", id, nil, req, fmt.Sprintf("Mengubah data blocklist: %s", req.FullName))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLiftBlocklist(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Format tidak valid."})
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Alasan pencabutan blokir wajib diisi."})
		return
	}
	nowStr := time.Now().Format("2006-01-02 15:04:05")
	res, err := s.store.DB().Exec(`
		UPDATE blocklist
		SET status='LIFTED', lifted_by=?, lifted_at=?, lifted_reason=?, updated_at=CURRENT_TIMESTAMP
		WHERE id=?
	`, sess.UserID, nowStr, reason, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	aff, _ := res.RowsAffected()
	if aff == 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Data blocklist tidak ditemukan."})
		return
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "LIFT_BLOCKLIST", "BLOCKLIST", id, nil, map[string]string{"lifted_reason": reason}, "Mencabut blokir: "+reason)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleExportBlocklistCSV(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	rows, err := s.store.DB().Query(`
		SELECT id, full_name, id_type, id_number, plate_number, transporter_name, category, reason, severity, block_type, start_date, end_date, status, evidence_note, lifted_reason, created_at
		FROM blocklist ORDER BY id DESC
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer rows.Close()

	filename := fmt.Sprintf("blocklist-%s.csv", time.Now().Format("2006-01-02"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	// UTF-8 BOM untuk Excel Windows
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})

	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"ID", "Nama Lengkap", "Tipe ID", "No. Identitas", "No. Polisi", "Transportir", "Kategori", "Alasan", "Tingkat Risiko", "Jenis Blokir", "Mulai", "Berakhir", "Status", "Bukti/Catatan", "Alasan Cabut", "Dibuat"})
	for rows.Next() {
		var id int64
		var fn, it, in, pl, tn, cat, rsn, sev, bt, sd, ed, st, ev, lr, ca string
		if err := rows.Scan(&id, &fn, &it, &in, &pl, &tn, &cat, &rsn, &sev, &bt, &sd, &ed, &st, &ev, &lr, &ca); err != nil {
			continue
		}
		_ = cw.Write([]string{strconv.FormatInt(id, 10), fn, it, in, pl, tn, cat, rsn, sev, bt, sd, ed, st, ev, lr, ca})
	}
	cw.Flush()
}

func readUploadedCSV(r *http.Request) ([][]string, error) {
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		return nil, fmt.Errorf("gagal membaca file upload CSV")
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		return nil, fmt.Errorf("file CSV wajib dipilih")
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, 10<<20))
	if err != nil {
		return nil, fmt.Errorf("gagal membaca isi file CSV")
	}
	// Strip UTF-8 BOM if present
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})

	// Detect delimiter (Excel Windows Indonesia often exports semicolon-delimited CSV)
	firstLine := raw
	if idx := bytes.IndexByte(raw, '\n'); idx >= 0 {
		firstLine = raw[:idx]
	}
	comma := ','
	if bytes.Count(firstLine, []byte(";")) > bytes.Count(firstLine, []byte(",")) {
		comma = ';'
	}

	cr := csv.NewReader(bytes.NewReader(raw))
	cr.Comma = comma
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("format CSV tidak valid: %v", err)
	}
	return rows, nil
}

func csvCell(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

// blocklistNameKey builds a fallback duplicate key for entries without ID or plate.
func blocklistNameKey(fullName, category string) string {
	return strings.ToLower(strings.TrimSpace(fullName)) + "|" + strings.ToLower(strings.TrimSpace(category))
}

func (s *Server) handleTemplateBlocklistCSV(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="template-import-blocklist.csv"`)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})

	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"Nama Lengkap", "Tipe ID", "No. Identitas", "No. Polisi", "Transportir",
		"Kategori", "Alasan", "Tingkat Risiko", "Jenis Blokir", "Mulai", "Berakhir", "Bukti/Catatan",
	})
	_ = cw.Write([]string{
		"Contoh Budi Santoso", "KTP", "3201010101900001", "B1234XYZ", "PT Contoh Transport",
		"Pelanggaran K3", "Tidak memakai APD saat bongkar muat", "HIGH", "TEMPORARY",
		time.Now().Format("2006-01-02"), time.Now().AddDate(0, 1, 0).Format("2006-01-02"), "BA-001/2026",
	})
	cw.Flush()
}

func (s *Server) handleImportBlocklistCSV(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	rows, err := readUploadedCSV(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if len(rows) <= 1 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "File CSV kosong atau hanya berisi header."})
		return
	}

	imported := 0
	skipped := 0
	duplicates := 0
	errs := make([]string, 0)
	today := time.Now().Format("2006-01-02")

	// Mark expired temporary blocks first so they do not count as duplicates.
	_, _ = s.store.ExpireOldBlocks()

	// Existing active entries become duplicate keys for this import.
	seenIDs, seenPlates, seenNames := s.blocklistActiveKeys(0)

	for i := 1; i < len(rows); i++ {
		row := rows[i]
		if len(row) == 0 || (len(row) == 1 && strings.TrimSpace(row[0]) == "") {
			continue
		}
		fullName := csvCell(row, 0)
		idType := csvCell(row, 1)
		idNumber := db.NormalizeID(csvCell(row, 2))
		plateNumber := db.NormalizePlate(csvCell(row, 3))
		transporterName := csvCell(row, 4)
		category := csvCell(row, 5)
		reason := csvCell(row, 6)
		severity := strings.ToUpper(csvCell(row, 7))
		blockType := strings.ToUpper(csvCell(row, 8))
		startDate := csvCell(row, 9)
		endDate := csvCell(row, 10)
		evidenceNote := csvCell(row, 11)

		if fullName == "" || category == "" || reason == "" {
			skipped++
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("Baris %d: Nama Lengkap, Kategori, dan Alasan wajib diisi.", i+1))
			}
			continue
		}
		if idType == "" {
			idType = "KTP"
		}
		switch severity {
		case "CRITICAL", "HIGH", "MEDIUM", "LOW":
		default:
			severity = "HIGH"
		}
		switch blockType {
		case "PERMANENT", "TEMPORARY":
		default:
			blockType = "PERMANENT"
		}
		if startDate == "" {
			startDate = today
		}
		if blockType == "PERMANENT" {
			endDate = ""
		} else if endDate == "" {
			skipped++
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("Baris %d: Tanggal Berakhir wajib diisi untuk blokir TEMPORARY.", i+1))
			}
			continue
		}

		nameKey := blocklistNameKey(fullName, category)
		isDuplicate := (idNumber != "" && seenIDs[idNumber]) ||
			(plateNumber != "" && seenPlates[plateNumber]) ||
			(idNumber == "" && plateNumber == "" && seenNames[nameKey])
		if isDuplicate {
			skipped++
			duplicates++
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("Baris %d: duplikat data blocklist aktif (No. Identitas/No. Polisi/Nama sudah terdaftar), dilewati.", i+1))
			}
			continue
		}

		status := "ACTIVE"
		if blockType == "TEMPORARY" && endDate < today {
			status = "EXPIRED"
		}

		_, err := s.store.DB().Exec(`
			INSERT INTO blocklist (full_name, id_type, id_number, plate_number, transporter_name, category, reason, severity, block_type, start_date, end_date, status, evidence_note, created_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, fullName, idType, idNumber, plateNumber, transporterName, category, reason, severity, blockType, startDate, endDate, status, evidenceNote, sess.UserID)
		if err != nil {
			skipped++
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("Baris %d: gagal menyimpan (%v).", i+1, err))
			}
			continue
		}
		if idNumber != "" {
			seenIDs[idNumber] = true
		}
		if plateNumber != "" {
			seenPlates[plateNumber] = true
		}
		if idNumber == "" && plateNumber == "" {
			seenNames[nameKey] = true
		}
		imported++
	}

	s.store.WriteAudit(sess.UserID, sess.Username, "IMPORT_BLOCKLIST", "BLOCKLIST", 0, nil,
		map[string]any{"imported": imported, "skipped": skipped, "duplicates": duplicates},
		fmt.Sprintf("Import CSV blocklist: %d berhasil, %d dilewati (%d duplikat)", imported, skipped, duplicates))

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"imported":   imported,
		"skipped":    skipped,
		"duplicates": duplicates,
		"errors":     errs,
	})
}

// --- ACCESS LOGS ---

type LogEntry struct {
	ID                 int64   `json:"id"`
	LogCode            string  `json:"log_code"`
	TransporterName    string  `json:"transporter_name"`
	DriverName         string  `json:"driver_name"`
	DriverIDNumber     string  `json:"driver_id_number"`
	HelperName         string  `json:"helper_name"`
	PlateNumber        string  `json:"plate_number"`
	DONumber           string  `json:"do_number"`
	CargoType          string  `json:"cargo_type"`
	Purpose            string  `json:"purpose"`
	GateName           string  `json:"gate_name"`
	CheckInAt          string  `json:"check_in_at"`
	CheckOutAt         *string `json:"check_out_at"`
	Status             string  `json:"status"`
	MatchedBlocklistID *int64  `json:"matched_blocklist_id"`
	OverrideByName     string  `json:"override_by_name"`
	OverrideReason     string  `json:"override_reason"`
	Notes              string  `json:"notes"`
	OperatorInName     string  `json:"operator_in_name"`
	OperatorOutName    string  `json:"operator_out_name"`
}

func (s *Server) queryLogs(status, fromDate, toDate, q string, limit int) ([]LogEntry, error) {
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	query := `
		SELECT l.id, l.log_code, l.transporter_name, l.driver_name, l.driver_id_number,
		       l.helper_name, l.plate_number, l.do_number, l.cargo_type, l.purpose, l.gate_name,
		       l.check_in_at, l.check_out_at, l.status, l.matched_blocklist_id,
		       COALESCE(uo.full_name, ''), l.override_reason, l.notes,
		       COALESCE(ui.full_name, ''), COALESCE(ux.full_name, '')
		FROM access_logs l
		LEFT JOIN users ui ON ui.id = l.operator_in_id
		LEFT JOIN users ux ON ux.id = l.operator_out_id
		LEFT JOIN users uo ON uo.id = l.override_by
		WHERE 1=1
	`
	args := []any{}
	switch status {
	case "", "ALL":
	case "ACTIVE_INSIDE":
		query += " AND l.status IN ('INSIDE', 'OVERRIDE_ADMIN') AND l.check_out_at IS NULL"
	default:
		query += " AND l.status = ?"
		args = append(args, status)
	}
	if fromDate != "" {
		query += " AND date(l.check_in_at) >= ?"
		args = append(args, fromDate)
	}
	if toDate != "" {
		query += " AND date(l.check_in_at) <= ?"
		args = append(args, toDate)
	}
	if q != "" {
		like := "%" + q + "%"
		query += " AND (l.log_code LIKE ? OR l.transporter_name LIKE ? OR l.driver_name LIKE ? OR l.driver_id_number LIKE ? OR l.plate_number LIKE ? OR l.do_number LIKE ?)"
		args = append(args, like, like, like, like, like, like)
	}
	query += " ORDER BY l.check_in_at DESC, l.id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.store.DB().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]LogEntry, 0)
	for rows.Next() {
		var e LogEntry
		var checkOut sql.NullString
		var matchedID sql.NullInt64
		if err := rows.Scan(
			&e.ID, &e.LogCode, &e.TransporterName, &e.DriverName, &e.DriverIDNumber,
			&e.HelperName, &e.PlateNumber, &e.DONumber, &e.CargoType, &e.Purpose, &e.GateName,
			&e.CheckInAt, &checkOut, &e.Status, &matchedID,
			&e.OverrideByName, &e.OverrideReason, &e.Notes,
			&e.OperatorInName, &e.OperatorOutName,
		); err != nil {
			return nil, err
		}
		if checkOut.Valid {
			e.CheckOutAt = &checkOut.String
		}
		if matchedID.Valid {
			v := matchedID.Int64
			e.MatchedBlocklistID = &v
		}
		list = append(list, e)
	}
	return list, rows.Err()
}

func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	fromDate := strings.TrimSpace(r.URL.Query().Get("from"))
	toDate := strings.TrimSpace(r.URL.Query().Get("to"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.queryLogs(status, fromDate, toDate, q, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) handleCheckIn(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		TransporterName    string `json:"transporter_name"`
		DriverName         string `json:"driver_name"`
		DriverIDType       string `json:"driver_id_type"`
		DriverIDNumber     string `json:"driver_id_number"`
		DriverPhone        string `json:"driver_phone"`
		HelperName         string `json:"helper_name"`
		PlateNumber        string `json:"plate_number"`
		VehicleType        string `json:"vehicle_type"`
		DONumber           string `json:"do_number"`
		CargoType          string `json:"cargo_type"`
		Purpose            string `json:"purpose"`
		GateName           string `json:"gate_name"`
		Notes              string `json:"notes"`
		Action             string `json:"action"` // ALLOW, DENY, OVERRIDE
		MatchedBlocklistID int64  `json:"matched_blocklist_id"`
		OverrideUsername   string `json:"override_username"`
		OverridePassword   string `json:"override_password"`
		OverrideReason     string `json:"override_reason"`
		ConfirmDuplicate   bool   `json:"confirm_duplicate"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Format data tidak valid."})
		return
	}

	req.TransporterName = strings.TrimSpace(req.TransporterName)
	req.DriverName = strings.TrimSpace(req.DriverName)
	req.DriverIDNumber = db.NormalizeID(req.DriverIDNumber)
	req.PlateNumber = db.NormalizePlate(req.PlateNumber)
	if req.DriverIDType == "" {
		req.DriverIDType = "KTP"
	}
	if req.GateName == "" {
		req.GateName = s.store.GetSetting("gate_name", "Pos Gerbang Utama")
	}
	action := strings.ToUpper(strings.TrimSpace(req.Action))
	if action == "" {
		action = "ALLOW"
	}

	if req.TransporterName == "" || req.DriverName == "" || req.DriverIDNumber == "" || req.PlateNumber == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Transportir, nama supir, No. KTP/SIM, dan No. Polisi wajib diisi."})
		return
	}

	matches, err := s.findBlockMatches(req.DriverName, req.DriverIDNumber, req.PlateNumber)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	status := "INSIDE"
	var matchedID any = nil
	var overrideBy any = nil
	overrideReason := ""

	switch action {
	case "ALLOW":
		for _, m := range matches {
			if strings.Contains(m.MatchType, "EXACT_") {
				writeJSON(w, http.StatusConflict, map[string]any{
					"error":   "Terdeteksi pada daftar BLOCKLIST aktif! Pilih Tolak Masuk atau Override Admin.",
					"blocked": true,
					"matches": matches,
				})
				return
			}
		}
	case "DENY":
		status = "DENIED_BLOCKED"
		if req.MatchedBlocklistID > 0 {
			matchedID = req.MatchedBlocklistID
		} else if len(matches) > 0 {
			matchedID = matches[0].ID
		}
	case "OVERRIDE":
		overrideReason = strings.TrimSpace(req.OverrideReason)
		if overrideReason == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Alasan Override Admin wajib diisi."})
			return
		}
		adminUser := strings.TrimSpace(req.OverrideUsername)
		if adminUser == "" {
			adminUser = sess.Username
		}
		var adminID int64
		var adminHash, adminRole string
		var adminActive int
		err := s.store.DB().QueryRow(
			`SELECT id, password_hash, role, is_active FROM users WHERE username = ?`, adminUser,
		).Scan(&adminID, &adminHash, &adminRole, &adminActive)
		if err != nil || adminActive == 0 || adminRole != "ADMIN" || !auth.CheckPassword(adminHash, req.OverridePassword) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "Otorisasi Admin gagal. Periksa username & password Admin."})
			return
		}
		status = "OVERRIDE_ADMIN"
		overrideBy = adminID
		if req.MatchedBlocklistID > 0 {
			matchedID = req.MatchedBlocklistID
		} else if len(matches) > 0 {
			matchedID = matches[0].ID
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Aksi tidak dikenal."})
		return
	}

	// Prevent duplicate Check-In when the NIK or plate is still INSIDE.
	// The operator must confirm the warning (confirm_duplicate=true) to continue.
	duplicateConfirmed := false
	if action != "DENY" {
		duplicates, err := s.findActiveDuplicates(req.DriverIDNumber, req.PlateNumber)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if len(duplicates) > 0 {
			if !req.ConfirmDuplicate {
				writeJSON(w, http.StatusConflict, map[string]any{
					"error":      "NIK atau No. Polisi ini masih berstatus DI DALAM (belum Check-Out). Periksa kembali sebelum melanjutkan Check-In.",
					"duplicate":  true,
					"duplicates": duplicates,
				})
				return
			}
			duplicateConfirmed = true
		}
	}

	now := time.Now()
	nowStr := now.Format("2006-01-02 15:04:05")
	logCode := fmt.Sprintf("LOG-%s-%03d", now.Format("20060102-150405"), now.Nanosecond()%1000)

	tx, err := s.store.DB().Begin()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer func() { _ = tx.Rollback() }()

	// Link transporter if exists
	var transporterID sql.NullInt64
	_ = tx.QueryRow(`SELECT id FROM transporters WHERE LOWER(name) = LOWER(?) LIMIT 1`, req.TransporterName).Scan(&transporterID)
	var tIDVal any = nil
	if transporterID.Valid {
		tIDVal = transporterID.Int64
	}

	// Upsert driver
	var driverIDVal any = nil
	_, _ = tx.Exec(`
		INSERT INTO drivers (id_type, id_number, full_name, phone, transporter_id)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id_number) DO UPDATE SET full_name=excluded.full_name, phone=CASE WHEN excluded.phone!='' THEN excluded.phone ELSE drivers.phone END
	`, req.DriverIDType, req.DriverIDNumber, req.DriverName, strings.TrimSpace(req.DriverPhone), tIDVal)
	var dID int64
	if err := tx.QueryRow(`SELECT id FROM drivers WHERE id_number = ?`, req.DriverIDNumber).Scan(&dID); err == nil {
		driverIDVal = dID
	}

	// Upsert vehicle
	vType := strings.TrimSpace(req.VehicleType)
	if vType == "" {
		vType = "Truk"
	}
	_, _ = tx.Exec(`
		INSERT INTO vehicles (plate_number, vehicle_type, transporter_id)
		VALUES (?, ?, ?)
		ON CONFLICT(plate_number) DO NOTHING
	`, req.PlateNumber, vType, tIDVal)

	res, err := tx.Exec(`
		INSERT INTO access_logs (
			log_code, transporter_id, transporter_name, driver_id, driver_name, driver_id_number,
			helper_name, plate_number, do_number, cargo_type, purpose, gate_name,
			check_in_at, status, matched_blocklist_id, override_by, override_reason, notes, operator_in_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, logCode, tIDVal, req.TransporterName, driverIDVal, req.DriverName, req.DriverIDNumber,
		strings.TrimSpace(req.HelperName), req.PlateNumber, strings.TrimSpace(req.DONumber),
		strings.TrimSpace(req.CargoType), strings.TrimSpace(req.Purpose), req.GateName,
		nowStr, status, matchedID, overrideBy, overrideReason, strings.TrimSpace(req.Notes), sess.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	logID, _ := res.LastInsertId()

	if err := tx.Commit(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	if status == "DENIED_BLOCKED" {
		s.store.WriteAudit(sess.UserID, sess.Username, "CHECKIN_DENIED_BLOCKED", "ACCESS_LOG", logID, nil, map[string]any{"driver": req.DriverName, "plate": req.PlateNumber, "id_number": req.DriverIDNumber}, "Percobaan masuk ditolak karena blocklist aktif")
	} else if status == "OVERRIDE_ADMIN" {
		s.store.WriteAudit(sess.UserID, sess.Username, "CHECKIN_OVERRIDE_ADMIN", "ACCESS_LOG", logID, nil, map[string]any{"driver": req.DriverName, "plate": req.PlateNumber, "override_reason": overrideReason}, "Override Admin: "+overrideReason)
	}
	if duplicateConfirmed {
		s.store.WriteAudit(sess.UserID, sess.Username, "CHECKIN_DUPLICATE_CONFIRMED", "ACCESS_LOG", logID, nil, map[string]any{"driver": req.DriverName, "plate": req.PlateNumber, "id_number": req.DriverIDNumber}, "Check-In dilanjutkan meski NIK/No. Polisi masih berstatus DI DALAM")
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":       true,
		"id":       logID,
		"log_code": logCode,
		"status":   status,
	})
}

func (s *Server) findActiveDuplicates(driverIDNumber, plateNumber string) ([]map[string]any, error) {
	rows, err := s.store.DB().Query(`
		SELECT id, log_code, transporter_name, driver_name, driver_id_number, plate_number, check_in_at, status
		FROM access_logs
		WHERE status IN ('INSIDE', 'OVERRIDE_ADMIN') AND check_out_at IS NULL
		  AND (driver_id_number = ? OR plate_number = ?)
		ORDER BY check_in_at DESC
	`, driverIDNumber, plateNumber)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id int64
		var logCode, transporter, driver, idNum, plate, checkInAt, status string
		if err := rows.Scan(&id, &logCode, &transporter, &driver, &idNum, &plate, &checkInAt, &status); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{
			"id": id, "log_code": logCode, "transporter_name": transporter, "driver_name": driver,
			"driver_id_number": idNum, "plate_number": plate, "check_in_at": checkInAt, "status": status,
		})
	}
	return items, rows.Err()
}

func (s *Server) handleCheckOut(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	var req struct {
		Notes string `json:"notes"`
		// Keterangan is an alias for notes used by the check-out form.
		Keterangan string `json:"keterangan"`
	}
	if err := decodeJSON(r, &req); err != nil && err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Format data tidak valid."})
		return
	}
	nowStr := time.Now().Format("2006-01-02 15:04:05")
	notes := strings.TrimSpace(req.Notes)
	if notes == "" {
		notes = strings.TrimSpace(req.Keterangan)
	}
	if notes == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Keterangan check-out wajib diisi."})
		return
	}

	res, err := s.store.DB().Exec(`
		UPDATE access_logs
		SET check_out_at = ?,
		    status = 'COMPLETED',
		    operator_out_id = ?,
		    notes = CASE WHEN notes != '' THEN notes || ' | Keluar: ' || ? ELSE 'Keluar: ' || ? END
		WHERE id = ? AND status IN ('INSIDE', 'OVERRIDE_ADMIN') AND check_out_at IS NULL
	`, nowStr, sess.UserID, notes, notes, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	aff, _ := res.RowsAffected()
	if aff == 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Data log aktif tidak ditemukan atau sudah check-out."})
		return
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "CHECKOUT", "ACCESS_LOG", id, nil, map[string]string{"keterangan": notes}, "Check-out: "+notes)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "check_out_at": nowStr})
}

func (s *Server) handleUpdateLogNotes(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	var req struct {
		Notes string `json:"notes"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Format data tidak valid."})
		return
	}
	notes := strings.TrimSpace(req.Notes)

	var oldNotes, logCode string
	err = s.store.DB().QueryRow(`SELECT notes, log_code FROM access_logs WHERE id = ?`, id).Scan(&oldNotes, &logCode)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Data log tidak ditemukan."})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	if _, err := s.store.DB().Exec(`UPDATE access_logs SET notes = ? WHERE id = ?`, notes, id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "UPDATE_LOG_NOTES", "ACCESS_LOG", id,
		map[string]string{"notes": oldNotes}, map[string]string{"notes": notes},
		fmt.Sprintf("Ubah catatan log %s", logCode))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "notes": notes})
}

func (s *Server) handleExportLogsCSV(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	fromDate := strings.TrimSpace(r.URL.Query().Get("from"))
	toDate := strings.TrimSpace(r.URL.Query().Get("to"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	list, err := s.queryLogs(status, fromDate, toDate, q, 2000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	filename := fmt.Sprintf("log-transportir-%s.csv", time.Now().Format("2006-01-02"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})

	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Kode Log", "Status", "Waktu Masuk", "Waktu Keluar", "Transportir", "No. Polisi", "Nama Supir", "NIK/No. ID", "Kenek", "No. DO/Surat Jalan", "Jenis Muatan", "Keperluan", "Gate", "Petugas Masuk", "Petugas Keluar", "Override Admin", "Alasan Override", "Catatan"})
	for _, e := range list {
		outStr := ""
		if e.CheckOutAt != nil {
			outStr = *e.CheckOutAt
		}
		_ = cw.Write([]string{e.LogCode, e.Status, e.CheckInAt, outStr, e.TransporterName, e.PlateNumber, e.DriverName, e.DriverIDNumber, e.HelperName, e.DONumber, e.CargoType, e.Purpose, e.GateName, e.OperatorInName, e.OperatorOutName, e.OverrideByName, e.OverrideReason, e.Notes})
	}
	cw.Flush()
}

// --- MASTER DATA ---

type Transporter struct {
	ID            int64  `json:"id"`
	Code          string `json:"code"`
	Name          string `json:"name"`
	ContactPerson string `json:"contact_person"`
	Phone         string `json:"phone"`
	Address       string `json:"address"`
	IsActive      bool   `json:"is_active"`
}

func (s *Server) handleListTransporters(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	rows, err := s.store.DB().Query(`SELECT id, COALESCE(code,''), name, contact_person, phone, address, is_active FROM transporters ORDER BY name ASC`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer rows.Close()
	list := make([]Transporter, 0)
	for rows.Next() {
		var t Transporter
		var active int
		if err := rows.Scan(&t.ID, &t.Code, &t.Name, &t.ContactPerson, &t.Phone, &t.Address, &active); err != nil {
			continue
		}
		t.IsActive = active == 1
		list = append(list, t)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) handleTemplateTransportersCSV(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="template-import-transportir.csv"`)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})

	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Kode", "Nama Perusahaan", "Contact Person", "No. Telepon", "Alamat"})
	_ = cw.Write([]string{"TRP-101", "PT Contoh Armada Nusantara", "Bapak Andi", "081234567890", "Jl. Industri Raya No. 12, Bekasi"})
	cw.Flush()
}

func (s *Server) handleImportTransportersCSV(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	rows, err := readUploadedCSV(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if len(rows) <= 1 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "File CSV kosong atau hanya berisi header."})
		return
	}

	imported := 0
	skipped := 0
	errs := make([]string, 0)

	for i := 1; i < len(rows); i++ {
		row := rows[i]
		if len(row) == 0 || (len(row) == 1 && strings.TrimSpace(row[0]) == "") {
			continue
		}
		code := strings.ToUpper(csvCell(row, 0))
		name := csvCell(row, 1)
		contact := csvCell(row, 2)
		phone := csvCell(row, 3)
		address := csvCell(row, 4)

		if name == "" {
			skipped++
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("Baris %d: Nama Perusahaan wajib diisi.", i+1))
			}
			continue
		}
		if code == "" {
			code = fmt.Sprintf("TRP-%03d-%d", time.Now().Unix()%1000, i)
		}

		res, err := s.store.DB().Exec(`
			INSERT INTO transporters (code, name, contact_person, phone, address, is_active)
			VALUES (?, ?, ?, ?, ?, 1)
			ON CONFLICT(code) DO NOTHING
		`, code, name, contact, phone, address)
		if err != nil {
			skipped++
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("Baris %d: gagal menyimpan (%v).", i+1, err))
			}
			continue
		}
		aff, _ := res.RowsAffected()
		if aff == 0 {
			skipped++
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("Baris %d: kode %s sudah ada (dilewati).", i+1, code))
			}
			continue
		}
		imported++
	}

	s.store.WriteAudit(sess.UserID, sess.Username, "IMPORT_TRANSPORTERS", "TRANSPORTER", 0, nil,
		map[string]any{"imported": imported, "skipped": skipped},
		fmt.Sprintf("Import CSV transportir: %d berhasil, %d dilewati", imported, skipped))

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"imported": imported,
		"skipped":  skipped,
		"errors":   errs,
	})
}

func (s *Server) handleCreateTransporter(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var t Transporter
	if err := decodeJSON(r, &t); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Data tidak valid."})
		return
	}
	t.Name = strings.TrimSpace(t.Name)
	t.Code = strings.ToUpper(strings.TrimSpace(t.Code))
	if t.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Nama transportir wajib diisi."})
		return
	}
	if t.Code == "" {
		t.Code = fmt.Sprintf("TRP-%03d", time.Now().Unix()%1000)
	}
	res, err := s.store.DB().Exec(
		`INSERT INTO transporters (code, name, contact_person, phone, address, is_active) VALUES (?, ?, ?, ?, ?, 1)`,
		t.Code, t.Name, strings.TrimSpace(t.ContactPerson), strings.TrimSpace(t.Phone), strings.TrimSpace(t.Address),
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Kode transportir mungkin sudah digunakan."})
		return
	}
	id, _ := res.LastInsertId()
	s.store.WriteAudit(sess.UserID, sess.Username, "CREATE_TRANSPORTER", "TRANSPORTER", id, nil, t, "Tambah transportir: "+t.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleUpdateTransporter(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	var t Transporter
	if err := decodeJSON(r, &t); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Data tidak valid."})
		return
	}
	t.Name = strings.TrimSpace(t.Name)
	t.Code = strings.ToUpper(strings.TrimSpace(t.Code))
	t.ContactPerson = strings.TrimSpace(t.ContactPerson)
	t.Phone = strings.TrimSpace(t.Phone)
	t.Address = strings.TrimSpace(t.Address)
	if t.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Nama transportir wajib diisi."})
		return
	}
	var old Transporter
	var oldActive int
	err = s.store.DB().QueryRow(`SELECT id, COALESCE(code,''), name, contact_person, phone, address, is_active FROM transporters WHERE id = ?`, id).
		Scan(&old.ID, &old.Code, &old.Name, &old.ContactPerson, &old.Phone, &old.Address, &oldActive)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Data transportir tidak ditemukan."})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	old.IsActive = oldActive == 1
	if t.Code == "" {
		t.Code = old.Code
	}
	active := 0
	if t.IsActive {
		active = 1
	}
	_, err = s.store.DB().Exec(
		`UPDATE transporters SET code=?, name=?, contact_person=?, phone=?, address=?, is_active=? WHERE id=?`,
		t.Code, t.Name, t.ContactPerson, t.Phone, t.Address, active, id,
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Kode transportir mungkin sudah digunakan."})
		return
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "UPDATE_TRANSPORTER", "TRANSPORTER", id, old, t, "Edit data transportir: "+t.Name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteTransporter(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	_, err = s.store.DB().Exec(`DELETE FROM transporters WHERE id=?`, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "DELETE_TRANSPORTER", "TRANSPORTER", id, nil, nil, "Hapus data transportir")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListDrivers(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	rows, err := s.store.DB().Query(`
		SELECT d.id, d.id_type, d.id_number, d.full_name, d.phone, COALESCE(t.name, ''), d.transporter_id
		FROM drivers d LEFT JOIN transporters t ON t.id = d.transporter_id
		ORDER BY d.full_name ASC LIMIT 500
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id int64
		var idType, idNum, name, phone, tName string
		var transporterID sql.NullInt64
		if err := rows.Scan(&id, &idType, &idNum, &name, &phone, &tName, &transporterID); err != nil {
			continue
		}
		items = append(items, map[string]any{
			"id": id, "id_type": idType, "id_number": idNum, "full_name": name, "phone": phone,
			"transporter_name": tName, "transporter_id": nullableInt(transporterID),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func nullableInt(v sql.NullInt64) any {
	if v.Valid {
		return v.Int64
	}
	return nil
}

func (s *Server) handleUpdateDriver(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	var req struct {
		IDType        string `json:"id_type"`
		IDNumber      string `json:"id_number"`
		FullName      string `json:"full_name"`
		Phone         string `json:"phone"`
		TransporterID int64  `json:"transporter_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Data tidak valid."})
		return
	}
	req.IDType = strings.TrimSpace(req.IDType)
	if req.IDType == "" {
		req.IDType = "KTP"
	}
	req.IDNumber = db.NormalizeID(req.IDNumber)
	req.FullName = strings.TrimSpace(req.FullName)
	req.Phone = strings.TrimSpace(req.Phone)
	if req.FullName == "" || req.IDNumber == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Nama supir dan No. KTP/SIM wajib diisi."})
		return
	}
	var oldIDType, oldIDNumber, oldName, oldPhone string
	var oldTransporter sql.NullInt64
	err = s.store.DB().QueryRow(`SELECT id_type, id_number, full_name, phone, transporter_id FROM drivers WHERE id = ?`, id).
		Scan(&oldIDType, &oldIDNumber, &oldName, &oldPhone, &oldTransporter)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Data supir tidak ditemukan."})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	var transporterID any = nil
	if req.TransporterID > 0 {
		transporterID = req.TransporterID
	}
	_, err = s.store.DB().Exec(
		`UPDATE drivers SET id_type=?, id_number=?, full_name=?, phone=?, transporter_id=? WHERE id=?`,
		req.IDType, req.IDNumber, req.FullName, req.Phone, transporterID, id,
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "NIK / No. Identitas sudah dipakai supir lain."})
		return
	}
	old := map[string]any{
		"id_type": oldIDType, "id_number": oldIDNumber, "full_name": oldName, "phone": oldPhone,
		"transporter_id": nullableInt(oldTransporter),
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "UPDATE_DRIVER", "DRIVER", id, old, map[string]any{
		"id_type": req.IDType, "id_number": req.IDNumber, "full_name": req.FullName, "phone": req.Phone,
		"transporter_id": transporterID,
	}, "Edit data supir: "+req.FullName)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListVehicles(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	rows, err := s.store.DB().Query(`
		SELECT v.id, v.plate_number, v.vehicle_type, COALESCE(t.name, ''), v.transporter_id
		FROM vehicles v LEFT JOIN transporters t ON t.id = v.transporter_id
		ORDER BY v.plate_number ASC LIMIT 500
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id int64
		var plate, vtype, tName string
		var transporterID sql.NullInt64
		if err := rows.Scan(&id, &plate, &vtype, &tName, &transporterID); err != nil {
			continue
		}
		items = append(items, map[string]any{
			"id": id, "plate_number": plate, "vehicle_type": vtype, "transporter_name": tName,
			"transporter_id": nullableInt(transporterID),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleUpdateVehicle(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	var req struct {
		PlateNumber   string `json:"plate_number"`
		VehicleType   string `json:"vehicle_type"`
		TransporterID int64  `json:"transporter_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Data tidak valid."})
		return
	}
	req.PlateNumber = db.NormalizePlate(req.PlateNumber)
	req.VehicleType = strings.TrimSpace(req.VehicleType)
	if req.VehicleType == "" {
		req.VehicleType = "Truk"
	}
	if req.PlateNumber == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "No. Polisi wajib diisi."})
		return
	}
	var oldPlate, oldType string
	var oldTransporter sql.NullInt64
	err = s.store.DB().QueryRow(`SELECT plate_number, vehicle_type, transporter_id FROM vehicles WHERE id = ?`, id).
		Scan(&oldPlate, &oldType, &oldTransporter)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Data kendaraan tidak ditemukan."})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	var transporterID any = nil
	if req.TransporterID > 0 {
		transporterID = req.TransporterID
	}
	_, err = s.store.DB().Exec(
		`UPDATE vehicles SET plate_number=?, vehicle_type=?, transporter_id=? WHERE id=?`,
		req.PlateNumber, req.VehicleType, transporterID, id,
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "No. Polisi sudah dipakai kendaraan lain."})
		return
	}
	old := map[string]any{"plate_number": oldPlate, "vehicle_type": oldType, "transporter_id": nullableInt(oldTransporter)}
	s.store.WriteAudit(sess.UserID, sess.Username, "UPDATE_VEHICLE", "VEHICLE", id, old, map[string]any{
		"plate_number": req.PlateNumber, "vehicle_type": req.VehicleType, "transporter_id": transporterID,
	}, "Edit data kendaraan: "+req.PlateNumber)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- USERS ---

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	rows, err := s.store.DB().Query(`SELECT id, username, full_name, role, is_active, must_change_password, created_at FROM users ORDER BY id ASC`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id int64
		var u, fn, role, ca string
		var act, mustChange int
		if err := rows.Scan(&id, &u, &fn, &role, &act, &mustChange, &ca); err != nil {
			continue
		}
		items = append(items, map[string]any{
			"id": id, "username": u, "full_name": fn, "role": role, "is_active": act == 1,
			"must_change_password": mustChange == 1, "created_at": ca,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		FullName string `json:"full_name"`
		Role     string `json:"role"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Data tidak valid."})
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	req.FullName = strings.TrimSpace(req.FullName)
	if req.Role != "ADMIN" {
		req.Role = "OPERATOR"
	}
	if req.Username == "" || len(req.Password) < 8 || req.FullName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Username, nama lengkap, dan password (min 8 karakter) wajib diisi."})
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	// New accounts must change the password chosen by the admin on first login.
	res, err := s.store.DB().Exec(`INSERT INTO users (username, password_hash, full_name, role, is_active, must_change_password) VALUES (?, ?, ?, ?, 1, 1)`, req.Username, hash, req.FullName, req.Role)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Username sudah digunakan."})
		return
	}
	id, _ := res.LastInsertId()
	s.store.WriteAudit(sess.UserID, sess.Username, "CREATE_USER", "USER", id, nil, map[string]string{"username": req.Username, "role": req.Role}, "Menambah user baru")
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "id": id})
}

func (s *Server) countOtherActiveAdmins(excludeID int64) int {
	var n int
	_ = s.store.DB().QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'ADMIN' AND is_active = 1 AND id != ?`, excludeID).Scan(&n)
	return n
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	var req struct {
		FullName string `json:"full_name"`
		Role     string `json:"role"`
		IsActive bool   `json:"is_active"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Data tidak valid."})
		return
	}
	var curUsername, curFullName, curRole string
	var curActive int
	err = s.store.DB().QueryRow(`SELECT username, full_name, role, is_active FROM users WHERE id = ?`, id).Scan(&curUsername, &curFullName, &curRole, &curActive)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Akun tidak ditemukan."})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if req.Role != "ADMIN" {
		req.Role = "OPERATOR"
	}
	act := 0
	if req.IsActive {
		act = 1
	}
	if id == sess.UserID && (req.Role != "ADMIN" || act == 0) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Anda tidak dapat menonaktifkan atau menurunkan role akun sendiri."})
		return
	}
	if curRole == "ADMIN" && curActive == 1 && (req.Role != "ADMIN" || act == 0) && s.countOtherActiveAdmins(id) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Minimal harus ada satu Administrator aktif."})
		return
	}
	if strings.TrimSpace(req.FullName) == "" {
		req.FullName = curFullName
	}
	newPassword := strings.TrimSpace(req.Password)
	if newPassword != "" {
		if len(newPassword) < 8 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Password minimal 8 karakter."})
			return
		}
		hash, err := auth.HashPassword(newPassword)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		// Password reset by admin must be changed again by the user on next login.
		_, err = s.store.DB().Exec(`UPDATE users SET full_name=?, role=?, is_active=?, password_hash=?, must_change_password=1 WHERE id=?`, strings.TrimSpace(req.FullName), req.Role, act, hash, id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		s.authMgr.DeleteSessionsByUser(id)
	} else {
		_, err = s.store.DB().Exec(`UPDATE users SET full_name=?, role=?, is_active=? WHERE id=?`, strings.TrimSpace(req.FullName), req.Role, act, id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if act == 0 {
			s.authMgr.DeleteSessionsByUser(id)
		}
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "UPDATE_USER", "USER", id, nil, map[string]any{"role": req.Role, "is_active": req.IsActive}, "Memperbarui akun user "+curUsername)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ID tidak valid."})
		return
	}
	if id == sess.UserID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Anda tidak dapat menghapus akun sendiri."})
		return
	}
	var username, role string
	var active int
	err = s.store.DB().QueryRow(`SELECT username, role, is_active FROM users WHERE id = ?`, id).Scan(&username, &role, &active)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Akun tidak ditemukan."})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if role == "ADMIN" && active == 1 && s.countOtherActiveAdmins(id) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Administrator aktif terakhir tidak dapat dihapus."})
		return
	}
	s.authMgr.DeleteSessionsByUser(id)
	if _, err := s.store.DB().Exec(`DELETE FROM users WHERE id = ?`, id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "DELETE_USER", "USER", id, map[string]any{"username": username, "role": role}, nil, "Menghapus akun user "+username)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- AUDIT TRAIL ---

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	rows, err := s.store.DB().Query(`
		SELECT id, COALESCE(username,''), action, entity_type, COALESCE(entity_id,0), note, created_at
		FROM audit_trails ORDER BY id DESC LIMIT 300
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id, eid int64
		var un, act, et, note, ca string
		if err := rows.Scan(&id, &un, &act, &et, &eid, &note, &ca); err != nil {
			continue
		}
		items = append(items, map[string]any{
			"id": id, "username": un, "action": act, "entity_type": et, "entity_id": eid, "note": note, "created_at": ca,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// --- SETTINGS & BACKUP ---

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	all, err := s.store.GetAllSettings()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": all})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req map[string]string
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Data tidak valid."})
		return
	}
	allowed := map[string]bool{
		"company_name":            true,
		"gate_name":               true,
		"overstay_hours":          true,
		"auto_backup_enabled":     true,
		"backup_interval_minutes": true,
		"backup_retention_count":  true,
		"backup_dir":              true,
	}
	for k, v := range req {
		if !allowed[k] {
			continue
		}
		if err := s.store.SetSetting(k, strings.TrimSpace(v)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	s.backupMgr.NotifyConfigChanged()
	s.store.WriteAudit(sess.UserID, sess.Username, "UPDATE_SETTINGS", "SETTINGS", 0, nil, req, "Memperbarui pengaturan aplikasi & auto-backup")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleBackupStatus(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	writeJSON(w, http.StatusOK, s.backupMgr.Status())
}

func (s *Server) handleBackupRun(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	info, err := s.backupMgr.RunBackup("MANUAL")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "BACKUP_MANUAL", "BACKUP", 0, nil, info, "Backup manual: "+info.Name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backup": info})
}

func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	name := r.PathValue("name")
	path, err := s.backupMgr.ResolveSafeBackupPath(name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(path)+`"`)
	http.ServeFile(w, r, path)
}

func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ct := r.Header.Get("Content-Type")
	var srcPath string
	var cleanup string

	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(100 << 20); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Gagal membaca file upload."})
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "File backup wajib dipilih."})
			return
		}
		defer f.Close()
		tmp, err := os.CreateTemp("", "restore-*.db")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if _, err := io.Copy(tmp, f); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		_ = tmp.Close()
		srcPath = tmp.Name()
		cleanup = srcPath
	} else {
		var req struct {
			Name string `json:"name"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Nama file tidak valid."})
			return
		}
		p, err := s.backupMgr.ResolveSafeBackupPath(req.Name)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		srcPath = p
	}
	if cleanup != "" {
		defer func() { _ = os.Remove(cleanup) }()
	}

	if err := s.backupMgr.RestoreFromFile(srcPath); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.store.WriteAudit(sess.UserID, sess.Username, "BACKUP_RESTORE", "BACKUP", 0, nil, nil, "Restore database berhasil dilakukan")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Database berhasil direstore."})
}
