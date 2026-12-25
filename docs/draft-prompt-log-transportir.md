# Draft Prompt: Aplikasi Desktop Manajemen Log Transportir & Blocklist Orang Masuk

> **Catatan Penggunaan:** Salin isi dokumen ini sebagai prompt utama ke AI coding assistant atau gunakan sebagai spesifikasi teknis (PRD) saat mulai mengembangkan aplikasi. Sesuaikan bagian **[Sesuaikan]** dengan kebutuhan operasional Anda.

---

## 1. Peran & Tujuan
Bertindaklah sebagai **Senior Desktop Application Engineer & UI/UX Designer**. Bangun sebuah **aplikasi desktop Windows (offline-first)** untuk **Manajemen Log Keluar-Masuk Transportir** yang dilengkapi fitur **Daftar Blokir (Blocklist) Orang Masuk** secara real-time di pos jaga/gate.

**Tujuan utama aplikasi:**
- Mencatat seluruh aktivitas masuk dan keluar armada/personil transportir dengan cepat dan akurat.
- Mencegah orang atau supir yang masuk daftar hitam (blocklist) memasuki area operasional melalui deteksi otomatis saat proses check-in.
- Menyediakan riwayat audit (audit trail) dan laporan operasional yang mudah dicari serta diekspor.

---

## 2. Rekomendasi Tech Stack
**[Sesuaikan salah satu opsi di bawah sesuai preferensi]**
- **Opsi A (Direkomendasikan — UI modern, mudah di-build ke `.exe`):** `Electron` + `React` + `TypeScript` + `Tailwind CSS` + `SQLite` (`better-sqlite3`).
- **Opsi B (Lebih ringan & cepat):** `Tauri` + `React` + `TypeScript` + `Tailwind CSS` + `SQLite`.
- **Opsi C (Python sederhana):** `Python` + `PySide6` (atau `CustomTkinter`) + `SQLite`.

**Target platform:** Windows 10/11 (`.exe` / installer).
**Penyimpanan:** Database lokal `SQLite` (bisa bekerja penuh tanpa koneksi internet).

---

## 3. Pengguna & Hak Akses (Role)
1. **Operator Pos / Security**
   - Melakukan Check-In & Check-Out transportir.
   - Melihat status Blocklist saat pencarian/check-in.
   - Mencatat percobaan masuk dari orang yang terblokir.
   - Melihat riwayat log harian & mencetak tiket/bukti masuk (opsional).
2. **Supervisor / Admin**
   - Semua akses Operator.
   - Menambah, mengubah, menonaktifkan, atau mencabut (unblock) data pada Blocklist.
   - Melakukan **Override Darurat** jika ada pengecualian masuk untuk orang terblokir (wajib input alasan & PIN/password Admin).
   - Mengelola Master Data (Transportir, Supir, Kendaraan, User).
   - Export laporan, backup & restore database, serta melihat Audit Trail.

---

## 4. Fitur Utama (Functional Requirements)

### A. Dashboard Ringkasan
- Kartu metrik hari ini:
  - Total kendaraan/transportir **Masuk**.
  - Total **Keluar**.
  - Total **Masih di Dalam Area**.
  - Total **Percobaan Masuk Terblokir** (alert card).
- Daftar ringkas aktivitas terbaru (real-time update).
- Daftar transportir yang terlalu lama berada di dalam area (opsional: indikator waktu tinggal > X jam).

### B. Check-In & Check-Out Transportir (Alur Cepat Pos Jaga)
- Form Check-In ergonomis (mendukung navigasi keyboard/Enter cepat):
  - Pilih/cari **Perusahaan Transportir**.
  - Input/cari **No. Polisi Kendaraan**.
  - Input/cari **Nama Supir** & **No. KTP/SIM (NIK)** (opsional: nama kenek/pendamping).
  - Input **No. DO / Surat Jalan**, **Jenis Muatan / Keperluan**, **Tujuan / Gate**, **Catatan**.
  - Waktu masuk tercatat otomatis (timestamp sistem).
