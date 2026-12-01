package main

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"encoding/base32"
	"encoding/json"
	"os"
	"strings"
	"time"
)

// Made-up devices for --demo (the repository is public: no real IDs,
// names or addresses). The IDs are invented but well-formed, so the form
// checks them like real ones.

// demoID makes a valid device ID that starts with seed (letters A-Z, 2-7).
func demoID(seed string) string {
	const filler = "QRSTUVWXYZ234567ABCDEFGHIJKLMNOPQRSTUVWXYZ234567ABCDEFGHIJ"
	s := (strings.ToUpper(seed) + filler)[:52]
	raw, err := base32.StdEncoding.DecodeString(s + "====")
	if err != nil || len(raw) != 32 {
		panic("demoID: bad seed " + seed)
	}
	return syncthing.FormatDeviceID(raw)
}

var (
	demoMyID      = demoID("THISPCDEMQ")
	demoOfficeID  = demoID("OFFICEPCDEM")
	demoNASID     = demoID("HOMESERVERX")
	demoLaptopID  = demoID("TRAVELLAPTOP")
	demoPhoneID   = demoID("SAMSPHONEZZ")
	demoPrinterID = demoID("RECEPTIONPC")
	demoNearbyID  = demoID("MEETINGROOMPC")
	demoStrangeID = demoID("UNKNOWNKKZ")
)

func demoPending(now time.Time) []syncthing.PendingDevice {
	return []syncthing.PendingDevice{
		{DeviceID: demoPhoneID, Name: "Sam's phone", Address: "192.0.2.41:22000", Time: now.Add(-4 * time.Minute)},
	}
}

func demoDevData(snap Snapshot) devData {
	now := time.Now()
	raw := func(ids ...string) (out []json.RawMessage) {
		for _, id := range ids {
			out = append(out, json.RawMessage(`{"deviceID":"`+id+`"}`))
		}
		return out
	}
	d := devData{
		configs: map[string]syncthing.DeviceSettings{
			demoMyID:     {DeviceID: demoMyID, Name: "My PC", Addresses: []string{"dynamic"}, Compression: "metadata"},
			demoOfficeID: {DeviceID: demoOfficeID, Name: "Office PC", Addresses: []string{"dynamic"}, Compression: "metadata"},
			demoNASID: {DeviceID: demoNASID, Name: "Home server", Addresses: []string{"tcp://198.51.100.7:22000", "dynamic"},
				Compression: "metadata", Untrusted: true, MaxSendKbps: 2048},
			demoLaptopID: {DeviceID: demoLaptopID, Name: "Travel laptop", Addresses: []string{"dynamic"}, Compression: "metadata"},
		},
		folders: []syncthing.DevFolder{
			{ID: "documents", Label: "Documents", Path: `C:\Users\Sam\Documents`, Devices: raw(demoMyID, demoOfficeID, demoLaptopID)},
			{ID: "photos", Label: "Photos", Path: `E:\Photos`, Devices: raw(demoMyID)},
			{ID: "projects", Label: "Projects", Path: `D:\Projects`, Devices: raw(demoMyID, demoOfficeID)},
		},
		ignored: []syncthing.IgnoredDevice{
			{DeviceID: demoStrangeID, Name: "UNKNOWN-PC", Address: "203.0.113.9:22000", Time: now.Add(-9 * 24 * time.Hour)},
		},
		nearby: []syncthing.NearbyDevice{
			{DeviceID: demoPhoneID, Addresses: []string{"tcp://192.0.2.41:22000"}},
			{DeviceID: demoNearbyID, Addresses: []string{"tcp://192.0.2.57:22000", "quic://192.0.2.57:22000"}},
		},
		defaults: syncthing.DeviceSettings{Addresses: []string{"dynamic"}, Compression: "metadata"},
		stats: map[string]syncthing.DeviceStats{
			demoLaptopID: {LastSeen: now.Add(-2 * time.Hour)},
		},
	}
	return d
}

// demoDialog opens a dialog for a screenshot: --demo-dialog=add-device,
// accept, edit, show-id or remove (or p.demoDlg, set by the screenshot test).
func (p *devicesPage) demoDialog(u *UI, snap Snapshot, data devData) {
	v := p.demoDlg
	for _, arg := range os.Args[1:] {
		if d, ok := strings.CutPrefix(arg, "--demo-dialog="); ok {
			v = d
		}
	}
	{
		switch v {
		case "add-device":
			p.form.openAdd(p, data, snap, syncthing.PendingDevice{})
			p.form.id.SetText(demoNearbyID)
			p.form.name.SetText("Meeting room PC")
			p.form.share["projects"].Value = true
		case "accept":
			if len(snap.PendingDevices) > 0 {
				p.form.openAdd(p, data, snap, snap.PendingDevices[0])
			}
		case "edit":
			p.form.openEdit(p, data, snap, data.configs[demoNASID])
		case "show-id":
			p.big.open = true
		case "remove":
			p.confirm.open, p.confirm.id, p.confirm.name = true, demoLaptopID, "Travel laptop"
		}
	}
}
