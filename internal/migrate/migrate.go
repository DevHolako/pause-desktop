// Package migrate nettoie ce que la version Electron laisse après la migration
// (voir build/windows/installer.nsi).
package migrate

import (
	"log"
	"os"
	"path/filepath"
)

// Cleanup supprime, une fois la version Go démarrée avec succès :
//   - la sauvegarde de l'application Electron (Programs\Pause-electron-backup) ;
//   - les installateurs téléchargés par electron-updater ;
//   - les caches Chromium d'Electron dans le dossier de données.
//
// Rien n'est supprimé si la version Electron est encore installée. Les données
// (state.json, history.sqlite) et leur copie backup-electron/ sont conservées.
func Cleanup(localAppData, dataDir string) {
	if localAppData == "" {
		return
	}
	programs := filepath.Join(localAppData, "Programs")
	if exists(filepath.Join(programs, "pause-salat-desktop", "Pause.exe")) {
		log.Printf("[migration] version Electron encore installée : rien n'est supprimé")
		return
	}

	// Sauvegarde de l'application Electron, reconnue à ses fichiers propres.
	backup := filepath.Join(programs, "Pause-electron-backup")
	if exists(filepath.Join(backup, "Pause.exe")) && exists(filepath.Join(backup, "resources")) &&
		exists(filepath.Join(backup, "LICENSE.electron.txt")) {
		remove(backup, "sauvegarde de la version Electron")
	}

	remove(filepath.Join(localAppData, "pause-salat-desktop-updater"), "cache electron-updater")

	if dataDir == "" {
		return
	}
	for _, name := range []string{
		"Cache", "Code Cache", "GPUCache", "DawnGraphiteCache", "DawnWebGPUCache", "GrShaderCache",
		"GPUPersistentCache", "blob_storage", "Shared Dictionary", "DIPS", "DIPS-wal",
	} {
		remove(filepath.Join(dataDir, name), "")
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func remove(p, what string) {
	if !exists(p) {
		return
	}
	if err := os.RemoveAll(p); err != nil {
		log.Printf("[migration] suppression de %s impossible : %v", p, err)
	} else if what != "" {
		log.Printf("[migration] %s supprimé(e) : %s", what, p)
	}
}
