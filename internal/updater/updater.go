// Package updater : mises à jour via GitHub Releases. Vérifie la dernière release,
// télécharge l'installateur (.exe) avec suivi de progression, puis le lance et quitte.
// Les états et messages sont ceux attendus par updater-ui.js / settings.js.
package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DevHolako/pause-desktop-go/internal/store"
)

const (
	backgroundInterval = 15 * time.Minute
	startupDelay       = 4 * time.Second
	dueAfter           = 10 * time.Minute
)

type UpdateInfo struct {
	Version      string `json:"version"`
	ReleaseName  string `json:"releaseName,omitempty"`
	ReleaseDate  string `json:"releaseDate,omitempty"`
	ReleaseNotes string `json:"releaseNotes,omitempty"`
	HTMLURL      string `json:"htmlUrl,omitempty"`
	DownloadURL  string `json:"downloadUrl,omitempty"`
	FileName     string `json:"fileName,omitempty"`
	FileSize     int64  `json:"fileSize,omitempty"`
}

type Progress struct {
	Percent        float64 `json:"percent"`
	BytesPerSecond int64   `json:"bytesPerSecond"`
	Transferred    int64   `json:"transferred"`
	Total          int64   `json:"total"`
}

type Status struct {
	State          string      `json:"state"`
	CurrentVersion string      `json:"currentVersion"`
	LatestVersion  string      `json:"latestVersion,omitempty"`
	UpdateInfo     *UpdateInfo `json:"updateInfo,omitempty"`
	Progress       *Progress   `json:"progress,omitempty"`
	Error          string      `json:"error,omitempty"`
	LastCheck      int64       `json:"lastCheck,omitempty"`
	IsManual       bool        `json:"isManual,omitempty"`
}

