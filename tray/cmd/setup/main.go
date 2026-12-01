// SyncthingTray-Setup-<version>.exe: the setup program, one file carrying
// both programs. Built by tools/release-fork.ps1, which first writes
// setup_payload.zip (sttray.exe and syncthing.exe of the same release) here:
//
//	go build -ldflags "-H windowsgui -X github.com/Alihkhawaher/syncthing/tray/internal/app.version=<v>" -o SyncthingTray-Setup-<v>.exe ./cmd/setup
//
// Command line: see app.RunSetup.
package main

import (
	_ "embed"
	"os"

	"github.com/Alihkhawaher/syncthing/tray/internal/app"
)

//go:embed setup_payload.zip
var setupPayload []byte

func main() { app.RunSetup(setupPayload, os.Args[1:]) }
