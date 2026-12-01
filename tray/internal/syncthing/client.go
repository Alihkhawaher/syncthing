package syncthing

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Client talks to Syncthing's REST API. The API key and address come from
// Syncthing's own config.xml, so there is nothing to configure.
type Client struct {
	base   string
	apiKey string
	http   *http.Client // short requests
	long   *http.Client // event long-polls
}

// NewClientAt is a client for the Syncthing at baseURL (e.g. a test server),
// using hc for every request.
func NewClientAt(baseURL, apiKey string, hc *http.Client) *Client {
	return &Client{base: baseURL, apiKey: apiKey, http: hc, long: hc}
}

// BaseURL is the address of the Syncthing this client talks to.
func (c *Client) BaseURL() string { return c.base }

type stConfigXML struct {
	GUI struct {
		TLS     bool   `xml:"tls,attr"`
		Address string `xml:"address"`
		APIKey  string `xml:"apikey"`
	} `xml:"gui"`
}

func NewClient(home string) (*Client, error) {
	bs, err := os.ReadFile(filepath.Join(home, "config.xml"))
	if err != nil {
		return nil, err
	}
	var cfg stConfigXML
	if err := xml.Unmarshal(bs, &cfg); err != nil {
		return nil, err
	}
	if cfg.GUI.APIKey == "" {
		return nil, errors.New("no API key in Syncthing's config.xml")
	}
	addr := cfg.GUI.Address
	if addr == "" {
		addr = "127.0.0.1:8384"
	}
	addr = strings.Replace(addr, "0.0.0.0", "127.0.0.1", 1)
	scheme := "http"
	if cfg.GUI.TLS {
		scheme = "https"
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} // Syncthing's own self-signed cert on localhost
	return &Client{
		base:   scheme + "://" + addr,
		apiKey: cfg.GUI.APIKey,
		http:   &http.Client{Transport: tr, Timeout: 30 * time.Second},
		long:   &http.Client{Transport: tr, Timeout: 90 * time.Second},
	}, nil
}

func (c *Client) do(ctx context.Context, hc *http.Client, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		bs, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(bs)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.apiKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(msg)))
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if b, ok := out.(*[]byte); ok {
		*b, err = io.ReadAll(resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.do(ctx, c.http, http.MethodGet, path, nil, out)
}

func (c *Client) Post(ctx context.Context, path string, body, out any) error {
	return c.do(ctx, c.http, http.MethodPost, path, body, out)
}

// --- API types (only the fields the tray uses) ---

type SystemStatus struct {
	MyID      string    `json:"myID"`
	StartTime time.Time `json:"startTime"`
}

type SystemVersion struct {
	Version string `json:"version"`
}

type FolderConfig struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Path    string `json:"path"`
	Paused  bool   `json:"paused"`
	Type    string `json:"type"`
	Devices []struct {
		DeviceID string `json:"deviceID"`
	} `json:"devices"`
}

type DeviceConfig struct {
	DeviceID string `json:"deviceID"`
	Name     string `json:"name"`
	Paused   bool   `json:"paused"`
}

type Config struct {
	Folders []FolderConfig `json:"folders"`
	Devices []DeviceConfig `json:"devices"`
}

type FolderStatus struct {
	State        string    `json:"state"`
	StateChanged time.Time `json:"stateChanged"`
	Error        string    `json:"error"`
	Errors       int       `json:"errors"`
	PullErrors   int       `json:"pullErrors"`
	LocalFiles   int64     `json:"localFiles"`
	LocalBytes   int64     `json:"localBytes"`
	GlobalFiles  int64     `json:"globalFiles"`
	GlobalBytes  int64     `json:"globalBytes"`
	NeedFiles    int64     `json:"needFiles"`
	NeedBytes    int64     `json:"needBytes"`
	NeedDeletes  int64     `json:"needDeletes"`
	InSyncBytes  int64     `json:"inSyncBytes"`
}

type Connections struct {
	Connections map[string]struct {
		Connected     bool   `json:"connected"`
		Paused        bool   `json:"paused"`
		Address       string `json:"address"`
		Type          string `json:"type"`
		InBytesTotal  int64  `json:"inBytesTotal"`
		OutBytesTotal int64  `json:"outBytesTotal"`
		At            string `json:"at"`
		ClientVersion string `json:"clientVersion"`
		IsLocal       bool   `json:"isLocal"`
	} `json:"connections"`
}

type Completion struct {
	Completion float64 `json:"completion"`
	NeedBytes  int64   `json:"needBytes"`
	NeedItems  int64   `json:"needItems"`
}

type Conflict struct {
	Folder             string    `json:"folder"`
	FolderLabel        string    `json:"folderLabel"`
	Conflict           string    `json:"conflict"`
	Original           string    `json:"original"`
	Time               time.Time `json:"time"`
	Device             string    `json:"device"`
	DeviceName         string    `json:"deviceName"`
	Size               int64     `json:"size"`
	Modified           time.Time `json:"modified"`
	OriginalExists     bool      `json:"originalExists"`
	OriginalSize       int64     `json:"originalSize"`
	OriginalModified   time.Time `json:"originalModified"`
	OriginalModifiedBy string    `json:"originalModifiedBy"`
}

