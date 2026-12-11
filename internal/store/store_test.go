package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreRoundTripAndChanges(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "state.json")
	// Fichier au format Electron, avec une clé inconnue et une valeur null.
	if err := os.WriteFile(file, []byte(`{"salatAlertLead": null, "unknownKey": {"b": 1, "a": [1, 2]}, "isPaused": false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Open(file)
	if v, ok := s.Raw("salatAlertLead"); !ok || string(v) != "null" {
		t.Fatalf("null doit rester présent, got %q %v", v, ok)
	}
	var got []Changes
	s.OnChange(func(c Changes) { got = append(got, c) })

	// Valeur identique (ordre de clés différent) : aucun changement.
	if c, _ := s.Set(map[string]json.RawMessage{"unknownKey": json.RawMessage(`{"a":[1,2],"b":1}`)}); len(c) != 0 {
		t.Fatalf("aucun changement attendu, got %v", c)
	}
	c, err := s.Set(map[string]json.RawMessage{"isPaused": json.RawMessage(`true`), "clockIn": json.RawMessage(`"08:30"`), "skip": nil})
	if err != nil {
		t.Fatal(err)
	}
	if len(c) != 2 || string(c["isPaused"].OldValue) != "false" || c["clockIn"].OldValue != nil || c.Has("skip") {
		t.Fatalf("changements inattendus : %+v", c)
	}
	b, _ := json.Marshal(c["clockIn"])
	if string(b) != `{"newValue":"08:30"}` {
		t.Fatalf("oldValue absent doit être omis : %s", b)
	}
	if c, _ := s.Remove([]string{"clockIn", "absent"}); len(c) != 1 || c["clockIn"].NewValue != nil {
		t.Fatalf("suppression inattendue : %+v", c)
	}
	if len(got) != 2 {
		t.Fatalf("2 notifications attendues, got %d", len(got))
	}
	// Relecture : la clé inconnue et la valeur null survivent.
	s2 := Open(file)
	if !s2.Bool("isPaused") || s2.String("clockIn") != "" {
		t.Fatal("relecture incorrecte")
	}
	if v, _ := s2.Raw("unknownKey"); string(v) != `{"a":[1,2],"b":1}` {
		t.Fatalf("clé inconnue perdue : %s", v)
	}
	if _, ok := s2.Raw("salatAlertLead"); !ok {
		t.Fatal("null perdu")
	}
}
