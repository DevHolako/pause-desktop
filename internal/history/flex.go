package history

import (
	"encoding/json"
	"math"
	"strconv"
)

// Int : entier tolérant à la lecture JSON (nombre décimal, chaîne ou null), comme les
// valeurs JavaScript reçues des pages ou d'un fichier de synchronisation.
type Int int

func (n *Int) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch t := v.(type) {
	case float64:
		*n = Int(math.Trunc(t))
	case string:
		f, _ := strconv.ParseFloat(t, 64)
		*n = Int(math.Trunc(f))
	default:
		*n = 0
	}
	return nil
}

// truthy : Boolean(x) en JavaScript.
func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	default:
		return true
	}
}

// UnmarshalJSON lit une journée comme le faisait la version JavaScript : ramadan est
// « truthy », et une pause illisible est ignorée au lieu de faire échouer toute la journée.
func (d *Day) UnmarshalJSON(b []byte) error {
	var raw struct {
		Date           string            `json:"date"`
		ClockIn        string            `json:"clockIn"`
		Ramadan        any               `json:"ramadan"`
		TotalPauseMins Int               `json:"totalPauseMins"`
		Departure      *string           `json:"departure"`
		Pauses         []json.RawMessage `json:"pauses"`
		UpdatedAt      Int               `json:"updatedAt"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*d = Day{Date: raw.Date, ClockIn: raw.ClockIn, Ramadan: truthy(raw.Ramadan),
		TotalPauseMins: raw.TotalPauseMins, Departure: raw.Departure, Pauses: []*Pause{}, UpdatedAt: raw.UpdatedAt}
	for _, r := range raw.Pauses {
		var p *Pause
		if json.Unmarshal(r, &p) == nil && p != nil {
			d.Pauses = append(d.Pauses, p)
		}
	}
	return nil
}
