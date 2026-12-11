package core

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
)

const (
	DefaultClockIn = "08:00"
	MaxPauses      = 30
	DayRulesKey    = "dayRulesConfig"
)

// ModeRules : minutes depuis minuit / durées en minutes.
type ModeRules struct {
	WorkMins     float64 `json:"workMins"`
	MinPauseMins float64 `json:"minPauseMins"`
	MaxPauseMins float64 `json:"maxPauseMins"`
	MinOut       float64 `json:"minOut"`
	MaxOut       float64 `json:"maxOut"`
}

type DayRules struct {
	Normal  ModeRules
	Ramadan ModeRules
}

// DefaultDayRules : 8h de travail (sortie 17:00–18:00), Ramadan 7h (sortie 15:30–16:30).
var DefaultDayRules = DayRules{
	Normal:  ModeRules{WorkMins: 480, MinPauseMins: 30, MaxPauseMins: 60, MinOut: 1020, MaxOut: 1080},
	Ramadan: ModeRules{WorkMins: 420, MinPauseMins: 30, MaxPauseMins: 60, MinOut: 930, MaxOut: 990},
}

func (r DayRules) Mode(ramadan bool) ModeRules {
	if ramadan {
		return r.Ramadan
	}
	return r.Normal
}

// ParseDayRules fusionne la configuration utilisateur (valeur brute de dayRulesConfig)
// sur les règles par défaut : toute valeur absente ou non numérique retombe sur le défaut.
func ParseDayRules(raw json.RawMessage) DayRules {
	rules := DefaultDayRules
	var cfg map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &cfg) != nil {
		return rules
	}
	merge := func(base ModeRules, raw json.RawMessage) ModeRules {
		var user map[string]any
		if json.Unmarshal(raw, &user) != nil {
			return base
		}
		pick := func(f string, def float64) float64 {
			if v, ok := user[f].(float64); ok && !math.IsInf(v, 0) && !math.IsNaN(v) {
				return v
			}
			return def
		}
		return ModeRules{
			WorkMins:     pick("workMins", base.WorkMins),
			MinPauseMins: pick("minPauseMins", base.MinPauseMins),
			MaxPauseMins: pick("maxPauseMins", base.MaxPauseMins),
			MinOut:       pick("minOut", base.MinOut),
			MaxOut:       pick("maxOut", base.MaxOut),
		}
	}
	rules.Normal = merge(rules.Normal, cfg["normal"])
	rules.Ramadan = merge(rules.Ramadan, cfg["ramadan"])
	return rules
}

// Pause : pause fermée, heures "HH:MM".
type Pause struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// ParsePauses lit une liste de pauses brute ; les entrées illisibles deviennent nil.
func ParsePauses(raw []json.RawMessage) []*Pause {
	out := make([]*Pause, 0, len(raw))
	for _, r := range raw {
		var p *Pause
		if json.Unmarshal(r, &p) != nil {
			p = nil
		}
		out = append(out, p)
	}
	return out
}

func pauseMins(p *Pause) float64 {
	if p == nil || p.Start == "" || p.End == "" {
		return math.NaN()
	}
	return TimeToMins(p.End) - TimeToMins(p.Start)
}

type DayInput struct {
	ClockIn    string
	Pauses     []*Pause
	ActiveSecs float64
	Ramadan    bool
}

type DayResult struct {
	TotalPauseMins         float64 `json:"totalPauseMins"`
	EffectivePauseMins     float64 `json:"effectivePauseMins"`
	MinPauseMins           float64 `json:"minPauseMins"`
	MandatoryRemainingMins float64 `json:"mandatoryRemainingMins"`
	RemainingBreakMins     float64 `json:"remainingBreakMins"`
	DepartureMins          float64 `json:"departureMins"`
}

// ComputeDay : total des pauses, pause effective (avec minimum obligatoire), capital restant, sortie.
func ComputeDay(rules DayRules, in DayInput) DayResult {
	r := rules.Mode(in.Ramadan)
	closed := 0.0
	for _, p := range in.Pauses {
		if d := pauseMins(p); d > 0 {
			closed += d
		}
	}
	total := closed + in.ActiveSecs/60
	minPause := math.Max(0, r.MinPauseMins)
	effective := math.Max(total, minPause)
	departure := TimeToMins(in.ClockIn) + r.WorkMins + effective
	departure = math.Min(math.Max(departure, r.MinOut), r.MaxOut)
	return DayResult{
		TotalPauseMins:         total,
		EffectivePauseMins:     effective,
		MinPauseMins:           minPause,
		MandatoryRemainingMins: math.Max(0, minPause-total),
		RemainingBreakMins:     r.MaxPauseMins - total,
		DepartureMins:          math.Floor(departure),
	}
}

// RecordPause ajoute la pause [startMs, endMs] à la liste (inchangée si startMs vaut 0
// ou si la limite est atteinte). Les entrées existantes sont conservées telles quelles.
func RecordPause(pauses []json.RawMessage, startMs, endMs int64) []json.RawMessage {
	if pauses == nil {
		pauses = []json.RawMessage{} // dayPauses || []
	}
	if startMs == 0 || len(pauses) >= MaxPauses {
		return pauses
	}
	entry, _ := json.Marshal(Pause{Start: FormatMoroccoHM(startMs), End: FormatMoroccoHM(endMs)})
	out := make([]json.RawMessage, 0, len(pauses)+1)
	out = append(out, pauses...)
	return append(out, entry)
}

// CheckPauses valide une liste de pauses saisie à la main (édition de l'historique) :
// heures HH:MM, fin après le début, pas de chevauchement, au plus MaxPauses. Renvoie les
// pauses triées par heure de début, ou un message d'erreur pour l'utilisateur.
func CheckPauses(in []Pause) ([]Pause, string) {
	if len(in) > MaxPauses {
		return nil, fmt.Sprintf("%d pauses au maximum par journée", MaxPauses)
	}
	out := make([]Pause, 0, len(in))
	for _, p := range in {
		if !validHM(p.Start) || !validHM(p.End) {
			return nil, "Heure de pause invalide"
		}
		start, end := TimeToMins(p.Start), TimeToMins(p.End)
		if end <= start {
			return nil, fmt.Sprintf("La pause %s → %s doit finir après son début", p.Start, p.End)
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return TimeToMins(out[i].Start) < TimeToMins(out[j].Start) })
	for i := 1; i < len(out); i++ {
		if TimeToMins(out[i].Start) < TimeToMins(out[i-1].End) {
			return nil, fmt.Sprintf("Les pauses %s → %s et %s → %s se chevauchent",
				out[i-1].Start, out[i-1].End, out[i].Start, out[i].End)
		}
	}
	return out, ""
}

// validHM : heure « HH:MM » entre 00:00 et 23:59.
func validHM(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return (s[0]-'0')*10+(s[1]-'0') < 24 && (s[3]-'0')*10+(s[4]-'0') < 60
}
