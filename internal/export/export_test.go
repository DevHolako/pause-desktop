package export

import (
	"bytes"
	"strings"
	"testing"

	"github.com/DevHolako/pause-desktop-go/internal/history"
	"github.com/xuri/excelize/v2"
)

func sample() []*history.Day {
	dep := "17:10"
	return []*history.Day{
		{Date: "2026-12-10", ClockIn: "08:05", Departure: &dep, TotalPauseMins: 75, Pauses: []*history.Pause{
			{Position: 1, Start: "10:00", End: "10:15", DurationMins: 15},
			{Position: 2, Start: "12:00", End: "13:00", DurationMins: 60},
		}},
		{Date: "2026-12-09", ClockIn: "08:00", Ramadan: true, Pauses: []*history.Pause{}},
	}
}

func TestCSV(t *testing.T) {
	got := CSV(sample())
	want := "\uFEFFDate;Heure d'arrivée;Heure de sortie;Durée pauses (minutes);Durée pauses (formaté);Mode Ramadan;Nombre de pauses;Détail des pauses\r\n" +
		`2026-12-10;08:05;17:10;75;1h 15m;Non;2;"#1: 10:00-10:15 (15m) | #2: 12:00-13:00 (60m)"` + "\r\n" +
		`2026-12-09;08:00;;0;0h 00m;Oui;0;""`
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestXLSX(t *testing.T) {
	b, err := XLSX(sample())
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if names := strings.Join(f.GetSheetList(), ","); names != "Journées,Détail des pauses" {
		t.Fatalf("onglets : %s", names)
	}
	checks := map[string]string{"Journées!A1": "Date", "Journées!C3": "--:--", "Journées!E2": "1h 15m", "Journées!H3": "Aucune pause",
		"Journées!H2": "#1: 10:00 - 10:15 (15 min) | #2: 12:00 - 13:00 (60 min)", "Détail des pauses!B3": "2", "Détail des pauses!E3": "60"}
	for ref, want := range checks {
		parts := strings.SplitN(ref, "!", 2)
		if got, _ := f.GetCellValue(parts[0], parts[1]); got != want {
			t.Errorf("%s = %q, want %q", ref, got, want)
		}
	}
}
