# Transportir Log & Blocklist (Aplikasi Desktop Windows)

Aplikasi desktop **ringan, single-file `.exe`, offline-first** untuk manajemen log keluar-masuk transportir dan **daftar blokir (blocklist) orang masuk**, lengkap dengan **auto-backup database otomatis**.

> **Download Aplikasi (`.exe`) — Versi 1.3.2:** Buka halaman [**Releases → v1.3.2**](https://github.com/alfidibesta/transportir-log/releases/latest) atau unduh langsung dari [`dist/transportir-log.exe`](dist/transportir-log.exe).
> **Spesifikasi / Draft Prompt (`.md`):** [`docs/draft-prompt-log-transportir.md`](docs/draft-prompt-log-transportir.md).

---

## Ringkasan Fitur
- **Ringan & Tanpa Install Runtime:** Dibangun dengan **Go + SQLite pure-Go (`modernc.org/sqlite`)** dan antarmuka HTML/CSS/JS yang di-embed langsung ke dalam satu file `.exe` (~11 MB). Tidak butuh Electron, Python, Node.js, atau internet.
- **100% Offline (1 PC):** Semua data tersimpan lokal di `data/transportir.db` di sebelah file `.exe`.
- **Deteksi Blocklist Real-Time:**
  - Exact match untuk **NIK/No. KTP/SIM** dan **No. Polisi Kendaraan** (dinormalisasi otomatis tanpa spasi/kapital).
  - Peringatan kemiripan berdasarkan **Nama Supir**.
  - Modal peringatan merah tegas dengan pilihan **Tolak Masuk & Catat Log (`DENIED_BLOCKED`)** atau **Override Admin (`OVERRIDE_ADMIN`)** yang wajib memasukkan username/password Admin + alasan dan tercatat di Audit Trail.
  - Blokir sementara otomatis menjadi **KEDALUWARSA (`EXPIRED`)** saat melewati tanggal berakhir.
  - Pencabutan blokir (Unblock) bersifat soft-update (`LIFTED`) — riwayat tidak hilang dan wajib menyertakan alasan.
- **Auto-Backup Otomatis & Restore Aman:**
  - Auto-backup saat aplikasi dibuka (`auto-startup`) dan berkala (default setiap 60 menit).
  - Retention otomatis menghapus file backup terlama (default simpan 30 file terakhir).
  - Folder tujuan backup dapat diarahkan ke drive lain / USB / folder cloud-sync (mis. `D:\BackupTransportir`).
  - Restore database otomatis membuat backup pengaman (`pre-restore`) sebelum menimpa database aktif.
- **Export & Import CSV/Excel (+ Template):**
  - Export laporan log & blocklist dilengkapi UTF-8 BOM sehingga langsung rapi saat dibuka di Microsoft Excel Windows.
  - Admin dapat mengunduh **Template CSV** dan melakukan **Import CSV** massal untuk **Blocklist Orang** dan **Perusahaan Transportir** (mendukung pemisah `,` maupun `;` dari Excel Indonesia).
- **Keamanan Akun & Kelola Pengguna:**
  - Password bawaan (`admin123` / `operator123`) **wajib diganti saat login pertama**. Aplikasi memblokir menu lain sampai password diganti.
  - Setiap pengguna dapat mengganti password sendiri lewat tombol **Password** di sidebar atau **Ganti Password Saya** di menu **Master Data → Akun Pengguna**. Password baru minimal 8 karakter dan tidak boleh memakai password bawaan.
  - Admin dapat **menonaktifkan** (sesi langsung berakhir dan tidak bisa login), **mengaktifkan kembali**, dan **menghapus** akun pengguna. Akun baru atau hasil reset password Admin wajib ganti password saat login berikutnya.
- **Cegah Check-In Ganda:** Jika NIK atau No. Polisi masih berstatus **DI DALAM** (belum Check-Out), Check-In menampilkan peringatan berisi data log aktif. Petugas dapat memilih **Batal** atau **Lanjut Check-In**. Pilihan lanjut tercatat di Audit Trail (`CHECKIN_DUPLICATE_CONFIRMED`).
- **Edit Master Data (Admin):** Di menu **Master Data**, Admin dapat mengedit data **Perusahaan Transportir**, **Supir**, dan **Kendaraan** (tombol **Edit**). Operator hanya dapat melihat. Setiap edit tercatat di Audit Trail (`UPDATE_TRANSPORTER`, `UPDATE_DRIVER`, `UPDATE_VEHICLE`) lengkap dengan nilai lama dan baru.
- **Check-Out Wajib Keterangan & Edit Catatan:**
  - Setiap Check-Out wajib mengisi **Keterangan Check-Out** (mis. kondisi segel atau barang). Server menolak Check-Out tanpa keterangan.
  - Catatan log bisa diubah setelah Check-In disimpan lewat tombol **Edit Catatan** di halaman **Riwayat Log**. Catatan kosong mengosongkan catatan.
  - Perubahan catatan dan Check-Out tercatat di **Audit Trail** (`UPDATE_LOG_NOTES` dan `CHECKOUT`).
- **Antarmuka Modern WinUI 3 Terang:** Sidebar menu dapat di-minimize/expand, dilengkapi **Global Search** di topbar, pencarian di setiap halaman, **Pagination** di seluruh tabel data (`10 / 25 / 50 / 100` baris/halaman), serta halaman **Tutorial / Panduan** langsung di dalam aplikasi.

---

## Cara Install di PC Windows
Aplikasi ini bersifat **portable** (tidak perlu wizard installer):

1. Unduh file **`transportir-log.exe`** dari [Releases](https://github.com/alfidibesta/transportir-log/releases/latest) (atau folder `dist/`).
2. Buat folder khusus di PC Windows, misalnya:
   ```text
   C:\Apps\TransportirLog\
   ```
3. Pindahkan `transportir-log.exe` ke folder tersebut.
4. Klik dua kali **`transportir-log.exe`**.
   - Jika muncul peringatan **Windows Defender SmartScreen** (*Windows protected your PC*), klik **More info → Run anyway** (karena file belum menggunakan code-signing certificate berbayar).
   - Aplikasi otomatis membuat folder `data/` dan `backups/` di sebelah file `.exe`.
   - Jendela aplikasi terbuka otomatis dalam mode desktop app menggunakan Microsoft Edge atau Google Chrome yang ada di Windows.
5. *(Opsional)* Buat shortcut di Desktop: klik kanan `transportir-log.exe` → **Send to → Desktop (create shortcut)**.
6. *(Opsional)* Jalankan otomatis saat PC nyala: tekan `Win + R`, ketik `shell:startup`, lalu taruh shortcut `transportir-log.exe` di sana.

---

## Akun Login Awal & Data Demo
Saat pertama kali dijalankan, database otomatis dibuat dengan akun awal:

| Role | Username | Password | Hak Akses |
| :--- | :--- | :--- | :--- |
| **Administrator** | `admin` | `admin123` | Akses penuh (Blocklist, Override, Backup/Restore, User, Pengaturan, Audit Trail) |
| **Operator Pos** | `operator` | `operator123` | Check-In/Check-Out, lihat log, cek blocklist |

> **Penting:** Password bawaan wajib diganti saat login pertama. Setelah login, aplikasi langsung meminta password baru sebelum menu lain bisa dipakai.

**Contoh data awal (untuk pengujian):**
- **Blocklist Aktif (Permanen, Kritis):** `Rudi Hartono` — NIK `3201019901850099` / Plat `B9999ZZZ`
- **Blocklist Aktif (Sementara, Tinggi):** `Agus Setiawan` — SIM `880412345678`
- 3 Perusahaan Transportir contoh, 2 Supir, 3 Kendaraan, dan 2 Log contoh.

---

## Panduan Mengelola (Manage) Aplikasi

### 1. Struktur Folder Data
Setelah aplikasi berjalan, struktur folder di PC Anda akan seperti ini:
```text
C:\Apps\TransportirLog\
├── transportir-log.exe      # File aplikasi utama
├── data\
│   └── transportir.db       # Database SQLite utama (JANGAN dihapus manual)
└── backups\
    ├── transportir-auto-startup-YYYY-MM-DD_HH-mm-ss.db
    ├── transportir-auto-YYYY-MM-DD_HH-mm-ss.db
    └── transportir-manual-YYYY-MM-DD_HH-mm-ss.db
```

### 2. Mengelola Auto-Backup & Restore
1. Login sebagai **Admin**, lalu buka menu **Backup & Pengaturan**.
2. Atur parameter sesuai kebutuhan:
   - **Aktifkan Auto-Backup Otomatis** (centang).
   - **Interval Auto-Backup:** 15 / 30 / 60 / 180 / 360 / 1440 menit.
   - **Simpan Maksimal Jumlah Backup:** misalnya `30` file terakhir.
   - **Folder Tujuan Backup:** ubah ke drive lain (mis. `D:\BackupTransportir` atau folder Google Drive/OneDrive) agar aman jika harddisk utama rusak.
3. Klik **Simpan Pengaturan**.
4. Untuk backup manual kapan saja, klik **Backup Sekarang**.
5. Untuk **Restore**, klik tombol **Restore** di salah satu baris riwayat backup (atau upload file `.db` dari luar). Sistem otomatis membuat file `pre-restore` sebelum menimpa data.

### 3. Mengelola Daftar Blocklist Orang Masuk
- **Tambah Blocklist (Admin):** Menu **Blocklist Orang → + Tambah Blocklist**. Isi nama, tipe & nomor identitas (NIK/SIM sangat disarankan), no. polisi opsional, kategori pelanggaran, tingkat risiko, jenis blokir (**Permanen** atau **Sementara**), dan alasan.
- **Ubah Data:** Klik **Edit** pada baris yang diinginkan.
- **Cabut Blokir (Unblock):** Klik **Cabut Blokir** dan wajib isi alasan. Data tidak hilang — status berubah menjadi `DICABUT` dan tercatat di **Audit Trail**.
- **Export Blocklist:** Klik **Export CSV** untuk arsip Excel.
- **Import Massal Blocklist (Admin):** Klik **Template CSV** untuk mengunduh contoh format, isi di Excel, lalu klik **Import CSV**.

### 4. Mengelola Akun & Master Data
- **Transportir:** Menu **Master Data → Perusahaan Transportir** (tambah/edit/hapus/import CSV massal + **Template CSV** oleh Admin).
- **Supir & Kendaraan:** Terisi otomatis setiap ada Check-In baru. Admin dapat menyesuaikan data lewat tombol **Edit** di tab **Data Supir** dan **Data Kendaraan**. Semua edit tercatat di **Audit Trail**.
- **Akun Pengguna:** Menu **Master Data → Akun Pengguna** (khusus Admin) untuk menambah akun operator pos atau admin baru, menonaktifkan/mengaktifkan kembali akun, serta menghapus akun. Tombol **Ganti Password Saya** di menu yang sama dipakai untuk mengganti password sendiri (semua pengguna juga bisa memakai tombol **Password** di pojok kiri bawah sidebar).

### 5. Export Laporan, Pencarian, Pagination & Tutorial
1. **Export Laporan Harian / Bulanan:** Buka menu **Riwayat Log**, atur filter (**Status**, **Dari Tanggal**, **Sampai Tanggal**, atau kata kunci), lalu klik **Export CSV/Excel** (UTF-8 BOM).
2. **Pencarian Cepat & Sidebar:** Gunakan **Global Search** di topbar (tekan `Enter` untuk langsung mencari di **Riwayat Log**) atau kolom pencarian di masing-masing halaman. Klik ikon garis tiga (`≡`) di sudut kiri atas untuk minimize/expand sidebar.
3. **Pagination Tabel:** Semua tabel data (**Sedang di Dalam**, **Riwayat Log**, **Blocklist**, **Master Data**, dan **Audit Trail**) dilengkapi pilihan jumlah baris per halaman (`10 / 25 / 50 / 100`) serta tombol navigasi **Sebelumnya / Berikutnya**.
4. **Tutorial di Dalam Aplikasi:** Operator maupun Admin dapat membuka menu **Tutorial / Panduan** di sidebar kapan saja untuk melihat alur kerja harian, penanganan blocklist/override, panduan import CSV, dan backup/restore.

### 6. Mengedit Catatan & Check-Out Wajib Keterangan
1. Setelah Check-In disimpan, buka menu **Riwayat Log**.
2. Klik tombol **Edit Catatan** di kolom **Aksi** pada baris log yang diinginkan, ubah catatannya, lalu klik **Simpan Catatan**. Mengosongkan catatan akan menghapus catatan tersebut.
3. Saat kendaraan keluar, klik **Check-Out** dari panel **Check-Out Cepat** atau menu **Sedang di Dalam**.
4. Isi **Keterangan Check-Out** (wajib), lalu klik **Simpan Check-Out**. Keterangan disimpan bersama catatan dan tercatat di **Audit Trail**.

### 7. Cara Update Versi Aplikasi (`.exe` Baru)
Data Anda aman karena terpisah di folder `data/` dan `backups/`:
1. Tutup aplikasi yang sedang berjalan.
2. Buat backup manual (atau salin folder `data/` untuk jaga-jaga).
3. Ganti file `transportir-log.exe` lama dengan versi baru.
4. Jalankan kembali `transportir-log.exe` — semua data lama tetap utuh.

### 8. Menghentikan / Memindahkan Aplikasi ke PC Lain
- **Tutup aplikasi:** Tutup jendela aplikasi (atau hentikan proses `transportir-log.exe` dari Task Manager jika masih berjalan di background).
- **Pindah ke PC lain:** Salin seluruh folder `C:\Apps\TransportirLog\` (termasuk folder `data/` dan `backups/`) ke PC baru, lalu jalankan `transportir-log.exe`.

---

## Riwayat Versi
- **v1.3.2** — Cegah data blocklist ganda saat tambah atau ubah lewat form manual (`POST /api/blocklist` dan `PUT /api/blocklist/{id}`), dengan aturan duplikat yang sama seperti import CSV. Lihat [catatan rilis v1.3.2](docs/releases/v1.3.2.md).
- **v1.3.1** — Perbaikan blocklist: normalisasi NIK/No. Polisi kini membuang spasi, titik, dan tanda hubung; import CSV blocklist melewati data duplikat (aktif maupun di dalam file yang sama). Lihat [catatan rilis v1.3.1](docs/releases/v1.3.1.md).
- **v1.3.0** — Cegah Check-In ganda untuk NIK atau No. Polisi yang masih berstatus DI DALAM (peringatan dengan pilihan Lanjut atau Batal), Admin dapat mengedit master data transportir/supir/kendaraan, dan audit trail untuk setiap edit master data. Lihat [catatan rilis v1.3.0](docs/releases/v1.3.0.md).
- **v1.2.0** — Wajib ganti password bawaan saat login pertama untuk Admin dan Operator, tombol ganti password sendiri, Admin dapat menonaktifkan dan menghapus akun pengguna, password baru minimal 8 karakter. Lihat [catatan rilis v1.2.0](docs/releases/v1.2.0.md).
- **v1.1.1** — Ikon aplikasi (`.exe`, favicon, logo di halaman login & sidebar), update Go ke 1.27.5, update dependensi. Lihat [catatan rilis v1.1.1](docs/releases/v1.1.1.md).
- **v1.1.0** — Edit catatan setelah Check-In, Check-Out wajib keterangan, Import CSV + Template, Pagination tabel, Tutorial di dalam aplikasi, dan detail file `.exe` (versi file, nama produk, versi produk, hak cipta, bahasa). Lihat [catatan rilis v1.1.0](docs/releases/v1.1.0.md).
- **v1.0.0** — Rilis awal: Check-In/Check-Out, blocklist real-time, override admin, auto-backup & restore, export CSV.

## Cara Build Ulang dari Source Code (Developer)
Prasyarat: Go 1.27.5+.

```bash
# Jalankan pengujian integrasi
go test -v ./...

# Build file Windows .exe (tanpa jendela console hitam)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-H=windowsgui -s -w" -o dist/transportir-log.exe .
```

Detail file `.exe` (versi file, nama produk, versi produk, hak cipta, bahasa) dan ikon aplikasi diatur di [`winres/winres.json`](winres/winres.json) dan sudah tertanam di `rsrc_windows_amd64.syso`. Sumber ikon: [`winres/icon.ico`](winres/icon.ico) (dibuat dari [`winres/icon.png`](winres/icon.png), ukuran 16–256 px). Jika detail atau ikon diubah, buat ulang file resource sebelum build:

```bash
go install github.com/tc-hib/go-winres@latest
$(go env GOPATH)/bin/go-winres make --in winres/winres.json --arch amd64 --out rsrc
```

Saat versi di `main.go` dinaikkan dan di-push ke `main`, workflow [`.github/workflows/release.yml`](.github/workflows/release.yml) otomatis membuild `.exe` dan membuat GitHub Release baru dengan tag `v<versi>` jika rilis tersebut belum ada.
