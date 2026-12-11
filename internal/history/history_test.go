package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func strp(s string) *string { return &s }

func TestSaveListDelete(t *testing.T) {
	file := filepath.Join(t.TempDir(), "history.sqlite")
	changes := 0
	h, err := Open(file, func() { changes++ })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	day := &Day{Date: "2026-12-10", ClockIn: "08:05", Departure: strp("17:10"), Pauses: []*Pause{
		{Start: "10:00", End: "10:15"}, nil, {Start: "12:00", End: "11:00"}, {Start: "13:00", End: "13:30"},
	}}
	if r := h.SaveDay(day); !r.OK {
		t.Fatal(r.Error)
	}
	if r := h.SaveDay(&Day{Date: "2026-12-11", ClockIn: "08:00", Ramadan: true}); !r.OK {
		t.Fatal(r.Error)
	}
	if r := h.SaveDay(&Day{Date: "2026-12-12", ClockIn: "08:00", Departure: strp("")}); r.OK || r.Error != "Heure de sortie invalide" {
		t.Fatalf("départ vide doit être refusé : %+v", r)
	}
	days, err := h.ListDays("")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range days {
		if d.UpdatedAt <= 0 {
			t.Fatalf("updatedAt absent : %+v", d)
		}
		d.UpdatedAt = 0
	}
	b, _ := json.Marshal(days)
	want := `[{"date":"2026-12-11","clockIn":"08:00","ramadan":true,"totalPauseMins":0,"departure":null,"pauses":[]},` +
		`{"date":"2026-12-10","clockIn":"08:05","ramadan":false,"totalPauseMins":45,"departure":"17:10","pauses":[` +
		`{"position":1,"start":"10:00","end":"10:15","durationMins":15},{"position":2,"start":"13:00","end":"13:30","durationMins":30}]}]`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
	if days, _ := h.ListDays("2026-12-11"); len(days) != 1 {
		t.Fatalf("fromDate : %d journées", len(days))
	}
	if r := h.DeleteDay("2026-12-10"); !r.OK {
		t.Fatal(r.Error)
	}
	if days, _ := h.ListDays(""); len(days) != 1 {
		t.Fatal("suppression inefficace")
	}
	if changes != 3 {
		t.Fatalf("3 notifications attendues, got %d", changes)
	}
	if b, err := h.ExportFile(); err != nil || len(b) < 100 || string(b[:15]) != "SQLite format 3" {
		t.Fatalf("export invalide : %v", err)
	}
}

// PAUSE_HISTORY_FIXTURE : copie d'un history.sqlite produit par la version Electron.
func TestOpenElectronDatabase(t *testing.T) {
	src := os.Getenv("PAUSE_HISTORY_FIXTURE")
	if src == "" {
		t.Skip("PAUSE_HISTORY_FIXTURE non défini")
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "history.sqlite")
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := Open(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	days, err := h.ListDays("")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d journées lues", len(days))
	if len(days) > 0 {
		d := *days[0]
		if r := h.SaveDay(&d); !r.OK {
			t.Fatal(r.Error)
		}
		again, _ := h.ListDays("")
		x, _ := json.Marshal(days[0])
		y, _ := json.Marshal(again[0])
		if string(x) != string(y) {
			t.Fatalf("réécriture non idempotente :\n%s\n%s", x, y)
		}
	}
}

func TestSaveDayKeepsGivenUpdatedAt(t *testing.T) {
	h, err := Open(filepath.Join(t.TempDir(), "h.sqlite"), nil)
	if err != nil {
		t.Fatal(err)
	}
	h.SaveDay(&Day{Date: "2026-12-10", ClockIn: "08:00", UpdatedAt: 1234})
	days, _ := h.ListDays("")
	if len(days) != 1 || days[0].UpdatedAt != 1234 {
		t.Fatalf("updatedAt non conservé : %+v", days)
	}
	var d Day
	if err := json.Unmarshal([]byte(`{"date":"2026-12-10","clockIn":"08:00","updatedAt":1.5e12}`), &d); err != nil || d.UpdatedAt != 1500000000000 {
		t.Fatalf("lecture updatedAt : %v %+v", err, d)
	}
}
