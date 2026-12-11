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

// PAUSE_SMOKE=edit : pilote l'éditeur de pauses de la page Historique comme un utilisateur
// (journée passée, puis journée en cours) et journalise le résultat.
const editSmokeScript = `(async () => {
  const say = (k, v) => console.error('SMOKE', k, typeof v === 'string' ? v : JSON.stringify(v));
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const brief = (d) => d && { date: d.date, total: d.totalPauseMins, departure: d.departure, pauses: d.pauses.map((p) => p.start + '-' + p.end) };
  const setTime = (input, v) => { input.value = v; input.dispatchEvent(new Event('input', { bubbles: true })); };
  try {
    document.querySelector('[data-range="all"]').click();
    await wait(1500);
    const days = await psHistory.listDays();
    const today = (await chrome.storage.local.get('workDate')).workDate;
    const old = days.find((d) => d.date !== today && d.pauses.length >= 2);
    say('old.before', brief(old));
    const idx = days.indexOf(old);
    let det = document.querySelectorAll('details.day')[idx];
    det.open = true;
    [...det.querySelectorAll('.btn-edit')][0].click();
    await wait(200);
    say('editor.rows', det.querySelectorAll('.pe-row').length);
    det.querySelector('.pe-remove').click();                         // supprime P1
    const add = [...det.querySelectorAll('.btn-edit')].find((b) => b.textContent.includes('Ajouter'));
    add.click();                                                        // ajoute une pause
    let rows = det.querySelectorAll('.pe-row');
    const last = rows[rows.length - 1].querySelectorAll('.pe-time');
    setTime(last[0], '16:00'); setTime(last[1], '16:20');
    const first = rows[0].querySelectorAll('.pe-time');
    setTime(first[1], '23:59');                                         // chevauchement volontaire
    det.querySelector('.btn-save').click();
    await wait(800);
    say('overlap.error', det.querySelector('.pe-error').textContent);
    det.scrollIntoView({ block: 'center' });
    await wait(3000); // capture d'écran possible
    say('editor.stillOpen', !!det.querySelector('.pause-editor'));
    setTime(first[1], first[0].value.replace(/:(\d\d)$/, (m, mm) => ':' + String(Math.min(59, +mm + 5)).padStart(2, '0')));
    det.querySelector('.btn-save').click();
    await wait(1500);
    const after = (await psHistory.listDays()).find((d) => d.date === old.date);
    say('old.after', brief(after));
    det = [...document.querySelectorAll('details.day')][idx];
    say('ui.reopened', { open: det.open, chips: det.querySelectorAll('.pause-chip').length });

    // Journée en cours : les pauses du popup suivent
    const res = await chrome.runtime.sendMessage({ type: 'history:setPauses', date: today, pauses: [{ start: '09:00', end: '09:10' }, { start: '08:00', end: '08:05' }] });
    const store = await chrome.storage.local.get('pauses');
    const t = (await psHistory.listDays()).find((d) => d.date === today);
    say('today', { res, store: store.pauses, history: brief(t) });
    say('bad', await chrome.runtime.sendMessage({ type: 'history:setPauses', date: old.date, pauses: [{ start: '10:00', end: '09:00' }] }));
    say('missing', await chrome.runtime.sendMessage({ type: 'history:setPauses', date: '1999-01-01', pauses: [] }));
  } catch (e) { say('edit FAILED', String(e && e.stack || e)); }
  say('done', location.pathname);
})();`

func (a *App) runEditSmoke() {
	log.Printf("[smoke] édition des pauses")
	a.openHistoryWindow()
	go func() {
		time.Sleep(5 * time.Second)
		a.winMu.Lock()
		w := a.historyWin
		a.winMu.Unlock()
		w.ExecJS(editSmokeScript)
		time.Sleep(15 * time.Second)
		log.Printf("[smoke] fin")
		a.Quit()
	}()
}
