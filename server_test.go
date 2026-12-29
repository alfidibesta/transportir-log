package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"transportir-log/internal/api"
	"transportir-log/internal/auth"
	"transportir-log/internal/backup"
	"transportir-log/internal/db"
)

func setupTestServer(t *testing.T) (http.Handler, *db.Store, *backup.Manager, string) {
	t.Helper()
	tmp := t.TempDir()
	store, err := db.Open(filepath.Join(tmp, "data", "transportir.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	authMgr := auth.NewManager(time.Hour)
	backupMgr := backup.NewManager(store, filepath.Join(tmp, "backups"))
	staticFS, err := fs.Sub(embeddedFiles, "web/static")
	if err != nil {
		t.Fatalf("static fs: %v", err)
	}
	srv := api.NewServer(store, authMgr, backupMgr, staticFS)
	return srv.Handler(), store, backupMgr, tmp
}

func doJSON(t *testing.T, h http.Handler, method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func loginAs(t *testing.T, h http.Handler, user, pass string) *http.Cookie {
	t.Helper()
	rr := doJSON(t, h, "POST", "/api/login", map[string]string{
		"username": user,
		"password": pass,
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("login %s failed: %d %s", user, rr.Code, rr.Body.String())
	}
	for _, c := range rr.Result().Cookies() {
		if c.Name == "transportir_session" {
			return c
		}
	}
	t.Fatalf("missing session cookie")
	return nil
}

func TestFullWorkflow(t *testing.T) {
	h, _, backupMgr, _ := setupTestServer(t)

	adminCookie := loginAs(t, h, "admin", "admin123")
	opCookie := loginAs(t, h, "operator", "operator123")

	// 1. Operator cannot create blocklist (RBAC)
	rr := doJSON(t, h, "POST", "/api/blocklist", map[string]any{
		"full_name": "Test Forbidden", "category": "Lainnya", "reason": "Test",
	}, opCookie)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for operator creating blocklist, got %d", rr.Code)
	}

	// 2. Check blocklist detects seeded blocked person (Rudi Hartono) by exact NIK & normalized plate
	rr = doJSON(t, h, "POST", "/api/blocklist/check", map[string]string{
		"full_name": "Rudi", "id_number": "3201019901850099", "plate_number": "b 9999 zzz",
	}, opCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("blocklist check failed: %d", rr.Code)
	}
	var checkRes struct {
		Blocked  bool `json:"blocked"`
		HasExact bool `json:"has_exact"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &checkRes)
	if !checkRes.Blocked || !checkRes.HasExact {
		t.Fatalf("expected exact blocklist hit, got %+v", checkRes)
	}

	// 3. Check-in with ALLOW must be rejected with 409
	rr = doJSON(t, h, "POST", "/api/logs/checkin", map[string]any{
		"transporter_name": "PT Test",
		"driver_name":      "Rudi Hartono",
		"driver_id_number": "3201019901850099",
		"plate_number":     "B9999ZZZ",
		"action":           "ALLOW",
	}, opCookie)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 on ALLOW for blocked person, got %d %s", rr.Code, rr.Body.String())
	}

	// 4. Check-in with DENY records DENIED_BLOCKED
	rr = doJSON(t, h, "POST", "/api/logs/checkin", map[string]any{
		"transporter_name": "PT Test",
		"driver_name":      "Rudi Hartono",
		"driver_id_number": "3201019901850099",
		"plate_number":     "B9999ZZZ",
		"action":           "DENY",
	}, opCookie)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 on DENY, got %d %s", rr.Code, rr.Body.String())
	}

	// 5. Override with wrong password fails
	rr = doJSON(t, h, "POST", "/api/logs/checkin", map[string]any{
		"transporter_name":  "PT Test",
		"driver_name":       "Rudi Hartono",
		"driver_id_number":  "3201019901850099",
		"plate_number":      "B9999ZZZ",
		"action":            "OVERRIDE",
		"override_username": "admin",
		"override_password": "wrong",
		"override_reason":   "Izin darurat",
	}, opCookie)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on bad override password, got %d", rr.Code)
	}

	// 6. Override with valid Admin password succeeds
	rr = doJSON(t, h, "POST", "/api/logs/checkin", map[string]any{
		"transporter_name":  "PT Test",
		"driver_name":       "Rudi Hartono",
		"driver_id_number":  "3201019901850099",
		"plate_number":      "B9999ZZZ",
		"action":            "OVERRIDE",
		"override_username": "admin",
		"override_password": "admin123",
		"override_reason":   "Izin khusus manajer",
	}, opCookie)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 on valid override, got %d %s", rr.Code, rr.Body.String())
	}

	// 7. Backup & Restore
	info, err := backupMgr.RunBackup("MANUAL")
	if err != nil {
		t.Fatalf("manual backup failed: %v", err)
	}
	if _, err := os.Stat(info.Path); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	if err := backupMgr.RestoreFromFile(info.Path); err != nil {
		t.Fatalf("restore failed: %v", err)
	}

	// 8. Admin can export CSV with UTF-8 BOM
	rr = doJSON(t, h, "GET", "/api/logs/export/csv", nil, adminCookie)
	if rr.Code != http.StatusOK || !bytes.HasPrefix(rr.Body.Bytes(), []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("expected CSV with UTF-8 BOM, got status %d", rr.Code)
	}

	// 9. Dashboard stats reflect denied & override
	rr = doJSON(t, h, "GET", "/api/dashboard", nil, opCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("dashboard failed: %d", rr.Code)
	}
	var dash struct {
		Stats map[string]int `json:"stats"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &dash)
	if dash.Stats["denied_today"] < 1 || dash.Stats["override_today"] < 1 {
		t.Fatalf("unexpected dashboard stats: %+v", dash.Stats)
	}
}

func TestCheckoutRequiresNotesAndEditNotes(t *testing.T) {
	h, store, _, _ := setupTestServer(t)
	opCookie := loginAs(t, h, "operator", "operator123")

	// Seeded LOG-DEMO-001 is INSIDE.
	var logID int64
	if err := store.DB().QueryRow(`SELECT id FROM access_logs WHERE log_code = 'LOG-DEMO-001'`).Scan(&logID); err != nil {
		t.Fatalf("seeded log missing: %v", err)
	}
	path := "/api/logs/" + strconv.FormatInt(logID, 10)

	// Check-out without notes must fail.
	rr := doJSON(t, h, "POST", path+"/checkout", map[string]any{}, opCookie)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on checkout without notes, got %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, h, "POST", path+"/checkout", map[string]any{"notes": "   "}, opCookie)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on checkout with blank notes, got %d %s", rr.Code, rr.Body.String())
	}

	// Check-out with notes succeeds.
	rr = doJSON(t, h, "POST", path+"/checkout", map[string]any{"notes": "Keluar dengan segel utuh"}, opCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 on checkout with notes, got %d %s", rr.Code, rr.Body.String())
	}

	// Edit notes after check-in is saved.
	rr = doJSON(t, h, "PUT", path+"/notes", map[string]any{"notes": "Catatan dikoreksi"}, opCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 on edit notes, got %d %s", rr.Code, rr.Body.String())
	}
	var notes string
	if err := store.DB().QueryRow(`SELECT notes FROM access_logs WHERE id = ?`, logID).Scan(&notes); err != nil {
		t.Fatalf("read notes: %v", err)
	}
	if notes != "Catatan dikoreksi" {
		t.Fatalf("unexpected notes after edit: %q", notes)
	}

	// Edit notes on unknown log returns 404.
	rr = doJSON(t, h, "PUT", "/api/logs/999999/notes", map[string]any{"notes": "x"}, opCookie)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown log, got %d", rr.Code)
	}
}

