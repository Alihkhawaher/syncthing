package main

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"time"
)

// Demo mode (sttray.exe --demo): the window filled with made-up data, for
// the README screenshots. It never talks to Syncthing, never shows a tray
// icon, and never reads or writes settings, so it can run next to the real
// tray. The repository is public: screenshots must not show real folders,
// devices, file names or addresses.

const demoFolder = "projects"

var demoContent = map[string]string{
	"clients/acme/proposal.md": `# Proposal: website redesign for ACME

## Scope
- New home page and product pages
- Contact form with spam protection
- Arabic and English versions

## Timeline
Design in two weeks, build in four.

## Price
Fixed price, paid in two parts.
`,
	"clients/acme/proposal.sync-conflict-20261130-142233-OFFICE1.md": `# Proposal: website redesign for ACME

## Scope
- New home page and product pages
- Contact form with spam protection
- Arabic and English versions
- Online booking for consultations

## Timeline
Design in two weeks, build in five.
Launch after one week of testing with the client.

## Price
Fixed price, paid in three parts.
`,
	"notes/meetings/2026-11-28.txt": `Weekly meeting, 28 Nov
- Backups: all offices green
- New laptop for reception ordered
- Printer on 2nd floor: toner low
`,
	"notes/meetings/2026-11-28.sync-conflict-20261130-091502-OFFICE1.txt": `Weekly meeting, 28 Nov
- Backups: all offices green
- New laptop for reception ordered and delivered
- Printer on 2nd floor: toner replaced
- Next meeting moved to Monday
`,
}

func demoConflicts(now time.Time) []syncthing.Conflict {
	return []syncthing.Conflict{
		{
			Folder: demoFolder, FolderLabel: "Projects",
			Conflict: "clients/acme/proposal.sync-conflict-20261130-142233-OFFICE1.md", Original: "clients/acme/proposal.md",
			Time: now.Add(-35 * time.Minute), Device: "OFFICE1", DeviceName: "Office PC",
			Size: int64(len(demoContent["clients/acme/proposal.sync-conflict-20261130-142233-OFFICE1.md"])), Modified: now.Add(-36 * time.Minute),
			OriginalExists: true, OriginalSize: int64(len(demoContent["clients/acme/proposal.md"])), OriginalModified: now.Add(-50 * time.Minute),
			OriginalModifiedBy: "this device",
		},
		{
			Folder: demoFolder, FolderLabel: "Projects",
			Conflict: "notes/meetings/2026-11-28.sync-conflict-20261130-091502-OFFICE1.txt", Original: "notes/meetings/2026-11-28.txt",
			Time: now.Add(-5 * time.Hour), Device: "OFFICE1", DeviceName: "Office PC",
			Size: int64(len(demoContent["notes/meetings/2026-11-28.sync-conflict-20261130-091502-OFFICE1.txt"])), Modified: now.Add(-5 * time.Hour),
			OriginalExists: true, OriginalSize: int64(len(demoContent["notes/meetings/2026-11-28.txt"])), OriginalModified: now.Add(-6 * time.Hour),
			OriginalModifiedBy: "this device",
		},
		{
			Folder: demoFolder, FolderLabel: "Projects",
			Conflict: "finance/budget-2027.sync-conflict-20261129-163010-OFFICE1.xlsx", Original: "finance/budget-2027.xlsx",
			Time: now.Add(-22 * time.Hour), Device: "OFFICE1", DeviceName: "Office PC",
			Size: 48213, Modified: now.Add(-22 * time.Hour),
			OriginalExists: true, OriginalSize: 47890, OriginalModified: now.Add(-21 * time.Hour),
			OriginalModifiedBy: "Office PC",
		},
	}
}

