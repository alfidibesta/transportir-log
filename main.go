package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"transportir-log/internal/api"
	"transportir-log/internal/auth"
	"transportir-log/internal/backup"
	"transportir-log/internal/db"
)

// version adalah versi aplikasi. Samakan dengan winres/winres.json dan README.
var version = "1.1.0"

//go:embed web/static/*
var embeddedFiles embed.FS

func main() {
	port := flag.Int("port", 0, "Port HTTP lokal (0 = otomatis)")
	headless := flag.Bool("headless", false, "Jalankan tanpa membuka jendela aplikasi")
	dataDirFlag := flag.String("data-dir", "", "Folder penyimpanan database & backup (default: di sebelah .exe)")
	flag.Parse()

	baseDir := *dataDirFlag
	if baseDir == "" {
		exe, err := os.Executable()
		if err != nil {
			baseDir = "."
		} else {
			baseDir = filepath.Dir(exe)
		}
	}

	dbPath := filepath.Join(baseDir, "data", "transportir.db")
	defaultBackupDir := filepath.Join(baseDir, "backups")

	store, err := db.Open(dbPath)
	if err != nil {
		log.Fatalf("Gagal membuka database: %v", err)
	}
	defer func() { _ = store.Close() }()

	authMgr := auth.NewManager(12 * time.Hour)
	backupMgr := backup.NewManager(store, defaultBackupDir)
	backupMgr.Start()
	defer backupMgr.Stop()

	staticFS, err := fs.Sub(embeddedFiles, "web/static")
	if err != nil {
		log.Fatalf("Gagal memuat aset UI: %v", err)
	}

	srv := api.NewServer(store, authMgr, backupMgr, staticFS)

	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("Gagal membuka port lokal %s: %v", addr, err)
	}
	url := "http://" + ln.Addr().String()

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Transportir Log & Blocklist v%s berjalan di %s", version, url)
		log.Printf("Database: %s", dbPath)
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server error: %v", err)
		}
	}()

	if !*headless {
		go func() {
			time.Sleep(350 * time.Millisecond)
			openAppWindow(url)
		}()
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
}

func openAppWindow(url string) {
	switch runtime.GOOS {
	case "windows":
		// Prioritaskan Edge / Chrome mode aplikasi agar tampil seperti desktop app native
		candidates := []string{
			filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), "Google", "Chrome", "Application", "chrome.exe"),
		}
		for _, bin := range candidates {
			if bin == "" {
				continue
			}
			if _, err := os.Stat(bin); err == nil {
				cmd := exec.Command(bin, "--app="+url, "--window-size=1366,820")
				if err := cmd.Start(); err == nil {
					return
				}
			}
		}
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		_ = exec.Command("open", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}
