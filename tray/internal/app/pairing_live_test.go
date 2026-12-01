//go:build pairtest

package app

// A live pairing test against two throwaway Syncthings, through the same
// client calls the Devices page makes. Not part of "go test ." (build tag):
//
//	set PAIRTEST_SYNCTHING=D:\path\to\syncthing.exe     (this fork's build)
//	set PAIRTEST_DIR=D:\path\to\empty\dir                (default ..\.pairtest)
//	go test -tags pairtest -run LivePairing -v .
//
// Each instance gets its own --home, free loopback-only GUI and sync ports
// (picked at start: other sessions' test instances may hold fixed ones) and
// no global or local discovery, relays or NAT, so nothing is announced or
// opened to the network, and nothing touches the Syncthing this PC normally
// runs. Before anything is changed, each instance's API must answer with the
// device ID of its own --home, so the test never talks to another Syncthing.

import (
	"github.com/Alihkhawaher/syncthing/tray/internal/syncthing"

	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type liveST struct {
	name, home, data string
	gui, sync        int
	cmd              *exec.Cmd
	c                *syncthing.Client
	id               string
}

func stEnv() []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "ST") {
			env = append(env, e)
		}
	}
	env = append(env, "STNOUPGRADE=1", "STNORESTART=1")
	if tr := os.Getenv("PAIRTEST_TRACE"); tr != "" {
		env = append(env, "STTRACE="+tr) // e.g. connections, for a failing run
	}
	return env
}

// freePort asks Windows for a loopback port nobody is listening on.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func setXML(cfg, tag, val string) string {
	re := regexp.MustCompile(`<` + tag + `>[^<]*</` + tag + `>`)
	return re.ReplaceAllString(cfg, "<"+tag+">"+val+"</"+tag+">")
}

func startLive(t *testing.T, exe, dir, name string) *liveST {
	t.Helper()
	gui, sync := freePort(t), freePort(t)
	s := &liveST{name: name, home: filepath.Join(dir, name, "home"), data: filepath.Join(dir, name, "data"), gui: gui, sync: sync}
	if err := os.MkdirAll(s.data, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.home, "config.xml")); err != nil {
		out, err := exec.Command(exe, "generate", "--home", s.home, "--no-port-probing").CombinedOutput()
		if err != nil {
			t.Fatalf("generate %s: %v\n%s", name, err, out)
		}
	}
	bs, err := os.ReadFile(filepath.Join(s.home, "config.xml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(bs)
	cfg = regexp.MustCompile(`(<gui [^>]*>\s*<address>)[^<]*(</address>)`).ReplaceAllString(cfg, fmt.Sprintf("${1}127.0.0.1:%d${2}", gui))
	cfg = regexp.MustCompile(`<listenAddress>[^<]*</listenAddress>(\s*<listenAddress>[^<]*</listenAddress>)*`).
		ReplaceAllString(cfg, fmt.Sprintf("<listenAddress>tcp://127.0.0.1:%d</listenAddress>", sync))
	for tag, v := range map[string]string{
		"globalAnnounceEnabled": "false", "localAnnounceEnabled": "false", "relaysEnabled": "false",
		"natEnabled": "false", "startBrowser": "false", "crashReportingEnabled": "false",
		"autoUpgradeIntervalH": "0", "urAccepted": "-1",
	} {
		cfg = setXML(cfg, tag, v)
	}
	if err := os.WriteFile(filepath.Join(s.home, "config.xml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	s.cmd = exec.Command(exe, "serve", "--home", s.home, "--no-browser", "--no-upgrade", "--no-restart",
		"--log-file", filepath.Join(dir, name, "syncthing.log"))
	s.cmd.Env = stEnv()
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.c.Shutdown(ctx)
		cancel()
		done := make(chan struct{})
		go func() { _ = s.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			_ = s.cmd.Process.Kill()
		}
	})
	out, err := exec.Command(exe, "device-id", "--home", s.home).Output()
	if err != nil {
		t.Fatalf("device-id %s: %v", name, err)
	}
	ownID := strings.TrimSpace(string(out))
	if s.c, err = syncthing.NewClient(s.home); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.c.BaseURL(), fmt.Sprint(gui)) {
		t.Fatalf("%s: GUI at %s, expected port %d", name, s.c.BaseURL(), gui)
	}
	waitFor(t, name+" up", 60*time.Second, func() bool {
		st, err := s.c.Status(context.Background())
		s.id = st.MyID
		return err == nil && st.MyID != ""
	})
	if s.id != ownID {
		t.Fatalf("%s: the API at %s is device %s, not this instance (%s)", name, s.c.BaseURL(), s.id, ownID)
	}
	return s
}

