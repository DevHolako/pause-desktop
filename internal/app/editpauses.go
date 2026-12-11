package app

import (
	"encoding/json"
	"log"

	"github.com/DevHolako/pause-desktop-go/internal/core"
	"github.com/DevHolako/pause-desktop-go/internal/history"
)

// setDayPauses remplace les pauses d'une journée (page Historique : ajout, modification,
// suppression). La sortie est recalculée avec les règles actuelles. Pour la journée en
// cours, les pauses du popup sont mises à jour aussi.
func (a *App) setDayPauses(date string, raw json.RawMessage) history.Result {
	var in []core.Pause
	if err := json.Unmarshal(raw, &in); err != nil {
		log.Printf("[history] pauses illisibles pour %s : %v", date, err)
		return history.Result{OK: false, Error: "Pauses illisibles"}
	}
	pauses, msg := core.CheckPauses(in)
	if msg != "" {
		return history.Result{OK: false, Error: msg}
	}
	list := make([]json.RawMessage, 0, len(pauses))
	for _, p := range pauses {
		b, _ := json.Marshal(p)
		list = append(list, b)
	}

	var r history.Result
	if date != "" && date == a.store.String("workDate") {
		if _, err := a.store.SetValues(map[string]any{"pauses": list}); err != nil {
			return history.Result{OK: false, Error: err.Error()}
		}
		r = a.saveToHistory(date, a.clockIn(), a.store.Bool("isRamadanMode"), list)
	} else {
		day := a.historyDay(date)
		if day == nil {
			return history.Result{OK: false, Error: "Journée introuvable dans l'historique"}
		}
		r = a.saveToHistory(date, day.ClockIn, day.Ramadan, list)
	}
	if r.OK {
		a.sync.TriggerAuto(0)
	}
	return r
}

func (a *App) historyDay(date string) *history.Day {
	if date == "" {
		return nil
	}
	days, err := a.history.ListDays(date)
	if err != nil {
		log.Printf("[history] lecture de %s impossible : %v", date, err)
		return nil
	}
	for _, d := range days {
		if d.Date == date {
			return d
		}
	}
	return nil
}
