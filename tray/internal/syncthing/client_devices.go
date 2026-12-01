package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"time"
)

// The REST calls of the Devices page (lib/api/api.go, confighandler.go;
// fields from lib/config/deviceconfiguration.go, observed.go).
//
// Edits PATCH only the fields the form shows, so everything else in a
// device's configuration (allowed networks, ignored folders, connection
// count...) stays as it was. Nothing here deletes files: removing a device
// or a folder share only changes Syncthing's configuration.

func init() {
	// Requests to connect arrive as this event; the page and the badge update
	// from it without polling.
	trayEvents += ",PendingDevicesChanged"
}

// DeviceSettings is a device's configuration, as far as the form edits it.
type DeviceSettings struct {
	DeviceID          string   `json:"deviceID"`
	Name              string   `json:"name"`
	Addresses         []string `json:"addresses"`
	Compression       string   `json:"compression"` // "metadata" (default), "always", "never"
	Introducer        bool     `json:"introducer"`
	Paused            bool     `json:"paused"`
	AutoAcceptFolders bool     `json:"autoAcceptFolders"`
	MaxSendKbps       int      `json:"maxSendKbps"`
	MaxRecvKbps       int      `json:"maxRecvKbps"`
	Untrusted         bool     `json:"untrusted"`
	IntroducedBy      string   `json:"introducedBy,omitempty"`
}

// editable is the PATCH/POST body: the fields the form owns, nothing else.
func (d DeviceSettings) editable() map[string]any {
	addrs := d.Addresses
	if len(addrs) == 0 {
		addrs = []string{"dynamic"}
	}
	comp := d.Compression
	if comp == "" {
		comp = "metadata"
	}
	return map[string]any{
		"name":              d.Name,
		"addresses":         addrs,
		"compression":       comp,
		"introducer":        d.Introducer && !d.Untrusted,
		"autoAcceptFolders": d.AutoAcceptFolders && !d.Untrusted,
		"maxSendKbps":       max(0, d.MaxSendKbps),
		"maxRecvKbps":       max(0, d.MaxRecvKbps),
		"untrusted":         d.Untrusted,
	}
}

// changes returns the form's fields of d that differ from base (the
// device as it was when the form opened, or Syncthing's defaults for a new
// device), so a save never writes back a value the user didn't change.
func (d DeviceSettings) changes(base DeviceSettings) map[string]any {
	now, was := d.editable(), base.editable()
	out := map[string]any{}
	for k, v := range now {
		if !reflect.DeepEqual(v, was[k]) {
			out[k] = v
		}
	}
	return out
}

// DevFolder is a folder as the Devices page needs it: who it is shared with.
type DevFolder struct {
	ID      string            `json:"id"`
	Label   string            `json:"label"`
	Path    string            `json:"path"`
	Devices []json.RawMessage `json:"devices"` // kept whole, so a PATCH keeps passwords etc.
}

func (f DevFolder) Name() string {
	if f.Label != "" {
		return f.Label
	}
	return f.ID
}

// SharedWith reports whether the folder is shared with device id.
func (f DevFolder) SharedWith(id string) bool {
	for _, raw := range f.Devices {
		if SameDevice(rawDeviceID(raw), id) {
			return true
		}
	}
	return false
}

func rawDeviceID(raw json.RawMessage) string {
	var d struct {
		DeviceID string `json:"deviceID"`
	}
	_ = json.Unmarshal(raw, &d)
	return d.DeviceID
}

// PendingDevice is a device that tried to connect but isn't added.
type PendingDevice struct {
	DeviceID string    `json:"-"`
	Time     time.Time `json:"time"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
}

// IgnoredDevice is an entry of the configuration's remoteIgnoredDevices.
type IgnoredDevice struct {
	Time     time.Time `json:"time"`
	DeviceID string    `json:"deviceID"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
}

// NearbyDevice is a device found by discovery (on this network) that isn't
// added yet.
type NearbyDevice struct {
	DeviceID  string
	Addresses []string
}

// DeviceStats is /rest/stats/device for one device.
type DeviceStats struct {
	LastSeen                time.Time `json:"lastSeen"`
	LastConnectionDurationS float64   `json:"lastConnectionDurationS"`
}

// --- calls ---

func (c *Client) DeviceConfigs(ctx context.Context) (ds []DeviceSettings, err error) {
	err = c.Get(ctx, "/rest/config/devices", &ds)
	return
}

func (c *Client) DevFolders(ctx context.Context) (fs []DevFolder, err error) {
	err = c.Get(ctx, "/rest/config/folders", &fs)
	return
}

