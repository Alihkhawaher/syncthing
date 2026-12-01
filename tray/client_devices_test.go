package main

import (
	"context"
	"encoding/json"
	"github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakeST is a tiny Syncthing REST API: it records what the client sends and
// answers with JSON shaped like Syncthing's (lib/config field names).
type fakeST struct {
	mu       sync.Mutex
	config   map[string]any // the whole /rest/config
	requests []string       // "METHOD path body"
}

const (
	idA = knownID
	idB = "MFZWI3D-BONSGYC-YLTMRWG-C43ENR5-QXGZDMM-FZWI3DP-BONSGYY-LTMRWAD"
)

func newFakeST(t *testing.T) (*fakeST, *syncthing.Client) {
	f := &fakeST{}
	cfgJSON := `{
	  "version": 51,
	  "folders": [{"id":"proj","label":"Projects","path":"D:\\P","devices":[
	      {"deviceID":"` + idA + `","introducedBy":"","encryptionPassword":"secret"}]}],
	  "devices": [{"deviceID":"` + idA + `","name":"Me","addresses":["dynamic"],"compression":"metadata",
	      "certName":"","introducer":false,"skipIntroductionRemovals":false,"introducedBy":"","paused":false,
	      "allowedNetworks":["192.0.2.0/24"],"autoAcceptFolders":false,"maxSendKbps":0,"maxRecvKbps":0,
	      "ignoredFolders":[],"maxRequestKiB":0,"untrusted":false,"remoteGUIPort":0,"numConnections":3,"group":""}],
	  "gui": {"user":"u","password":"$2a$10$hash"},
	  "options": {"listenAddresses":["default"]},
	  "remoteIgnoredDevices": [],
	  "defaults": {"device":{"addresses":["dynamic"]}}
	}`
	if err := json.Unmarshal([]byte(cfgJSON), &f.config); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, syncthing.NewClientAt(srv.URL, "k", srv.Client())
}

func (f *fakeST) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI()+" "+string(body))
	send := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	devices := func() []any { return f.config["devices"].([]any) }
	folders := func() []any { return f.config["folders"].([]any) }
	switch {
	case r.Method == "GET" && r.URL.Path == "/rest/config":
		send(f.config)
	case r.Method == "PUT" && r.URL.Path == "/rest/config":
		var c map[string]any
		if err := json.Unmarshal(body, &c); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		f.config = c
	case r.Method == "GET" && r.URL.Path == "/rest/config/defaults/device":
		send(map[string]any{"addresses": []string{"dynamic"}, "compression": "metadata", "maxSendKbps": 0})
	case r.Method == "GET" && r.URL.Path == "/rest/config/devices":
		send(devices())
	case r.Method == "POST" && r.URL.Path == "/rest/config/devices":
		var d map[string]any
		_ = json.Unmarshal(body, &d)
		f.config["devices"] = append(devices(), d)
	case r.Method == "PATCH" && strings.HasPrefix(r.URL.Path, "/rest/config/devices/"):
		id := strings.TrimPrefix(r.URL.Path, "/rest/config/devices/")
		for _, d := range devices() {
			if dm := d.(map[string]any); dm["deviceID"] == id {
				var patch map[string]any
				_ = json.Unmarshal(body, &patch)
				for k, v := range patch {
					dm[k] = v
				}
			}
		}
	case r.Method == "GET" && r.URL.Path == "/rest/config/folders/proj":
		send(folders()[0])
	case r.Method == "PATCH" && r.URL.Path == "/rest/config/folders/proj":
		fo := folders()[0].(map[string]any)
		var patch map[string]any
		_ = json.Unmarshal(body, &patch)
		for k, v := range patch {
			fo[k] = v
		}
	case r.Method == "GET" && r.URL.Path == "/rest/cluster/pending/devices":
		send(map[string]any{idB: map[string]any{"time": "2026-11-30T10:00:00Z", "name": "Laptop", "address": "192.0.2.9:22000"}})
	case r.Method == "DELETE" && r.URL.Path == "/rest/cluster/pending/devices":
	case r.Method == "GET" && r.URL.Path == "/rest/system/discovery":
		send(map[string]any{
			idA: map[string]any{"addresses": []string{"tcp://192.0.2.1:22000"}},
			idB: map[string]any{"addresses": []string{"tcp://192.0.2.9:22000"}},
		})
	default:
		http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, 404)
	}
}

func (f *fakeST) last(prefix string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if strings.HasPrefix(f.requests[i], prefix) {
			return f.requests[i]
		}
	}
	return ""
}

