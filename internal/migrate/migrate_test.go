package migrate

import (
	"os"
	"path/filepath"
	"testing"
)

func touch(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (local, data string) {
	root := t.TempDir()
	local, data = filepath.Join(root, "Local"), filepath.Join(root, "Roaming", "Pause")
	b := filepath.Join(local, "Programs", "Pause-electron-backup")
	touch(t, filepath.Join(b, "Pause.exe"))
	touch(t, filepath.Join(b, "LICENSE.electron.txt"))
	touch(t, filepath.Join(b, "resources", "app.asar"))
	touch(t, filepath.Join(b, "_migration", "uninstall.reg"))
	touch(t, filepath.Join(local, "pause-salat-desktop-updater", "pending", "Pause-Setup-2.0.0.exe"))
	touch(t, filepath.Join(local, "Programs", "Pause", "Pause.exe"))
	for _, f := range []string{"state.json", "history.sqlite", "pause.log", "backup-electron/history.sqlite", "GPUCache/data_0", "Code Cache/js/index", "Local Storage/leveldb/LOG"} {
		touch(t, filepath.Join(data, f))
	}
	return local, data
}

func TestCleanupRemovesLeftoversKeepsData(t *testing.T) {
	local, data := fixture(t)
	Cleanup(local, data)
	for _, gone := range []string{
		filepath.Join(local, "Programs", "Pause-electron-backup"),
		filepath.Join(local, "pause-salat-desktop-updater"),
		filepath.Join(data, "GPUCache"),
		filepath.Join(data, "Code Cache"),
	} {
		if exists(gone) {
			t.Errorf("devrait être supprimé : %s", gone)
		}
	}
	for _, kept := range []string{
		filepath.Join(local, "Programs", "Pause", "Pause.exe"),
		filepath.Join(data, "state.json"),
		filepath.Join(data, "history.sqlite"),
		filepath.Join(data, "pause.log"),
		filepath.Join(data, "backup-electron", "history.sqlite"),
		filepath.Join(data, "Local Storage"),
	} {
		if !exists(kept) {
			t.Errorf("devrait être conservé : %s", kept)
		}
	}
}

func TestCleanupKeepsEverythingWhileElectronInstalled(t *testing.T) {
	local, data := fixture(t)
	touch(t, filepath.Join(local, "Programs", "pause-salat-desktop", "Pause.exe"))
	Cleanup(local, data)
	for _, kept := range []string{
		filepath.Join(local, "Programs", "Pause-electron-backup", "Pause.exe"),
		filepath.Join(local, "pause-salat-desktop-updater"),
		filepath.Join(data, "GPUCache"),
	} {
		if !exists(kept) {
			t.Errorf("devrait être conservé : %s", kept)
		}
	}
}

func TestCleanupLeavesUnrecognisedBackupFolder(t *testing.T) {
	local, data := fixture(t)
	b := filepath.Join(local, "Programs", "Pause-electron-backup")
	os.Remove(filepath.Join(b, "LICENSE.electron.txt"))
	Cleanup(local, data)
	if !exists(filepath.Join(b, "Pause.exe")) {
		t.Error("un dossier qui n'est pas une installation Electron ne doit pas être supprimé")
	}
}
