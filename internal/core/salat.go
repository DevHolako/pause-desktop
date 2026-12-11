package core

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

var PrayerOrder = []string{"Fajr", "Dhuhr", "Asr", "Maghrib", "Isha"}

const (
	SalatCity              = "Marrakesh"
	SalatCountry           = "MA"
	SalatMethod            = 21 // Ministère des Habous (Maroc)
	FajrFallbackWindowMins = 90 // si l'heure du lever du soleil manque (ancien cache)
	DefaultAlertLeadMins   = 10
)

// SalatDay : horaires du jour en minutes depuis minuit ; Sunrise est facultatif.
type SalatDay struct {
	Date  string             `json:"date"`
	Times map[string]float64 `json:"times"`
}

func (d *SalatDay) time(name string) float64 {
	if v, ok := d.Times[name]; ok {
		return v
	}
	return math.NaN()
}

// FetchSalatDay récupère les horaires du jour auprès de l'API Aladhan.
func FetchSalatDay(ctx context.Context, client *http.Client, dateKey string) (*SalatDay, error) {
	p := strings.Split(dateKey, "-")
	if len(p) != 3 {
		return nil, fmt.Errorf("date invalide : %s", dateKey)
	}
	url := fmt.Sprintf("https://api.aladhan.com/v1/timingsByCity/%s-%s-%s?city=%s&country=%s&method=%d",
		p[2], p[1], p[0], SalatCity, SalatCountry, SalatMethod)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("Aladhan HTTP %d", res.StatusCode)
	}
	var body struct {
		Code int `json:"code"`
		Data *struct {
			Timings map[string]string `json:"timings"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("Aladhan: réponse invalide")
	}
	if body.Code != 200 || body.Data == nil || body.Data.Timings == nil {
		return nil, fmt.Errorf("Aladhan: réponse invalide")
	}
	times := map[string]float64{}
	for _, k := range PrayerOrder {
		m := TimeToMins(body.Data.Timings[k])
		if math.IsNaN(m) {
			return nil, fmt.Errorf("Aladhan: horaire %s invalide", k)
		}
		times[k] = m
	}
	if s := TimeToMins(body.Data.Timings["Sunrise"]); !math.IsNaN(s) {
		times["Sunrise"] = s // fin du temps de Fajr
	}
	return &SalatDay{Date: dateKey, Times: times}, nil
}

// NextPrayer : prochaine prière (demain Fajr si Isha est passée).
func NextPrayer(times map[string]float64, nowSecs int64) (string, float64) {
	d := SalatDay{Times: times}
	for _, k := range PrayerOrder {
		if d.time(k)*60 > float64(nowSecs) {
			return k, d.time(k)
		}
	}
	return "Fajr", d.time("Fajr") + 1440
}

// prayerEndMins : lever du soleil pour Fajr, prière suivante sinon, minuit pour Isha.
func prayerEndMins(d *SalatDay, name string) float64 {
	if name == "Fajr" {
		if v, ok := d.Times["Sunrise"]; ok {
			return v
		}
		return d.time("Fajr") + FajrFallbackWindowMins
	}
	for i, k := range PrayerOrder {
		if k == name && i+1 < len(PrayerOrder) {
			return d.time(PrayerOrder[i+1])
		}
	}
	return 1440
}

// SalatAlert : rappel actif.
type SalatAlert struct {
	Name      string  `json:"name"`
	Mins      float64 `json:"mins"`
	Key       string  `json:"key"`
	SecsUntil float64 `json:"secsUntil"`
}

// ActiveSalatAlert : la dernière prière du jour dont la fenêtre de rappel a commencé ;
// reste active tant que le temps de la prière n'est pas terminé. lead nil = rappels désactivés.
func ActiveSalatAlert(day *SalatDay, lead *float64, nowSecs int64, todayKey string) *SalatAlert {
	if day == nil || day.Date != todayKey || lead == nil {
		return nil
	}
	now := float64(nowSecs)
	active := ""
	for _, k := range PrayerOrder {
		if (day.time(k)-*lead)*60 <= now {
			active = k
		}
	}
	if active == "" || now >= prayerEndMins(day, active)*60 {
		return nil
	}
	return &SalatAlert{
		Name:      active,
		Mins:      day.time(active),
		Key:       todayKey + "|" + active,
		SecsUntil: day.time(active)*60 - now,
	}
}

// AlertState : clés de stockage lues par pendingSalatAlert.
type AlertState struct {
	SalatDay     *SalatDay
	LeadSet      bool     // clé salatAlertLead présente (même à null)
	Lead         *float64 // nil = null (rappels désactivés)
	DismissedKey string
}

// EffectiveLead : avance du rappel (défaut si la clé est absente, nil si désactivé).
func (s AlertState) EffectiveLead() *float64 {
	if !s.LeadSet {
		v := float64(DefaultAlertLeadMins)
		return &v
	}
	return s.Lead
}

// PendingSalatAlert : rappel à afficher (non fermé par l'utilisateur), ou nil.
func PendingSalatAlert(s AlertState, nowMs int64) *SalatAlert {
	a := ActiveSalatAlert(s.SalatDay, s.EffectiveLead(), MoroccoNowSecs(nowMs), MoroccoDateKey(nowMs))
	if a == nil || a.Key == s.DismissedKey {
		return nil
	}
	return a
}
