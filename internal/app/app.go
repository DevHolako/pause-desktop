// Package app : processus principal de Pause (portage de src/main/main.ts).
// Fenêtre principale + icône de notification, écrans de pause plein écran sur chaque
// moniteur, rappel de prière, horaires Aladhan, historique SQLite, synchronisation
// et mises à jour GitHub Releases.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DevHolako/pause-desktop-go/internal/autostart"
	"github.com/DevHolako/pause-desktop-go/internal/core"
	"github.com/DevHolako/pause-desktop-go/internal/history"
	"github.com/DevHolako/pause-desktop-go/internal/store"
	"github.com/DevHolako/pause-desktop-go/internal/syncer"
	"github.com/DevHolako/pause-desktop-go/internal/updater"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var dayKeys = []string{"clockIn", "pauses", "isPaused", "pauseStartTime", "workDate"}

// configKeys : réglages dont la modification date la configuration synchronisée.
var configKeys = []string{core.DayRulesKey, "isRamadanMode", "salatAlertLead", "autoLaunch", "fullscreenPause"}

const salatRefreshPeriod = 15 * time.Minute

type Options struct {
	Version  string
	Assets   fs.FS // racine de frontend/ (index.html, bridge.js, renderer/, shared/)
	Icon     []byte
	TrayIcon []byte
	DataDir  string // %APPDATA%\Pause
	DevMode  bool   // données de test : pas de reprise du démarrage auto, instance séparée
	Args     []string
}

type App struct {
	opts    Options
	wails   *application.App
	store   *store.Store
	history *history.History
	sync    *syncer.Manager
	updater *updater.Updater
	http    *http.Client

	quitting atomic.Bool

	winMu       sync.Mutex
	mainWin     *application.WebviewWindow
	historyWin  *application.WebviewWindow
	settingsWin *application.WebviewWindow
	alertWin    *application.WebviewWindow
	pauseWins   map[string]*pauseWindow // idÉcran → fenêtre

	salatMu    sync.Mutex // une seule récupération des horaires à la fois
	alertMu    sync.Mutex
	alertTimer *time.Timer
}

type pauseWindow struct {
	win     *application.WebviewWindow
	closing atomic.Bool // fermeture décidée par l'application (ne termine pas la pause)
}

// Run démarre l'application et bloque jusqu'à sa fermeture.
func Run(opts Options) error {
	if err := os.MkdirAll(opts.DataDir, 0o755); err != nil {
		return err
	}
	a := &App{opts: opts, pauseWins: map[string]*pauseWindow{}, http: &http.Client{}}

	uniqueID := "com.devholako.pause-salat"
	webviewDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "Pause", "WebView2")
	if opts.DevMode || os.Getenv("LOCALAPPDATA") == "" {
		uniqueID += ".dev"
		webviewDir = filepath.Join(opts.DataDir, "WebView2")
	}

	a.wails = application.New(application.Options{
		Name:        "Pause",
		Description: "Suivi de la journée de travail, des pauses et des horaires de prière.",
		Icon:        opts.Icon,
		Services:    []application.Service{application.NewService(&Bridge{app: a})},
		Assets:      application.AssetOptions{Handler: assetHandler(opts.Assets)},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: uniqueID,
			// Relancer l'application ramène simplement la fenêtre au premier plan
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { a.showMainWindow() },
		},
		Windows: application.WindowsOptions{WebviewUserDataPath: webviewDir},
	})

	a.store = store.Open(filepath.Join(opts.DataDir, "state.json"))
	h, err := history.Open(filepath.Join(opts.DataDir, "history.sqlite"), a.broadcastHistoryChanged)
	if err != nil {
		return fmt.Errorf("ouverture de l'historique : %w", err)
	}
	a.history = h
	defer h.Close()
	a.sync = syncer.New(a.store, a.history, func(s syncer.Status) { a.emit("sync:status", s) })
	a.updater = updater.New(a.store, opts.Version, func(s updater.Status) { a.emit("updater:status", s) },
		a.launchInstaller, a.openURL)

	if _, ok := a.store.Raw("salatAlertLead"); !ok {
		a.store.SetValues(map[string]any{"salatAlertLead": core.DefaultAlertLeadMins})
	}
	if !opts.DevMode {
		if err := autostart.Migrate(); err != nil {
			log.Printf("[autostart] reprise de l'entrée impossible : %v", err)
		}
	}
	a.stampArrivalOnBootLaunch()

	a.store.OnChange(a.onStoreChanged)
	a.createTray()
	a.createMainWindow()

	a.wails.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		a.updater.StartBackgroundChecks()
		a.sync.StartSchedule()
		go a.salatLoop()
		a.dispatchPauseScreens()
		switch smoke := os.Getenv("PAUSE_SMOKE"); {
		case !opts.DevMode || smoke == "":
		case smoke == "fullscreen":
			a.runFullscreenSmoke()
		case smoke == "edit":
			a.runEditSmoke()
		default:
			a.runSmoke()
		}
	})

	err = a.wails.Run()
	a.updater.StopBackgroundChecks()
	a.sync.StopSchedule()
	return err
}