- **Validasi Blocklist Otomatis saat Check-In:**
  - Setiap kali operator mengetik/memilih **NIK/No. ID**, **Nama**, atau **No. Polisi**, sistem otomatis memeriksa tabel `blocklist` yang aktif.
  - Pencocokan: **exact match** untuk NIK/No. KTP/No. Polisi, dan **fuzzy/partial match** (peringatan mirip) untuk Nama.
  - Jika ditemukan kecocokan aktif:
    - Tampilkan **Modal Peringatan Merah** (jelas & tidak mudah terlewat) berisi: Nama, NIK, Alasan Blokir, Kategori/Tingkat Risiko, Masa Berlaku, dan Catatan.
    - Tombol utama: **"Tolak Masuk & Catat Kejadian"** (langsung menyimpan ke log dengan status `DITOLAK_TERBLOKIR`).
    - Tombol sekunder (hanya jika diizinkan): **"Override Admin"** yang meminta otorisasi password/PIN Admin + alasan wajib (tersimpan di `audit_trails` dan log berstatus `OVERRIDE_ADMIN`).
- Form Check-Out:
  - Daftar cepat semua transportir berstatus `DI_DALAM`.
  - Tombol **"Check-Out"** satu klik (opsional: input catatan keluar / no. segel / verifikasi).
  - Menghitung **durasi kunjungan** secara otomatis.

### C. Manajemen Blocklist (Daftar Blokir Orang Masuk)
- CRUD data Blocklist dengan kolom:
  - Nama Lengkap, Tipe Identitas (KTP/SIM/Paspor/Lainnya), Nomor Identitas, No. Telepon (opsional).
  - Perusahaan Transportir terkait (opsional) & No. Polisi terkait (opsional).
  - **Alasan Blokir** (kategori + deskripsi detail, misal: Pelanggaran K3, Kekerasan/Ancaman, Pencurian, Dokumen Palsu, Dilarang Manajemen, dll.).
  - **Tingkat Keparahan:** Rendah / Sedang / Tinggi / Kritis.
  - **Jenis Blokir:** `Permanen` atau `Sementara` (dengan tanggal mulai & tanggal berakhir otomatis).
  - **Status:** `Aktif` / `Dicabut` / `Kedaluwarsa`.
  - Lampiran foto wajah/bukti dokumen (opsional, disimpan lokal di folder data aplikasi).
- Fitur **Cabut Blokir (Unblock)** tidak menghapus data permanen (soft update), melainkan wajib mencatat alasan pencabutan, tanggal, dan user yang mencabut.
- Pencarian & filter cepat berdasarkan nama, NIK, transportir, status, atau tingkat keparahan.
- Import/Export daftar blocklist (CSV/Excel) untuk memudahkan migrasi data.

### D. Master Data
- **Perusahaan Transportir** (nama, kode, kontak, alamat, status aktif).
- **Personil / Supir** (riwayat kunjungan otomatis terhubung berdasarkan NIK).
- **Kendaraan** (no. polisi, jenis truk/armada, perusahaan transportir).
- **Pengaturan Gate / Pos & Kategori Alasan Blokir**.

### E. Riwayat Log, Laporan & Export
- Tabel riwayat lengkap dengan filter:
  - Rentang tanggal & jam.
  - Status (`DI_DALAM`, `SELESAI`, `DITOLAK_TERBLOKIR`, `OVERRIDE_ADMIN`).
  - Transportir, No. Polisi, Nama Supir, NIK, Petugas Gate.
- Export laporan ke **Excel (`.xlsx`)**, **CSV**, dan **PDF** (siap cetak).
- Laporan khusus **Insiden Percobaan Masuk Terblokir**.
- Opsional: cetak tiket/struk gate (thermal printer / PDF).

