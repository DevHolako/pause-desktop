package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/DevHolako/pause-desktop-go/internal/export"
	"github.com/DevHolako/pause-desktop-go/internal/history"
	"github.com/DevHolako/pause-desktop-go/internal/syncer"
	"github.com/DevHolako/pause-desktop-go/internal/updater"
)

// Bridge : méthodes appelées par frontend/bridge.js (équivalent des canaux IPC Electron).
// Les noms sont référencés tels quels côté JavaScript.
type Bridge struct {
	app *App
}

// keyList lit l'argument « keys » de chrome.storage : null, une clé ou une liste.
func keyList(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil {
		return nil, errors.New("clés de stockage invalides")
	}
	return many, nil
}

// ---------------------------------------------------------------- Stockage

func (b *Bridge) StoreGet(keys json.RawMessage) (map[string]json.RawMessage, error) {
	list, err := keyList(keys)
	if err != nil {
		return nil, err
	}
	return b.app.store.Get(list), nil
}

func (b *Bridge) StoreSet(values map[string]json.RawMessage) error {
	_, err := b.app.store.Set(values)
	return err
}

func (b *Bridge) StoreRemove(keys json.RawMessage) error {
	list, err := keyList(keys)
	if err != nil {
		return err
	}
	_, err = b.app.store.Remove(list)
	return err
}

// ---------------------------------------------------------------- Messages (chrome.runtime.sendMessage)

// RuntimeMessage : chrome.runtime.sendMessage. Le type est lu d'abord, puis les champs
// propres à chaque message, avec la même tolérance que le JavaScript.
func (b *Bridge) RuntimeMessage(raw json.RawMessage) (any, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		log.Printf("[message] illisible : %v (%.200s)", err, raw)
		return nil, nil
	}
	var fields map[string]json.RawMessage
	json.Unmarshal(raw, &fields)
	a := b.app
	switch head.Type {
	case "salat:ensure":
		var force any
		json.Unmarshal(fields["force"], &force)
		return a.ensureSalatDay(jsTruthy(force)), nil
	case "pause:stop":
		return a.endPauseNow(), nil
	case "pause:quickAdd":
		return a.addQuickPause(jsNumber(fields["mins"])), nil
	case "history:saveDay":
		var day *history.Day
		if err := json.Unmarshal(fields["day"], &day); err != nil || day == nil {
			log.Printf("[message] journée illisible : %v (%.200s)", err, fields["day"])
			return history.Result{OK: false, Error: "Date de journée invalide"}, nil
		}
		return a.history.SaveDay(day), nil
	case "history:setPauses":
		var date string
		json.Unmarshal(fields["date"], &date)
		return a.setDayPauses(date, fields["pauses"]), nil
	case "history:deleteDay":
		var date string
		json.Unmarshal(fields["date"], &date)
		return a.history.DeleteDay(date), nil
	}
	return nil, nil
}

// jsNumber : Number(x) (NaN si illisible).
func jsNumber(raw json.RawMessage) float64 {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return math.NaN()
	}
	switch t := v.(type) {
	case float64:
		return t
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return math.NaN()
		}
		return f
	case bool:
		if t {
			return 1
		}
		return 0
	}
	return math.NaN()
}

func jsTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	}
	return true
}

var (
	historyPage  = regexp.MustCompile(`history\.html$`)
	settingsPage = regexp.MustCompile(`settings\.html$`)
)

func (b *Bridge) TabsCreate(url string) {
	switch {
	case historyPage.MatchString(url):
		b.app.openHistoryWindow()
	case settingsPage.MatchString(url):
		b.app.openSettingsWindow()
	default:
		b.app.openURL(url)
	}
}

func (b *Bridge) CloseWindow(name string) { b.app.closeWindow(name) }

// PageReady : la page a chargé le pont (voir migration.go).
func (b *Bridge) PageReady(window string) { b.app.pageReady(window) }

// ---------------------------------------------------------------- Système

func (b *Bridge) GetAutoLaunch() bool        { return b.app.readAutoLaunch() }
func (b *Bridge) SetAutoLaunch(on bool) bool { return b.app.setAutoLaunch(on) }

