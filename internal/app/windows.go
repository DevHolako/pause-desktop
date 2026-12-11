package app

import (
	"fmt"
	"log"

	"github.com/DevHolako/pause-desktop-go/internal/core"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var (
	pageBackground = application.NewRGBA(0xf1, 0xf2, 0xf7, 0xff)
	inkBackground  = application.NewRGBA(0x17, 0x1a, 0x3a, 0xff)
)

func page(name string) string { return "/renderer/" + name }

// ---------------------------------------------------------------- Fenêtre principale

func (a *App) createMainWindow() {
	w := a.wails.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "Pause",
		Width:            480,
		Height:           860,
		MinWidth:         420,
		MinHeight:        600,
		BackgroundColour: pageBackground,
		URL:              page("popup.html"),
	})
	// Fermer la fenêtre la cache : l'application vit dans la zone de notification
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if a.quitting.Load() {
			return
		}
		e.Cancel()
		w.Hide()
	})
	a.winMu.Lock()
	a.mainWin = w
	a.winMu.Unlock()
}

func (a *App) showMainWindow() {
	a.winMu.Lock()
	w := a.mainWin
	a.winMu.Unlock()
	if w == nil {
		a.createMainWindow()
		return
	}
	if w.IsMinimised() {
		w.Restore()
	}
	w.Show()
	w.Focus()
	a.updater.CheckIfDue()
}

// ---------------------------------------------------------------- Zone de notification

func (a *App) createTray() {
	tray := a.wails.SystemTray.New()
	if len(a.opts.TrayIcon) > 0 {
		tray.SetIcon(a.opts.TrayIcon)
	}
	tray.SetTooltip("Pause")

	menu := a.wails.NewMenu()
	menu.Add("Ouvrir").OnClick(func(*application.Context) { a.showMainWindow() })
	quick := menu.AddSubmenu("Pause rapide (+)")
	for _, mins := range []float64{5, 10, 15, 30} {
		m := mins
		quick.Add(fmt.Sprintf("+%d min", int(m))).OnClick(func(*application.Context) { go a.addQuickPause(m) })
	}
	menu.AddSeparator()
	menu.Add("Historique").OnClick(func(*application.Context) { a.openHistoryWindow() })
	menu.Add("Réglages").OnClick(func(*application.Context) { a.openSettingsWindow() })
	menu.AddSeparator()
	menu.Add("Synchroniser maintenant").OnClick(func(*application.Context) {
		go func() {
			if r := a.sync.Sync(); !r.OK {
				log.Printf("[tray] erreur de synchronisation : %s", r.Error)
			}
		}()
	})
	menu.Add("Vérifier les mises à jour...").OnClick(func(*application.Context) {
		a.showMainWindow()
		go a.updater.Check(false)
	})
	menu.AddSeparator()
	menu.Add("Quitter").OnClick(func(*application.Context) { a.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(a.showMainWindow)
	tray.OnDoubleClick(a.showMainWindow)
}

// ---------------------------------------------------------------- Historique et réglages

// openSingleton ouvre (ou ramène) une fenêtre dont il n'existe qu'un exemplaire.
func (a *App) openSingleton(ref **application.WebviewWindow, opts application.WebviewWindowOptions) {
	a.winMu.Lock()
	if w := *ref; w != nil {
		a.winMu.Unlock()
		w.Show()
		w.Focus()
		return
	}
	w := a.wails.Window.NewWithOptions(opts)
	*ref = w
	a.winMu.Unlock()
	w.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		a.winMu.Lock()
		if *ref == w {
			*ref = nil
		}
		a.winMu.Unlock()
	})
}

func (a *App) openHistoryWindow() {
	a.openSingleton(&a.historyWin, application.WebviewWindowOptions{
		Name: "history", Title: "Historique des journées", Width: 1000, Height: 760,
		BackgroundColour: pageBackground, URL: page("history.html"),
	})
}

func (a *App) openSettingsWindow() {
	a.openSingleton(&a.settingsWin, application.WebviewWindowOptions{
		Name: "settings", Title: "Réglages — Pause", Width: 840, Height: 780,
		BackgroundColour: pageBackground, URL: page("settings.html"),
	})
}