// loadDemo fills the state with the made-up PCs, folders and conflicts.
func (s *State) loadDemo() {
	now := time.Now()
	s.mu.Lock()
	s.running = true
	s.myID = demoMyID // demo_devices.go: made-up IDs that pass the check
	s.version = "v2.1.8-usn-journal"
	s.startTime = now.Add(-3*time.Hour - 12*time.Minute)
	s.folders = map[string]*FolderView{
		"documents": {ID: "documents", Label: "Documents", Path: `C:\Users\Sam\Documents`, Completion: 100,
			Status: syncthing.FolderStatus{State: "idle", StateChanged: now.Add(-12 * time.Minute), LocalFiles: 12480, LocalBytes: 18_400_000_000, GlobalBytes: 18_400_000_000, InSyncBytes: 18_400_000_000}},
		"projects": {ID: "projects", Label: "Projects", Path: `D:\Projects`, Completion: 64,
			Status: syncthing.FolderStatus{State: "syncing", StateChanged: now.Add(-2 * time.Minute), LocalFiles: 48211, LocalBytes: 96_300_000_000, GlobalBytes: 97_500_000_000, InSyncBytes: 62_400_000_000, NeedFiles: 312, NeedBytes: 1_200_000_000}},
		"photos": {ID: "photos", Label: "Photos", Path: `E:\Photos`, Completion: 100,
			Status: syncthing.FolderStatus{State: "scanning", StateChanged: now.Add(-40 * time.Second), LocalFiles: 31502, LocalBytes: 412_000_000_000, GlobalBytes: 412_000_000_000, InSyncBytes: 412_000_000_000}},
	}
	s.folderList = []string{"documents", "photos", "projects"}
	s.devices = map[string]*DeviceView{
		s.myID: {ID: s.myID, Name: "This PC", Connected: true},
		demoOfficeID: {ID: demoOfficeID, Name: "Office PC", Connected: true, Address: "192.0.2.20:22000", Type: "tcp-lan",
			Version: "v2.1.8", Completion: 64, InRate: 4_200_000, OutRate: 120_000},
		demoNASID: {ID: demoNASID, Name: "Home server", Connected: true, Address: "198.51.100.7:22000", Type: "quic-wan",
			Version: "v2.1.7", Completion: 100, InRate: 0, OutRate: 2_048},
		demoLaptopID: {ID: demoLaptopID, Name: "Travel laptop", Connected: false, DisconnTime: now.Add(-2 * time.Hour)},
	}
	s.deviceList = []string{s.myID, demoOfficeID, demoNASID, demoLaptopID}
	s.dev.pending, s.dev.loaded = demoPending(now), true
	s.conflicts = demoConflicts(now)
	s.proc = ProcStats{PID: 4242, CPUPercent: 0.4, MemMB: 86, IOPriority: 1, Class: "below normal"}
	acts := []struct {
		ago          time.Duration
		folder, kind string
		path, err    string
	}{
		{25 * time.Minute, "Documents", "changed here", `Reports\Q4-summary.docx`, ""},
		{22 * time.Minute, "Projects", "synced", `clients\acme\logo-final.svg`, ""},
		{21 * time.Minute, "Projects", "synced", `clients\acme\brief.pdf`, ""},
		{18 * time.Minute, "Photos", "changed here", `2026\11\IMG_4021.jpg`, ""},
		{18 * time.Minute, "Photos", "changed here", `2026\11\IMG_4022.jpg`, ""},
		{15 * time.Minute, "Projects", "changed remotely", `notes\meetings\2026-11-30.txt`, ""},
		{14 * time.Minute, "Projects", "synced", `notes\meetings\2026-11-30.txt`, ""},
		{12 * time.Minute, "Documents", "changed here (deleted)", `Drafts\old-letter.docx`, ""},
		{9 * time.Minute, "Projects", "synced", `finance\invoices\INV-0142.pdf`, ""},
		{7 * time.Minute, "Projects", "deleted", `tmp\export-old.csv`, ""},
		{5 * time.Minute, "Projects", "synced", `design\mockups\home-v3.png`, ""},
		{4 * time.Minute, "Projects", "synced", `design\mockups\product-v2.png`, ""},
		{3 * time.Minute, "Projects", "synced", `video\intro.mp4`, "file is locked by another program"},
		{2 * time.Minute, "Documents", "changed here", `Reports\Q4-summary.docx`, ""},
		{1 * time.Minute, "Projects", "synced", `clients\acme\contract-signed.pdf`, ""},
	}
	s.activity = nil
	for _, a := range acts {
		s.activity = append(s.activity, Activity{Time: now.Add(-a.ago), Folder: a.folder, Kind: a.kind, Path: a.path, Error: a.err})
	}
	s.loadDemoFoldersLocked(now) // demo_folders.go
	s.mu.Unlock()
	s.notify()
}
