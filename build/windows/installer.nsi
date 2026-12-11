; Installateur Windows de Pause (version Go), par utilisateur, sans droits administrateur.
;
; Migration depuis la version Electron (pause-salat-desktop) :
;   1. ferme Pause, copie state.json et history.sqlite dans %APPDATA%\Pause\backup-electron ;
;   2. déplace l'application Electron dans %LOCALAPPDATA%\Programs\Pause-electron-backup
;      (sauvegarde, pas de suppression) et retire son inscription, ses raccourcis et son
;      démarrage automatique (sauvegardés pour pouvoir les restaurer) ;
;   3. installe Pause.exe, le lance et attend qu'il signale que l'interface fonctionne
;      (%APPDATA%\Pause\go-ready) ; sinon restaure la version Electron ;
;   4. après 5 minutes de fonctionnement, l'application supprime la sauvegarde
;      (internal/migrate) ; les données et leur copie backup-electron sont conservées.
;
; makensis -DVERSION=2.0.0 -DVERSION4=2.0.0.0 -DEXE=… -DICON=… -DWEBVIEW2=… -DOUTFILE=… installer.nsi
; Tous les emplacements (dossiers, registre, nom de l'exécutable) peuvent être remplacés par -D
; pour tester l'installateur sans toucher à l'installation réelle (voir scripts/test-installer.sh).

Unicode true
ManifestDPIAware true
!include LogicLib.nsh
!include FileFunc.nsh

!ifndef VERSION
  !error "VERSION manquant"
!endif

!define /ifndef APP_EXE      "Pause.exe"
!define /ifndef INSTALL_DIR  "$LOCALAPPDATA\Programs\Pause"
!define /ifndef LEGACY_DIR   "$LOCALAPPDATA\Programs\pause-salat-desktop"
!define /ifndef BACKUP_DIR   "$LOCALAPPDATA\Programs\Pause-electron-backup"
!define /ifndef DATA_DIR     "$APPDATA\Pause"
!define /ifndef LINK_DESKTOP "${LINK_DESKTOP}"
!define /ifndef LINK_MENU    "${LINK_MENU}"
!define /ifndef APPKEY       "Software\Microsoft\Windows\CurrentVersion\Uninstall\com.devholako.pause"
!define /ifndef RUNKEY       "Software\Microsoft\Windows\CurrentVersion\Run"
!define /ifndef RUN_NAME     "Pause"
!define /ifndef LEGACY_KEY   "Software\Microsoft\Windows\CurrentVersion\Uninstall\d3d87231-a7c2-5ce9-9156-77f6589085db"
!define /ifndef LEGACY_RUN   "electron.app.Pause"
!define /ifndef READY_WAIT   90
!define WV2_GUID "{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

Name "Pause"
OutFile "${OUTFILE}"
Icon "${ICON}"
UninstallIcon "${ICON}"
InstallDir "${INSTALL_DIR}"
RequestExecutionLevel user
SetCompressor /SOLID lzma
ShowInstDetails show
ShowUninstDetails nevershow
AutoCloseWindow true
BrandingText "Pause ${VERSION}"
Caption "Installation de Pause ${VERSION}"
UninstallCaption "Désinstallation de Pause"

VIProductVersion "${VERSION4}"
VIAddVersionKey "ProductName" "Pause"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "FileDescription" "Installation de Pause"
VIAddVersionKey "CompanyName" "DevHolako"
VIAddVersionKey "LegalCopyright" "DevHolako"

Page instfiles
UninstPage instfiles

Var LegacyDir
Var BackupDir
Var HadLegacy
Var LegacyRun
Var HadAutostart

; Laisse Pause se fermer (la mise à jour est lancée pendant qu'il quitte), puis le force.
; Pas de /T : l'installateur peut être un processus enfant de Pause.
Function KillPause
  StrCpy $2 0
  ${Do}
    nsExec::Exec 'cmd.exe /C tasklist /NH /FI "IMAGENAME eq ${APP_EXE}" | find /I "${APP_EXE}"'
    Pop $0
    ${If} $0 != 0
    ${OrIf} $2 >= 8
      ${Break}
    ${EndIf}
    IntOp $2 $2 + 1
    Sleep 1000
  ${Loop}
  nsExec::Exec 'taskkill /F /IM ${APP_EXE}'
  Pop $0
  Sleep 1500
FunctionEnd

; ---------------------------------------------------------------- Sauvegarde Electron

Function BackupLegacy
  DetailPrint "Sauvegarde de l'ancienne version de Pause..."
  CreateDirectory "${DATA_DIR}\backup-electron"
  CopyFiles /SILENT "${DATA_DIR}\state.json" "${DATA_DIR}\backup-electron"
  CopyFiles /SILENT "${DATA_DIR}\history.sqlite" "${DATA_DIR}\backup-electron"

  RMDir /r "$BackupDir"
  ClearErrors
  Rename "$LegacyDir" "$BackupDir"
  ${If} ${Errors}
    Sleep 3000
    ClearErrors
    Rename "$LegacyDir" "$BackupDir"
  ${EndIf}
  ${If} ${Errors}
  ${OrIfNot} ${FileExists} "$BackupDir\${APP_EXE}"
    ; Fichiers encore verrouillés : on relance l'ancienne version et on s'arrête là
    Exec '"$LegacyDir\${APP_EXE}"'
    MessageBox MB_ICONSTOP "Impossible de remplacer l'ancienne version de Pause (fichiers utilisés). Fermez Pause puis relancez l'installation." /SD IDOK
    SetErrorLevel 3
    Quit
  ${EndIf}
  StrCpy $HadLegacy 1

  ; Inscription, démarrage automatique : sauvegardés puis retirés
  CreateDirectory "$BackupDir\_migration"
  nsExec::Exec 'reg.exe export "HKCU\${LEGACY_KEY}" "$BackupDir\_migration\uninstall.reg" /y'
  Pop $0
  ReadRegStr $LegacyRun HKCU "${RUNKEY}" "${LEGACY_RUN}"
  ${If} $LegacyRun != ""
    StrCpy $HadAutostart 1
  ${EndIf}
  DeleteRegKey HKCU "${LEGACY_KEY}"
  DeleteRegValue HKCU "${RUNKEY}" "${LEGACY_RUN}"
  Delete "${LINK_DESKTOP}"
  Delete "${LINK_MENU}"
FunctionEnd

Function Rollback
  DetailPrint "La nouvelle version ne démarre pas : restauration de l'ancienne..."
  Call KillPause
  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\Uninstall Pause.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${APPKEY}"
  DeleteRegValue HKCU "${RUNKEY}" "${RUN_NAME}"

  Rename "$BackupDir" "$LegacyDir"
  nsExec::Exec 'reg.exe import "$LegacyDir\_migration\uninstall.reg"'
  Pop $0
  RMDir /r "$LegacyDir\_migration"
  ${If} $LegacyRun != ""
    WriteRegStr HKCU "${RUNKEY}" "${LEGACY_RUN}" "$LegacyRun"
  ${EndIf}
  CreateShortcut "${LINK_DESKTOP}" "$LegacyDir\${APP_EXE}"
  CreateShortcut "${LINK_MENU}" "$LegacyDir\${APP_EXE}"
  Exec '"$LegacyDir\${APP_EXE}"'
  MessageBox MB_ICONEXCLAMATION "La nouvelle version de Pause n'a pas pu démarrer. L'ancienne version a été restaurée, vos données sont intactes." /SD IDOK
  SetErrorLevel 2
FunctionEnd

; ---------------------------------------------------------------- WebView2

Function EnsureWebView2
  SetRegView 64
  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\${WV2_GUID}" "pv"
  ${If} $0 == ""
    ReadRegStr $0 HKLM "SOFTWARE\Microsoft\EdgeUpdate\Clients\${WV2_GUID}" "pv"
  ${EndIf}
  ${If} $0 == ""
    ReadRegStr $0 HKCU "Software\Microsoft\EdgeUpdate\Clients\${WV2_GUID}" "pv"
  ${EndIf}
  SetRegView lastused
  ${If} $0 == ""
  ${OrIf} $0 == "0.0.0.0"
    DetailPrint "Installation du composant WebView2..."
    InitPluginsDir
    SetOutPath "$PLUGINSDIR"
    File "/oname=MicrosoftEdgeWebview2Setup.exe" "${WEBVIEW2}"
    ExecWait '"$PLUGINSDIR\MicrosoftEdgeWebview2Setup.exe" /silent /install'
  ${EndIf}
FunctionEnd

; ---------------------------------------------------------------- Installation

Section "Pause"
  SetShellVarContext current
  ; /D= (passé par electron-updater) est ignoré : la version Go s'installe toujours ici
  StrCpy $INSTDIR "${INSTALL_DIR}"
  StrCpy $LegacyDir "${LEGACY_DIR}"
  StrCpy $BackupDir "${BACKUP_DIR}"
  StrCpy $HadLegacy 0
  StrCpy $HadAutostart 0

  DetailPrint "Fermeture de Pause..."
  Call KillPause

  ${If} ${FileExists} "$LegacyDir\${APP_EXE}"
    Call BackupLegacy
  ${EndIf}
  ReadRegStr $0 HKCU "${RUNKEY}" "${RUN_NAME}"
  ${If} $0 != ""
    StrCpy $HadAutostart 1
  ${EndIf}

  Call EnsureWebView2

  DetailPrint "Installation de Pause ${VERSION}..."
  SetOutPath "$INSTDIR"
  File "/oname=${APP_EXE}" "${EXE}"
  WriteUninstaller "$INSTDIR\Uninstall Pause.exe"

  WriteRegStr HKCU "${APPKEY}" "DisplayName" "Pause"
  WriteRegStr HKCU "${APPKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${APPKEY}" "Publisher" "DevHolako"
  WriteRegStr HKCU "${APPKEY}" "DisplayIcon" "$INSTDIR\${APP_EXE},0"
  WriteRegStr HKCU "${APPKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${APPKEY}" "UninstallString" '"$INSTDIR\Uninstall Pause.exe"'
  WriteRegStr HKCU "${APPKEY}" "QuietUninstallString" '"$INSTDIR\Uninstall Pause.exe" /S'
  WriteRegDWORD HKCU "${APPKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${APPKEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  WriteRegDWORD HKCU "${APPKEY}" "EstimatedSize" $0

  CreateShortcut "${LINK_DESKTOP}" "$INSTDIR\${APP_EXE}"
  CreateShortcut "${LINK_MENU}" "$INSTDIR\${APP_EXE}"
  ${If} $HadAutostart == 1
    WriteRegStr HKCU "${RUNKEY}" "${RUN_NAME}" '"$INSTDIR\${APP_EXE}" --autostart'
  ${EndIf}

  ; Démarrage et contrôle : l'interface doit signaler qu'elle fonctionne
  DetailPrint "Démarrage de Pause..."
  Delete "${DATA_DIR}\go-ready"
  Exec '"$INSTDIR\${APP_EXE}"'
  StrCpy $1 0
  ${Do}
    ${If} ${FileExists} "${DATA_DIR}\go-ready"
      ${Break}
    ${EndIf}
    IntOp $1 $1 + 1
    ${If} $1 > ${READY_WAIT}
      ${Break}
    ${EndIf}
    Sleep 1000
  ${Loop}

  ${If} ${FileExists} "${DATA_DIR}\go-ready"
    DetailPrint "Pause ${VERSION} est installé et fonctionne."
  ${ElseIf} $HadLegacy == 1
    Call Rollback
  ${Else}
    MessageBox MB_ICONEXCLAMATION "Pause est installé mais n'a pas pu démarrer. Vérifiez que Microsoft Edge WebView2 est installé, puis relancez Pause." /SD IDOK
    SetErrorLevel 2
  ${EndIf}
SectionEnd

; ---------------------------------------------------------------- Désinstallation

Section "Uninstall"
  SetShellVarContext current
  nsExec::Exec 'taskkill /F /IM ${APP_EXE}'
  Pop $0
  Sleep 1000
  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\Uninstall Pause.exe"
  RMDir "$INSTDIR"
  Delete "${LINK_DESKTOP}"
  Delete "${LINK_MENU}"
  DeleteRegKey HKCU "${APPKEY}"
  DeleteRegValue HKCU "${RUNKEY}" "${RUN_NAME}"
  ; Les données (%APPDATA%\Pause) sont conservées
SectionEnd
