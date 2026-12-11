// Pont entre les fenêtres et le processus Go : remplace preload.ts de la version Electron.
// Injecté en premier script de chaque page (voir internal/app/assets.go). Script classique :
// tout est défini de façon synchrone, les appels attendent que le runtime Wails soit prêt.
// Expose les mêmes objets qu'avant : chrome.storage/runtime/tabs (ajoutés à window.chrome,
// sans le remplacer : WebView2 s'en sert pour son transport), psHistory, psSystem,
// psUpdater et psSync. Les fichiers de src/renderer tournent sans modification.
(function () {
    'use strict';

    const SERVICE = 'github.com/DevHolako/pause-desktop-go/internal/app.Bridge.';
    let windowName = '';
    const ready = import('/wails/runtime.js').then(async (rt) => {
        try {
            windowName = await rt.Window.Name();
        } catch (_) {}
        return rt;
    });
    // Signale au processus Go que la page fonctionne (contrôle de l'installateur)
    window.addEventListener('DOMContentLoaded', () => {
        ready.then((rt) => rt.Call.ByName(SERVICE + 'PageReady', windowName)).catch(() => {});
    });

    // Les écritures de stockage étaient synchrones (sendSync) : on les garde ordonnées,
    // et tout autre appel attend que les écritures déjà demandées soient faites.
    let storageChain = Promise.resolve();
    function rawCall(method, args) {
        return ready.then((rt) => rt.Call.ByName(SERVICE + method, ...args));
    }
    function call(method, ...args) {
        return storageChain.then(() => rawCall(method, args));
    }
    function storageCall(method, ...args) {
        const p = storageChain.then(() => rawCall(method, args));
        storageChain = p.catch(() => {});
        return p;
    }

    // Événements Go → fenêtres : un abonnement Wails par nom, diffusé aux écouteurs locaux.
    function channel(name) {
        const listeners = new Set();
        ready.then((rt) => rt.Events.On(name, (ev) => {
            for (const fn of [...listeners]) {
                try {
                    fn(ev.data);
                } catch (err) {
                    console.error(err);
                }
            }
        }));
        return listeners;
    }
    const storeChanged = channel('store-changed');
    const historyChanged = channel('history-changed');
    const updaterStatus = channel('updater:status');
    const syncStatus = channel('sync:status');

    function subscribe(set, fn) {
        set.add(fn);
        return () => set.delete(fn);
    }

    function base64ToBytes(b64) {
        const bin = atob(b64 || '');
        const out = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
        return out;
    }
    function bytesToBase64(buffer) {
        const bytes = new Uint8Array(buffer);
        let bin = '';
        for (let i = 0; i < bytes.length; i += 0x8000) {
            bin += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
        }
        return btoa(bin);
    }

    // Forme chrome.storage : callback facultatif, sinon promesse.
    function withCallback(promise, cb, fallback) {
        if (typeof cb === 'function') {
            promise.then((res) => cb(res), (err) => {
                console.error('[Pause] Stockage :', err);
                cb(fallback);
            });
            return undefined;
        }
        return promise;
    }

    const storeListeners = new Set();
    storeChanged.add((changes) => {
        for (const fn of [...storeListeners]) {
            try {
                fn(changes, 'local');
            } catch (err) {
                console.error(err);
            }
        }
    });

    const chromeShim = {
        storage: {
            local: {
                get(keys, cb) {
                    if (typeof keys === 'function') {
                        cb = keys;
                        keys = null;
                    }
                    const p = storageCall('StoreGet', keys === undefined ? null : keys).then((r) => r || {});
                    return withCallback(p, cb, {});
                },
                set(values, cb) {
                    const p = storageCall('StoreSet', values || {}).then(() => undefined);
                    return withCallback(p, cb, undefined);
                },
                remove(keys, cb) {
                    const p = storageCall('StoreRemove', keys).then(() => undefined);
                    return withCallback(p, cb, undefined);
                }
            },
            onChanged: {
                addListener: (fn) => storeListeners.add(fn),
                removeListener: (fn) => storeListeners.delete(fn)
            }
        },
        runtime: {
            id: 'pause-salat-desktop',
            getURL: (p) => String(p || '').replace(/^\/+/, ''),
            sendMessage: (msg) => call('RuntimeMessage', msg),
            onMessage: { addListener() {}, removeListener() {} }
        },
        tabs: {
            create: ({ url }) => call('TabsCreate', String(url || ''))
        }
    };

    const host = window.chrome || {};
    for (const [k, v] of Object.entries(chromeShim)) {
        Object.defineProperty(host, k, { value: v, writable: true, configurable: true });
    }
    if (!window.chrome) Object.defineProperty(window, 'chrome', { value: host, writable: true, configurable: true });

    window.psHistory = {
        listDays: (opts) => call('HistoryListDays', opts || {}),
        exportFile: () => call('HistoryExportFile').then(base64ToBytes),
        exportXlsx: (opts) => call('HistoryExportXlsx', opts || {}).then(base64ToBytes),
        exportCsv: (opts) => call('HistoryExportCsv', opts || {}),
        deleteDay: (date) => call('RuntimeMessage', { type: 'history:deleteDay', date }),
        onChange: (cb) => subscribe(historyChanged, () => cb())
    };

    window.psSystem = {
        getAutoLaunch: () => call('GetAutoLaunch'),
        setAutoLaunch: (on) => call('SetAutoLaunch', Boolean(on))
    };

    window.psUpdater = {
        check: (isManual = true) => call('UpdaterCheck', Boolean(isManual)),
        download: () => call('UpdaterDownload'),
        install: () => call('UpdaterInstall'),
        getStatus: () => call('UpdaterGetStatus'),
        openReleaseUrl: (url) => call('UpdaterOpenReleaseUrl', url || ''),
        onStatusChange: (cb) => subscribe(updaterStatus, cb)
    };

    window.psSync = {
        getConfig: () => call('SyncGetConfig'),
        saveConfig: (config) => call('SyncSaveConfig', config || {}),
        syncNow: () => call('SyncNow'),
        chooseFolder: () => ready.then(() => call('SyncChooseFolder', windowName)),
        openFolder: (folderPath) => call('SyncOpenFolder', folderPath || ''),
        exportPackage: () => call('SyncExportPackage'),
        importPackage: (jsonStr) => call('SyncImportPackage', String(jsonStr || '')),
        getStatus: () => call('SyncGetStatus'),
        onStatusChange: (cb) => subscribe(syncStatus, cb)
    };

    // window.close() ferme la fenêtre native (fenêtre de pause, rappel de prière).
    window.close = function () {
        ready.then(() => call('CloseWindow', windowName));
    };

    // Téléchargements <a download href="blob:…"> : enregistrement via une boîte de dialogue
    // native. Les Blob sont mémorisés car certaines pages révoquent l'URL juste après le clic.
    const blobs = new Map();
    const createObjectURL = URL.createObjectURL.bind(URL);
    const revokeObjectURL = URL.revokeObjectURL.bind(URL);
    URL.createObjectURL = function (obj) {
        const url = createObjectURL(obj);
        if (obj instanceof Blob) blobs.set(url, obj);
        return url;
    };
    URL.revokeObjectURL = function (url) {
        setTimeout(() => {
            blobs.delete(url);
            revokeObjectURL(url);
        }, 60000);
    };
    async function saveDownload(href, filename) {
        try {
            const blob = blobs.get(href) || await (await fetch(href)).blob();
            const b64 = bytesToBase64(await blob.arrayBuffer());
            await ready;
            await call('SaveFile', windowName, filename || 'export', b64);
        } catch (err) {
            console.error('[Pause] Enregistrement impossible :', err);
        }
    }
    function isDownload(a) {
        return a && a.hasAttribute('download') && /^(blob|data):/.test(a.href);
    }
    const anchorClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function () {
        if (isDownload(this)) {
            saveDownload(this.href, this.getAttribute('download'));
            return;
        }
        return anchorClick.call(this);
    };
    document.addEventListener('click', (e) => {
        const a = e.target && e.target.closest ? e.target.closest('a[download]') : null;
        if (isDownload(a)) {
            e.preventDefault();
            saveDownload(a.href, a.getAttribute('download'));
        }
    }, true);

    // Erreurs des pages → journal Go (pause.log).
    function report(level, parts) {
        const text = parts.map((p) => {
            if (p instanceof Error) return p.stack || p.message;
            if (typeof p === 'object') {
                try {
                    return JSON.stringify(p);
                } catch (_) {}
            }
            return String(p);
        }).join(' ');
        rawCall('Log', [level, (windowName || location.pathname) + ': ' + text]).catch(() => {});
    }
    const consoleError = console.error.bind(console);
    console.error = function (...args) {
        consoleError(...args);
        report('error', args);
    };
    window.addEventListener('error', (e) => report('error', [e.message, e.filename + ':' + e.lineno]));
    window.addEventListener('unhandledrejection', (e) => report('error', ['unhandledrejection', e.reason]));
})();
