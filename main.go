// Pause : suivi de la journée de travail, des pauses et des horaires de prière
// (réécriture Go/Wails de pause-desktop). L'interface (frontend/) est celle de la
// version Electron, servie telle quelle ; frontend/bridge.js remplace le preload.
package main

import (
	"embed"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"github.com/DevHolako/pause-desktop-go/internal/app"
)

// Version est injectée à la compilation : -ldflags "-X main.Version=2.0.0".
var Version = "dev"

//go:embed all:frontend
var frontend embed.FS

//go:embed build/icon.png
var appIcon []byte

const maxLogSize = 2 << 20

func main() {
	dataDir, devMode := dataDirectory()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		log.Fatal(err)
	}
	setupLog(filepath.Join(dataDir, "pause.log"))
	log.Printf("Pause %s — données : %s", Version, dataDir)

	assets, err := fs.Sub(frontend, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	tray, _ := fs.ReadFile(assets, "renderer/tray.png")
	if len(tray) == 0 {
		tray, _ = fs.ReadFile(assets, "renderer/icon.png")
	}
	if err := app.Run(app.Options{
		Version:  Version,
		Assets:   assets,
		Icon:     appIcon,
		TrayIcon: tray,
		DataDir:  dataDir,
		DevMode:  devMode,
		Args:     os.Args[1:],
	}); err != nil {
		log.Fatal(err)
	}
}

// dataDirectory : %APPDATA%\Pause (mêmes fichiers que la version Electron).
// PAUSE_DATA_DIR permet de tester sur une copie sans toucher aux vraies données.
func dataDirectory() (string, bool) {
	if dir := os.Getenv("PAUSE_DATA_DIR"); dir != "" {
		return dir, true
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "Pause"), false
}

func setupLog(file string) {
	if st, err := os.Stat(file); err == nil && st.Size() > maxLogSize {
		os.Rename(file, file+".old")
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	// Fichier seul : un exécutable -H windowsgui lancé par Windows n'a pas de stderr,
	// et io.MultiWriter s'arrêterait à la première écriture en échec.
	log.SetOutput(f)
}