// DefaultDevice is the configuration Syncthing gives a new device
// (Settings › Defaults in the web page); the add form starts from it.
func (c *Client) DefaultDevice(ctx context.Context) (d DeviceSettings, err error) {
	err = c.Get(ctx, "/rest/config/defaults/device", &d)
	return
}

// AddDevice adds a new device: Syncthing's defaults for a device, with the
// name and whatever the form changed from defaults on top. Refuses an ID
// that is already configured (POST would replace that device's whole
// configuration).
func (c *Client) AddDevice(ctx context.Context, d, defaults DeviceSettings) error {
	chk := CheckDeviceID(d.DeviceID)
	if !chk.OK {
		return errors.New("not a valid device ID")
	}
	existing, err := c.DeviceConfigs(ctx)
	if err != nil {
		return err
	}
	for _, e := range existing {
		if SameDevice(e.DeviceID, chk.ID) {
			return fmt.Errorf("this device is already added (as %q)", e.Name)
		}
	}
	body := d.changes(defaults)
	body["deviceID"] = chk.ID
	body["name"] = d.Name
	return c.do(ctx, c.http, http.MethodPost, "/rest/config/devices", body, nil)
}

// UpdateDevice changes the fields of an existing device that the user
// changed in the form (orig is the device as the form showed it).
func (c *Client) UpdateDevice(ctx context.Context, d, orig DeviceSettings) error {
	body := d.changes(orig)
	if len(body) == 0 {
		return nil
	}
	return c.do(ctx, c.http, http.MethodPatch, "/rest/config/devices/"+url.PathEscape(d.DeviceID), body, nil)
}

func (c *Client) SetDevicePaused(ctx context.Context, id string, paused bool) error {
	return c.do(ctx, c.http, http.MethodPatch, "/rest/config/devices/"+url.PathEscape(id), map[string]any{"paused": paused}, nil)
}

// RemoveDevice removes a device from the configuration. Syncthing then stops
// syncing with it; no file is deleted on either side.
func (c *Client) RemoveDevice(ctx context.Context, id string) error {
	return c.do(ctx, c.http, http.MethodDelete, "/rest/config/devices/"+url.PathEscape(id), nil, nil)
}

// ShareFolderWith adds (share) or removes (!share) device id in a folder's
// device list, keeping every other entry exactly as it was.
func (c *Client) ShareFolderWith(ctx context.Context, folder, id string, share bool) error {
	var f DevFolder
	if err := c.Get(ctx, "/rest/config/folders/"+url.PathEscape(folder), &f); err != nil {
		return err
	}
	devs, changed := shareList(f.Devices, id, share)
	if !changed {
		return nil
	}
	return c.do(ctx, c.http, http.MethodPatch, "/rest/config/folders/"+url.PathEscape(folder), map[string]any{"devices": devs}, nil)
}

// shareList returns the folder's device list with id added or removed.
func shareList(list []json.RawMessage, id string, share bool) ([]json.RawMessage, bool) {
	out := make([]json.RawMessage, 0, len(list)+1)
	found := false
	for _, raw := range list {
		if SameDevice(rawDeviceID(raw), id) {
			found = true
			if !share {
				continue
			}
		}
		out = append(out, raw)
	}
	if share && !found {
		bs, _ := json.Marshal(map[string]string{"deviceID": id})
		out = append(out, bs)
	}
	return out, share != found
}

