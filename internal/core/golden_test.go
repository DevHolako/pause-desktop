package core

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// testdata/golden.json est produit par les fichiers src/shared/*.js de l'application
// Electron (v1.0.12) : chaque cas compare la sortie Go à la sortie JavaScript.

type golden struct {
	Compute []struct {
		Config json.RawMessage `json:"config"`
		Input  struct {
			ClockIn    string            `json:"clockIn"`
			DayPauses  []json.RawMessage `json:"dayPauses"`
			ActiveSecs json.RawMessage   `json:"activeSecs"`
			Ramadan    bool              `json:"ramadan"`
		} `json:"input"`
		Output map[string]json.RawMessage `json:"output"`
	} `json:"compute"`
	Alerts []struct {
		Day     SalatDay        `json:"day"`
		Lead    *float64        `json:"lead"`
		NowSecs int64           `json:"nowSecs"`
		Today   string          `json:"today"`
		Output  json.RawMessage `json:"output"`
	} `json:"alerts"`
	Nexts []struct {
		Times   map[string]float64 `json:"times"`
		NowSecs int64              `json:"nowSecs"`
		Output  struct {
			Name string  `json:"name"`
			Mins float64 `json:"mins"`
		} `json:"output"`
	} `json:"nexts"`
	Fmt []struct {
		Mins json.RawMessage `json:"mins"`
		HM   string          `json:"hm"`
		Dur  string          `json:"dur"`
	} `json:"fmt"`
	Keys []struct {
		TS  int64  `json:"ts"`
		Key string `json:"key"`
		HM  string `json:"hm"`
	} `json:"keys"`
}

func loadGolden(t *testing.T) golden {
	t.Helper()
	b, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

// num lit un nombre JSON, ou la chaîne "NaN" utilisée par le générateur.
func num(t *testing.T, raw json.RawMessage) float64 {
	t.Helper()
	if string(raw) == `"NaN"` || len(raw) == 0 || string(raw) == "null" {
		return math.NaN()
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("pas un nombre : %s", raw)
	}
	return f
}

func same(a, b float64) bool {
	return (math.IsNaN(a) && math.IsNaN(b)) || math.Abs(a-b) < 1e-9
}

func TestComputeDayMatchesJS(t *testing.T) {
	g := loadGolden(t)
	if len(g.Compute) == 0 {
		t.Fatal("aucun cas")
	}
	for i, c := range g.Compute {
		rules := ParseDayRules(c.Config)
		in := DayInput{
			ClockIn:    c.Input.ClockIn,
			Pauses:     ParsePauses(c.Input.DayPauses),
			ActiveSecs: num(t, c.Input.ActiveSecs),
			Ramadan:    c.Input.Ramadan,
		}
		out := ComputeDay(rules, in)
		got := map[string]float64{
			"totalPauseMins":         out.TotalPauseMins,
			"effectivePauseMins":     out.EffectivePauseMins,
			"minPauseMins":           out.MinPauseMins,
			"mandatoryRemainingMins": out.MandatoryRemainingMins,
			"remainingBreakMins":     out.RemainingBreakMins,
			"departureMins":          out.DepartureMins,
		}
		for k, v := range got {
			if want := num(t, c.Output[k]); !same(v, want) {
				t.Errorf("cas %d %s : go %v, js %v (config %s)", i, k, v, want, c.Config)
			}
		}
	}
}

func TestActiveSalatAlertMatchesJS(t *testing.T) {
	g := loadGolden(t)
	for i, c := range g.Alerts {
		today := c.Today
		if today == "" {
			today = "2026-12-10"
		}
		day := c.Day
		got := ActiveSalatAlert(&day, c.Lead, c.NowSecs, today)
		if string(c.Output) == "null" {
			if got != nil {
				t.Errorf("cas %d : go %+v, js null", i, *got)
			}
			continue
		}
		var want SalatAlert
		if err := json.Unmarshal(c.Output, &want); err != nil {
			t.Fatal(err)
		}
		if got == nil || got.Name != want.Name || got.Key != want.Key || !same(got.SecsUntil, want.SecsUntil) || !same(got.Mins, want.Mins) {
			t.Errorf("cas %d : go %+v, js %+v", i, got, want)
		}
	}
}

func TestNextPrayerMatchesJS(t *testing.T) {
	g := loadGolden(t)
	for i, c := range g.Nexts {
		name, mins := NextPrayer(c.Times, c.NowSecs)
		if name != c.Output.Name || !same(mins, c.Output.Mins) {
			t.Errorf("cas %d : go %s %v, js %s %v", i, name, mins, c.Output.Name, c.Output.Mins)
		}
	}
}

func TestFormattingMatchesJS(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.Fmt {
		m := num(t, c.Mins)
		if got := MinsToHM(m); got != c.HM {
			t.Errorf("MinsToHM(%v) = %q, js %q", m, got, c.HM)
		}
		if got := FormatDuration(m); got != c.Dur {
			t.Errorf("FormatDuration(%v) = %q, js %q", m, got, c.Dur)
		}
	}
	for _, c := range g.Keys {
		if got := MoroccoDateKey(c.TS); got != c.Key {
			t.Errorf("MoroccoDateKey(%d) = %q, js %q", c.TS, got, c.Key)
		}
		if got := FormatMoroccoHM(c.TS); got != c.HM {
			t.Errorf("FormatMoroccoHM(%d) = %q, js %q", c.TS, got, c.HM)
		}
	}
}

func TestRecordPause(t *testing.T) {
	existing := []json.RawMessage{json.RawMessage(`{"start":"09:00","end":"09:10","durationMins":10}`)}
	// 2026-12-10 10:00:00 UTC → 10:15:00 UTC
	out := RecordPause(existing, 1796896800000, 1796897700000)
	if len(out) != 2 || string(out[0]) != string(existing[0]) || string(out[1]) != `{"start":"10:00","end":"10:15"}` {
		t.Fatalf("inattendu : %s", out)
	}
	if got := RecordPause(existing, 0, 1); len(got) != 1 {
		t.Fatal("startMs = 0 doit laisser la liste inchangée")
	}
	full := make([]json.RawMessage, MaxPauses)
	if got := RecordPause(full, 1, 2); len(got) != MaxPauses {
		t.Fatal("limite MaxPauses non respectée")
	}
}

func TestCheckPauses(t *testing.T) {
	got, msg := CheckPauses([]Pause{{"13:00", "13:30"}, {"10:00", "10:15"}})
	if msg != "" || len(got) != 2 || got[0].Start != "10:00" {
		t.Fatalf("tri : %v %q", got, msg)
	}
	if got, msg := CheckPauses(nil); msg != "" || got == nil || len(got) != 0 {
		t.Fatalf("liste vide : %v %q", got, msg)
	}
	for _, bad := range [][]Pause{
		{{"10:00", "09:00"}},
		{{"10:00", "10:00"}},
		{{"1000", "10:30"}},
		{{"10:00", ""}},
		{{"25:00", "25:30"}},
		{{"10:00", "10:30"}, {"10:20", "10:40"}},
	} {
		if _, msg := CheckPauses(bad); msg == "" {
			t.Errorf("devrait être refusé : %v", bad)
		}
	}
	if _, msg := CheckPauses([]Pause{{"10:00", "10:30"}, {"10:30", "10:40"}}); msg != "" {
		t.Errorf("pauses consécutives acceptées : %q", msg)
	}
}
