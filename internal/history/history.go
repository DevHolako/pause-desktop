// Package history : historique des journées dans history.sqlite (même schéma que la
// version Electron/sql.js, user_version = 1). Le processus est le seul à y écrire ;
// les écritures sont sérialisées.
package history

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

var (
	hmRE   = regexp.MustCompile(`^\d{2}:\d{2}$`)
	dateRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// Pause d'une journée enregistrée.
type Pause struct {
	Position     Int    `json:"position,omitempty"`
	Start        string `json:"start"`
	End          string `json:"end"`
	DurationMins Int    `json:"durationMins,omitempty"`
}

// Day : journée enregistrée (forme de listDays côté Electron).
type Day struct {
	Date           string   `json:"date"`
	ClockIn        string   `json:"clockIn"`
	Ramadan        bool     `json:"ramadan"`
	TotalPauseMins Int      `json:"totalPauseMins"`
	Departure      *string  `json:"departure"`
	Pauses         []*Pause `json:"pauses"`
	// UpdatedAt : dernière modification (ms). Sert à la synchronisation pour garder la
	// version la plus récente ; absent des sauvegardes de la version Electron.
	UpdatedAt Int `json:"updatedAt,omitempty"`
}

// Result : réponse { ok, error } attendue par les fenêtres.
type Result struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func resultOf(err error) Result {
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true}
}

type History struct {
	file     string
	onChange func()

	mu sync.Mutex
	db *sql.DB
}

func Open(file string, onChange func()) (*History, error) {
	dsn := file + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(delete)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migration de l'historique : %w", err)
	}
	if onChange == nil {
		onChange = func() {}
	}
	return &History{file: file, onChange: onChange, db: db}, nil
}

func (h *History) Close() error { return h.db.Close() }

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version;").Scan(&version); err != nil {
		return err
	}
	if version >= 1 {
		return nil
	}
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS days (
			date TEXT PRIMARY KEY,
			clock_in TEXT NOT NULL,
			ramadan INTEGER NOT NULL DEFAULT 0,
			total_pause_mins INTEGER NOT NULL DEFAULT 0,
			departure TEXT,
			updated_at INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS pauses (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			date TEXT NOT NULL REFERENCES days(date) ON DELETE CASCADE,
			position INTEGER NOT NULL,
			start TEXT NOT NULL,
			end TEXT NOT NULL,
			duration_mins INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_pauses_date ON pauses(date);
		PRAGMA user_version = ` + strconv.Itoa(schemaVersion) + `;`)
	return err
}

func hmMins(t string) int {
	h, _ := strconv.Atoi(t[:2])
	m, _ := strconv.Atoi(t[3:])
	return h*60 + m
}

func durationMins(start, end string) int { return hmMins(end) - hmMins(start) }

// validPauses : valide la journée et ne garde que les pauses complètes de durée > 0.
func validPauses(d *Day) ([]*Pause, error) {
	if d == nil || !dateRE.MatchString(d.Date) {
		return nil, errors.New("Date de journée invalide")
	}
	if !hmRE.MatchString(d.ClockIn) {
		return nil, errors.New("Heure d'arrivée invalide")
	}
	if d.Departure != nil && !hmRE.MatchString(*d.Departure) {
		return nil, errors.New("Heure de sortie invalide")
	}
	var out []*Pause
	for _, p := range d.Pauses {
		if p != nil && hmRE.MatchString(p.Start) && hmRE.MatchString(p.End) && durationMins(p.Start, p.End) > 0 {
			out = append(out, p)
		}
	}
	return out, nil
}

// SaveDay crée ou remplace une journée et ses pauses.
func (h *History) SaveDay(d *Day) Result {
	h.mu.Lock()
	err := h.saveDayLocked(d)
	h.mu.Unlock()
	if err == nil {
		h.onChange()
	}
	return resultOf(err)
}

func (h *History) saveDayLocked(d *Day) error {
	pauses, err := validPauses(d)
	if err != nil {
		return err
	}
	total := 0
	for _, p := range pauses {
		total += durationMins(p.Start, p.End)
	}
	var departure any
	if d.Departure != nil && *d.Departure != "" {
		departure = *d.Departure
	}
	ramadan := 0
	if d.Ramadan {
		ramadan = 1
	}
	// Une journée reçue d'une autre machine garde sa date de modification
	updatedAt := int64(d.UpdatedAt)
	if updatedAt <= 0 {
		updatedAt = time.Now().UnixMilli()
	}
	tx, err := h.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO days (date, clock_in, ramadan, total_pause_mins, departure, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(date) DO UPDATE SET
			clock_in = excluded.clock_in,
			ramadan = excluded.ramadan,
			total_pause_mins = excluded.total_pause_mins,
			departure = excluded.departure,
			updated_at = excluded.updated_at;`,
		d.Date, d.ClockIn, ramadan, total, departure, updatedAt); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM pauses WHERE date = ?;`, d.Date); err != nil {
		return err
	}
	for i, p := range pauses {
		if _, err := tx.Exec(`INSERT INTO pauses (date, position, start, end, duration_mins) VALUES (?, ?, ?, ?, ?);`,
			d.Date, i+1, p.Start, p.End, durationMins(p.Start, p.End)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteDay supprime une journée et ses pauses.
func (h *History) DeleteDay(date string) Result {
	if !dateRE.MatchString(date) {
		return Result{OK: false, Error: "Date invalide"}
	}
	h.mu.Lock()
	err := func() error {
		tx, err := h.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`DELETE FROM pauses WHERE date = ?;`, date); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM days WHERE date = ?;`, date); err != nil {
			return err
		}
		return tx.Commit()
	}()
	h.mu.Unlock()
	if err == nil {
		h.onChange()
	}
	return resultOf(err)
}

// ListDays : journées (les plus récentes d'abord) avec leurs pauses ; fromDate (YYYY-MM-DD) facultatif.
func (h *History) ListDays(fromDate string) ([]*Day, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var from any
	if fromDate != "" {
		from = fromDate
	}
	rows, err := h.db.Query(`SELECT date, clock_in, ramadan, total_pause_mins, departure, updated_at
		FROM days WHERE (? IS NULL OR date >= ?) ORDER BY date DESC;`, from, from)
	if err != nil {
		return nil, err
	}
	days := []*Day{}
	index := map[string]*Day{}
	for rows.Next() {
		d := &Day{Pauses: []*Pause{}}
		var ramadan int
		var departure sql.NullString
		if err := rows.Scan(&d.Date, &d.ClockIn, &ramadan, &d.TotalPauseMins, &departure, &d.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		d.Ramadan = ramadan == 1
		if departure.Valid {
			s := departure.String
			d.Departure = &s
		}
		days = append(days, d)
		index[d.Date] = d
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(days) == 0 {
		return days, nil
	}
	prows, err := h.db.Query(`SELECT date, position, start, end, duration_mins FROM pauses ORDER BY date, position;`)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	for prows.Next() {
		var date string
		p := &Pause{}
		if err := prows.Scan(&date, &p.Position, &p.Start, &p.End, &p.DurationMins); err != nil {
			return nil, err
		}
		if d, ok := index[date]; ok {
			d.Pauses = append(d.Pauses, p)
		}
	}
	return days, prows.Err()
}

// ExportFile renvoie le fichier SQLite complet.
func (h *History) ExportFile() ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return os.ReadFile(h.file)
}