func (c *Client) PendingDevices(ctx context.Context) ([]PendingDevice, error) {
	var m map[string]PendingDevice
	if err := c.Get(ctx, "/rest/cluster/pending/devices", &m); err != nil {
		return nil, err
	}
	out := make([]PendingDevice, 0, len(m))
	for id, p := range m {
		p.DeviceID = id
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

// DismissPendingDevice forgets a request; it comes back if the device tries
// again.
func (c *Client) DismissPendingDevice(ctx context.Context, id string) error {
	return c.do(ctx, c.http, http.MethodDelete, "/rest/cluster/pending/devices?device="+url.QueryEscape(id), nil, nil)
}

// Discovery is everything discovery knows (device ID → addresses).
func (c *Client) Discovery(ctx context.Context) (map[string][]string, error) {
	var m map[string]struct {
		Addresses []string `json:"addresses"`
	}
	if err := c.Get(ctx, "/rest/system/discovery", &m); err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(m))
	for id, e := range m {
		out[id] = e.Addresses
	}
	return out, nil
}

func (c *Client) DeviceStats(ctx context.Context) (m map[string]DeviceStats, err error) {
	err = c.Get(ctx, "/rest/stats/device", &m)
	return
}

// IgnoredDevices reads the configuration's remoteIgnoredDevices.
func (c *Client) IgnoredDevices(ctx context.Context) ([]IgnoredDevice, error) {
	raw, err := c.rawConfig(ctx)
	if err != nil {
		return nil, err
	}
	var ign []IgnoredDevice
	if bs, ok := raw["remoteIgnoredDevices"]; ok {
		if err := json.Unmarshal(bs, &ign); err != nil {
			return nil, err
		}
	}
	return ign, nil
}

// IgnoreDevice adds a device to remoteIgnoredDevices (it can't ask to
// connect any more) and drops its pending request; UnignoreDevice takes
// it out again. There is no endpoint for that list alone, so this is a
// read-modify-write of the whole configuration as the web page does it,
// with every other key passed back untouched.
func (c *Client) IgnoreDevice(ctx context.Context, d IgnoredDevice) error {
	err := c.editIgnored(ctx, func(list []IgnoredDevice) []IgnoredDevice {
		for _, e := range list {
			if SameDevice(e.DeviceID, d.DeviceID) {
				return list
			}
		}
		if d.Time.IsZero() {
			d.Time = time.Now()
		}
		return append(list, d)
	})
	if err != nil {
		return err
	}
	// The ignore is done; Syncthing drops the request anyway on its next
	// attempt, so a failed dismiss is not an error.
	if err := c.DismissPendingDevice(ctx, d.DeviceID); err != nil {
		log.Println("dismiss after ignore:", err)
	}
	return nil
}

func (c *Client) UnignoreDevice(ctx context.Context, id string) error {
	return c.editIgnored(ctx, func(list []IgnoredDevice) []IgnoredDevice {
		out := list[:0]
		for _, e := range list {
			if !SameDevice(e.DeviceID, id) {
				out = append(out, e)
			}
		}
		return out
	})
}

func (c *Client) editIgnored(ctx context.Context, edit func([]IgnoredDevice) []IgnoredDevice) error {
	raw, err := c.rawConfig(ctx)
	if err != nil {
		return err
	}
	var ign []IgnoredDevice
	if bs, ok := raw["remoteIgnoredDevices"]; ok && string(bs) != "null" {
		if err := json.Unmarshal(bs, &ign); err != nil {
			return err
		}
	}
	ign = edit(ign)
	if ign == nil {
		ign = []IgnoredDevice{}
	}
	bs, err := json.Marshal(ign)
	if err != nil {
		return err
	}
	raw["remoteIgnoredDevices"] = bs
	return c.do(ctx, c.http, http.MethodPut, "/rest/config", raw, nil)
}

func (c *Client) rawConfig(ctx context.Context) (map[string]json.RawMessage, error) {
	var raw map[string]json.RawMessage
	if err := c.Get(ctx, "/rest/config", &raw); err != nil {
		return nil, err
	}
	if raw == nil || raw["devices"] == nil {
		return nil, errors.New("unexpected configuration from Syncthing")
	}
	return raw, nil
}

// --- helpers for showing addresses and connections ---

// ParseAddresses reads the form's address field: "dynamic" (or empty) lets
// Syncthing find the device; otherwise a list of addresses, separated by
// commas or spaces. A bare host:port gets tcp:// in front, as Syncthing
// expects URLs.
func ParseAddresses(s string) ([]string, error) {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' || r == ';' })
	if len(f) == 0 {
		return []string{"dynamic"}, nil
	}
	out := make([]string, 0, len(f))
	for _, a := range f {
		if strings.EqualFold(a, "dynamic") {
			out = append(out, "dynamic")
			continue
		}
		if !strings.Contains(a, "://") {
			a = "tcp://" + a
		}
		u, err := url.Parse(a)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("%q is not an address; use e.g. tcp://192.0.2.10:22000 or dynamic", a)
		}
		switch u.Scheme {
		case "tcp", "tcp4", "tcp6", "quic", "quic4", "quic6", "relay":
		default:
			return nil, fmt.Errorf("%q: unknown kind %q (tcp, quic or relay)", a, u.Scheme)
		}
		out = append(out, a)
	}
	return out, nil
}

func AddressesText(a []string) string {
	if len(a) == 0 {
		return "dynamic"
	}
	return strings.Join(a, ", ")
}

// ConnKind says how a device is connected, from Syncthing's connection type
// ("tcp-lan", "quic-wan", "relay-wan"...).
func ConnKind(t string) string {
	proto, where, _ := strings.Cut(t, "-")
	switch {
	case proto == "relay":
		return "Relay (through a relay server, slower)"
	case where == "lan":
		return "LAN (" + strings.ToUpper(proto) + ")"
	case where == "wan":
		return "Internet (" + strings.ToUpper(proto) + ")"
	case t == "":
		return ""
	}
	return t
}

// HostOf drops the scheme from an address for display.
func HostOf(a string) string {
	if _, rest, ok := strings.Cut(a, "://"); ok {
		return rest
	}
	return a
}
