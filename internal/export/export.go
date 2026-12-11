// Package export : exportation de l'historique en Excel (.xlsx) et CSV (.csv).
package export

import (
	"fmt"
	"strings"

	"github.com/DevHolako/pause-desktop-go/internal/history"
	"github.com/xuri/excelize/v2"
)

func formatTotal(mins history.Int) string {
	return fmt.Sprintf("%dh %02dm", mins/60, mins%60)
}

func orDash(s string) string {
	if s == "" {
		return "--:--"
	}
	return s
}

func departure(d *history.Day) string {
	if d.Departure == nil {
		return ""
	}
	return *d.Departure
}

func ouiNon(b bool) string {
	if b {
		return "Oui"
	}
	return "Non"
}

type column struct {
	header string
	width  float64
}

// XLSX : classeur à deux onglets (« Journées » et « Détail des pauses »).
func XLSX(days []*history.Day) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	f.SetDocProps(&excelize.DocProperties{Creator: "Pause"})

	center := &excelize.Alignment{Vertical: "center", Horizontal: "center"}
	header := func(fill string) (int, error) {
		return f.NewStyle(&excelize.Style{
			Font:      &excelize.Font{Family: "Segoe UI", Size: 11, Bold: true, Color: "FFFFFF"},
			Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{fill}},
			Alignment: center,
		})
	}
	cell := func(horizontal string, striped bool) (int, error) {
		s := &excelize.Style{Alignment: &excelize.Alignment{Vertical: "center", Horizontal: horizontal}}
		if striped {
			s.Fill = excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F6F7FB"}}
		}
		return f.NewStyle(s)
	}
	setup := func(sheet string, cols []column, headerFill string) error {
		for i, c := range cols {
			name, _ := excelize.ColumnNumberToName(i + 1)
			if err := f.SetColWidth(sheet, name, name, c.width); err != nil {
				return err
			}
			if err := f.SetCellValue(sheet, name+"1", c.header); err != nil {
				return err
			}
		}
		st, err := header(headerFill)
		if err != nil {
			return err
		}
		last, _ := excelize.ColumnNumberToName(len(cols))
		if err := f.SetCellStyle(sheet, "A1", last+"1", st); err != nil {
			return err
		}
		if err := f.SetRowHeight(sheet, 1, 26); err != nil {
			return err
		}
		return f.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	}

	// Onglet 1 : synthèse quotidienne
	const s1 = "Journées"
	f.SetSheetName("Sheet1", s1)
	cols1 := []column{
		{"Date", 14}, {"Heure d'arrivée", 16}, {"Heure de sortie", 16}, {"Total pauses (min)", 20},
		{"Total pauses (format)", 20}, {"Mode Ramadan", 16}, {"Nb pauses", 14}, {"Détail des pauses", 50},
	}
	if err := setup(s1, cols1, "3B3DBF"); err != nil {
		return nil, err
	}
	// alignement horizontal par colonne ("" = par défaut)
	aligns1 := []string{"center", "center", "center", "right", "center", "center", "center", ""}
	for i, d := range days {
		row := i + 2
		parts := make([]string, 0, len(d.Pauses))
		for j, p := range d.Pauses {
			parts = append(parts, fmt.Sprintf("#%d: %s - %s (%d min)", j+1, p.Start, p.End, p.DurationMins))
		}
		detail := strings.Join(parts, " | ")
		if detail == "" {
			detail = "Aucune pause"
		}
		values := []any{d.Date, orDash(d.ClockIn), orDash(departure(d)), d.TotalPauseMins,
			formatTotal(d.TotalPauseMins), ouiNon(d.Ramadan), len(d.Pauses), detail}
		for c, v := range values {
			name, _ := excelize.ColumnNumberToName(c + 1)
			ref := fmt.Sprintf("%s%d", name, row)
			if err := f.SetCellValue(s1, ref, v); err != nil {
				return nil, err
			}
			st, err := cell(aligns1[c], i%2 == 1)
			if err != nil {
				return nil, err
			}
			if err := f.SetCellStyle(s1, ref, ref, st); err != nil {
				return nil, err
			}
		}
	}

	// Onglet 2 : détail des pauses
	const s2 = "Détail des pauses"
	if _, err := f.NewSheet(s2); err != nil {
		return nil, err
	}
	cols2 := []column{{"Date", 14}, {"N° Pause", 12}, {"Heure début", 16}, {"Heure fin", 16}, {"Durée (minutes)", 18}}
	if err := setup(s2, cols2, "171A3A"); err != nil {
		return nil, err
	}
	row := 2
	for _, d := range days {
		for j, p := range d.Pauses {
			pos := int(p.Position)
			if pos == 0 {
				pos = j + 1
			}
			st, err := cell("center", (row-2)%2 == 1)
			if err != nil {
				return nil, err
			}
			for c, v := range []any{d.Date, pos, p.Start, p.End, p.DurationMins} {
				name, _ := excelize.ColumnNumberToName(c + 1)
				ref := fmt.Sprintf("%s%d", name, row)
				if err := f.SetCellValue(s2, ref, v); err != nil {
					return nil, err
				}
				if err := f.SetCellStyle(s2, ref, ref, st); err != nil {
					return nil, err
				}
			}
			row++
		}
	}
	f.SetActiveSheet(0)
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// CSV : UTF-8 avec BOM, séparateur « ; » (compatible Excel), lignes CRLF.
func CSV(days []*history.Day) string {
	lines := []string{strings.Join([]string{
		"Date", "Heure d'arrivée", "Heure de sortie", "Durée pauses (minutes)", "Durée pauses (formaté)",
		"Mode Ramadan", "Nombre de pauses", "Détail des pauses",
	}, ";")}
	for _, d := range days {
		parts := make([]string, 0, len(d.Pauses))
		for j, p := range d.Pauses {
			parts = append(parts, fmt.Sprintf("#%d: %s-%s (%dm)", j+1, p.Start, p.End, p.DurationMins))
		}
		detail := strings.ReplaceAll(strings.Join(parts, " | "), `"`, `""`)
		lines = append(lines, strings.Join([]string{
			d.Date, d.ClockIn, departure(d), fmt.Sprint(d.TotalPauseMins), formatTotal(d.TotalPauseMins),
			ouiNon(d.Ramadan), fmt.Sprint(len(d.Pauses)), `"` + detail + `"`,
		}, ";"))
	}
	return "\uFEFF" + strings.Join(lines, "\r\n")
}
