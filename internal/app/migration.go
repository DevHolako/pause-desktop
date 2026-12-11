package app

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/DevHolako/pause-desktop-go/internal/migrate"
)

// Migration depuis la version Electron (voir build/windows/installer.nsi) :
//  1. l'installateur déplace l'ancienne application dans Pause-electron-backup, installe
//     cette version, la lance et attend le fichier go-ready ;
//  2. sans go-ready dans les 90 s, il restaure la version Electron ;
//  3. après 5 minutes de fonctionnement normal, l'application supprime la sauvegarde
//     Electron et ses caches (voir internal/migrate). Les données (state.json,
//     history.sqlite) et leur copie backup-electron/ sont conservées.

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

func (a *App) cleanupElectron() {
	if a.quitting.Load() {
		return
	}
	migrate.Cleanup(os.Getenv("LOCALAPPDATA"), a.opts.DataDir)
}
