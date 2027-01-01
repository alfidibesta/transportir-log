package main

import (
	"bytes"
	"database/sql"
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

// newTestPasswords are the passwords used after the forced first-login change.
var newTestPasswords = map[string]string{
	"admin":    "AdminBaru#2026",
	"operator": "OperatorBaru#2026",
}

func loginAs(t *testing.T, h http.Handler, user, pass string) *http.Cookie {
	t.Helper()
	rr := doJSON(t, h, "POST", "/api/login", map[string]string{
		"username": user,
		"password": pass,
	}, nil)
	if rr.Code == http.StatusUnauthorized {
		if np, ok := newTestPasswords[user]; ok {
			pass = np
			rr = doJSON(t, h, "POST", "/api/login", map[string]string{
				"username": user,
				"password": pass,
			}, nil)
		}
	}
	if rr.Code != http.StatusOK {
		t.Fatalf("login %s failed: %d %s", user, rr.Code, rr.Body.String())
	}
	var resp struct {
		User struct {
			MustChangePassword bool `json:"must_change_password"`
		} `json:"user"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	var cookie *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == "transportir_session" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatalf("missing session cookie")
	}
	if resp.User.MustChangePassword {
		np := newTestPasswords[user]
		if np == "" {
			t.Fatalf("no test password for %s", user)
		}
		rr = doJSON(t, h, "POST", "/api/me/password", map[string]string{
			"current_password": pass,
			"new_password":     np,
		}, cookie)
		if rr.Code != http.StatusOK {
			t.Fatalf("forced password change for %s failed: %d %s", user, rr.Code, rr.Body.String())
		}
	}
	return cookie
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
		"override_password": newTestPasswords["admin"],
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

func TestBlocklistNormalizationAndCSVDuplicateSkip(t *testing.T) {
	h, store, _, _ := setupTestServer(t)
	adminCookie := loginAs(t, h, "admin", "admin123")

	// Row 2 repeats row 1's ID with different separators, so it is a duplicate.
	blCSV := "Nama Lengkap,Tipe ID,No. Identitas,No. Polisi,Transportir,Kategori,Alasan,Tingkat Risiko,Jenis Blokir,Mulai,Berakhir,Bukti/Catatan\n" +
		"Import Normalisasi,KTP,3201.9900.0001-11,B 9900-XYZ,PT Import,Pelanggaran K3,Uji normalisasi,HIGH,PERMANENT,2026-01-01,,BA-NORM\n" +
		"Import Normalisasi,KTP,3201 9900 0001 11,,PT Import,Pelanggaran K3,Duplikat dalam file,HIGH,PERMANENT,2026-01-01,,BA-NORM\n"

	importOne := func() (int, int, int) {
		rr := doMultipartCSV(t, h, "/api/blocklist/import/csv", "bl.csv", blCSV, adminCookie)
		if rr.Code != http.StatusOK {
			t.Fatalf("blocklist import failed: %d %s", rr.Code, rr.Body.String())
		}
		var res struct {
			Imported   int `json:"imported"`
			Skipped    int `json:"skipped"`
			Duplicates int `json:"duplicates"`
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &res)
		return res.Imported, res.Skipped, res.Duplicates
	}

	if imp, skp, dup := importOne(); imp != 1 || skp != 1 || dup != 1 {
		t.Fatalf("first import: imported=%d skipped=%d duplicates=%d, want 1/1/1", imp, skp, dup)
	}
	if imp, skp, dup := importOne(); imp != 0 || skp != 2 || dup != 2 {
		t.Fatalf("second import: imported=%d skipped=%d duplicates=%d, want 0/2/2", imp, skp, dup)
	}

	var count int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM blocklist WHERE id_number = ?`, "32019900000111").Scan(&count); err != nil {
		t.Fatalf("count blocklist: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 stored row, got %d", count)
	}
	var storedPlate string
	if err := store.DB().QueryRow(`SELECT plate_number FROM blocklist WHERE id_number = ?`, "32019900000111").Scan(&storedPlate); err != nil {
		t.Fatalf("read plate: %v", err)
	}
	if storedPlate != "B9900XYZ" {
		t.Fatalf("normalized plate = %q, want B9900XYZ", storedPlate)
	}

	// A check-in lookup with messy formatting must still match both ID and plate.
	rr := doJSON(t, h, "POST", "/api/blocklist/check", map[string]any{
		"full_name":    "",
		"id_number":    "3201.9900-0001 11",
		"plate_number": "b 9900.xyz",
	}, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("blocklist check failed: %d %s", rr.Code, rr.Body.String())
	}
	var check struct {
		Blocked  bool `json:"blocked"`
		HasExact bool `json:"has_exact"`
		Matches  []struct {
			MatchType string `json:"match_type"`
		} `json:"matches"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &check)
	if !check.Blocked || !check.HasExact || len(check.Matches) == 0 {
		t.Fatalf("expected exact block match, got %+v", check)
	}
	if check.Matches[0].MatchType != "EXACT_ID+EXACT_PLATE" {
		t.Fatalf("match_type = %q, want EXACT_ID+EXACT_PLATE", check.Matches[0].MatchType)
	}
}

func TestManualBlocklistDuplicateRejected(t *testing.T) {
	h, store, _, _ := setupTestServer(t)
	adminCookie := loginAs(t, h, "admin", "admin123")

	create := func(body map[string]any) *httptest.ResponseRecorder {
		return doJSON(t, h, "POST", "/api/blocklist", body, adminCookie)
	}
	first := map[string]any{
		"full_name":    "Manual Duplikat",
		"id_number":    "3201.8800.0002-22",
		"plate_number": "B 8800-XYZ",
		"category":     "Pelanggaran K3",
		"reason":       "Uji duplikat manual",
		"block_type":   "PERMANENT",
	}
	if rr := create(first); rr.Code != http.StatusCreated {
		t.Fatalf("first create failed: %d %s", rr.Code, rr.Body.String())
	}

	// Same NIK with different separators must be rejected.
	rr := create(map[string]any{
		"full_name":    "Manual Duplikat",
		"id_number":    "3201 8800 0002 22",
		"category":     "Pelanggaran K3",
		"reason":       "Duplikat NIK",
		"block_type":   "PERMANENT",
	})
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate NIK create: got %d %s, want 409", rr.Code, rr.Body.String())
	}

	// Same plate with different formatting must be rejected.
	rr = create(map[string]any{
		"full_name":    "Nama Lain",
		"plate_number": "b8800xyz",
		"category":     "Pelanggaran K3",
		"reason":       "Duplikat plat",
		"block_type":   "PERMANENT",
	})
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate plate create: got %d %s, want 409", rr.Code, rr.Body.String())
	}

	var count int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM blocklist WHERE id_number = ?`, "32018800000222").Scan(&count); err != nil {
		t.Fatalf("count blocklist: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 stored row, got %d", count)
	}

	// Name + category fallback duplicate when no ID and no plate.
	if rr := create(map[string]any{
		"full_name":  "Tanpa Identitas",
		"category":   "Lainnya",
		"reason":     "Uji nama",
		"block_type": "PERMANENT",
	}); rr.Code != http.StatusCreated {
		t.Fatalf("first name-only create failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = create(map[string]any{
		"full_name":  "  tanpa identitas ",
		"category":   "lainnya",
		"reason":     "Uji nama duplikat",
		"block_type": "PERMANENT",
	})
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate name create: got %d %s, want 409", rr.Code, rr.Body.String())
	}
}