// Quit ferme l'application (les fenêtres ne sont plus retenues).
func (a *App) Quit() {
	a.quitting.Store(true)
	a.wails.Quit()
}

func (a *App) emit(name string, data any) { a.wails.Event.Emit(name, data) }

func (a *App) broadcastHistoryChanged() { a.emit("history-changed", nil) }

func (a *App) openURL(url string) {
	if err := a.wails.Browser.OpenURL(url); err != nil {
		log.Printf("[app] ouverture de %s impossible : %v", url, err)
	}
}

// launchInstaller lance l'installateur téléchargé puis quitte.
func (a *App) launchInstaller(path string) error {
	cmd := exec.Command(path)
	if err := cmd.Start(); err != nil {
		return err
	}
	cmd.Process.Release()
	a.Quit()
	return nil
}

// ---------------------------------------------------------------- Horaires salat

func (a *App) salatLoop() {
	a.refreshSalat()
	t := time.NewTicker(salatRefreshPeriod)
	defer t.Stop()
	for range t.C {
		if a.quitting.Load() {
			return
		}
		a.refreshSalat()
	}
}

func (a *App) refreshSalat() {
	a.ensureSalatDay(false)
	a.scheduleAlert()
	a.dispatchAlert()
}

// ensureSalatDay renvoie les horaires du jour (récupérés si besoin), ou null.
func (a *App) ensureSalatDay(force bool) json.RawMessage {
	a.salatMu.Lock()
	defer a.salatMu.Unlock()
	today := core.MoroccoDateKey(core.NowMs())
	cached, _ := a.store.Raw("salatDay")
	var day core.SalatDay
	if !force && a.store.Decode("salatDay", &day) && day.Date == today {
		return cached
	}
	fresh, err := core.FetchSalatDay(context.Background(), a.http, today)
	if err != nil {
		log.Printf("[salat] échec de récupération des horaires : %v", err)
		a.store.SetValues(map[string]any{"salatError": err.Error()})
		if len(cached) == 0 {
			return json.RawMessage("null")
		}
		return cached
	}
	a.store.SetValues(map[string]any{"salatDay": fresh, "salatError": nil})
	b, _ := json.Marshal(fresh)
	return b
}

func (a *App) alertState() core.AlertState {
	var s core.AlertState
	var day core.SalatDay
	if a.store.Decode("salatDay", &day) {
		s.SalatDay = &day
	}
	if raw, ok := a.store.Raw("salatAlertLead"); ok {
		s.LeadSet = true
		var lead float64
		if string(raw) != "null" && json.Unmarshal(raw, &lead) == nil {
			s.Lead = &lead
		}
	}
	s.DismissedKey = a.store.String("salatDismissedKey")
	return s
}

// scheduleAlert programme l'ouverture du prochain rappel (heure de prière − avance).
func (a *App) scheduleAlert() {
	a.alertMu.Lock()
	defer a.alertMu.Unlock()
	if a.alertTimer != nil {
		a.alertTimer.Stop()
		a.alertTimer = nil
	}
	s := a.alertState()
	lead := s.EffectiveLead()
	now := core.NowMs()
	if lead == nil || s.SalatDay == nil || s.SalatDay.Date != core.MoroccoDateKey(now) {
		return
	}
	nowSecs := float64(core.MoroccoNowSecs(now))
	for _, k := range core.PrayerOrder {
		t, ok := s.SalatDay.Times[k]
		if !ok {
			t = 0
		}
		start := (t - *lead) * 60
		if start > nowSecs {
			a.alertTimer = time.AfterFunc(time.Duration((start-nowSecs)*float64(time.Second)), func() {
				a.dispatchAlert()
				a.scheduleAlert()
			})
			return
		}
	}
}

// ---------------------------------------------------------------- Pause

func (a *App) rules() core.DayRules {
	raw, _ := a.store.Raw(core.DayRulesKey)
	return core.ParseDayRules(raw)
}

func (a *App) dayPauses() []json.RawMessage {
	var pauses []json.RawMessage
	a.store.Decode("pauses", &pauses)
	return pauses
}

