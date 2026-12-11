package updater

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DevHolako/pause-desktop-go/internal/store"
)

func TestSemverCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{{"1.0.1", "1.0.0", 1}, {"v2.0.0", "1.0.12", 1}, {"1.0.12", "1.0.12", 0}, {"1.0", "1.0.0", 0}, {"1.0.9", "1.0.12", -1}, {"2.0.0-beta", "2.0.0", 0}}
	for _, c := range cases {
		if got := SemverCompare(c.a, c.b); got != c.want {
			t.Errorf("SemverCompare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestPlainTextNotes(t *testing.T) {
	got := PlainTextNotes("<h2>Nouveautés</h2><ul><li>Pause &amp; salat</li><li>Export</li></ul>\n## Titre\n- point\n\n")
	want := "Nouveautés\n• Pause & salat\n• Export\nTitre\n• point"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCheckDownloadInstall(t *testing.T) {
	payload := []byte("MZ fake installer")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v2.1.0","name":"","body":"<li>fix</li>","published_at":"2026-12-01T00:00:00Z","html_url":"https://x/rel",
				"assets":[{"name":"latest.yml","browser_download_url":"%[1]s/latest.yml","size":10},{"name":"Pause-Setup-2.1.0.exe","browser_download_url":"%[1]s/dl","size":%[2]d}]}`, srv.URL, len(payload))
		case "/dl":
			w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
			w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := store.Open(filepath.Join(t.TempDir(), "state.json"))
	var launched atomic.Value
	u := New(st, "2.0.0", nil, func(p string) error { launched.Store(p); return nil }, func(string) {})
	u.Owner, u.Repo, u.APIBase = "o", "r", srv.URL

	s := u.Check(false)
	if s.State != "available" || s.LatestVersion != "2.1.0" || s.UpdateInfo.FileName != "Pause-Setup-2.1.0.exe" || s.UpdateInfo.ReleaseName != "Version 2.1.0" || !s.IsManual {
		t.Fatalf("état inattendu : %+v %+v", s, s.UpdateInfo)
	}
	if ok, e := u.Download(); !ok {
		t.Fatal(e)
	}
	deadline := time.Now().Add(5 * time.Second)
	for u.Status().State != "downloaded" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if u.Status().State != "downloaded" {
		t.Fatalf("téléchargement non terminé : %+v", u.Status())
	}
	if err := u.Install(); err != nil {
		t.Fatal(err)
	}
	p, _ := launched.Load().(string)
	b, err := os.ReadFile(p)
	if err != nil || string(b) != string(payload) {
		t.Fatalf("installateur incorrect : %v", err)
	}
	os.Remove(p)

	// Version déjà à jour.
	u.Version = "2.1.0"
	if s := u.Check(true); s.State != "not-available" {
		t.Fatalf("%+v", s)
	}
	// Dépôt sans release : 404 → not-available.
	u.Repo = "absent"
	if s := u.Check(true); s.State != "not-available" {
		t.Fatalf("%+v", s)
	}
}