func waitFor(t *testing.T, what string, d time.Duration, f func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if f() {
			t.Logf("ok: %s", what)
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

// steady is true once f has held for 3 checks in a row.
func steady(f func() bool) func() bool {
	n := 0
	return func() bool {
		if f() {
			n++
		} else {
			n = 0
		}
		return n >= 3
	}
}

func connected(c *syncthing.Client, id string) bool {
	cs, err := c.Connections(context.Background())
	return err == nil && cs.Connections[id].Connected
}

func pendingHas(c *syncthing.Client, id string) (syncthing.PendingDevice, bool) {
	ps, _ := c.PendingDevices(context.Background())
	for _, p := range ps {
		if syncthing.SameDevice(p.DeviceID, id) {
			return p, true
		}
	}
	return syncthing.PendingDevice{}, false
}

func TestLivePairing(t *testing.T) {
	exe := os.Getenv("PAIRTEST_SYNCTHING")
	if exe == "" {
		t.Skip("PAIRTEST_SYNCTHING not set")
	}
	dir := os.Getenv("PAIRTEST_DIR")
	if dir == "" {
		dir = filepath.Join("..", "..", "..", ".pairtest") // the repository root (git-ignored)
	}
	dir, _ = filepath.Abs(filepath.Join(dir, time.Now().Format("20060102-150405"))) // fresh instances every run
	ctx := context.Background()
	a := startLive(t, exe, dir, "pc-a")
	b := startLive(t, exe, dir, "pc-b")
	t.Logf("A = %s, B = %s", a.id, b.id)

	// The test folder on A (the Folders page's job; set up here directly).
	if err := a.c.Post(ctx, "/rest/config/folders", map[string]any{
		"id": "pairtest", "label": "Pair test", "path": a.data, "fsWatcherEnabled": false, "rescanIntervalS": 5,
	}, nil); err != nil {
		t.Fatal(err)
	}

	// 1. On A: Add device with B's ID as typed by a person (lower case, no
	// dashes), a fixed address (no discovery here), sharing the folder.
	typed := strings.ToLower(strings.ReplaceAll(b.id, "-", " "))
	chk := syncthing.CheckDeviceID(typed)
	if !chk.OK || chk.ID != b.id {
		t.Fatalf("syncthing.CheckDeviceID(%q) = %+v", typed, chk)
	}
	defsA, err := a.c.DefaultDevice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	formA := defsA // the form starts from Syncthing's defaults
	formA.DeviceID, formA.Name, formA.Addresses = chk.ID, "PC B", []string{fmt.Sprintf("tcp://127.0.0.1:%d", b.sync)}
	if err := a.c.AddDevice(ctx, formA, defsA); err != nil {
		t.Fatal(err)
	}
	if err := a.c.ShareFolderWith(ctx, "pairtest", chk.ID, true); err != nil {
		t.Fatal(err)
	}

	// 2. On B: A's request appears; Accept opens the form with its ID and
	// name, and Add device saves it (addresses dynamic).
	var req syncthing.PendingDevice
	waitFor(t, "B sees A's request to connect", 90*time.Second, func() bool {
		var ok bool
		req, ok = pendingHas(b.c, a.id)
		return ok
	})
	t.Logf("request on B: name=%q address=%q", req.Name, req.Address)
	// The tray's event filter (with PendingDevicesChanged) is accepted and
	// delivers the request: that is what updates the badge and notifies.
	evs, err := b.c.Events(ctx, 0)
	if err != nil {
		t.Fatalf("events with the tray's filter: %v", err)
	}
	sawPending := false
	for _, ev := range evs {
		if ev.Type == "PendingDevicesChanged" && strings.Contains(string(ev.Data), a.id) {
			sawPending = true
		}
	}
	if !sawPending {
		t.Errorf("no PendingDevicesChanged event for A among %d events", len(evs))
	}
	st := newState(nil)
	if fx := st.Apply(syncthing.Event{Type: "PendingDevicesChanged"}); !fx.PendingDevices {
		t.Error("State.Apply ignores PendingDevicesChanged")
	}
	defsB, err := b.c.DefaultDevice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	formB := defsB
	formB.DeviceID, formB.Name = req.DeviceID, req.Name
	if err := b.c.AddDevice(ctx, formB, defsB); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "A and B connected", 90*time.Second, func() bool { return connected(a.c, b.id) && connected(b.c, a.id) })
	waitFor(t, "B's request list empty after accepting", 30*time.Second, func() bool {
		_, ok := pendingHas(b.c, a.id)
		return !ok
	})

	// 3. B accepts the shared folder (Folders page's job) into its own path.
	if err := b.c.Post(ctx, "/rest/config/folders", map[string]any{
		"id": "pairtest", "label": "Pair test", "path": b.data, "fsWatcherEnabled": false, "rescanIntervalS": 5,
		"devices": []map[string]string{{"deviceID": a.id}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	content := "hello from A " + time.Now().Format(time.RFC3339Nano)
	if err := os.WriteFile(filepath.Join(a.data, "hello.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = a.c.Rescan(ctx, "pairtest")
	waitFor(t, "hello.txt synced to B", 120*time.Second, func() bool {
		bs, err := os.ReadFile(filepath.Join(b.data, "hello.txt"))
		return err == nil && string(bs) == content
	})

	// Edit: the PATCH keeps the connection and renames.
	ds, _ := a.c.DeviceConfigs(ctx)
	for _, d := range ds {
		if d.DeviceID == b.id {
			ed := d
			ed.Name, ed.MaxRecvKbps = "PC B renamed", 5000
			if err := a.c.UpdateDevice(ctx, ed, d); err != nil {
				t.Fatal(err)
			}
		}
	}
	ds, _ = a.c.DeviceConfigs(ctx)
	for _, d := range ds {
		if d.DeviceID == b.id && (d.Name != "PC B renamed" || d.MaxRecvKbps != 5000) {
			t.Errorf("after edit: %+v", d)
		}
	}

	// Pause and resume.
	if err := a.c.SetDevicePaused(ctx, b.id, true); err != nil {
		t.Fatal(err)
	}
	// A connection that is being replaced blinks: wait for a steady state.
	waitFor(t, "paused: disconnected", 30*time.Second, steady(func() bool { return !connected(a.c, b.id) }))
	if err := a.c.SetDevicePaused(ctx, b.id, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed: connected again", 90*time.Second, steady(func() bool { return connected(a.c, b.id) }))

	// Remove B on A: no file is deleted on either side; B, which still has
	// A, then asks A to connect (B needs A's address for that, as there is
	// no discovery in this test).
	bds, _ := b.c.DeviceConfigs(ctx)
	for _, d := range bds {
		if d.DeviceID == a.id {
			ed := d
			ed.Addresses = []string{fmt.Sprintf("tcp://127.0.0.1:%d", a.sync)}
			if err := b.c.UpdateDevice(ctx, ed, d); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := a.c.RemoveDevice(ctx, b.id); err != nil {
		t.Fatal(err)
	}
	// B redials within its reconnect interval (60 s).
	waitFor(t, "A asked by B again after the removal", 180*time.Second, func() bool {
		_, ok := pendingHas(a.c, b.id)
		return ok
	})
	for _, p := range []string{filepath.Join(a.data, "hello.txt"), filepath.Join(b.data, "hello.txt")} {
		if bs, err := os.ReadFile(p); err != nil || string(bs) != content {
			t.Errorf("%s after removing the device: %v", p, err)
		}
	}

	// Ignore that request: it's gone and listed as ignored; un-ignore.
	r, _ := pendingHas(a.c, b.id)
	if err := a.c.IgnoreDevice(ctx, syncthing.IgnoredDevice{DeviceID: r.DeviceID, Name: r.Name, Address: r.Address}); err != nil {
		t.Fatal(err)
	}
	ign, _ := a.c.IgnoredDevices(ctx)
	if len(ign) != 1 || ign[0].DeviceID != b.id {
		t.Errorf("ignored = %+v", ign)
	}
	time.Sleep(3 * time.Second)
	if _, ok := pendingHas(a.c, b.id); ok {
		t.Error("an ignored device still asks")
	}
	if err := a.c.UnignoreDevice(ctx, b.id); err != nil {
		t.Fatal(err)
	}
	if ign, _ := a.c.IgnoredDevices(ctx); len(ign) != 0 {
		t.Errorf("after un-ignore: %+v", ign)
	}
	// The rest of A's configuration survived the whole-config writes.
	fs, _ := a.c.DevFolders(ctx)
	if len(fs) != 1 || fs[0].ID != "pairtest" {
		t.Errorf("A's folders after ignore/un-ignore: %+v", fs)
	}
}
