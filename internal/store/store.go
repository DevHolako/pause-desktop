// Package store remplace chrome.storage.local : un stockage clé/valeur persistant
// dans state.json (même fichier et même format que la version Electron).
// Les valeurs sont gardées en JSON brut : les clés inconnues survivent, et une clé
// à null reste distincte d'une clé absente (salatAlertLead null = rappels désactivés).
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
)

// Change décrit le changement d'une clé, comme chrome.storage.onChanged :
// OldValue absent si la clé n'existait pas, NewValue absent si elle a été supprimée.
type Change struct {
	OldValue json.RawMessage `json:"oldValue,omitempty"`
	NewValue json.RawMessage `json:"newValue,omitempty"`
}

type Changes map[string]Change

// Has indique si la clé fait partie des changements.
func (c Changes) Has(key string) bool { _, ok := c[key]; return ok }

type Store struct {
	file string

	mu        sync.Mutex
	data      map[string]json.RawMessage
	listeners []func(Changes)
}

// Open charge le fichier (absent ou illisible : stockage vide).
func Open(file string) *Store {
	s := &Store{file: file, data: map[string]json.RawMessage{}}
	b, err := os.ReadFile(file)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("[store] lecture impossible, repart à vide : %v", err)
		}
		return s
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(b, &data); err != nil {
		log.Printf("[store] stockage illisible, repart à vide : %v", err)
		return s
	}
	for k, v := range data {
		s.data[k] = canonical(v)
	}
	return s
}

// canonical normalise une valeur JSON (clés triées, sans espaces) pour pouvoir comparer.
func canonical(v json.RawMessage) json.RawMessage {
	var x any
	if json.Unmarshal(v, &x) != nil {
		return v
	}
	out, err := json.Marshal(x)
	if err != nil {
		return v
	}
	return out
}

// OnChange enregistre un écouteur appelé après chaque écriture effective.
func (s *Store) OnChange(fn func(Changes)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listeners = append(s.listeners, fn)
}

// Get renvoie les clés demandées (toutes si keys est nil) ; les clés absentes sont omises.
func (s *Store) Get(keys []string) map[string]json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]json.RawMessage{}
	if keys == nil {
		for k, v := range s.data {
			out[k] = v
		}
		return out
	}
	for _, k := range keys {
		if v, ok := s.data[k]; ok {
			out[k] = v
		}
	}
	return out
}

// Raw renvoie la valeur brute d'une clé et sa présence.
func (s *Store) Raw(key string) (json.RawMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[key]
	return v, ok
}

// Decode lit une clé dans dst ; renvoie false si la clé est absente ou illisible.
func (s *Store) Decode(key string, dst any) bool {
	v, ok := s.Raw(key)
	if !ok {
		return false
	}
	return json.Unmarshal(v, dst) == nil
}

// Bool : valeur « truthy » façon Boolean(x) pour les clés booléennes (absent/null → false).
func (s *Store) Bool(key string) bool {
	v, ok := s.Raw(key)
	if !ok {
		return false
	}
	var x any
	if json.Unmarshal(v, &x) != nil {
		return false
	}
	switch t := x.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	case nil:
		return false
	default:
		return true
	}
}

// String lit une chaîne ("" si absente ou d'un autre type).
func (s *Store) String(key string) string {
	var v string
	s.Decode(key, &v)
	return v
}

// Set écrit des valeurs JSON brutes ; seules les valeurs réellement modifiées sont émises.
func (s *Store) Set(values map[string]json.RawMessage) (Changes, error) {
	s.mu.Lock()
	changes := Changes{}
	for k, v := range values {
		if len(v) == 0 {
			continue // undefined
		}
		v = canonical(v)
		old, had := s.data[k]
		if had && bytes.Equal(old, v) {
			continue
		}
		c := Change{NewValue: v}
		if had {
			c.OldValue = old
		}
		changes[k] = c
		s.data[k] = v
	}
	return s.commit(changes)
}

// SetValues sérialise des valeurs Go puis les écrit.
func (s *Store) SetValues(values map[string]any) (Changes, error) {
	raw := make(map[string]json.RawMessage, len(values))
	for k, v := range values {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("clé %s : %w", k, err)
		}
		raw[k] = b
	}
	return s.Set(raw)
}

// Remove supprime des clés.
func (s *Store) Remove(keys []string) (Changes, error) {
	s.mu.Lock()
	changes := Changes{}
	for _, k := range keys {
		old, had := s.data[k]
		if !had {
			continue
		}
		changes[k] = Change{OldValue: old}
		delete(s.data, k)
	}
	return s.commit(changes)
}

// commit écrit le fichier (atomiquement) puis notifie les écouteurs. Appelé verrou pris ;
// le relâche avant de notifier pour que les écouteurs puissent relire le stockage.
func (s *Store) commit(changes Changes) (Changes, error) {
	if len(changes) == 0 {
		s.mu.Unlock()
		return changes, nil
	}
	err := s.writeLocked()
	listeners := append([]func(Changes){}, s.listeners...)
	s.mu.Unlock()
	if err != nil {
		log.Printf("[store] écriture impossible : %v", err)
	}
	for _, fn := range listeners {
		fn(changes)
	}
	return changes, err
}

// writeLocked : même mise en forme que JSON.stringify(data, null, 1).
func (s *Store) writeLocked() error {
	b, err := json.MarshalIndent(s.data, "", " ")
	if err != nil {
		return err
	}
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.file)
}