// windowByName : fenêtre appelante (pour rattacher une boîte de dialogue).
func (a *App) windowByName(name string) application.Window {
	if name == "" {
		return nil
	}
	if w, ok := a.wails.Window.GetByName(name); ok {
		return w
	}
	return nil
}

// closeWindow : window.close() appelé depuis une page.
func (a *App) closeWindow(name string) {
	if w := a.windowByName(name); w != nil {
		w.Close()
	}
}

// ---------------------------------------------------------------- Rappel de prière

func (a *App) dispatchAlert() {
	alert := core.PendingSalatAlert(a.alertState(), core.NowMs())
	a.winMu.Lock()
	w := a.alertWin
	if alert == nil {
		a.alertWin = nil
		a.winMu.Unlock()
		if w != nil {
			w.Close()
		}
		return
	}
	if w != nil {
		a.winMu.Unlock()
		if !w.IsVisible() {
			w.Show()
		}
		return
	}
	const width, height = 560, 500
	opts := application.WebviewWindowOptions{
		Name: "alert", Title: "Rappel de prière", Width: width, Height: height,
		Frameless: true, DisableResize: true, AlwaysOnTop: true,
		BackgroundColour: inkBackground, URL: page("alert.html"),
		InitialPosition: application.WindowCentered,
	}
	if primary := a.wails.Screen.GetPrimary(); primary != nil {
		opts.Screen = primary
	}
	w = a.wails.Window.NewWithOptions(opts)
	a.alertWin = w
	a.winMu.Unlock()
	w.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		a.winMu.Lock()
		if a.alertWin == w {
			a.alertWin = nil
		}
		a.winMu.Unlock()
	})
}

// ---------------------------------------------------------------- Écrans de pause plein écran

func (a *App) fullscreenPauseEnabled() bool {
	raw, ok := a.store.Raw("fullscreenPause")
	return !ok || string(raw) != "false"
}

// dispatchPauseScreens ouvre un écran de pause sur chaque moniteur pendant une pause
// (si l'option plein écran est active) et les ferme sinon.
func (a *App) dispatchPauseScreens() {
	show := a.store.Bool("isPaused") && a.fullscreenPauseEnabled()
	var screens []*application.Screen
	if show {
		screens = a.wails.Screen.GetAll()
	}
	seen := map[string]bool{}
	var toClose []*pauseWindow

	a.winMu.Lock()
	for _, s := range screens {
		seen[s.ID] = true
		if _, ok := a.pauseWins[s.ID]; !ok {
			a.pauseWins[s.ID] = a.openPauseWindowOn(s)
		}
	}
	for id, pw := range a.pauseWins {
		if !seen[id] {
			pw.closing.Store(true)
			toClose = append(toClose, pw)
			delete(a.pauseWins, id)
		}
	}
	a.winMu.Unlock()

	for _, pw := range toClose {
		pw.win.Close()
	}
}

// openPauseWindowOn : appelé verrou winMu pris.
func (a *App) openPauseWindowOn(s *application.Screen) *pauseWindow {
	pw := &pauseWindow{}
	b := s.Bounds
	w := a.wails.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "pause-" + s.ID,
		Title:            "Je suis en pause",
		X:                b.X,
		Y:                b.Y,
		Width:            b.Width,
		Height:           b.Height,
		InitialPosition:  application.WindowXY,
		Frameless:        true,
		AlwaysOnTop:      true,
		DisableResize:    true,
		StartState:       application.WindowStateFullscreen,
		BackgroundColour: inkBackground,
		URL:              page("pause.html"),
		Windows:          application.WindowsWindow{HiddenOnTaskbar: true},
	})
	pw.win = w
	id := s.ID
	w.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		a.winMu.Lock()
		if cur, ok := a.pauseWins[id]; ok && cur == pw {
			delete(a.pauseWins, id)
		}
		a.winMu.Unlock()
		// Fermer un écran de pause (Alt+F4, bouton « Terminer ») termine la pause
		if !pw.closing.Load() && !a.quitting.Load() && a.store.Bool("isPaused") {
			go a.endPauseNow()
		}
	})
	return pw
}
