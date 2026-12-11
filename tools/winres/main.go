// Génère rsrc_windows_amd64.syso (icône, manifeste DPI/Common Controls v6, version)
// comme `wails3 generate syso`. Usage : go run ./tools/winres 2.0.0
package main

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

func main() {
	ver := "0.0.0"
	if len(os.Args) > 1 {
		ver = strings.TrimPrefix(os.Args[1], "v")
	}
	quad := ver + strings.Repeat(".0", max(0, 3-strings.Count(ver, ".")))

	rs := winres.ResourceSet{}
	f, err := os.Open("build/icon.ico")
	if err != nil {
		log.Fatal(err)
	}
	ico, err := winres.LoadICO(f)
	f.Close()
	if err != nil {
		log.Fatal(err)
	}
	// Identifiant 3 : celui que Wails charge pour les fenêtres, l'icône de notification et les dialogues
	if err := rs.SetIcon(winres.RT_ICON, ico); err != nil {
		log.Fatal(err)
	}

	manifest, err := os.ReadFile("build/windows/app.exe.manifest")
	if err != nil {
		log.Fatal(err)
	}
	m, err := winres.AppManifestFromXML([]byte(strings.Replace(string(manifest), `version="0.0.0.0"`, fmt.Sprintf(`version="%s"`, quad), 1)))
	if err != nil {
		log.Fatal(err)
	}
	rs.SetManifest(m)

	var v version.Info
	v.SetFileVersion(quad)
	v.SetProductVersion(quad)
	for k, val := range map[string]string{
		version.ProductName:      "Pause",
		version.FileDescription:  "Pause : journée de travail, pauses et horaires de prière",
		version.CompanyName:      "DevHolako",
		version.OriginalFilename: "Pause.exe",
		version.ProductVersion:   ver,
		version.FileVersion:      ver,
	} {
		v.Set(0, k, val)
	}
	rs.SetVersionInfo(v)

	out, err := os.Create("rsrc_windows_amd64.syso")
	if err != nil {
		log.Fatal(err)
	}
	defer out.Close()
	if err := rs.WriteObject(out, winres.ArchAMD64); err != nil {
		log.Fatal(err)
	}
}
