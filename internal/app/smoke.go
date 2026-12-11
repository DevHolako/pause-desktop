package app

import (
	"log"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Essai de fumée (PAUSE_SMOKE=1, uniquement avec PAUSE_DATA_DIR) : ouvre toutes les pages,
// exerce le pont JavaScript depuis une vraie page, journalise les résultats puis quitte.
// Les écrans de pause et de rappel sont ouverts en petites fenêtres (pas en plein écran).

const smokeScript = `(async () => {
  const say = (k, v) => console.error('SMOKE', k, typeof v === 'string' ? v : JSON.stringify(v));
  const t = async (k, f) => { try { say(k, await f()); } catch (e) { say(k + ' FAILED', String(e && e.stack || e)); } };
  await t('storage.get', async () => Object.keys(await chrome.storage.local.get(null)).sort().join(','));
  await t('storage.cb', () => new Promise((r) => chrome.storage.local.get(['clockIn', 'workDate'], r)));
  await t('storage.set+get', async () => { await chrome.storage.local.set({ smokeKey: { a: 1 } }); const r = await chrome.storage.local.get('smokeKey'); await chrome.storage.local.remove('smokeKey'); return r; });
  await t('salat:ensure', async () => (await chrome.runtime.sendMessage({ type: 'salat:ensure' })) ? 'ok' : 'null');
  await t('listDays', async () => (await psHistory.listDays()).length + ' days');
  await t('exportXlsx', async () => { const b = await psHistory.exportXlsx(); return b.constructor.name + ' ' + b.length + ' PK=' + (b[0] === 0x50 && b[1] === 0x4b); });
  await t('exportFile', async () => { const b = await psHistory.exportFile(); return String.fromCharCode(...b.slice(0, 15)); });
  await t('exportCsv', async () => (await psHistory.exportCsv()).split('\r\n')[0]);
  await t('sync.status', async () => { const s = await psSync.getStatus(); return { syncing: s.isSyncing, status: s.lastSyncStatus, folder: !!s.config.folderPath }; });
  await t('updater.status', async () => (await psUpdater.getStatus()).state);
  await t('autoLaunch', () => psSystem.getAutoLaunch());
  await t('webview', () => String(!!(window.chrome && window.chrome.webview)));
  let historyEvents = 0, pausedChange = null;
  psHistory.onChange(() => historyEvents++);
  chrome.storage.onChanged.addListener((c) => { if (c.isPaused) pausedChange = c.isPaused; });
  await t('saveDay', () => chrome.runtime.sendMessage({ type: 'history:saveDay', day: { date: '2000-01-01', clockIn: '08:00', ramadan: 1, totalPauseMins: 12.5, departure: '17:00', pauses: [{ start: '10:00', end: '10:12', durationMins: 12.0 }, null, { start: 5 }] } }));
  await t('listDays.after', async () => { const d = (await psHistory.listDays({ fromDate: '2000-01-01' })).find((x) => x.date === '2000-01-01'); return d && { ramadan: d.ramadan, total: d.totalPauseMins, pauses: d.pauses.length }; });
  await t('deleteDay', () => chrome.runtime.sendMessage({ type: 'history:deleteDay', date: '2000-01-01' }));
  await t('listDays.deleted', async () => String(!(await psHistory.listDays()).some((x) => x.date === '2000-01-01')));
  const before = await chrome.storage.local.get(['pauses', 'workDate']);
  await t('quickAdd', async () => { const r = await chrome.runtime.sendMessage({ type: 'pause:quickAdd', mins: '5' }); return { ok: r.ok, pauses: r.pauses.length, before: (before.pauses || []).length }; });
  await t('pause:stop', async () => { const r = await chrome.runtime.sendMessage({ type: 'pause:stop' }); const s = await chrome.storage.local.get(['isPaused', 'pauseStartTime', 'pauses']); return { r, isPaused: s.isPaused, start: s.pauseStartTime, pauses: s.pauses.length }; });
  await t('history.today', async () => { const d = (await psHistory.listDays()).find((x) => x.date === before.workDate); return d && { pauses: d.pauses.length, departure: d.departure }; });
  await new Promise((r) => setTimeout(r, 1500));
  await t('events', () => ({ historyEvents, pausedChange }));
  say('done', location.pathname);
})();`

func (a *App) runSmoke() {
	log.Printf("[smoke] démarrage")
	a.openHistoryWindow()
	a.openSettingsWindow()
	for _, p := range []string{"pause.html", "alert.html"} {
		a.wails.Window.NewWithOptions(application.WebviewWindowOptions{
			Name: "smoke-" + p, Title: p, Width: 420, Height: 380, URL: page(p),
		})
	}
	go func() {
		time.Sleep(6 * time.Second)
		a.winMu.Lock()
		w := a.mainWin
		a.winMu.Unlock()
		w.ExecJS(smokeScript)
		time.Sleep(12 * time.Second)
		for _, w := range a.wails.Window.GetAll() {
			log.Printf("[smoke] fenêtre ouverte : %s", w.Name())
		}
		log.Printf("[smoke] fin")
		a.Quit()
	}()
}

// runFullscreenSmoke (PAUSE_SMOKE=fullscreen, données en pause) : vérifie la position des
// écrans de pause sur chaque moniteur, termine la pause et contrôle leur fermeture.
func (a *App) runFullscreenSmoke() {
	go func() {
		time.Sleep(3 * time.Second)
		screens := map[string]*application.Screen{}
		for _, s := range a.wails.Screen.GetAll() {
			screens[s.ID] = s
		}
		a.winMu.Lock()
		for id, pw := range a.pauseWins {
			if s := screens[id]; s != nil {
				log.Printf("[smoke] écran %s : fenêtre %+v, moniteur %+v, plein écran=%v", id, pw.win.Bounds(), s.Bounds, pw.win.IsFullscreen())
			}
		}
		log.Printf("[smoke] %d écran(s) de pause pour %d moniteur(s)", len(a.pauseWins), len(screens))
		a.winMu.Unlock()
		a.endPauseNow()
		time.Sleep(2 * time.Second)
		a.winMu.Lock()
		log.Printf("[smoke] après la fin de pause : %d écran(s) de pause, isPaused=%v", len(a.pauseWins), a.store.Bool("isPaused"))
		a.winMu.Unlock()
		for _, w := range a.wails.Window.GetAll() {
			log.Printf("[smoke] fenêtre ouverte : %s", w.Name())
		}
		a.Quit()
	}()
}