### F. Audit Trail, Backup & Keamanan
- Password user di-hash secara aman (bcrypt/scrypt/argon2).
- Semua aksi sensitif (tambah/edit/unblock blocklist, override admin, hapus/edit log, ubah user) dicatat di `audit_trails`.
- Fitur **Backup & Restore Database** lokal ke folder pilihan (atau flashdisk/shared drive) + pengingat backup berkala.

---

## 5. Rancangan Skema Database (SQLite)

```sql
-- Master user & autentikasi
users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT UNIQUE NOT NULL,
  password_hash TEXT NOT NULL,
  full_name TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('OPERATOR', 'ADMIN')),
  is_active INTEGER NOT NULL DEFAULT 1,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Master perusahaan transportir
transporters (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  code TEXT UNIQUE,
  name TEXT NOT NULL,
  contact_person TEXT,
  phone TEXT,
  address TEXT,
  is_active INTEGER NOT NULL DEFAULT 1,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Master supir / orang
drivers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  id_type TEXT DEFAULT 'KTP',
  id_number TEXT UNIQUE NOT NULL,
  full_name TEXT NOT NULL,
  phone TEXT,
  transporter_id INTEGER REFERENCES transporters(id),
  photo_path TEXT,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Master kendaraan
vehicles (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  plate_number TEXT UNIQUE NOT NULL,
  vehicle_type TEXT,
  transporter_id INTEGER REFERENCES transporters(id),
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Daftar blokir orang / armada
blocklist (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  full_name TEXT NOT NULL,
  id_type TEXT DEFAULT 'KTP',
  id_number TEXT,
  plate_number TEXT,
  transporter_name TEXT,
  category TEXT NOT NULL,
  reason TEXT NOT NULL,
  severity TEXT NOT NULL CHECK (severity IN ('LOW', 'MEDIUM', 'HIGH', 'CRITICAL')),
  block_type TEXT NOT NULL CHECK (block_type IN ('PERMANENT', 'TEMPORARY')),
  start_date DATE NOT NULL,
  end_date DATE,
  status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'LIFTED', 'EXPIRED')),
  photo_path TEXT,
  evidence_note TEXT,
  created_by INTEGER REFERENCES users(id),
  lifted_by INTEGER REFERENCES users(id),
  lifted_at DATETIME,
  lifted_reason TEXT,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Log keluar-masuk transportir
access_logs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  log_code TEXT UNIQUE NOT NULL,
  transporter_id INTEGER REFERENCES transporters(id),
  transporter_name TEXT NOT NULL,
  driver_id INTEGER REFERENCES drivers(id),
  driver_name TEXT NOT NULL,
  driver_id_number TEXT NOT NULL,
  helper_name TEXT,
  plate_number TEXT NOT NULL,
  do_number TEXT,
  cargo_type TEXT,
  purpose TEXT,
  gate_name TEXT,
  check_in_at DATETIME NOT NULL,
  check_out_at DATETIME,
  status TEXT NOT NULL CHECK (status IN ('INSIDE', 'COMPLETED', 'DENIED_BLOCKED', 'OVERRIDE_ADMIN')),
  matched_blocklist_id INTEGER REFERENCES blocklist(id),
  override_by INTEGER REFERENCES users(id),
  override_reason TEXT,
  notes TEXT,
  operator_in_id INTEGER REFERENCES users(id),
  operator_out_id INTEGER REFERENCES users(id),
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- Jejak audit
audit_trails (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER REFERENCES users(id),
  action TEXT NOT NULL,
  entity_type TEXT NOT NULL,
  entity_id INTEGER,
  old_value TEXT,
  new_value TEXT,
  note TEXT,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
```

> Tambahkan index pada `blocklist(id_number)`, `blocklist(plate_number)`, `blocklist(full_name)`, `access_logs(check_in_at)`, `access_logs(status)`, dan `access_logs(plate_number)` agar pencarian tetap instan meski data mencapai puluhan ribu baris.

---