type release struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	HTMLURL     string `json:"html_url"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

// Updater. Version vide ou "dev" : téléchargement simulé (pour tester l'interface).
type Updater struct {
	Owner, Repo string
	APIBase     string // https://api.github.com (remplaçable pour les tests)
	Version     string
	store       *store.Store
	client      *http.Client
	broadcast   func(Status)
	launch      func(path string) error // lance l'installateur puis quitte l'application
	openURL     func(url string)

	mu          sync.Mutex
	status      Status
	downloading bool
	downloaded  string
	stop        chan struct{}
}

func New(st *store.Store, version string, broadcast func(Status), launch func(string) error, openURL func(string)) *Updater {
	owner, repo := os.Getenv("GH_REPO_OWNER"), os.Getenv("GH_REPO_NAME")
	if owner == "" {
		owner = "DevHolako"
	}
	if repo == "" {
		repo = "pause-desktop"
	}
	var last int64
	st.Decode("lastUpdateCheck", &last)
	return &Updater{
		Owner: owner, Repo: repo, APIBase: "https://api.github.com", Version: version, store: st,
		client:    &http.Client{Timeout: 0},
		broadcast: broadcast, launch: launch, openURL: openURL,
		status: Status{State: "idle", CurrentVersion: version, LastCheck: last},
	}
}

func (u *Updater) isDev() bool { return u.Version == "" || u.Version == "dev" }

func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

// set applique une mise à jour partielle de l'état puis le diffuse.
func (u *Updater) set(fn func(*Status)) Status {
	u.mu.Lock()
	fn(&u.status)
	u.status.CurrentVersion = u.Version
	var last int64
	if u.store.Decode("lastUpdateCheck", &last) && last > 0 {
		u.status.LastCheck = last
	}
	s := u.status
	u.mu.Unlock()
	if u.broadcast != nil {
		u.broadcast(s)
	}
	return s
}

// StartBackgroundChecks : vérification 4 s après le démarrage, puis toutes les 15 minutes.
func (u *Updater) StartBackgroundChecks() {
	u.mu.Lock()
	if u.stop != nil {
		u.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	u.stop = stop
	u.mu.Unlock()
	go func() {
		startup := time.NewTimer(startupDelay)
		ticker := time.NewTicker(backgroundInterval)
		defer startup.Stop()
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-startup.C:
				u.Check(true)
			case <-ticker.C:
				u.Check(true)
			}
		}
	}()
}

func (u *Updater) StopBackgroundChecks() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stop != nil {
		close(u.stop)
		u.stop = nil
	}
}

// CheckIfDue : vérification silencieuse si la dernière date de plus de 10 minutes.
func (u *Updater) CheckIfDue() {
	s := u.Status()
	if time.Since(time.UnixMilli(s.LastCheck)) > dueAfter && s.State != "checking" && s.State != "downloading" {
		go u.Check(true)
	}
}

// Check interroge GitHub Releases.
func (u *Updater) Check(silent bool) Status {
	u.set(func(s *Status) { s.State = "checking"; s.IsManual = !silent; s.Error = "" })
	now := time.Now().UnixMilli()
	u.store.SetValues(map[string]any{"lastUpdateCheck": now})

	rel, err := u.fetchLatest()
	if err != nil {
		log.Printf("[updater] échec de la vérification : %v", err)
		state, text := humanize(err, "check")
		return u.set(func(s *Status) { s.State = state; s.Error = text; s.LastCheck = now })
	}
	if rel == nil {
		return u.set(func(s *Status) { s.State = "not-available"; s.LatestVersion = u.Version; s.LastCheck = now })
	}
	latest := strings.TrimPrefix(strings.TrimPrefix(rel.TagName, "v"), "V")
	if SemverCompare(latest, u.Version) <= 0 {
		return u.set(func(s *Status) { s.State = "not-available"; s.LatestVersion = u.Version; s.LastCheck = now })
	}
	info := &UpdateInfo{
		Version: latest, ReleaseName: rel.Name, ReleaseDate: rel.PublishedAt,
		ReleaseNotes: PlainTextNotes(rel.Body), HTMLURL: rel.HTMLURL,
	}
	if info.ReleaseName == "" {
		info.ReleaseName = "Version " + latest
	}
	for _, a := range rel.Assets {
		if strings.HasSuffix(strings.ToLower(a.Name), ".exe") {
			info.DownloadURL, info.FileName, info.FileSize = a.BrowserDownloadURL, a.Name, a.Size
			break
		}
	}
	return u.set(func(s *Status) {
		s.State = "available"
		s.LatestVersion = latest
		s.UpdateInfo = info
		s.LastCheck = now
	})
}

type httpStatusError struct {
	code int
	body string
}

func (e *httpStatusError) Error() string { return fmt.Sprintf("GitHub HTTP %d: %s", e.code, e.body) }

var errRateLimit = errors.New("rate_limit")

func (u *Updater) fetchLatest() (*release, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	url := fmt.Sprintf("%s/repos/%s/%s/releases/latest", u.APIBase, u.Owner, u.Repo)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("User-Agent", "Pause-Desktop-App")
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	res, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, nil // pas encore de release
	case res.StatusCode == http.StatusForbidden && res.Header.Get("X-RateLimit-Remaining") == "0":
		return nil, errRateLimit
	case res.StatusCode < 200 || res.StatusCode >= 300:
		return nil, &httpStatusError{code: res.StatusCode, body: string(body)}
	}
	var rel release
	if err := json.Unmarshal(body, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// Download télécharge l'installateur dans le dossier temporaire.
func (u *Updater) Download() (ok bool, errText string) {
	u.mu.Lock()
	if u.downloading {
		u.mu.Unlock()
		return true, ""
	}
	u.downloading = true
	info := u.status.UpdateInfo
	latest := u.status.LatestVersion
	u.mu.Unlock()

	if u.isDev() {
		go u.simulateDownload()
		return true, ""
	}
	finish := func() { u.mu.Lock(); u.downloading = false; u.mu.Unlock() }

	if info == nil || info.DownloadURL == "" {
		finish()
		text := "Le fichier d’installation est momentanément indisponible sur GitHub Releases."
		u.set(func(s *Status) { s.State = "error"; s.Error = text })
		return false, text
	}
	name := info.FileName
	if name == "" {
		name = "Pause-Setup-" + latest + ".exe"
	}
	target := filepath.Join(os.TempDir(), filepath.Base(name))
	u.set(func(s *Status) { s.State = "downloading"; s.Error = "" })
	go func() {
		err := u.downloadFile(info.DownloadURL, target)
		finish()
		if err != nil {
			log.Printf("[updater] échec du téléchargement : %v", err)
			_, text := humanize(err, "download")
			u.set(func(s *Status) { s.State = "error"; s.Error = text })
			return
		}
		u.mu.Lock()
		u.downloaded = target
		u.mu.Unlock()
		u.set(func(s *Status) { s.State = "downloaded" })
	}()
	return true, ""
}

func (u *Updater) downloadFile(url, dest string) error {
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("User-Agent", "Pause-Desktop-App")
	client := &http.Client{Timeout: 30 * time.Minute}
	res, err := client.Do(req) // suit les redirections
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return &httpStatusError{code: res.StatusCode}
	}
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	total := res.ContentLength
	if total < 0 {
		total = 0
	}
	start := time.Now()
	last := time.Time{}
	var transferred int64
	buf := make([]byte, 64*1024)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return werr
			}
			transferred += int64(n)
			if time.Since(last) >= 200*time.Millisecond || (total > 0 && transferred == total) {
				last = time.Now()
				elapsed := max(0.1, time.Since(start).Seconds())
				p := &Progress{Transferred: transferred, Total: total, BytesPerSecond: int64(float64(transferred) / elapsed)}
				if total > 0 {
					p.Percent = float64(int64(float64(transferred)/float64(total)*1000)) / 10
				}
				u.set(func(s *Status) { s.State = "downloading"; s.Progress = p })
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if total > 0 && transferred != total {
		return fmt.Errorf("téléchargement incomplet (%d/%d octets)", transferred, total)
	}
	return os.Rename(tmp, dest)
}

// simulateDownload : progression factice en développement.
func (u *Updater) simulateDownload() {
	size := int64(120 * 1024 * 1024)
	if s := u.Status(); s.UpdateInfo != nil && s.UpdateInfo.FileSize > 0 {
		size = s.UpdateInfo.FileSize
	}
	for p := 10; p <= 100; p += 10 {
		time.Sleep(350 * time.Millisecond)
		pr := &Progress{Percent: float64(p), BytesPerSecond: int64(1024 * 1024 * 4.5), Transferred: size * int64(p) / 100, Total: size}
		u.set(func(s *Status) { s.State = "downloading"; s.Progress = pr })
	}
	u.mu.Lock()
	u.downloading = false
	u.mu.Unlock()
	u.set(func(s *Status) { s.State = "downloaded" })
}

// Install lance l'installateur téléchargé puis quitte (en dev : ouvre la page de la release).
func (u *Updater) Install() error {
	u.mu.Lock()
	path := u.downloaded
	info := u.status.UpdateInfo
	u.mu.Unlock()
	if path != "" {
		if _, err := os.Stat(path); err == nil {
			return u.launch(path)
		}
	}
	if info != nil && info.HTMLURL != "" {
		u.openURL(info.HTMLURL)
		return nil
	}
	return errors.New("aucune mise à jour téléchargée")
}

// OpenReleaseURL ouvre la page de la release (ou la liste des releases).
func (u *Updater) OpenReleaseURL(url string) {
	if url == "" {
		url = fmt.Sprintf("https://github.com/%s/%s/releases", u.Owner, u.Repo)
	}
	u.openURL(url)
}

// humanize convertit une erreur technique en état + message clair.
func humanize(err error, phase string) (state, text string) {
	msg := strings.ToLower(err.Error())
	var netErr net.Error
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) || (errors.As(err, &netErr) && netErr.Timeout()) || errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(msg, "no such host") || strings.Contains(msg, "timeout") || strings.Contains(msg, "connectex") {
		return "offline", "Aucune connexion internet détectée. Vérifiez votre réseau."
	}
	if errors.Is(err, errRateLimit) || strings.Contains(msg, "rate limit") {
		return "rate-limited", "Limite de requêtes GitHub temporairement atteinte. Veuillez réessayer plus tard."
	}
	var hs *httpStatusError
	if errors.As(err, &hs) && hs.code == 404 {
		if phase == "download" {
			return "error", "Le fichier d’installation est momentanément indisponible sur GitHub Releases."
		}
		return "not-available", "Aucune version publiée trouvée sur GitHub Releases pour le moment."
	}
	if phase == "download" {
		return "error", fmt.Sprintf("Échec du téléchargement (%s).", err.Error())
	}
	return "error", fmt.Sprintf("Échec de la recherche de mise à jour (%s).", err.Error())
}

// SemverCompare : 1 si v1 > v2, -1 si v1 < v2, 0 si égal.
func SemverCompare(v1, v2 string) int {
	parse := func(v string) []int {
		v = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V"))
		var out []int
		for _, p := range strings.Split(v, ".") {
			n, _ := strconv.Atoi(leadingDigits(p))
			out = append(out, n)
		}
		return out
	}
	a, b := parse(v1), parse(v2)
	n := max(len(a), len(b), 3)
	for i := 0; i < n; i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x > y {
			return 1
		}
		if x < y {
			return -1
		}
	}
	return 0
}

// leadingDigits reproduit parseInt : "3-beta" → "3".
func leadingDigits(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

var (
	reLi       = regexp.MustCompile(`(?i)<li[^>]*>`)
	reBlockEnd = regexp.MustCompile(`(?i)</(p|div|h[1-6]|li|ul|ol|blockquote|tr)>`)
	reBr       = regexp.MustCompile(`(?i)<br\s*/?>`)
	reTag      = regexp.MustCompile(`<[^>]+>`)
	reHeading  = regexp.MustCompile(`(?m)^#{1,6}\s+`)
	reBullet   = regexp.MustCompile(`(?m)^\s*[-*]\s+`)
	reEntity   = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'", "&#039;", "'", "&nbsp;", " ")
)

// PlainTextNotes convertit des notes de version (HTML ou Markdown) en texte brut.
func PlainTextNotes(raw string) string {
	if raw == "" {
		return ""
	}
	s := reEntity.Replace(raw)
	s = reLi.ReplaceAllString(s, "\n• ")
	s = reBlockEnd.ReplaceAllString(s, "\n")
	s = reBr.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	s = reHeading.ReplaceAllString(s, "")
	s = reBullet.ReplaceAllString(s, "• ")
	var lines []string
	for _, l := range regexp.MustCompile(`\r?\n`).Split(s, -1) {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}
