#!/usr/bin/env bash
# Teste l'installateur sous WSL, sur une fausse installation Electron dans %TEMP%, avec des
# noms de test (exécutable PauseInstallTest.exe, registre HKCU\Software\PauseInstallTest) :
# l'installation réelle, son registre et ses raccourcis ne sont pas touchés.
# Scénarios : migration réussie + désinstallation, échec du démarrage -> restauration,
# ancienne version verrouillée -> abandon.   Usage : scripts/test-installer.sh  (après package.sh)
set -uo pipefail
cd "$(dirname "$0")/.."
MAKENSIS="${MAKENSIS:-makensis}"
TMPW="$(cmd.exe /C 'echo %TEMP%' 2>/dev/null | tr -d '\r')"
L="$(wslpath -u "$TMPW")/pause-installer-test"; W="$TMPW\\pause-installer-test"
REG='HKCU\Software\PauseInstallTest'
EXE_NAME=PauseInstallTest.exe
FAIL=0
ok()   { echo "  ok   $*"; }
bad()  { echo "  FAIL $*"; FAIL=1; }
check(){ local what="$1"; shift; if "$@" >/dev/null 2>&1; then ok "$what"; else bad "$what"; fi; }
regq() { reg.exe query "$REG\\$1" /v "$2" >/dev/null 2>&1; }
regk() { reg.exe query "$REG\\$1" >/dev/null 2>&1; }

WEBVIEW2="$(go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v3)/internal/commands/webview2/MicrosoftEdgeWebview2Setup.exe"
build() { # $1 sortie, $2 exe à installer, $3 attente
  "$MAKENSIS" -V1 -INPUTCHARSET UTF8 -DVERSION=2.0.0 -DVERSION4=2.0.0.0 -DEXE="$2" -DICON="$PWD/build/icon.ico" \
    -DWEBVIEW2="$WEBVIEW2" -DOUTFILE="$1" -DAPP_EXE=$EXE_NAME -DREADY_WAIT="$3" \
    -DINSTALL_DIR="$W\\Programs\\Pause" -DLEGACY_DIR="$W\\Programs\\pause-salat-desktop" \
    -DBACKUP_DIR="$W\\Programs\\Pause-electron-backup" -DDATA_DIR="$W\\data" \
    -DLINK_DESKTOP="$W\\links\\desktop.lnk" -DLINK_MENU="$W\\links\\menu.lnk" \
    -DAPPKEY='Software\PauseInstallTest\Uninstall\go' -DRUNKEY='Software\PauseInstallTest\Run' \
    -DLEGACY_KEY='Software\PauseInstallTest\Uninstall\electron' build/windows/installer.nsi
}
setup() { # fausse installation Electron + données
  reg.exe delete "$REG" /f >/dev/null 2>&1; rm -rf "$L"
  mkdir -p "$L/Programs/pause-salat-desktop/resources" "$L/data" "$L/links" "$L/bin"
  cp /mnt/c/Windows/System32/whoami.exe "$L/Programs/pause-salat-desktop/$EXE_NAME"
  echo electron > "$L/Programs/pause-salat-desktop/LICENSE.electron.txt"
  cp /mnt/c/Windows/System32/whoami.exe "$L/bin/not-pause.exe"
  cp "${DATA_SRC:-$(wslpath -u "$(cmd.exe /C 'echo %APPDATA%' 2>/dev/null | tr -d '\r')")/Pause}"/{state.json,history.sqlite} "$L/data/"
  echo lnk > "$L/links/desktop.lnk"; echo lnk > "$L/links/menu.lnk"
  reg.exe add "$REG\\Uninstall\\electron" /v DisplayName /d "Pause (Electron)" /f >/dev/null
  reg.exe add "$REG\\Run" /v electron.app.Pause /d "\"$W\\Programs\\pause-salat-desktop\\$EXE_NAME\" --autostart" /f >/dev/null
}
run() { (cd "$L" && WSLENV=PAUSE_DATA_DIR/p PAUSE_DATA_DIR="$L/data" timeout 180 "./$1" /S --updated --force-run); }
stop_test_app() { taskkill.exe /F /IM $EXE_NAME >/dev/null 2>&1; sleep 1; }

mkdir -p "$L.build"
build "$L.build/ok.exe" "$PWD/build/package/Pause.exe" 40 || exit 1
build "$L.build/broken.exe" /mnt/c/Windows/System32/whoami.exe 5 || exit 1