## 6. Desain UI/UX
- **Bahasa antarmuka:** Bahasa Indonesia yang jelas dan singkat.
- **Tata letak:** Sidebar navigasi di kiri dengan menu:
  1. Dashboard
  2. Check-In / Check-Out
  3. Daftar Sedang di Dalam
  4. Riwayat Log
  5. Blocklist (Daftar Blokir) *(tampilkan badge jumlah aktif)*
  6. Master Data
  7. Laporan & Export
  8. Audit Trail & Pengaturan *(khusus Admin)*
- **Skema warna status (konsisten & kontras tinggi):**
  - Hijau: `SELESAI` / Aman (tidak terblokir)
  - Biru/Kuning: `DI_DALAM` / Peringatan nama mirip
  - Merah tegas: `DITOLAK_TERBLOKIR` / Orang terblokir aktif
  - Oranye/Ungu: `OVERRIDE_ADMIN`
- **Responsif di layar desktop standar (1366×768 ke atas)** dan nyaman dipakai di pos jaga (font jelas, tombol besar, kontras baik).

---

## 7. Persyaratan Non-Fungsional
- **Offline-first:** Semua fitur inti berjalan 100% tanpa internet.
- **Keandalan data:** Gunakan transaksi SQLite untuk operasi check-in, check-out, override, dan perubahan blocklist.
- **Validasi ketat:** Input wajib divalidasi di frontend dan backend/main process (normalisasi No. Polisi huruf kapital tanpa spasi berlebih, normalisasi NIK trim angka/teks).
- **Data awal (seed):** Sediakan 1 akun Admin default (`admin`, wajib ganti password saat login pertama atau konfigurasi awal), 1 akun Operator demo, serta beberapa contoh data transportir, log, dan blocklist (opsional untuk testing).
- **Packaging Windows:** Sertakan konfigurasi build installer Windows (`.exe`) serta GitHub Actions workflow (`windows-latest`) bila diperlukan.

---

## 8. Tahapan Output yang Diharapkan
1. Buat **struktur folder proyek** yang rapi dan modular (pisahkan UI, state/service, database/repository, dan validasi).
2. Implementasikan **database layer + migrasi + seed** terlebih dahulu.
3. Implementasikan **autentikasi & manajemen role**.
4. Implementasikan **logika pengecekan Blocklist** (termasuk exact match NIK/Plat, fuzzy match Nama, dan cek kedaluwarsa otomatis blokir sementara).
5. Implementasikan **UI lengkap** untuk seluruh menu utama.
6. Implementasikan **export Excel/CSV/PDF** dan **backup/restore database**.
7. Sertakan **unit test / checklist verifikasi** untuk skenario kritis (check-in normal, check-in orang terblokir, override admin, unblock, check-out, dan filter laporan).
8. Tuliskan **`README.md`** berisi cara menjalankan di mode development dan cara mem-build installer Windows (`.exe`).

---

## 9. Kriteria Selesai (Acceptance Criteria)
- [ ] Operator bisa check-in dan check-out transportir dalam < 20 detik.
- [ ] Check-in dengan NIK atau No. Polisi yang ada di Blocklist aktif **langsung terdeteksi** dan menampilkan peringatan merah sebelum data disimpan sebagai masuk.
- [ ] Percobaan masuk terblokir tercatat otomatis dengan status `DITOLAK_TERBLOKIR`.
- [ ] Override oleh Admin wajib memasukkan kredensial Admin + alasan, dan tercatat di `audit_trails`.
- [ ] Blocklist sementara otomatis berstatus kedaluwarsa saat melewati `end_date`.
- [ ] Data blocklist tidak bisa hilang permanen tanpa jejak; pencabutan blokir wajib berstatus `LIFTED` dengan alasan.
- [ ] Export Excel/CSV/PDF berfungsi sesuai filter aktif.
- [ ] Backup & restore database SQLite berjalan tanpa merusak data.
