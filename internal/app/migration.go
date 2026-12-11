package app

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Migration depuis la version Electron (voir build/windows/installer.nsi) :
//  1. l'installateur déplace l'ancienne application dans Pause-electron-backup, installe
//     cette version, la lance et attend le fichier go-ready ;
//  2. sans go-ready dans les 90 s, il restaure la version Electron ;
//  3. après 5 minutes de fonctionnement normal, l'application supprime les caches
//     qu'Electron laissait derrière lui. La sauvegarde de l'application Electron
//     (Programs\Pause-electron-backup), les données (state.json, history.sqlite) et leur
//     copie backup-electron/ sont conservées : une version ultérieure supprimera la
//     sauvegarde une fois la version Go confirmée.

const (
	readyFile          = "go-ready"
	electronCleanupAge = 5 * time.Minute
)

var readyOnce sync.Once

// pageReady : appelé par chaque page une fois le pont prêt ; la fenêtre principale
// confirme que l'interface (WebView2 + pont) fonctionne.
func (a *App) pageReady(window string) {
	if window != "main" {
		return
	}
	readyOnce.Do(func() {
		marker := filepath.Join(a.opts.DataDir, readyFile)
		content := fmt.Sprintf("%s %s\n", a.opts.Version, time.Now().Format(time.RFC3339))
		if err := os.WriteFile(marker, []byte(content), 0o644); err != nil {
			log.Printf("[migration] écriture de %s impossible : %v", marker, err)
		}
		if a.opts.DevMode {
			return
		}
		time.AfterFunc(electronCleanupAge, a.cleanupElectron)
	})
}

func localAppData() string { return os.Getenv("LOCALAPPDATA") }

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// cleanupElectron supprime les caches de l'application Electron, seulement si elle
// n'est plus installée.
func (a *App) cleanupElectron() {
	if a.quitting.Load() || localAppData() == "" {
		return
	}
	programs := filepath.Join(localAppData(), "Programs")
	if exists(filepath.Join(programs, "pause-salat-desktop", "Pause.exe")) {
		log.Printf("[migration] version Electron encore installée : rien n'est supprimé")
		return
	}

	// Installateurs téléchargés par electron-updater.
	updaterCache := filepath.Join(localAppData(), "pause-salat-desktop-updater")
	if exists(updaterCache) {
		if err := os.RemoveAll(updaterCache); err == nil {
			log.Printf("[migration] cache electron-updater supprimé")
		}
	}

	// Caches Chromium d'Electron dans le dossier de données (jamais les données elles-mêmes).
	for _, name := range []string{
		"Cache", "Code Cache", "GPUCache", "DawnGraphiteCache", "DawnWebGPUCache", "GrShaderCache",
		"GPUPersistentCache", "blob_storage", "Shared Dictionary", "DIPS", "DIPS-wal",
	} {
		p := filepath.Join(a.opts.DataDir, name)
		if exists(p) {
			if err := os.RemoveAll(p); err != nil {
				log.Printf("[migration] suppression de %s impossible : %v", p, err)
			}
		}
	}
}
