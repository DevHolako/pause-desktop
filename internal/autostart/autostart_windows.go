//go:build windows

// Package autostart : démarrage avec Windows via HKCU\…\Run, avec l'argument --autostart
// (l'application pointe alors l'heure d'arrivée). Reprend l'entrée de la version Electron.
package autostart

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	runKey     = `Software\Microsoft\Windows\CurrentVersion\Run`
	valueName  = "Pause"
	legacyName = "electron.app.Pause" // entrée créée par la version Electron
	Arg        = "--autostart"
)

func command() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return `"` + exe + `" ` + Arg, nil
}

func open(access uint32) (registry.Key, error) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, access)
	return k, err
}

func has(k registry.Key, name string) bool {
	_, _, err := k.GetStringValue(name)
	return err == nil
}

// Enabled indique si le démarrage automatique est enregistré (nouvelle ou ancienne entrée).
func Enabled() (bool, error) {
	k, err := open(registry.QUERY_VALUE)
	if err != nil {
		return false, err
	}
	defer k.Close()
	return has(k, valueName) || has(k, legacyName), nil
}

// Set active ou désactive le démarrage automatique ; l'ancienne entrée Electron est retirée.
func Set(on bool) error {
	k, err := open(registry.QUERY_VALUE | registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if has(k, legacyName) {
		if err := k.DeleteValue(legacyName); err != nil {
			return err
		}
	}
	if !on {
		if err := k.DeleteValue(valueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	cmd, err := command()
	if err != nil {
		return err
	}
	return k.SetStringValue(valueName, cmd)
}

// Migrate : met à jour notre entrée si l'exécutable a changé de place, et reprend
// l'entrée Electron seulement quand l'exécutable qu'elle lance n'existe plus
// (version Electron désinstallée) ; tant qu'il existe, elle n'est pas touchée.
func Migrate() error {
	k, err := open(registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	current, _, curErr := k.GetStringValue(valueName)
	legacy, _, legacyErr := k.GetStringValue(legacyName)
	k.Close()
	cmd, err := command()
	if err != nil {
		return err
	}
	legacyGone := false
	if legacyErr == nil {
		if exe := commandExe(legacy); exe != "" {
			if _, statErr := os.Stat(exe); errors.Is(statErr, os.ErrNotExist) {
				legacyGone = true
			}
		}
	}
	if legacyGone || (curErr == nil && current != cmd) {
		return Set(true)
	}
	return nil
}

// commandExe extrait l'exécutable d'une ligne de commande ("C:\…\app.exe" --arg).
func commandExe(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, `"`) {
		if end := strings.Index(cmd[1:], `"`); end >= 0 {
			return cmd[1 : end+1]
		}
		return ""
	}
	if i := strings.IndexByte(cmd, ' '); i >= 0 {
		return cmd[:i]
	}
	return cmd
}
