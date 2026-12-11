// Package syncer : synchronisation de l'historique et des réglages via un dossier
// (Google Drive pour ordinateur, OneDrive, clé USB…). Fusion bidirectionnelle : aucune
// journée n'est perdue, les réglages les plus récents l'emportent, et le dossier reçoit
// l'ensemble fusionné. Format pause_sync_data.json identique à la version Electron.
package syncer

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/DevHolako/pause-desktop-go/internal/history"
	"github.com/DevHolako/pause-desktop-go/internal/store"
)

const (
	SyncFileName   = "pause_sync_data.json"
	BackupFileName = "pause_sync_data.backup.json"
	payloadVersion = 1
)

// Config : clé syncConfig du stockage.
type Config struct {
	Enabled             bool    `json:"enabled"`
	FolderPath          string  `json:"folderPath"`
	AutoSync            bool    `json:"autoSync"`
	SyncIntervalMins    float64 `json:"syncIntervalMins"`
	LastSyncTime        *int64  `json:"lastSyncTime,omitempty"`
	LastSyncStatus      string  `json:"lastSyncStatus,omitempty"`
	LastSyncError       string  `json:"lastSyncError,omitempty"`
	LastSyncMergedCount *int    `json:"lastSyncMergedCount,omitempty"`
}

var defaultConfig = Config{SyncIntervalMins: 30, LastSyncStatus: "idle"}

// PayloadConfig : réglages transportés ; un champ absent du stockage reste absent.
type PayloadConfig struct {
	DayRulesConfig json.RawMessage `json:"dayRulesConfig,omitempty"`
	IsRamadanMode  json.RawMessage `json:"isRamadanMode,omitempty"`
	SalatAlertLead json.RawMessage `json:"salatAlertLead,omitempty"`
	AutoLaunch     json.RawMessage `json:"autoLaunch,omitempty"`
	UpdatedAt      *float64        `json:"updatedAt,omitempty"`
}

type Payload struct {
	Version    int            `json:"version"`
	AppName    string         `json:"appName"`
	ExportDate string         `json:"exportDate"`
	DeviceID   string         `json:"deviceId"`
	UpdatedAt  int64          `json:"updatedAt"`
	Config     *PayloadConfig `json:"config"`
	History    []*history.Day `json:"history"`
}

type Result struct {
	OK              bool   `json:"ok"`
	MergedDaysCount *int   `json:"mergedDaysCount,omitempty"`
	ConfigUpdated   *bool  `json:"configUpdated,omitempty"`
	Error           string `json:"error,omitempty"`
	SyncedAt        *int64 `json:"syncedAt,omitempty"`
	FolderPath      string `json:"folderPath,omitempty"`
}

type Status struct {
	IsSyncing           bool    `json:"isSyncing"`
	LastSyncTime        *int64  `json:"lastSyncTime,omitempty"`
	LastSyncStatus      string  `json:"lastSyncStatus,omitempty"`
	LastSyncError       string  `json:"lastSyncError,omitempty"`
	LastSyncMergedCount *int    `json:"lastSyncMergedCount,omitempty"`
	DetectedDrivePath   *string `json:"detectedDrivePath"`
	Config              Config  `json:"config"`
}

