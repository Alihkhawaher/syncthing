package app

import (
	"archive/zip"
	"bytes"
	"image/color"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// What setup looks at before it installs: the folder, the space, the version
// that is there. Nothing here writes anything.

// setupFacts is what was found out about a folder and this PC.
type setupFacts struct {
	Dir         string
	There       bool   // the program is in the folder already
	Version     string // its version; "" if unknown
	Folder      folderFault
	Free        int64 // on the folder's drive; -1 if unknown
	Need        int64
	Syncthing   bool // this PC has a Syncthing configuration
	SyncTrayzor bool // it is running
}

type folderFault int

const (
	folderFine    folderFault = iota
	folderNoPath              // not a full path on a drive that is there
	folderForeign             // other things are in it
)

// newerThere reports whether the installed version is newer than this one.
func (f setupFacts) newerThere() bool { return f.There && versionLess(version, f.Version) }

// noRoom reports whether the drive is too full: the new programs are written
// beside the old ones, so for a moment both are there.
func (f setupFacts) noRoom() bool { return f.Free >= 0 && f.Free < 2*f.Need }

func (f setupFacts) mayInstall() bool {
	return f.Folder == folderFine && !f.newerThere() && !f.noRoom()
}

func lookAtSetup(payload []byte, dir string) setupFacts {
	f := setupFacts{Dir: dir, There: isInstallDir(dir), Free: -1, Need: payloadSize(payload)}
	f.Folder = checkSetupFolder(dir)
	if f.There {
		f.Version = installedVersion(dir)
	}
	if f.Folder != folderNoPath {
		f.Free = freeSpace(dir)
	}
	f.Syncthing = fileExists(filepath.Join(os.Getenv("LOCALAPPDATA"), "Syncthing", "config.xml"))
	f.SyncTrayzor = processRunning("SyncTrayzor.exe")
	return f
}

// checkSetupFolder: the program gets a folder of its own. It may be new,
// empty, an install, or what an uninstall left (this PC's settings).
func checkSetupFolder(dir string) folderFault {
	if !filepath.IsAbs(dir) || !fileExists(filepath.VolumeName(dir)+`\`) {
		return folderNoPath
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return folderFine // made by the install, which says so if it can't
	}
	if !fi.IsDir() {
		return folderNoPath
	}
	if isInstallDir(dir) || fileExists(dataDirFor(dir)) {
		return folderFine
	}
	if es, err := os.ReadDir(dir); err != nil || len(es) > 0 {
		return folderForeign
	}
	return folderFine
}

// installedVersion is the version of the install in dir, from its Settings >
// Apps entry; "" if the entry is about another folder.
func installedVersion(dir string) string {
	if loc, ours := appsEntryProject(); !ours || loc == "" || !samePath(loc, dir) {
		return ""
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("DisplayVersion")
	return v
}

var releaseVersion = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)-win\.(\d+)$`)

// versionLess compares two releases (v2.2.0-win.1). A version it can't read,
// such as a local build's "dev", is neither older nor newer.
func versionLess(a, b string) bool {
	ma, mb := releaseVersion.FindStringSubmatch(a), releaseVersion.FindStringSubmatch(b)
	if ma == nil || mb == nil {
		return false
	}
	for i := 1; i < len(ma); i++ {
		na, _ := strconv.Atoi(ma[i])
		nb, _ := strconv.Atoi(mb[i])
		if na != nb {
			return na < nb
		}
	}
	return false
}

// payloadSize is how much the two programs take once unpacked.
func payloadSize(payload []byte) int64 {
	zr, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return 0
	}
	var n int64
	for _, f := range zr.File {
		n += int64(f.UncompressedSize64)
	}
	return n
}

// freeSpace is what this user may still write on dir's drive, -1 if unknown.
// dir itself need not be there yet.
func freeSpace(dir string) int64 {
	for {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			break
		}
		up := filepath.Dir(dir)
		if up == dir {
			return -1
		}
		dir = up
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return -1
	}
	var free uint64
	if windows.GetDiskFreeSpaceEx(p, &free, nil, nil) != nil {
		return -1
	}
	return int64(free)
}

// folderSize adds up the files under dir; what can't be read counts as nothing.
func folderSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// setupLine is one line of the card about this PC.
type setupLine struct {
	col   color.NRGBA
	words string
}

func (f setupFacts) lines(l setupLang) []setupLine {
	var out []setupLine
	switch {
	case f.Folder == folderNoPath:
		out = append(out, setupLine{cRed, l.say("Choose a full folder path on a drive of this PC, such as D:\\Apps\\Technlov Sync.",
			"اختر مسار مجلد كاملاً على قرص في هذا الجهاز.")})
	case f.Folder == folderForeign:
		out = append(out, setupLine{cRed, l.say("Other files are in this folder. The program needs a folder of its own.",
			"في هذا المجلد ملفات أخرى، ويحتاج البرنامج إلى مجلد خاص به.")})
	case f.noRoom():
		out = append(out, setupLine{cRed, l.say("Too little space: "+sizeWords(f.Free)+" free, "+sizeWords(2*f.Need)+" needed.",
			"المساحة لا تكفي: المتاح "+arabicBytes(f.Free)+" والمطلوب "+arabicBytes(2*f.Need)+".")})
	case f.Free >= 0:
		out = append(out, setupLine{cGreen, l.say(sizeWords(f.Free)+" free", "المساحة المتاحة "+arabicBytes(f.Free))})
	}
	if f.Syncthing {
		out = append(out, setupLine{cGreen, l.say("Syncthing is set up on this PC. Its folders and devices stay as they are.",
			"Syncthing مُعَدّ على هذا الجهاز، وستبقى مجلداته وأجهزته كما هي.")})
	}
	if f.SyncTrayzor {
		out = append(out, setupLine{cAmber, l.say("SyncTrayzor is open. It is closed and no longer starts with Windows; uninstalling puts that back.",
			"برنامج SyncTrayzor مفتوح. سيُغلق ولن يبدأ مع Windows، ويعود ذلك كما كان عند إزالة التثبيت.")})
	}
	return out
}

// sizeWords is a size without a ".0": 312 GB, 52.4 MB.
func sizeWords(n int64) string { return strings.Replace(humanBytes(n), ".0 ", " ", 1) }

// arabicBytes keeps a size such as "68.1 MB" together, left to right, in an
// Arabic sentence.
func arabicBytes(n int64) string { return ltrText(sizeWords(n)) }

func ltrText(s string) string { return "\u2066" + s + "\u2069" }