func TestUpdateBlocklistDuplicateRejected(t *testing.T) {
	h, store, _, _ := setupTestServer(t)
	adminCookie := loginAs(t, h, "admin", "admin123")

	create := func(body map[string]any) int64 {
		rr := doJSON(t, h, "POST", "/api/blocklist", body, adminCookie)
		if rr.Code != http.StatusCreated {
			t.Fatalf("create failed: %d %s", rr.Code, rr.Body.String())
		}
		var res struct {
			ID int64 `json:"id"`
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &res)
		return res.ID
	}
	id1 := create(map[string]any{
		"full_name": "Baris Satu", "id_number": "3201.7700.0003-33",
		"category": "Pelanggaran K3", "reason": "Uji", "block_type": "PERMANENT",
	})
	id2 := create(map[string]any{
		"full_name": "Baris Dua", "id_number": "3201.7700.0004-44",
		"category": "Pelanggaran K3", "reason": "Uji", "block_type": "PERMANENT",
	})

	put := func(id int64, body map[string]any) *httptest.ResponseRecorder {
		return doJSON(t, h, "PUT", "/api/blocklist/"+strconv.FormatInt(id, 10), body, adminCookie)
	}

	// Editing row 2 to use row 1's NIK (different separators) must fail.
	rr := put(id2, map[string]any{
		"full_name": "Baris Dua", "id_number": "3201 7700 0003 33",
		"category": "Pelanggaran K3", "reason": "Uji", "block_type": "PERMANENT",
	})
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate NIK on update: got %d %s, want 409", rr.Code, rr.Body.String())
	}

	// Editing row 1 with its own NIK (same or different format) must succeed.
	rr = put(id1, map[string]any{
		"full_name": "Baris Satu", "id_number": "32017700000333",
		"category": "Pelanggaran K3", "reason": "Uji ubah diri sendiri", "block_type": "PERMANENT",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("self update should succeed: got %d %s", rr.Code, rr.Body.String())
	}

	// Plate duplicate against another active row must fail.
	id3 := create(map[string]any{
		"full_name": "Baris Tiga", "plate_number": "B 7700-AAA",
		"category": "Pelanggaran K3", "reason": "Uji", "block_type": "PERMANENT",
	})
	rr = put(id3, map[string]any{
		"full_name": "Baris Tiga", "plate_number": "b7700aaa",
		"category": "Pelanggaran K3", "reason": "Uji", "block_type": "PERMANENT",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("self update with own plate should succeed: got %d %s", rr.Code, rr.Body.String())
	}
	rr = put(id2, map[string]any{
		"full_name": "Baris Dua", "id_number": "32017700000444", "plate_number": "B.7700 AAA",
		"category": "Pelanggaran K3", "reason": "Uji", "block_type": "PERMANENT",
	})
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate plate on update: got %d %s, want 409", rr.Code, rr.Body.String())
	}

	// Name + category duplicate without IDs against another active row must fail.
	id4 := create(map[string]any{
		"full_name": "Nama Sama", "category": "Lainnya", "reason": "Uji", "block_type": "PERMANENT",
	})
	id5 := create(map[string]any{
		"full_name": "Nama Beda", "category": "Lainnya", "reason": "Uji", "block_type": "PERMANENT",
	})
	rr = put(id5, map[string]any{
		"full_name": " nama sama ", "category": "lainnya", "reason": "Uji", "block_type": "PERMANENT",
	})
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate name on update: got %d %s, want 409", rr.Code, rr.Body.String())
	}
	_ = id4

	var count int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM blocklist WHERE id_number = ?`, "32017700000333").Scan(&count); err != nil {
		t.Fatalf("count blocklist: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 stored row with NIK, got %d", count)
	}
}

func TestForcedPasswordChangeOnFirstLogin(t *testing.T) {
	h, store, _, _ := setupTestServer(t)

	for _, account := range []struct {
		username string
		oldPass  string
		newPass  string
	}{
		{"admin", "admin123", newTestPasswords["admin"]},
		{"operator", "operator123", newTestPasswords["operator"]},
	} {
		// Login with the built-in password must succeed but flag the account.
		rr := doJSON(t, h, "POST", "/api/login", map[string]string{
			"username": account.username,
			"password": account.oldPass,
		}, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("login %s failed: %d %s", account.username, rr.Code, rr.Body.String())
		}
		var loginResp struct {
			User struct {
				MustChangePassword bool `json:"must_change_password"`
			} `json:"user"`
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &loginResp)
		if !loginResp.User.MustChangePassword {
			t.Fatalf("expected must_change_password=true for %s", account.username)
		}
		var cookie *http.Cookie
		for _, c := range rr.Result().Cookies() {
			if c.Name == "transportir_session" {
				cookie = c
			}
		}
		if cookie == nil {
			t.Fatalf("missing session cookie for %s", account.username)
		}

		// Normal endpoints must be blocked until the password changes.
		for _, ep := range []struct{ method, path string }{
			{"GET", "/api/dashboard"},
			{"GET", "/api/logs"},
			{"GET", "/api/blocklist"},
			{"POST", "/api/blocklist/check"},
		} {
			rr = doJSON(t, h, ep.method, ep.path, map[string]any{}, cookie)
			if rr.Code != http.StatusForbidden {
				t.Fatalf("%s %s should be blocked for %s, got %d", ep.method, ep.path, account.username, rr.Code)
			}
			var blocked struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(rr.Body.Bytes(), &blocked)
			if blocked.Code != "PASSWORD_CHANGE_REQUIRED" {
				t.Fatalf("expected code PASSWORD_CHANGE_REQUIRED, got %q", blocked.Code)
			}
		}

		// /api/me stays reachable so the UI can show the forced form.
		rr = doJSON(t, h, "GET", "/api/me", nil, cookie)
		if rr.Code != http.StatusOK {
			t.Fatalf("/api/me failed while password change pending: %d", rr.Code)
		}

		// Invalid changes are rejected.
		bad := []map[string]string{
			{"current_password": "salah", "new_password": account.newPass},
			{"current_password": account.oldPass, "new_password": account.oldPass},
			{"current_password": account.oldPass, "new_password": "pendek"},
			{"current_password": account.oldPass, "new_password": "operator123"},
			{"current_password": account.oldPass, "new_password": "admin123"},
		}
		for _, body := range bad {
			rr = doJSON(t, h, "POST", "/api/me/password", body, cookie)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for invalid password change %v, got %d %s", body, rr.Code, rr.Body.String())
			}
		}

		// Valid change unlocks the app.
		rr = doJSON(t, h, "POST", "/api/me/password", map[string]string{
			"current_password": account.oldPass,
			"new_password":     account.newPass,
		}, cookie)
		if rr.Code != http.StatusOK {
			t.Fatalf("password change for %s failed: %d %s", account.username, rr.Code, rr.Body.String())
		}
		rr = doJSON(t, h, "GET", "/api/dashboard", nil, cookie)
		if rr.Code != http.StatusOK {
			t.Fatalf("dashboard should work after password change for %s, got %d", account.username, rr.Code)
		}
		rr = doJSON(t, h, "GET", "/api/me", nil, cookie)
		var meResp struct {
			User struct {
				MustChangePassword bool `json:"must_change_password"`
			} `json:"user"`
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &meResp)
		if meResp.User.MustChangePassword {
			t.Fatalf("must_change_password should be false after change for %s", account.username)
		}

		// The old built-in password no longer works; the new one logs in without the flag.
		rr = doJSON(t, h, "POST", "/api/login", map[string]string{
			"username": account.username,
			"password": account.oldPass,
		}, nil)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("old password should fail after change for %s, got %d", account.username, rr.Code)
		}
		rr = doJSON(t, h, "POST", "/api/login", map[string]string{
			"username": account.username,
			"password": account.newPass,
		}, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("new password login failed for %s: %d %s", account.username, rr.Code, rr.Body.String())
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &loginResp)
		if loginResp.User.MustChangePassword {
			t.Fatalf("new password login should not require change for %s", account.username)
		}

		var flag int
		if err := store.DB().QueryRow(`SELECT must_change_password FROM users WHERE username = ?`, account.username).Scan(&flag); err != nil {
			t.Fatalf("read flag: %v", err)
		}
		if flag != 0 {
			t.Fatalf("db flag should be cleared for %s", account.username)
		}
	}

	var auditCount int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM audit_trails WHERE action = 'CHANGE_PASSWORD'`).Scan(&auditCount); err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if auditCount < 2 {
		t.Fatalf("expected CHANGE_PASSWORD audit rows, got %d", auditCount)
	}
}

