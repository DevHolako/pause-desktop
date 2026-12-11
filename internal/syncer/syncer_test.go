package syncer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/DevHolako/pause-desktop-go/internal/history"
	"github.com/DevHolako/pause-desktop-go/internal/store"
)

func strp(s string) *string { return &s }

func newManager(t *testing.T, dir string) (*Manager, *store.Store, *history.History) {
	t.Helper()
	st := store.Open(filepath.Join(dir, "state.json"))
	h, err := history.Open(filepath.Join(dir, "history.sqlite"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return New(st, h, nil), st, h
}

func TestTwoDeviceMerge(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "drive", "pause") // dossier inexistant : créé
	a, stA, hA := newManager(t, t.TempDir())
	b, stB, hB := newManager(t, t.TempDir())
	for _, m := range []*Manager{a, b} {
		if _, err := m.SaveConfig(map[string]json.RawMessage{"folderPath": mustJSON(shared), "enabled": json.RawMessage("true")}); err != nil {
			t.Fatal(err)
		}
	}
	hA.SaveDay(&history.Day{Date: "2026-12-01", ClockIn: "08:00"})
	hA.SaveDay(&history.Day{Date: "2026-12-02", ClockIn: "08:00"})
	hB.SaveDay(&history.Day{Date: "2026-12-02", ClockIn: "08:10", Departure: strp("17:10")}) // plus complète
	hB.SaveDay(&history.Day{Date: "2026-12-03", ClockIn: "08:00"})
	stA.SetValues(map[string]any{"syncConfigUpdatedAt": 1000, "isRamadanMode": false})
	stB.SetValues(map[string]any{"syncConfigUpdatedAt": 2000, "isRamadanMode": true, "salatAlertLead": nil})

	if r := a.Sync(); !r.OK || *r.MergedDaysCount != 2 {
		t.Fatalf("première synchro : %+v", r)
	}
	if r := b.Sync(); !r.OK || *r.MergedDaysCount != 1 || *r.ConfigUpdated {
		t.Fatalf("seconde synchro : %+v", r) // B reçoit 12-01 ; sa config (plus récente) reste
	}
	if r := a.Sync(); !r.OK || *r.MergedDaysCount != 2 || !*r.ConfigUpdated {
		t.Fatalf("troisième synchro : %+v", r) // A reçoit 12-02 (complète) et 12-03 + config de B
	}
	days, _ := hA.ListDays("")
	if len(days) != 3 || days[1].Departure == nil || *days[1].Departure != "17:10" {
		t.Fatalf("historique fusionné inattendu : %s", mustJSON(days))
	}
	if !stA.Bool("isRamadanMode") {
		t.Fatal("la config la plus récente doit être appliquée")
	}
	if v, ok := stA.Raw("salatAlertLead"); !ok || string(v) != "null" {
		t.Fatal("salatAlertLead null doit être transmis")
	}
	if _, err := os.Stat(filepath.Join(shared, BackupFileName)); err != nil {
		t.Fatal("sauvegarde absente")
	}
	// Fichier principal corrompu : repli sur la sauvegarde.
	os.WriteFile(filepath.Join(shared, SyncFileName), []byte("{corrompu"), 0o644)
	if r := a.Sync(); !r.OK {
		t.Fatalf("repli sur sauvegarde : %+v", r)
	}
	if st := a.Status(); st.LastSyncStatus != "success" || st.IsSyncing {
		t.Fatalf("statut : %+v", st)
	}
}

func TestImportRejectsInvalid(t *testing.T) {
	m, _, _ := newManager(t, t.TempDir())
	if r := m.ImportPackage("nope"); r.OK || r.Error != "Fichier JSON invalide" {
		t.Fatalf("%+v", r)
	}
	if r := m.ImportPackage(`{"history": 3}`); r.OK {
		t.Fatalf("%+v", r)
	}
	if r := m.ImportPackage(`{"history": [{"date":"2026-12-05","clockIn":"08:00","pauses":[]}]}`); !r.OK || *r.MergedDaysCount != 1 {
		t.Fatalf("%+v", r)
	}
}

// PAUSE_SYNC_FIXTURE : copie d'un pause_sync_data.json produit par la version Electron.
func TestReadElectronPayload(t *testing.T) {
	src := os.Getenv("PAUSE_SYNC_FIXTURE")
	if src == "" {
		t.Skip("PAUSE_SYNC_FIXTURE non défini")
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	m, _, h := newManager(t, t.TempDir())
	if r := m.ImportPackage(string(b)); !r.OK {
		t.Fatalf("%+v", r)
	}
	var p Payload
	json.Unmarshal(b, &p)
	days, _ := h.ListDays("")
	if len(days) != len(p.History) {
		t.Fatalf("%d journées importées sur %d", len(days), len(p.History))
	}
	// Ré-export : mêmes journées, même forme que l'original.
	out, _ := m.ExportPackage()
	var back Payload
	json.Unmarshal([]byte(out), &back)
	if string(mustJSON(back.History)) != string(mustJSON(p.History)) {
		t.Fatal("les journées ré-exportées diffèrent de l'original")
	}
	t.Logf("%d journées, config %s", len(days), mustJSON(p.Config))
}

func mustJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

// Une pause supprimée sur une machine ne doit pas revenir depuis la copie de l'autre.
func TestEditedDayWinsOverFullerOlderCopy(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "pause")
	a, _, hA := newManager(t, t.TempDir())
	b, _, hB := newManager(t, t.TempDir())
	for _, m := range []*Manager{a, b} {
		m.SaveConfig(map[string]json.RawMessage{"folderPath": mustJSON(shared), "enabled": json.RawMessage("true")})
	}
	two := []*history.Pause{{Start: "10:00", End: "10:15"}, {Start: "13:00", End: "13:30"}}
	hA.SaveDay(&history.Day{Date: "2026-12-01", ClockIn: "08:00", Departure: strp("17:15"), Pauses: two, UpdatedAt: 1000})
	if r := a.Sync(); !r.OK {
		t.Fatal(r.Error)
	}
	if r := b.Sync(); !r.OK {
		t.Fatal(r.Error)
	}
	// B supprime une pause (modification plus récente)
	hB.SaveDay(&history.Day{Date: "2026-12-01", ClockIn: "08:00", Departure: strp("17:00"), Pauses: two[:1], UpdatedAt: 2000})
	if r := b.Sync(); !r.OK {
		t.Fatal(r.Error)
	}
	if r := a.Sync(); !r.OK {
		t.Fatal(r.Error)
	}
	for name, h := range map[string]*history.History{"A": hA, "B": hB} {
		days, _ := h.ListDays("")
		if len(days) != 1 || len(days[0].Pauses) != 1 || days[0].UpdatedAt != 2000 {
			t.Fatalf("%s : la suppression doit gagner : %s", name, mustJSON(days))
		}
	}
}

// Fichier d'une ancienne version (sans date par journée) : la date d'écriture du fichier sert
// de référence. Une modification locale postérieure gagne, une antérieure perd.
func TestOldClientFileUsesPayloadTime(t *testing.T) {
	for _, tc := range []struct {
		fileTime int64
		want     int
	}{{1500, 1}, {3000, 2}} {
		shared := filepath.Join(t.TempDir(), "pause")
		a, _, hA := newManager(t, t.TempDir())
		a.SaveConfig(map[string]json.RawMessage{"folderPath": mustJSON(shared), "enabled": json.RawMessage("true")})
		two := []*history.Pause{{Start: "10:00", End: "10:15"}, {Start: "13:00", End: "13:30"}}
		hA.SaveDay(&history.Day{Date: "2026-12-01", ClockIn: "08:00", Departure: strp("17:15"), Pauses: two, UpdatedAt: 1000})
		if r := a.Sync(); !r.OK {
			t.Fatal(r.Error)
		}
		file := filepath.Join(shared, SyncFileName)
		var p map[string]any
		b, _ := os.ReadFile(file)
		json.Unmarshal(b, &p)
		for _, d := range p["history"].([]any) {
			delete(d.(map[string]any), "updatedAt")
		}
		p["updatedAt"] = tc.fileTime
		b, _ = json.Marshal(p)
		os.WriteFile(file, b, 0o644)

		hA.SaveDay(&history.Day{Date: "2026-12-01", ClockIn: "08:00", Departure: strp("17:00"), Pauses: two[:1], UpdatedAt: 2000})
		if r := a.Sync(); !r.OK {
			t.Fatal(r.Error)
		}
		days, _ := hA.ListDays("")
		if len(days) != 1 || len(days[0].Pauses) != tc.want {
			t.Fatalf("fichier daté %d : %d pause(s) attendue(s) : %s", tc.fileTime, tc.want, mustJSON(days))
		}
	}
}
