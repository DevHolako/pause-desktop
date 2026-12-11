# Pause — version Go (Wails v3)

Réécriture en Go de [pause-desktop](https://github.com/DevHolako/pause-desktop) (Electron 1.0.12).
Même interface, mêmes fonctions, mêmes données ; un exécutable d'environ 19 Mo au lieu d'une
installation Electron d'environ 150 Mo. L'affichage passe par WebView2, déjà présent sur Windows 10/11.

## Architecture

| Dossier | Rôle | Équivalent Electron |
|---|---|---|
| `frontend/renderer`, `frontend/shared` | Interface, **copiée sans modification** | `src/renderer`, `src/shared` |
| `frontend/bridge.js` | Pont JS → Go, injecté en premier script de chaque page | `src/main/preload.ts` |
| `internal/app` | Fenêtres, zone de notification, écrans de pause, rappel, IPC | `src/main/main.ts` |
| `internal/core` | Heure du Maroc, horaires salat, règles de la journée | `src/shared/*.js` (partie utilisée par le processus principal) |
| `internal/store` | `state.json` (chrome.storage.local) | `store.ts` |
| `internal/history` | `history.sqlite`, même schéma (SQLite pur Go, sans CGO) | `history.ts` |
| `internal/syncer` | Synchronisation par dossier, même format `pause_sync_data.json` | `sync.ts` |
| `internal/export` | Export XLSX / CSV | `exporter.ts` |
| `internal/updater` | Mises à jour via GitHub Releases | `updater.ts` |
| `internal/autostart` | Démarrage avec Windows (`HKCU\…\Run`, `--autostart`) | `setLoginItemSettings` |

Le pont garde les API attendues par les pages (`chrome.storage`, `chrome.runtime.sendMessage`,
`chrome.tabs.create`, `psHistory`, `psSystem`, `psUpdater`, `psSync`). Il gère aussi
`window.close()` et enregistre les téléchargements `<a download>` via une boîte de dialogue native.
Les erreurs JavaScript sont écrites dans `pause.log`.

## Compiler

Depuis WSL/Linux (compilation croisée, sans CGO) :

```bash
scripts/build.sh 2.0.0      # tests + icône/manifeste + build/bin/Pause.exe
```

La version doit être supérieure à 1.0.12 pour que la vérification des mises à jour fonctionne.

## Publier une version

```bash
scripts/package.sh 2.0.1        # build + release/Pause-Setup-2.0.1.exe + release/latest.yml (makensis requis)
scripts/test-installer.sh       # sous WSL : teste l'installateur sur une fausse installation
```

Le workflow `.github/workflows/release.yml` fait la même chose sur GitHub Actions :

- pousser un tag `v2.0.1` publie la release directement (elle devient « Latest ») ;
- le lancer à la main (« Run workflow », version `2.0.1`) crée un **brouillon** par défaut, à
  vérifier puis publier depuis la page des releases.

Chaque release contient l'installateur et `latest.yml`, que lisent les versions Electron 1.x
pour proposer la mise à jour. Garder un seul `.exe` par release : la version Go prend le premier.

## Migration depuis la version Electron

L'installateur (`build/windows/installer.nsi`, par utilisateur, sans droits administrateur) :

1. ferme Pause et copie `state.json` et `history.sqlite` dans `%APPDATA%\Pause\backup-electron` ;
2. déplace l'application Electron dans `%LOCALAPPDATA%\Programs\Pause-electron-backup`
   (rien n'est supprimé) et retire son inscription, ses raccourcis et son démarrage
   automatique, sauvegardés dans `_migration` ;
3. installe `%LOCALAPPDATA%\Programs\Pause\Pause.exe`, le lance et attend jusqu'à 90 s que
   l'interface signale qu'elle fonctionne (`%APPDATA%\Pause\go-ready`) ;
4. sinon, restaure la version Electron (dossier, inscription, raccourcis, démarrage
   automatique) et la relance.

Les données ne changent pas de place. Depuis la 2.0.1, 5 minutes après un démarrage réussi,
l'application supprime la sauvegarde Electron, le cache d'`electron-updater` et les caches
Chromium (`internal/migrate`). La copie des données dans `backup-electron` est conservée.

## Tester sans toucher aux vraies données

`PAUSE_DATA_DIR` fait travailler l'application sur une copie. Dans ce mode, le registre n'est
pas modifié et l'instance est séparée de l'application installée :

```bash
# depuis WSL : /p convertit le chemin pour Windows
WSLENV=PAUSE_DATA_DIR/p:PAUSE_SMOKE PAUSE_DATA_DIR=/mnt/c/…/copie PAUSE_SMOKE=1 ./Pause.exe
```

Avec `PAUSE_SMOKE=1`, l'application ouvre toutes les pages, appelle chaque API du pont depuis une
vraie page (lecture, écriture, pause, historique, export), journalise les résultats (`SMOKE …`
dans `pause.log`) puis se ferme. Avec `PAUSE_SMOKE=edit`, elle pilote l'éditeur de pauses de l'historique. Avec
`PAUSE_SMOKE=fullscreen` et des données en pause, elle
vérifie la position des écrans de pause sur chaque moniteur, termine la pause puis se ferme.
Ces deux modes ne fonctionnent qu'avec `PAUSE_DATA_DIR`.

`go test ./internal/core/...` (et les autres paquets sauf `internal/app`) tourne sous Linux.
`internal/core/testdata/golden.json` contient environ 2 500 cas calculés par les fichiers
JavaScript de la version 1.0.12. Pour les régénérer après un changement des règles :
`node tools/golden/regen.js <pause-desktop>/src/shared internal/core/testdata/golden.json internal/core/testdata/golden.json`.

Tests facultatifs sur de vraies données (copies) :

```bash
PAUSE_HISTORY_FIXTURE=/chemin/copie/history.sqlite go test ./internal/history/
PAUSE_SYNC_FIXTURE=/chemin/copie/pause_sync_data.json go test ./internal/syncer/
```

## Compatibilité avec la version Electron

- **Données** : `%APPDATA%\Pause\state.json` et `history.sqlite`, lus et écrits dans le même format.
  Les clés inconnues sont conservées, et `null` reste distinct d'une clé absente.
- **Profil WebView2** : `%LOCALAPPDATA%\Pause\WebView2`, séparé du profil Chromium d'Electron.
- **Synchronisation** : même fichier et même fusion. Un poste Electron et un poste Go peuvent
  partager le même dossier.
- **Démarrage automatique** : entrée `Pause` (avec `--autostart`). L'entrée Electron
  `electron.app.Pause` n'est reprise automatiquement que lorsque l'exécutable Electron n'existe
  plus (version désinstallée). Activer ou désactiver l'option dans Réglages la remplace aussi.

## Différences volontaires

- **Synchronisation** : dans la version Electron, chaque mise à jour du statut de synchronisation
  relançait le planificateur, ce qui déclenchait une nouvelle synchronisation toutes les
  ~8 secondes tant que la synchro automatique était active. Ici, le planificateur n'est relancé
  que si un réglage de planification change.
- **Mises à jour** : plus d'`electron-updater`. L'application lit la dernière release GitHub,
  télécharge l'asset `.exe`, le lance puis se ferme (`latest.yml` ne sert plus qu'aux postes
  encore en 1.x).
- **Modifier les pauses passées** : dans Historique, « Modifier les pauses » permet d'ajouter,
  de changer ou de supprimer les pauses d'une journée (heures valides, sans chevauchement). La
  sortie est recalculée ; pour la journée en cours, le popup suit.
- **Synchronisation des modifications** : chaque journée porte sa date de modification
  (`updatedAt`) et la version la plus récente l'emporte, pour qu'une pause supprimée ne revienne
  pas depuis l'autre machine. Face à un fichier sans ces dates (Electron, Go ≤ 2.0.1), la date
  d'écriture du fichier sert de référence.
- **Logs** : `%APPDATA%\Pause\pause.log` (≈ 2 Mo, puis `pause.log.old`).