echo "1. migration réussie"
setup; cp "$L.build/ok.exe" "$L/"; run ok.exe; code=$?
[ $code = 0 ] && ok "code de sortie 0" || bad "code de sortie $code"
check "go-ready écrit par l'application"       test -f "$L/data/go-ready"
check "nouvelle version installée"             test -f "$L/Programs/Pause/$EXE_NAME"
check "ancienne version déplacée en sauvegarde" test -f "$L/Programs/Pause-electron-backup/$EXE_NAME"
check "ancien dossier libéré"                  test ! -e "$L/Programs/pause-salat-desktop"
check "inscription Electron exportée"          test -s "$L/Programs/Pause-electron-backup/_migration/uninstall.reg"
check "données copiées dans backup-electron"   test -f "$L/data/backup-electron/history.sqlite"
check "inscription Electron retirée"           bash -c "! reg.exe query '$REG\\Uninstall\\electron' >/dev/null 2>&1"
check "démarrage auto Electron retiré"         bash -c "! reg.exe query '$REG\\Run' /v electron.app.Pause >/dev/null 2>&1"
check "démarrage auto repris par Pause"        regq Run Pause
check "inscription Pause créée"                regq 'Uninstall\go' DisplayVersion
check "raccourcis recréés (non vides)"         test "$(stat -c %s "$L/links/desktop.lnk")" -gt 10
check "application lancée"                     bash -c "tasklist.exe /FI 'IMAGENAME eq $EXE_NAME' | grep -q $EXE_NAME"
stop_test_app
(cd "$L/Programs/Pause" && timeout 60 "./Uninstall Pause.exe" /S "_?=$W\\Programs\\Pause")
check "désinstallation : exécutable supprimé"  test ! -e "$L/Programs/Pause/$EXE_NAME"
check "désinstallation : inscription retirée"  bash -c "! reg.exe query '$REG\\Uninstall\\go' >/dev/null 2>&1"
check "désinstallation : données conservées"   test -f "$L/data/history.sqlite"

echo "2. la nouvelle version ne démarre pas -> restauration"
setup; cp "$L.build/broken.exe" "$L/"; run broken.exe; code=$?
[ $code = 2 ] && ok "code de sortie 2" || bad "code de sortie $code"
check "ancienne version restaurée"             test -f "$L/Programs/pause-salat-desktop/$EXE_NAME"
check "sauvegarde vidée"                       test ! -e "$L/Programs/Pause-electron-backup"
check "nouvelle version retirée"               test ! -e "$L/Programs/Pause/$EXE_NAME"
check "inscription Electron restaurée"         regk 'Uninstall\electron'
check "démarrage auto Electron restauré"       regq Run electron.app.Pause
check "démarrage auto Pause retiré"            bash -c "! reg.exe query '$REG\\Run' /v Pause >/dev/null 2>&1"
check "inscription Pause retirée"              bash -c "! reg.exe query '$REG\\Uninstall\\go' >/dev/null 2>&1"
stop_test_app

echo "3. ancienne version verrouillée -> abandon sans rien changer"
setup; cp "$L.build/ok.exe" "$L/"
# Un fichier ouvert sans partage bloque le déplacement du dossier (un exécutable lancé ne suffit pas)
LOCKED="$W\\Programs\\pause-salat-desktop\\LICENSE.electron.txt"
PID="$(powershell.exe -NoProfile -Command "(Start-Process powershell.exe -ArgumentList '-NoProfile','-Command','\$f=[IO.File]::Open(''$LOCKED'',''Open'',''Read'',''None''); Start-Sleep 120' -WindowStyle Hidden -PassThru).Id" | tr -d '\r')"
sleep 3
run ok.exe; code=$?
taskkill.exe /F /PID "$PID" >/dev/null 2>&1
[ $code = 3 ] && ok "code de sortie 3" || bad "code de sortie $code"
check "ancienne version intacte"               test -f "$L/Programs/pause-salat-desktop/$EXE_NAME"
check "rien d'installé"                        test ! -e "$L/Programs/Pause/$EXE_NAME"
check "inscription Electron intacte"           regk 'Uninstall\electron'
check "démarrage auto Electron intact"         regq Run electron.app.Pause
stop_test_app

sleep 1; reg.exe delete "$REG" /f >/dev/null 2>&1; rm -rf "$L" "$L.build"
[ $FAIL = 0 ] && echo "installateur : tous les tests passent" || { echo "installateur : ÉCHECS"; exit 1; }