// saveToHistory enregistre la journée avec l'heure de sortie calculée.
func (a *App) saveToHistory(workDate, clockIn string, ramadan bool, pauses []json.RawMessage) history.Result {
	res := core.ComputeDay(a.rules(), core.DayInput{ClockIn: clockIn, Pauses: core.ParsePauses(pauses), Ramadan: ramadan})
	departure := core.MinsToHM(res.DepartureMins)
	day := &history.Day{Date: workDate, ClockIn: clockIn, Ramadan: ramadan, Departure: &departure}
	for _, p := range core.ParsePauses(pauses) {
		if p != nil {
			day.Pauses = append(day.Pauses, &history.Pause{Start: p.Start, End: p.End})
		}
	}
	r := a.history.SaveDay(day)
	if !r.OK {
		log.Printf("[history] enregistrement de %s impossible : %s", workDate, r.Error)
	}
	return r
}

func (a *App) clockIn() string {
	if c := a.store.String("clockIn"); c != "" {
		return c
	}
	return core.DefaultClockIn
}

// endPauseNow termine la pause en cours et l'enregistre dans l'historique.
func (a *App) endPauseNow() map[string]any {
	if !a.store.Bool("isPaused") {
		return map[string]any{"ok": true}
	}
	var start float64
	a.store.Decode("pauseStartTime", &start)
	pauses := core.RecordPause(a.dayPauses(), int64(start), core.NowMs())
	a.store.SetValues(map[string]any{"isPaused": false, "pauseStartTime": nil, "pauses": pauses})

	if workDate := a.store.String("workDate"); workDate != "" {
		a.saveToHistory(workDate, a.clockIn(), a.store.Bool("isRamadanMode"), pauses)
		a.sync.TriggerAuto(0)
	}
	return map[string]any{"ok": true}
}

// addQuickPause ajoute directement une pause de N minutes, sans écran plein écran.
func (a *App) addQuickPause(mins float64) map[string]any {
	if !(mins > 0) || math.IsInf(mins, 0) {
		return map[string]any{"ok": false, "error": "Durée invalide"}
	}
	now := core.NowMs()
	start := now - int64(mins*60*1000)
	workDate := a.store.String("workDate")
	if workDate == "" {
		workDate = core.MoroccoDateKey(now)
	}
	clockIn := a.clockIn()
	pauses := core.RecordPause(a.dayPauses(), start, now)
	a.store.SetValues(map[string]any{"pauses": pauses, "workDate": workDate, "clockIn": clockIn})
	a.saveToHistory(workDate, clockIn, a.store.Bool("isRamadanMode"), pauses)
	a.sync.TriggerAuto(0)
	return map[string]any{"ok": true, "pauses": pauses}
}

// stampArrivalOnBootLaunch : lancé par le démarrage de Windows (--autostart) un nouveau jour,
// archive la journée précédente et pointe l'arrivée à l'heure actuelle.
func (a *App) stampArrivalOnBootLaunch() {
	if !slices.Contains(a.opts.Args, autostart.Arg) {
		return
	}
	now := core.NowMs()
	today := core.MoroccoDateKey(now)
	workDate := a.store.String("workDate")
	if workDate == today {
		return
	}
	if workDate != "" {
		a.saveToHistory(workDate, a.clockIn(), a.store.Bool("isRamadanMode"), a.dayPauses())
		a.sync.TriggerAuto(0)
	}
	a.store.Remove(dayKeys)
	a.store.SetValues(map[string]any{"clockIn": core.FormatMoroccoHM(now), "workDate": today})
}

// ---------------------------------------------------------------- Démarrage automatique

func (a *App) readAutoLaunch() bool {
	on, err := autostart.Enabled()
	if err != nil {
		return a.store.Bool("autoLaunch")
	}
	if on != a.store.Bool("autoLaunch") {
		a.store.SetValues(map[string]any{"autoLaunch": on})
	}
	return on
}

func (a *App) setAutoLaunch(on bool) bool {
	if err := autostart.Set(on); err != nil {
		log.Printf("[autostart] modification impossible : %v", err)
	}
	a.store.SetValues(map[string]any{"autoLaunch": on})
	if reg, err := autostart.Enabled(); err == nil {
		return reg
	}
	return on
}

// ---------------------------------------------------------------- Réactions aux changements d'état

func (a *App) onStoreChanged(changes store.Changes) {
	a.emit("store-changed", changes)

	if changes.Has("isPaused") || changes.Has("fullscreenPause") {
		a.dispatchPauseScreens()
	}
	if changes.Has("salatDay") || changes.Has("salatAlertLead") {
		a.scheduleAlert()
	}
	if changes.Has("salatDay") || changes.Has("salatAlertLead") || changes.Has("salatDismissedKey") {
		a.dispatchAlert()
	}
	for _, k := range configKeys {
		if changes.Has(k) {
			// Date de modification de la configuration, pour la synchronisation
			a.store.SetValues(map[string]any{"syncConfigUpdatedAt": core.NowMs()})
			a.sync.TriggerAuto(3 * time.Second)
			break
		}
	}
}