func TestAdminDeactivateAndDeleteUser(t *testing.T) {
	h, store, _, _ := setupTestServer(t)
	adminCookie := loginAs(t, h, "admin", "admin123")

	// Short password is rejected.
	rr := doJSON(t, h, "POST", "/api/users", map[string]string{
		"username": "kasir", "full_name": "Kasir Pos", "password": "pendek", "role": "OPERATOR",
	}, adminCookie)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for short password, got %d", rr.Code)
	}

	// Create new operator account.
	rr = doJSON(t, h, "POST", "/api/users", map[string]string{
		"username": "kasir", "full_name": "Kasir Pos", "password": "KasirBaru#2026", "role": "OPERATOR",
	}, adminCookie)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create user failed: %d %s", rr.Code, rr.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &created)
	if created.ID == 0 {
		t.Fatalf("missing new user id")
	}
	userPath := "/api/users/" + strconv.FormatInt(created.ID, 10)

	// New account must change its admin-chosen password on first login.
	rr = doJSON(t, h, "POST", "/api/login", map[string]string{"username": "kasir", "password": "KasirBaru#2026"}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("kasir login failed: %d %s", rr.Code, rr.Body.String())
	}
	var loginResp struct {
		User struct {
			MustChangePassword bool `json:"must_change_password"`
		} `json:"user"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &loginResp)
	if !loginResp.User.MustChangePassword {
		t.Fatalf("new account should require password change on first login")
	}
	var kasirCookie *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == "transportir_session" {
			kasirCookie = c
		}
	}
	rr = doJSON(t, h, "POST", "/api/me/password", map[string]string{
		"current_password": "KasirBaru#2026", "new_password": "KasirSendiri#2026",
	}, kasirCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("kasir change password failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, h, "GET", "/api/dashboard", nil, kasirCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("kasir dashboard failed after password change: %d", rr.Code)
	}

	// Admin deactivates the account: active session is revoked and login is blocked.
	rr = doJSON(t, h, "PUT", userPath, map[string]any{
		"full_name": "Kasir Pos", "role": "OPERATOR", "is_active": false,
	}, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("deactivate failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, h, "GET", "/api/dashboard", nil, kasirCookie)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("deactivated user session should be revoked, got %d", rr.Code)
	}
	rr = doJSON(t, h, "POST", "/api/login", map[string]string{"username": "kasir", "password": "KasirSendiri#2026"}, nil)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("deactivated user should not log in, got %d", rr.Code)
	}

	// Admin reactivates, then resets password: reset forces change again.
	rr = doJSON(t, h, "PUT", userPath, map[string]any{
		"full_name": "Kasir Pos", "role": "OPERATOR", "is_active": true,
	}, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("reactivate failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, h, "PUT", userPath, map[string]any{
		"full_name": "Kasir Pos", "role": "OPERATOR", "is_active": true, "password": "ResetBaru#2026",
	}, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("password reset failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, h, "POST", "/api/login", map[string]string{"username": "kasir", "password": "ResetBaru#2026"}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("login after reset failed: %d %s", rr.Code, rr.Body.String())
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &loginResp)
	if !loginResp.User.MustChangePassword {
		t.Fatalf("password reset by admin should require change on next login")
	}

	// Delete the account.
	rr = doJSON(t, h, "DELETE", userPath, nil, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("delete user failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, h, "POST", "/api/login", map[string]string{"username": "kasir", "password": "ResetBaru#2026"}, nil)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("deleted user should not log in, got %d", rr.Code)
	}
	var count int
	_ = store.DB().QueryRow(`SELECT COUNT(*) FROM users WHERE id = ?`, created.ID).Scan(&count)
	if count != 0 {
		t.Fatalf("deleted user still in database")
	}

	// Admin cannot deactivate or delete their own account.
	var adminID int64
	_ = store.DB().QueryRow(`SELECT id FROM users WHERE username = 'admin'`).Scan(&adminID)
	adminPath := "/api/users/" + strconv.FormatInt(adminID, 10)
	rr = doJSON(t, h, "DELETE", adminPath, nil, adminCookie)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("admin should not delete self, got %d", rr.Code)
	}
	rr = doJSON(t, h, "PUT", adminPath, map[string]any{
		"full_name": "Administrator", "role": "ADMIN", "is_active": false,
	}, adminCookie)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("admin should not deactivate self, got %d", rr.Code)
	}

	// Operator cannot deactivate or delete users.
	rr = doJSON(t, h, "DELETE", adminPath, nil, loginAs(t, h, "operator", "operator123"))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("operator should not delete users, got %d", rr.Code)
	}
}

func TestDuplicateCheckInWarning(t *testing.T) {
	h, store, _, _ := setupTestServer(t)
	opCookie := loginAs(t, h, "operator", "operator123")

	// Seeded LOG-DEMO-001 is INSIDE: NIK 3275011203880001, plate B9123UYT.
	sameNIK := map[string]any{
		"transporter_name": "PT Sinar Logistik Nusantara",
		"driver_name":      "Hendra Gunawan",
		"driver_id_number": "3275011203880001",
		"plate_number":     "B1234ZZZ",
		"action":           "ALLOW",
	}
	rr := doJSON(t, h, "POST", "/api/logs/checkin", sameNIK, opCookie)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate warning for same NIK, got %d %s", rr.Code, rr.Body.String())
	}
	var dup struct {
		Duplicate  bool             `json:"duplicate"`
		Duplicates []map[string]any `json:"duplicates"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &dup)
	if !dup.Duplicate || len(dup.Duplicates) != 1 || dup.Duplicates[0]["log_code"] != "LOG-DEMO-001" {
		t.Fatalf("unexpected duplicate payload: %+v", dup)
	}
	var count int
	_ = store.DB().QueryRow(`SELECT COUNT(*) FROM access_logs WHERE plate_number = 'B1234ZZZ'`).Scan(&count)
	if count != 0 {
		t.Fatalf("duplicate check-in must not insert a log without confirmation, got %d", count)
	}

	// Same plate with a different NIK also triggers the warning.
	rr = doJSON(t, h, "POST", "/api/logs/checkin", map[string]any{
		"transporter_name": "PT Lain",
		"driver_name":      "Supir Lain",
		"driver_id_number": "9999000011112222",
		"plate_number":     "b 9123 uyt",
		"action":           "ALLOW",
	}, opCookie)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate warning for same plate, got %d %s", rr.Code, rr.Body.String())
	}

	// Different NIK and plate is allowed without warning.
	rr = doJSON(t, h, "POST", "/api/logs/checkin", map[string]any{
		"transporter_name": "PT Baru",
		"driver_name":      "Supir Baru",
		"driver_id_number": "8888000011112222",
		"plate_number":     "B5555NEW",
		"action":           "ALLOW",
	}, opCookie)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 for distinct check-in, got %d %s", rr.Code, rr.Body.String())
	}

	// Choosing to continue (confirm_duplicate=true) creates the log and records an audit row.
	sameNIK["confirm_duplicate"] = true
	rr = doJSON(t, h, "POST", "/api/logs/checkin", sameNIK, opCookie)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 after confirming duplicate, got %d %s", rr.Code, rr.Body.String())
	}
	_ = store.DB().QueryRow(`SELECT COUNT(*) FROM access_logs WHERE driver_id_number = '3275011203880001' AND status = 'INSIDE'`).Scan(&count)
	if count != 2 {
		t.Fatalf("expected 2 active logs for confirmed duplicate, got %d", count)
	}
	_ = store.DB().QueryRow(`SELECT COUNT(*) FROM audit_trails WHERE action = 'CHECKIN_DUPLICATE_CONFIRMED'`).Scan(&count)
	if count != 1 {
		t.Fatalf("expected CHECKIN_DUPLICATE_CONFIRMED audit row, got %d", count)
	}

	// DENY records a rejected attempt and is not blocked by the duplicate warning.
	rr = doJSON(t, h, "POST", "/api/logs/checkin", map[string]any{
		"transporter_name": "PT Sinar Logistik Nusantara",
		"driver_name":      "Hendra Gunawan",
		"driver_id_number": "3275011203880001",
		"plate_number":     "B6666DENY",
		"action":           "DENY",
	}, opCookie)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 for DENY action, got %d %s", rr.Code, rr.Body.String())
	}
}

