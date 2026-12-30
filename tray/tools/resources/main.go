// resources writes the icon and the file details (what Explorer shows under
// Properties > Details) of the released programs as .syso files, which
// "go build" then puts into sttray.exe, syncthing.exe and the setup program.
// The release script runs it, in tray\:
//
//	go run ./tools/resources -version v2.2.0-win.1
//
// The files are git-ignored; a local build without them only lacks the icon.
// syncthing.exe needs the details too: without them Windows' firewall question,
// the first thing a new user sees, says "Publisher: Unknown".
package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"

	"github.com/Alihkhawaher/syncthing/tray/internal/app"
)

func main() {
	log.SetFlags(0)
	v := flag.String("version", "", "the release, such as v2.2.0-win.1")
	flag.Parse()
	m := regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)-win\.(\d+)$`).FindStringSubmatch(*v)
	if m == nil {
		log.Fatalf("-version must look like v2.2.0-win.1, not %q", *v)
	}
	number := fmt.Sprintf("%s.%s.%s.%s", m[1], m[2], m[3], m[4])
	ico, err := app.AppIconICO()
	if err != nil {
		log.Fatal(err)
	}
	name, maker, copyright := app.ProductInfo()
	for dir, about := range map[string][2]string{
		"cmd/sttray":              {name, "sttray.exe"},
		"cmd/setup":               {name + " setup", "TechnlovSync-Setup.exe"},
		"../engine/cmd/syncthing": {name + " engine (Syncthing)", "syncthing.exe"},
	} {
		icon, err := winres.LoadICO(bytes.NewReader(ico))
		if err != nil {
			log.Fatal(err)
		}
		rs := winres.ResourceSet{}
		if err := rs.SetIcon(winres.ID(1), icon); err != nil { // 1: the window's icon too (Gio)
			log.Fatal(err)
		}
		vi := version.Info{}
		vi.SetFileVersion(number)
		vi.SetProductVersion(number)
		for k, s := range map[string]string{
			version.ProductName:      name,
			version.CompanyName:      maker,
			version.FileDescription:  about[0],
			version.OriginalFilename: about[1],
			version.LegalCopyright:   copyright,
			version.ProductVersion:   *v,
		} {
			if err := vi.Set(version.LangDefault, k, s); err != nil {
				log.Fatal(err)
			}
		}
		rs.SetVersionInfo(vi)
		p := filepath.Join(filepath.FromSlash(dir), "resource_windows_amd64.syso")
		f, err := os.Create(p)
		if err != nil {
			log.Fatal(err)
		}
		if err := rs.WriteObject(f, winres.ArchAMD64); err != nil {
			log.Fatal(err)
		}
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
		fmt.Println("wrote", p)
	}
}