// ResolveItem carries what the user was shown, so Syncthing refuses to act
// if either file changed since.
type ResolveItem struct {
	Conflict         string     `json:"conflict"`
	Action           string     `json:"action"`
	OriginalSize     *int64     `json:"originalSize,omitempty"`
	OriginalModified *time.Time `json:"originalModified,omitempty"`
	ConflictSize     *int64     `json:"conflictSize,omitempty"`
}

func ResolveItemFor(c Conflict, action string) ResolveItem {
	it := ResolveItem{Conflict: c.Conflict, Action: action}
	cs := c.Size
	it.ConflictSize = &cs
	if c.OriginalExists {
		os, om := c.OriginalSize, c.OriginalModified
		it.OriginalSize, it.OriginalModified = &os, &om
	}
	return it
}

type ResolveResult struct {
	Conflict string `json:"conflict"`
	Action   string `json:"action"`
	OK       bool   `json:"ok"`
	Error    string `json:"error"`
	Result   string `json:"result"`
}

type Event struct {
	ID   int64           `json:"id"`
	Type string          `json:"type"`
	Time time.Time       `json:"time"`
	Data json.RawMessage `json:"data"`
}

// --- calls ---

func (c *Client) Ping(ctx context.Context) error {
	return c.Get(ctx, "/rest/system/ping", nil)
}

func (c *Client) Status(ctx context.Context) (s SystemStatus, err error) {
	err = c.Get(ctx, "/rest/system/status", &s)
	return
}

func (c *Client) Version(ctx context.Context) (v SystemVersion, err error) {
	err = c.Get(ctx, "/rest/system/version", &v)
	return
}

func (c *Client) Config(ctx context.Context) (cfg Config, err error) {
	err = c.Get(ctx, "/rest/config", &cfg)
	return
}

func (c *Client) FolderStatus(ctx context.Context, folder string) (s FolderStatus, err error) {
	err = c.Get(ctx, "/rest/db/status?folder="+url.QueryEscape(folder), &s)
	return
}

func (c *Client) Connections(ctx context.Context) (s Connections, err error) {
	err = c.Get(ctx, "/rest/system/connections", &s)
	return
}

func (c *Client) Completion(ctx context.Context, device string) (s Completion, err error) {
	err = c.Get(ctx, "/rest/db/completion?device="+url.QueryEscape(device), &s)
	return
}

func (c *Client) Conflicts(ctx context.Context) (cs []Conflict, err error) {
	err = c.Get(ctx, "/rest/db/conflicts", &cs)
	return
}

func (c *Client) ConflictContent(ctx context.Context, folder, file string) ([]byte, error) {
	var b []byte
	err := c.Get(ctx, "/rest/db/conflicts/content?folder="+url.QueryEscape(folder)+"&file="+url.QueryEscape(file), &b)
	return b, err
}

func (c *Client) Resolve(ctx context.Context, folder string, items []ResolveItem) (rs []ResolveResult, err error) {
	err = c.Post(ctx, "/rest/db/conflicts/resolve", map[string]any{"folder": folder, "items": items}, &rs)
	return
}

func (c *Client) Rescan(ctx context.Context, folder string) error {
	q := ""
	if folder != "" {
		q = "?folder=" + url.QueryEscape(folder)
	}
	return c.Post(ctx, "/rest/db/scan"+q, nil, nil)
}

func (c *Client) PauseAll(ctx context.Context) error {
	return c.Post(ctx, "/rest/system/pause", nil, nil)
}
func (c *Client) ResumeAll(ctx context.Context) error {
	return c.Post(ctx, "/rest/system/resume", nil, nil)
}
func (c *Client) Shutdown(ctx context.Context) error {
	return c.Post(ctx, "/rest/system/shutdown", nil, nil)
}

// SetFolderPaused pauses or resumes one folder.
func (c *Client) SetFolderPaused(ctx context.Context, folder string, paused bool) error {
	return c.do(ctx, c.http, http.MethodPatch, "/rest/config/folders/"+url.PathEscape(folder), map[string]any{"paused": paused}, nil)
}

var trayEvents = strings.Join([]string{
	"StartupComplete", "ConfigSaved",
	"StateChanged", "FolderSummary", "FolderCompletion", "FolderErrors", "FolderPaused", "FolderResumed",
	"DeviceConnected", "DeviceDisconnected", "DevicePaused", "DeviceResumed",
	"ItemFinished", "LocalChangeDetected", "RemoteChangeDetected",
}, ",")

// Events long-polls for the event types the tray needs: one blocked request,
// no polling timer.
func (c *Client) Events(ctx context.Context, since int64) ([]Event, error) {
	var evs []Event
	err := c.do(ctx, c.long, http.MethodGet, fmt.Sprintf("/rest/events?since=%d&timeout=60&events=%s", since, trayEvents), nil, &evs)
	return evs, err
}

func (c *Client) WebURL() string { return c.base + "/" }