func TestAdminMasterDataEditWithAudit(t *testing.T) {
	h, store, _, _ := setupTestServer(t)
	adminCookie := loginAs(t, h, "admin", "admin123")
	opCookie := loginAs(t, h, "operator", "operator123")

	// Read transportir list for relation checks.
	rr := doJSON(t, h, "GET", "/api/transporters", nil, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("list transporters failed: %d", rr.Code)
	}
	var trList struct {
		Items []api.Transporter `json:"items"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &trList)
	if len(trList.Items) < 2 {
		t.Fatalf("expected seeded transporters, got %d", len(trList.Items))
	}
	trID := trList.Items[0].ID

	// Transportir: operator forbidden, admin can edit and audit is recorded.
	trPath := "/api/transporters/" + strconv.FormatInt(trID, 10)
	rr = doJSON(t, h, "PUT", trPath, map[string]any{
		"code": trList.Items[0].Code, "name": "Nama Diubah Operator", "is_active": true,
	}, opCookie)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("operator should not edit transporters, got %d", rr.Code)
	}
	rr = doJSON(t, h, "PUT", trPath, map[string]any{
		"code": trList.Items[0].Code, "name": "PT Sinar Logistik Nusantara (Disesuaikan)",
		"contact_person": "Budi Santoso", "phone": "081200009999", "address": "Jl. Baru No. 1", "is_active": true,
	}, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin update transporter failed: %d %s", rr.Code, rr.Body.String())
	}
	var trName, trPhone string
	_ = store.DB().QueryRow(`SELECT name, phone FROM transporters WHERE id = ?`, trID).Scan(&trName, &trPhone)
	if trName != "PT Sinar Logistik Nusantara (Disesuaikan)" || trPhone != "081200009999" {
		t.Fatalf("transporter not updated: name=%q phone=%q", trName, trPhone)
	}

	// Drivers: operator forbidden, admin can adjust and audit is recorded.
	rr = doJSON(t, h, "GET", "/api/drivers", nil, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("list drivers failed: %d", rr.Code)
	}
	var drList struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &drList)
	if len(drList.Items) < 2 {
		t.Fatalf("expected seeded drivers, got %d", len(drList.Items))
	}
	if _, ok := drList.Items[0]["transporter_id"]; !ok {
		t.Fatalf("driver payload should include transporter_id")
	}
	driverID := int64(drList.Items[0]["id"].(float64))
	drPath := "/api/drivers/" + strconv.FormatInt(driverID, 10)
	rr = doJSON(t, h, "PUT", drPath, map[string]any{
		"full_name": "Diubah Operator", "id_type": "KTP", "id_number": "1111222233334444", "transporter_id": trID,
	}, opCookie)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("operator should not edit drivers, got %d", rr.Code)
	}
	rr = doJSON(t, h, "PUT", drPath, map[string]any{
		"full_name": "Hendra Gunawan Disesuaikan", "id_type": "SIM", "id_number": "3275011203880001",
		"phone": "081277778888", "transporter_id": trID,
	}, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin update driver failed: %d %s", rr.Code, rr.Body.String())
	}
	var drName, drType string
	var drTr sql.NullInt64
	_ = store.DB().QueryRow(`SELECT full_name, id_type, transporter_id FROM drivers WHERE id = ?`, driverID).Scan(&drName, &drType, &drTr)
	if drName != "Hendra Gunawan Disesuaikan" || drType != "SIM" || !drTr.Valid || drTr.Int64 != trID {
		t.Fatalf("driver not updated: name=%q type=%q transporter=%v", drName, drType, drTr)
	}
	// Duplicate NIK for another driver is rejected.
	rr = doJSON(t, h, "PUT", drPath, map[string]any{
		"full_name": "Hendra", "id_type": "KTP", "id_number": "3578020504900002", "transporter_id": trID,
	}, adminCookie)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for duplicate driver NIK, got %d", rr.Code)
	}

	// Vehicles: operator forbidden, admin can adjust and audit is recorded.
	rr = doJSON(t, h, "GET", "/api/vehicles", nil, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("list vehicles failed: %d", rr.Code)
	}
	var vhList struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &vhList)
	if len(vhList.Items) < 2 {
		t.Fatalf("expected seeded vehicles, got %d", len(vhList.Items))
	}
	var vehicleID int64
	var oldPlate string
	for _, v := range vhList.Items {
		if v["plate_number"] == "B9900XYZ" {
			vehicleID = int64(v["id"].(float64))
			oldPlate = "B9900XYZ"
		}
	}
	if vehicleID == 0 {
		t.Fatalf("seeded vehicle B9900XYZ missing")
	}
	_ = oldPlate
	vhPath := "/api/vehicles/" + strconv.FormatInt(vehicleID, 10)
	rr = doJSON(t, h, "PUT", vhPath, map[string]any{
		"plate_number": "B7777NEW", "vehicle_type": "Pickup", "transporter_id": trID,
	}, opCookie)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("operator should not edit vehicles, got %d", rr.Code)
	}
	rr = doJSON(t, h, "PUT", vhPath, map[string]any{
		"plate_number": "B 7777 NEW", "vehicle_type": "Pickup", "transporter_id": trID,
	}, adminCookie)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin update vehicle failed: %d %s", rr.Code, rr.Body.String())
	}
	var vhPlate, vhType string
	_ = store.DB().QueryRow(`SELECT plate_number, vehicle_type FROM vehicles WHERE id = ?`, vehicleID).Scan(&vhPlate, &vhType)
	if vhPlate != "B7777NEW" || vhType != "Pickup" {
		t.Fatalf("vehicle not updated: plate=%q type=%q", vhPlate, vhType)
	}
	rr = doJSON(t, h, "PUT", vhPath, map[string]any{
		"plate_number": "B9123UYT", "vehicle_type": "Truk", "transporter_id": trID,
	}, adminCookie)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for duplicate plate, got %d", rr.Code)
	}

	// Audit trail records all master data edits with old and new values.
	for _, action := range []string{"UPDATE_TRANSPORTER", "UPDATE_DRIVER", "UPDATE_VEHICLE"} {
		var auditCount int
		var oldVal, newVal string
		err := store.DB().QueryRow(`SELECT COUNT(*), COALESCE(MAX(old_value), ''), COALESCE(MAX(new_value), '') FROM audit_trails WHERE action = ?`, action).Scan(&auditCount, &oldVal, &newVal)
		if err != nil {
			t.Fatalf("read audit %s: %v", action, err)
		}
		if auditCount < 1 || oldVal == "" || newVal == "" {
			t.Fatalf("expected audit %s with old/new values, got count=%d old=%q new=%q", action, auditCount, oldVal, newVal)
		}
	}
}