// DetectDrivePath cherche un dossier Google Drive (ou OneDrive) sur la machine.
func DetectDrivePath() *string {
	home, _ := os.UserHomeDir()
	candidates := []string{
		`G:\Mon Drive`, `G:\My Drive`, `G:\`,
		filepath.Join(home, "Google Drive", "Mon Drive"),
		filepath.Join(home, "Google Drive", "My Drive"),
		filepath.Join(home, "Google Drive"),
		filepath.Join(home, "OneDrive"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return &c
		}
	}
	return nil
}

type Manager struct {
	store     *store.Store
	history   *history.History
	broadcast func(Status)
	deviceID  string

	mu        sync.Mutex
	isSyncing bool
	stop      chan struct{}
}

func New(st *store.Store, h *history.History, broadcast func(Status)) *Manager {
	if broadcast == nil {
		broadcast = func(Status) {}
	}
	m := &Manager{store: st, history: h, broadcast: broadcast}
	m.deviceID = st.String("syncDeviceId")
	if m.deviceID == "" {
		b := make([]byte, 6)
		rand.Read(b)
		m.deviceID = "pause_" + hex.EncodeToString(b)
		st.SetValues(map[string]any{"syncDeviceId": m.deviceID})
	}
	return m
}

func (m *Manager) Config() Config {
	c := defaultConfig
	m.store.Decode("syncConfig", &c)
	return c
}

// AutoSyncEnabled : synchronisation automatique active.
func (m *Manager) AutoSyncEnabled() bool {
	c := m.Config()
	return c.Enabled && c.AutoSync
}

// SaveConfig fusionne un patch JSON dans la configuration. Le planificateur n'est
// relancé que si un réglage de planification change (la version Electron le relançait
// à chaque mise à jour de statut, ce qui resynchronisait toutes les 8 secondes).
func (m *Manager) SaveConfig(patch map[string]json.RawMessage) (Config, error) {
	cur := m.Config()
	merged := map[string]json.RawMessage{}
	b, _ := json.Marshal(cur)
	json.Unmarshal(b, &merged)
	for k, v := range patch {
		if len(v) > 0 {
			merged[k] = v
		}
	}
	b, _ = json.Marshal(merged)
	next := defaultConfig
	if err := json.Unmarshal(b, &next); err != nil {
		return cur, fmt.Errorf("configuration de synchronisation invalide : %w", err)
	}
	m.save(next)
	if cur.Enabled != next.Enabled || cur.AutoSync != next.AutoSync || cur.FolderPath != next.FolderPath || cur.SyncIntervalMins != next.SyncIntervalMins {
		m.StartSchedule()
	}
	m.broadcast(m.Status())
	return next, nil
}

func (m *Manager) save(c Config) {
	if _, err := m.store.SetValues(map[string]any{"syncConfig": c}); err != nil {
		log.Printf("[sync] enregistrement de la configuration impossible : %v", err)
	}
}

func (m *Manager) update(fn func(*Config)) {
	c := m.Config()
	fn(&c)
	m.save(c)
}

func (m *Manager) Status() Status {
	c := m.Config()
	m.mu.Lock()
	syncing := m.isSyncing
	m.mu.Unlock()
	return Status{
		IsSyncing:           syncing,
		LastSyncTime:        c.LastSyncTime,
		LastSyncStatus:      c.LastSyncStatus,
		LastSyncError:       c.LastSyncError,
		LastSyncMergedCount: c.LastSyncMergedCount,
		DetectedDrivePath:   DetectDrivePath(),
		Config:              c,
	}
}

// StartSchedule (re)lance la synchronisation périodique et la synchro initiale (8 s).
func (m *Manager) StartSchedule() {
	m.StopSchedule()
	c := m.Config()
	if !c.Enabled || !c.AutoSync || c.FolderPath == "" {
		return
	}
	mins := c.SyncIntervalMins
	if mins == 0 {
		mins = 30
	}
	interval := time.Duration(max(5, mins) * float64(time.Minute))
	stop := make(chan struct{})
	m.mu.Lock()
	m.stop = stop
	m.mu.Unlock()
	go func() {
		startup := time.NewTimer(8 * time.Second)
		ticker := time.NewTicker(interval)
		defer startup.Stop()
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-startup.C:
				if m.AutoSyncEnabled() {
					m.Sync()
				}
			case <-ticker.C:
				m.Sync()
			}
		}
	}()
}

func (m *Manager) StopSchedule() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop != nil {
		close(m.stop)
		m.stop = nil
	}
}

// TriggerAuto lance une synchronisation en arrière-plan si la synchro automatique est active.
func (m *Manager) TriggerAuto(delay time.Duration) {
	if !m.AutoSyncEnabled() {
		return
	}
	go func() {
		time.Sleep(delay)
		m.Sync()
	}()
}

// Sync : lit le dossier, fusionne, réécrit le dossier.
func (m *Manager) Sync() Result {
	m.mu.Lock()
	if m.isSyncing {
		m.mu.Unlock()
		return Result{OK: false, Error: "Une synchronisation est déjà en cours"}
	}
	c := m.Config()
	if c.FolderPath == "" {
		m.mu.Unlock()
		return Result{OK: false, Error: "Veuillez sélectionner un dossier de synchronisation (ex: votre dossier Google Drive)"}
	}
	m.isSyncing = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.isSyncing = false
		m.mu.Unlock()
		m.broadcast(m.Status())
	}()

	m.update(func(c *Config) { c.LastSyncStatus = "syncing"; c.LastSyncError = "" })
	m.broadcast(m.Status())

	merged, err := m.syncFolder(c.FolderPath)
	if err != nil {
		log.Printf("[sync] échec de la synchronisation : %v", err)
		m.update(func(c *Config) { c.LastSyncStatus = "error"; c.LastSyncError = err.Error() })
		return Result{OK: false, Error: err.Error(), FolderPath: c.FolderPath}
	}
	now := time.Now().UnixMilli()
	m.update(func(c *Config) {
		c.LastSyncTime = &now
		c.LastSyncStatus = "success"
		c.LastSyncError = ""
		c.LastSyncMergedCount = &merged.count
	})
	return Result{OK: true, MergedDaysCount: &merged.count, ConfigUpdated: &merged.configUpdated, SyncedAt: &now, FolderPath: c.FolderPath}
}

type mergeOutcome struct {
	payload       *Payload
	count         int
	configUpdated bool
}

func (m *Manager) syncFolder(folder string) (*mergeOutcome, error) {
	local, err := m.buildLocalPayload()
	if err != nil {
		return nil, err
	}
	remote, err := readFromFolder(folder)
	if err != nil {
		return nil, err
	}
	out := m.merge(local, remote)
	if err := writeToFolder(folder, out.payload); err != nil {
		return nil, err
	}
	return out, nil
}

func isoNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func (m *Manager) buildLocalPayload() (*Payload, error) {
	days, err := m.history.ListDays("")
	if err != nil {
		return nil, err
	}
	raw := func(k string) json.RawMessage { v, _ := m.store.Raw(k); return v }
	var updatedAt float64
	if !m.store.Decode("syncConfigUpdatedAt", &updatedAt) || updatedAt == 0 {
		updatedAt = float64(time.Now().UnixMilli())
	}
	return &Payload{
		Version:    payloadVersion,
		AppName:    "Pause",
		ExportDate: isoNow(),
		DeviceID:   m.deviceID,
		UpdatedAt:  time.Now().UnixMilli(),
		Config: &PayloadConfig{
			DayRulesConfig: raw("dayRulesConfig"),
			IsRamadanMode:  raw("isRamadanMode"),
			SalatAlertLead: raw("salatAlertLead"),
			AutoLaunch:     raw("autoLaunch"),
			UpdatedAt:      &updatedAt,
		},
		History: days,
	}, nil
}

func dayJSON(d *history.Day) string { b, _ := json.Marshal(d); return string(b) }

// pickBestDay : la version modifiée le plus récemment quand les deux portent leur date de
// modification (une pause supprimée ou raccourcie n'est donc pas annulée) ; sinon, comme la
// version Electron : celle avec heure de sortie, puis la plus de pauses, puis le plus long total.
func pickBestDay(a, b *history.Day) *history.Day {
	if a.UpdatedAt > 0 && b.UpdatedAt > 0 && a.UpdatedAt != b.UpdatedAt {
		if b.UpdatedAt > a.UpdatedAt {
			return b
		}
		return a
	}
	aDep := a.Departure != nil && *a.Departure != ""
	bDep := b.Departure != nil && *b.Departure != ""
	if aDep && !bDep {
		return a
	}
	if bDep && !aDep {
		return b
	}
	if len(b.Pauses) > len(a.Pauses) {
		return b
	}
	if len(a.Pauses) > len(b.Pauses) {
		return a
	}
	if b.TotalPauseMins >= a.TotalPauseMins {
		return b
	}
	return a
}

func (m *Manager) merge(local, remote *Payload) *mergeOutcome {
	if remote == nil {
		return &mergeOutcome{payload: local, count: len(local.History)}
	}
	count := 0
	localDays := map[string]*history.Day{}
	for _, d := range local.History {
		localDays[d.Date] = d
	}
	remoteDays := map[string]*history.Day{}
	for _, d := range remote.History {
		if d != nil {
			// Fichier écrit par une version sans date par journée (Electron, Go ≤ 2.0.1) :
			// chaque journée date au plus de l'écriture du fichier.
			if d.UpdatedAt <= 0 && remote.UpdatedAt > 0 {
				d.UpdatedAt = history.Int(remote.UpdatedAt)
			}
			remoteDays[d.Date] = d
		}
	}
	var merged []*history.Day
	for date, l := range localDays {
		r, ok := remoteDays[date]
		if !ok {
			merged = append(merged, l)
			continue
		}
		chosen := pickBestDay(l, r)
		if chosen == r && dayJSON(r) != dayJSON(l) {
			m.history.SaveDay(r)
			count++
		}
		merged = append(merged, chosen)
	}
	for date, r := range remoteDays {
		if _, ok := localDays[date]; ok {
			continue
		}
		// Nouvelle journée reçue de l'autre machine : on l'enregistre en local
		m.history.SaveDay(r)
		merged = append(merged, r)
		count++
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Date > merged[j].Date })
	if merged == nil {
		merged = []*history.Day{}
	}

	config := local.Config
	configUpdated := false
	if rc := remote.Config; rc != nil && rc.UpdatedAt != nil {
		localTime := 0.0
		if local.Config.UpdatedAt != nil {
			localTime = *local.Config.UpdatedAt
		}
		if *rc.UpdatedAt > localTime {
			// Réglages distants plus récents : on les applique en local
			patch := map[string]json.RawMessage{}
			patch["syncConfigUpdatedAt"], _ = json.Marshal(*rc.UpdatedAt)
			for k, v := range map[string]json.RawMessage{
				"dayRulesConfig": rc.DayRulesConfig, "isRamadanMode": rc.IsRamadanMode,
				"salatAlertLead": rc.SalatAlertLead, "autoLaunch": rc.AutoLaunch,
			} {
				if len(v) > 0 {
					patch[k] = v
				}
			}
			m.store.Set(patch)
			copied := *rc
			config = &copied
			configUpdated = true
		}
	}
	return &mergeOutcome{
		payload: &Payload{
			Version: payloadVersion, AppName: "Pause", ExportDate: isoNow(), DeviceID: m.deviceID,
			UpdatedAt: time.Now().UnixMilli(), Config: config, History: merged,
		},
		count:         count,
		configUpdated: configUpdated,
	}
}

// ExportPackage : sauvegarde manuelle (JSON indenté).
func (m *Manager) ExportPackage() (string, error) {
	p, err := m.buildLocalPayload()
	if err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	return string(b), err
}

// ImportPackage fusionne une sauvegarde manuelle (sans écrire dans le dossier).
func (m *Manager) ImportPackage(jsonStr string) Result {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jsonStr), &probe); err != nil {
		return Result{OK: false, Error: "Fichier JSON invalide"}
	}
	var hist []json.RawMessage
	if json.Unmarshal(probe["history"], &hist) != nil || hist == nil {
		return Result{OK: false, Error: "Le fichier ne contient pas d’historique valide"}
	}
	var remote Payload
	if err := json.Unmarshal([]byte(jsonStr), &remote); err != nil {
		return Result{OK: false, Error: "Le fichier ne contient pas d’historique valide"}
	}
	local, err := m.buildLocalPayload()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	out := m.merge(local, &remote)
	now := time.Now().UnixMilli()
	return Result{OK: true, MergedDaysCount: &out.count, ConfigUpdated: &out.configUpdated, SyncedAt: &now}
}

func readFromFolder(folder string) (*Payload, error) {
	if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
		return nil, os.MkdirAll(folder, 0o755)
	}
	file := filepath.Join(folder, SyncFileName)
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var p Payload
	if err == nil {
		if err = json.Unmarshal(b, &p); err == nil {
			return &p, nil
		}
	}
	log.Printf("[sync] fichier de synchronisation illisible, tentative avec la sauvegarde : %v", err)
	if bb, berr := os.ReadFile(filepath.Join(folder, BackupFileName)); berr == nil {
		var bp Payload
		if jerr := json.Unmarshal(bb, &bp); jerr != nil {
			return nil, jerr
		}
		return &bp, nil
	}
	return nil, fmt.Errorf("Fichier de synchronisation corrompu : %v", err)
}

func writeToFolder(folder string, p *Payload) error {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	target := filepath.Join(folder, SyncFileName)
	content, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	// Sauvegarder la version précédente s'il y en a une
	if prev, err := os.ReadFile(target); err == nil {
		os.WriteFile(filepath.Join(folder, BackupFileName), prev, 0o644)
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, content, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}