func bodyKeys(t *testing.T, req string) map[string]any {
	t.Helper()
	i := strings.Index(req, " {")
	if i < 0 {
		t.Fatalf("no JSON body in %q", req)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(req[i+1:]), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func keys(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func TestDeviceConfigRoundTrip(t *testing.T) {
	f, c := newFakeST(t)
	ctx := context.Background()

	ds, err := c.DeviceConfigs(ctx)
	if err != nil || len(ds) != 1 || ds[0].Name != "Me" || ds[0].Compression != "metadata" || ds[0].Addresses[0] != "dynamic" {
		t.Fatalf("DeviceConfigs = %+v, %v", ds, err)
	}

	// Add: the ID in canonical form, the name, and only what differs from
	// Syncthing's defaults for a new device (which fill in the rest).
	defs, err := c.DefaultDevice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d := syncthing.DeviceSettings{DeviceID: strings.ToLower(strings.ReplaceAll(idB, "-", "")), Name: "Laptop", Addresses: []string{"dynamic"},
		Compression: "metadata", MaxSendKbps: 100, Introducer: true, Untrusted: true}
	if err := c.AddDevice(ctx, d, defs); err != nil {
		t.Fatal(err)
	}
	add := bodyKeys(t, f.last("POST /rest/config/devices"))
	want := []string{"deviceID", "maxSendKbps", "name", "untrusted"}
	if !reflect.DeepEqual(keys(add), want) {
		t.Errorf("add body keys %v, want %v (no introducer for an untrusted device)", keys(add), want)
	}
	if add["deviceID"] != idB || add["untrusted"] != true {
		t.Errorf("add body %v: want the canonical ID", add)
	}
	// Adding it again is refused (POST would replace its whole config).
	if err := c.AddDevice(ctx, d, defs); err == nil || !strings.Contains(err.Error(), "already added") {
		t.Errorf("second add: %v", err)
	}
	if err := c.AddDevice(ctx, syncthing.DeviceSettings{DeviceID: "nonsense"}, defs); err == nil {
		t.Error("invalid ID accepted")
	}

	// Edit: a PATCH of only what the user changed, so allowedNetworks and
	// whatever changed elsewhere since the form opened stay.
	orig := ds[0]
	ed := orig
	ed.Name, ed.Addresses = "Renamed", []string{"tcp://192.0.2.1:22000"}
	if err := c.UpdateDevice(ctx, ed, orig); err != nil {
		t.Fatal(err)
	}
	patch := bodyKeys(t, f.last("PATCH /rest/config/devices/"))
	if !reflect.DeepEqual(keys(patch), []string{"addresses", "name"}) {
		t.Errorf("PATCH sends %v, want only the changed addresses and name", keys(patch))
	}
	n := len(f.requests)
	if err := c.UpdateDevice(ctx, orig, orig); err != nil || len(f.requests) != n {
		t.Errorf("unchanged edit: %v, %d requests", err, len(f.requests)-n)
	}
	ds, _ = c.DeviceConfigs(ctx)
	var me map[string]any
	for _, dv := range f.config["devices"].([]any) {
		if dv.(map[string]any)["deviceID"] == idA {
			me = dv.(map[string]any)
		}
	}
	if me["name"] != "Renamed" || me["allowedNetworks"].([]any)[0] != "192.0.2.0/24" || me["numConnections"] != float64(3) {
		t.Errorf("after PATCH: %v", me)
	}

	if err := c.SetDevicePaused(ctx, idA, true); err != nil {
		t.Fatal(err)
	}
	if p := bodyKeys(t, f.last("PATCH /rest/config/devices/")); !reflect.DeepEqual(keys(p), []string{"paused"}) {
		t.Errorf("pause sends %v", p)
	}
}

func TestShareFolderKeepsOtherEntries(t *testing.T) {
	f, c := newFakeST(t)
	ctx := context.Background()
	if err := c.ShareFolderWith(ctx, "proj", idB, true); err != nil {
		t.Fatal(err)
	}
	fo, _ := json.Marshal(f.config["folders"].([]any)[0])
	if !strings.Contains(string(fo), `"encryptionPassword":"secret"`) || !strings.Contains(string(fo), idB) {
		t.Errorf("after share: %s", fo)
	}
	// Sharing again changes nothing (no request).
	n := len(f.requests)
	if err := c.ShareFolderWith(ctx, "proj", idB, true); err != nil || len(f.requests) != n+1 {
		t.Errorf("second share: %v, %d requests", err, len(f.requests)-n)
	}
	if err := c.ShareFolderWith(ctx, "proj", idB, false); err != nil {
		t.Fatal(err)
	}
	fo, _ = json.Marshal(f.config["folders"].([]any)[0])
	if strings.Contains(string(fo), idB) || !strings.Contains(string(fo), "secret") {
		t.Errorf("after unshare: %s", fo)
	}
}

func TestIgnoreDeviceKeepsConfig(t *testing.T) {
	f, c := newFakeST(t)
	ctx := context.Background()
	before, _ := json.Marshal(f.config["gui"])
	if err := c.IgnoreDevice(ctx, syncthing.IgnoredDevice{DeviceID: idB, Name: "Laptop", Address: "192.0.2.9:22000"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.last("DELETE /rest/cluster/pending/devices"), "device="+idB) {
		t.Error("the request was not dismissed")
	}
	ign, err := c.IgnoredDevices(ctx)
	if err != nil || len(ign) != 1 || ign[0].DeviceID != idB || ign[0].Time.IsZero() {
		t.Fatalf("ignored = %+v, %v", ign, err)
	}
	after, _ := json.Marshal(f.config["gui"])
	if string(before) != string(after) || f.config["version"] != float64(51) || f.config["options"] == nil || len(f.config["folders"].([]any)) != 1 {
		t.Errorf("the rest of the config changed: %v", f.config)
	}
	// Twice: still one entry.
	_ = c.IgnoreDevice(ctx, syncthing.IgnoredDevice{DeviceID: idB})
	if ign, _ := c.IgnoredDevices(ctx); len(ign) != 1 {
		t.Errorf("ignored twice: %+v", ign)
	}
	if err := c.UnignoreDevice(ctx, idB); err != nil {
		t.Fatal(err)
	}
	if ign, _ := c.IgnoredDevices(ctx); len(ign) != 0 {
		t.Errorf("after un-ignore: %+v", ign)
	}
	if !strings.Contains(f.last("PUT /rest/config"), `"remoteIgnoredDevices":[]`) {
		t.Error("un-ignore should write an empty list, not null")
	}
}

func TestPendingAndNearby(t *testing.T) {
	_, c := newFakeST(t)
	ctx := context.Background()
	ps, err := c.PendingDevices(ctx)
	if err != nil || len(ps) != 1 || ps[0].DeviceID != idB || ps[0].Name != "Laptop" || ps[0].Address != "192.0.2.9:22000" {
		t.Fatalf("pending = %+v, %v", ps, err)
	}
	disc, err := c.Discovery(ctx)
	if err != nil || len(disc) != 2 {
		t.Fatalf("discovery = %v, %v", disc, err)
	}
	// This PC (idA) and configured/ignored devices are not "nearby".
	near := nearbyFrom(disc, map[string]syncthing.DeviceSettings{}, nil, idA)
	if len(near) != 1 || near[0].DeviceID != idB {
		t.Errorf("nearby = %+v", near)
	}
	if near := nearbyFrom(disc, map[string]syncthing.DeviceSettings{idB: {}}, nil, idA); len(near) != 0 {
		t.Errorf("configured device listed as nearby: %+v", near)
	}
	if near := nearbyFrom(disc, nil, []syncthing.IgnoredDevice{{DeviceID: idB}}, idA); len(near) != 0 {
		t.Errorf("ignored device listed as nearby: %+v", near)
	}
}

func TestPendingNotifiedOnce(t *testing.T) {
	s := newState(nil)
	p := syncthing.PendingDevice{DeviceID: idB, Name: "Laptop"}
	if fresh := s.SetPendingDevices([]syncthing.PendingDevice{p}); len(fresh) != 0 {
		t.Error("a request there at start is not news")
	}
	q := syncthing.PendingDevice{DeviceID: idA, Name: "Phone"}
	if fresh := s.SetPendingDevices([]syncthing.PendingDevice{p, q}); len(fresh) != 1 || fresh[0].DeviceID != idA {
		t.Errorf("fresh = %+v", fresh)
	}
	// Held back (not marked): still news on the next change.
	if fresh := s.SetPendingDevices([]syncthing.PendingDevice{p, q}); len(fresh) != 1 {
		t.Errorf("a held-back request is dropped: %+v", fresh)
	}
	s.MarkPendingAnnounced([]syncthing.PendingDevice{q})
	if fresh := s.SetPendingDevices([]syncthing.PendingDevice{q}); len(fresh) != 0 {
		t.Error("announced twice")
	}
	// Dismissed (gone from the list), then asking again: news again.
	s.SetPendingDevices(nil)
	if fresh := s.SetPendingDevices([]syncthing.PendingDevice{q}); len(fresh) != 1 {
		t.Errorf("a request that came back is not news: %+v", fresh)
	}
	if snap := s.Snapshot(); len(snap.PendingDevices) != 1 {
		t.Errorf("snapshot pending = %+v", snap.PendingDevices)
	}
}

// knownID is a valid device ID for these tests.
const knownID = "P56IOI7-MZJNU2Y-IQGDREY-DM2MGTI-MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ2"
