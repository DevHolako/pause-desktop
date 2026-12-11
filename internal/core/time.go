// Package core porte les règles partagées de src/shared (salat-core.js, day-core.js,
// salat-card.js) dont le processus principal a besoin. Les fenêtres gardent leurs
// copies JavaScript : ce paquet doit rester aligné sur elles (voir golden_test.go).
package core

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MAOffsetHours : depuis le 20/09/2026 le Maroc est officiellement à GMT (UTC+0).
const MAOffsetHours = 0

func moroccoTime(tsMs int64) time.Time {
	return time.UnixMilli(tsMs + MAOffsetHours*3600000).UTC()
}

// NowMs renvoie l'heure courante en millisecondes depuis l'époque (Date.now()).
func NowMs() int64 { return time.Now().UnixMilli() }

// MoroccoDateKey : date du jour au Maroc, format YYYY-MM-DD.
func MoroccoDateKey(tsMs int64) string {
	return moroccoTime(tsMs).Format("2006-01-02")
}

// MoroccoNowSecs : secondes écoulées depuis minuit (heure du Maroc).
func MoroccoNowSecs(tsMs int64) int64 {
	t := moroccoTime(tsMs)
	return int64((t.Hour()*60+t.Minute())*60 + t.Second())
}

// FormatMoroccoHM : HH:MM (heure du Maroc).
func FormatMoroccoHM(tsMs int64) string {
	t := moroccoTime(tsMs)
	return fmt.Sprintf("%02d:%02d", t.Hour(), t.Minute())
}

var hmPrefix = regexp.MustCompile(`^\d{1,2}:\d{2}`)

// TimeToMins : "HH:MM" → minutes depuis minuit, NaN si invalide.
func TimeToMins(t string) float64 {
	if !hmPrefix.MatchString(t) {
		return math.NaN()
	}
	parts := strings.Split(t, ":")
	h, _ := strconv.Atoi(parts[0])
	m, err := strconv.Atoi(parts[1])
	if err != nil {
		// Number("05xyz") vaut NaN en JS
		return math.NaN()
	}
	return float64(h*60 + m)
}

// jsRound reproduit Math.round (arrondi vers +∞ à .5).
func jsRound(x float64) float64 { return math.Floor(x + 0.5) }

func pad2(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) < 2 {
		s = "0" + s
	}
	return s
}

// MinsToHM : minutes → "HH:MM" (modulo 24 h), comme minsToHM en JS.
func MinsToHM(mins float64) string {
	if math.IsNaN(mins) || math.IsInf(mins, 0) {
		return "NaN:NaN"
	}
	m := int64(jsRound(mins))
	h := int64(math.Floor(float64(m)/60)) % 24
	return pad2(h) + ":" + pad2(m%60)
}

// FormatDuration : minutes → "Hh MMm".
func FormatDuration(mins float64) string {
	if math.IsNaN(mins) || math.IsInf(mins, 0) {
		return "NaNh NaNm"
	}
	m := int64(math.Max(0, math.Floor(mins)))
	return fmt.Sprintf("%dh %sm", m/60, pad2(m%60))
}
