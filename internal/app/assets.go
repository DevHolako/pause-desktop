package app

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var bridgeTag = []byte(`<script src="/bridge.js"></script>`)

// assetHandler sert frontend/ et injecte bridge.js en premier script de chaque page HTML
// (rôle du preload Electron) : les fichiers de l'interface restent inchangés.
func assetHandler(assets fs.FS) http.Handler {
	files := application.BundledAssetFileServer(assets) // sert aussi /wails/runtime.js
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if !strings.HasSuffix(name, ".html") {
			files.ServeHTTP(w, r)
			return
		}
		b, err := fs.ReadFile(assets, name)
		if err != nil {
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(injectBridge(b))
	})
}

func injectBridge(page []byte) []byte {
	lower := bytes.ToLower(page)
	at := bytes.Index(lower, []byte("<head>"))
	if at < 0 {
		return append(append([]byte{}, bridgeTag...), page...)
	}
	at += len("<head>")
	out := make([]byte, 0, len(page)+len(bridgeTag))
	out = append(out, page[:at]...)
	out = append(out, bridgeTag...)
	return append(out, page[at:]...)
}