func doMultipartCSV(t *testing.T, h http.Handler, path, filename, content string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = fw.Write([]byte(content))
	_ = mw.Close()

	req := httptest.NewRequest("POST", path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestCSVTemplateAndImport(t *testing.T) {
	h, _, _, _ := setupTestServer(t)
	adminCookie := loginAs(t, h, "admin", "admin123")
	opCookie := loginAs(t, h, "operator", "operator123")

	// Templates require admin and return CSV with UTF-8 BOM
	for _, ep := range []string{"/api/blocklist/template/csv", "/api/transporters/template/csv"} {
		rr := doJSON(t, h, "GET", ep, nil, adminCookie)
		if rr.Code != http.StatusOK || !bytes.HasPrefix(rr.Body.Bytes(), []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("template %s failed: status=%d", ep, rr.Code)
		}
		rrOp := doJSON(t, h, "GET", ep, nil, opCookie)
		if rrOp.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for operator template %s, got %d", ep, rrOp.Code)
		}
	}

	// Import blocklist CSV (comma-delimited, 1 valid + 1 invalid row)
	blCSV := "Nama Lengkap,Tipe ID,No. Identitas,No. Polisi,Transportir,Kategori,Alasan,Tingkat Risiko,Jenis Blokir,Mulai,Berakhir,Bukti/Catatan\n" +
		"Import Test Satu,KTP,3201999900001111,B 1111 AAA,PT Import,Pelanggaran K3,Uji coba import,CRITICAL,PERMANENT,2026-12-01,,BA-IMP\n" +
		",KTP,123,,,,Alasan kosong,HIGH,TEMPORARY,2026-12-01,,\n"
	rr := doMultipartCSV(t, h, "/api/blocklist/import/csv", "bl.csv", blCSV, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("blocklist import failed: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		Imported int `json:"imported"`
		Skipped  int `json:"skipped"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	if res.Imported != 1 || res.Skipped != 1 {
		t.Fatalf("unexpected blocklist import counts: %+v", res)
	}

	// Import transporters CSV (semicolon-delimited, Excel Indonesia style)
	trCSV := "Kode;Nama Perusahaan;Contact Person;No. Telepon;Alamat\n" +
		"TRP-IMP1;PT Excel Indo;Andi;0812000111;Bekasi\n"
	rr = doMultipartCSV(t, h, "/api/transporters/import/csv", "tr.csv", trCSV, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("transporters import failed: %d %s", rr.Code, rr.Body.String())
	}
	res = struct {
		Imported int `json:"imported"`
		Skipped  int `json:"skipped"`
	}{}
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	if res.Imported != 1 || res.Skipped != 0 {
		t.Fatalf("unexpected transporter import counts: %+v", res)
	}

	// Operator cannot import
	rrOp := doMultipartCSV(t, h, "/api/blocklist/import/csv", "bl.csv", blCSV, opCookie)
	if rrOp.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for operator blocklist import, got %d", rrOp.Code)
	}
}