// SaveFile enregistre un téléchargement de page (<a download>) via une boîte de dialogue.
// Renvoie le chemin choisi, ou "" si l'utilisateur annule.
func (b *Bridge) SaveFile(window, filename, data string) (string, error) {
	bytes, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", err
	}
	dlg := b.app.wails.Dialog.SaveFile().SetFilename(filename)
	if w := b.app.windowByName(window); w != nil {
		dlg.AttachToWindow(w)
	}
	path, err := dlg.PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	return path, os.WriteFile(path, bytes, 0o644)
}

// Log : erreurs des pages, écrites dans pause.log.
func (b *Bridge) Log(level, text string) { log.Printf("[js:%s] %s", level, text) }

// ---------------------------------------------------------------- Historique

type listOptions struct {
	FromDate string `json:"fromDate"`
}

func (b *Bridge) HistoryListDays(opts listOptions) ([]*history.Day, error) {
	return b.app.history.ListDays(opts.FromDate)
}

func (b *Bridge) HistoryExportFile() ([]byte, error) { return b.app.history.ExportFile() }

func (b *Bridge) HistoryExportXlsx(opts listOptions) ([]byte, error) {
	days, err := b.app.history.ListDays(opts.FromDate)
	if err != nil {
		return nil, err
	}
	return export.XLSX(days)
}

func (b *Bridge) HistoryExportCsv(opts listOptions) (string, error) {
	days, err := b.app.history.ListDays(opts.FromDate)
	if err != nil {
		return "", err
	}
	return export.CSV(days), nil
}

// ---------------------------------------------------------------- Mises à jour

func (b *Bridge) UpdaterCheck(isManual bool) updater.Status { return b.app.updater.Check(!isManual) }

func (b *Bridge) UpdaterDownload() map[string]any {
	ok, text := b.app.updater.Download()
	if !ok {
		return map[string]any{"ok": false, "error": text}
	}
	return map[string]any{"ok": true}
}

func (b *Bridge) UpdaterInstall() error            { return b.app.updater.Install() }
func (b *Bridge) UpdaterGetStatus() updater.Status { return b.app.updater.Status() }
func (b *Bridge) UpdaterOpenReleaseUrl(url string) bool {
	b.app.updater.OpenReleaseURL(url)
	return true
}

// ---------------------------------------------------------------- Synchronisation

func (b *Bridge) SyncGetConfig() syncer.Config { return b.app.sync.Config() }

func (b *Bridge) SyncSaveConfig(patch map[string]json.RawMessage) (syncer.Config, error) {
	return b.app.sync.SaveConfig(patch)
}

func (b *Bridge) SyncNow() syncer.Result { return b.app.sync.Sync() }

func (b *Bridge) SyncChooseFolder(window string) (*string, error) {
	a := b.app
	start := a.sync.Config().FolderPath
	if start == "" {
		if p := syncer.DetectDrivePath(); p != nil {
			start = *p
		} else {
			start, _ = os.UserHomeDir()
		}
	}
	dlg := a.wails.Dialog.OpenFile().
		SetTitle("Sélectionner le dossier de synchronisation (Google Drive, local...)").
		CanChooseDirectories(true).CanChooseFiles(false).CanCreateDirectories(true).
		SetDirectory(start)
	if w := a.windowByName(window); w != nil {
		dlg.AttachToWindow(w)
	}
	path, err := dlg.PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, err
	}
	patch := map[string]json.RawMessage{"enabled": json.RawMessage("true")}
	patch["folderPath"], _ = json.Marshal(path)
	if _, err := a.sync.SaveConfig(patch); err != nil {
		return nil, err
	}
	return &path, nil
}

func (b *Bridge) SyncOpenFolder(folder string) bool {
	if folder == "" {
		folder = b.app.sync.Config().FolderPath
	}
	if folder == "" {
		return false
	}
	if _, err := os.Stat(folder); err != nil {
		return false
	}
	if err := b.app.wails.Env.OpenFileManager(folder, false); err != nil {
		log.Printf("[sync] ouverture du dossier impossible : %v", err)
		return false
	}
	return true
}

func (b *Bridge) SyncExportPackage() (string, error) { return b.app.sync.ExportPackage() }

func (b *Bridge) SyncImportPackage(jsonStr string) syncer.Result {
	return b.app.sync.ImportPackage(jsonStr)
}

func (b *Bridge) SyncGetStatus() syncer.Status { return b.app.sync.Status() }
