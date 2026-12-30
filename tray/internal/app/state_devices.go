package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"log"
	"sync"
	"time"
)

// devicesState is the part of State about devices asking to connect
// (guarded by State.mu). The list is fetched when Syncthing says it changed
// (PendingDevicesChanged), after every configuration reload, and on connect.
type devicesState struct {
	pending   []syncthing.PendingDevice
	loaded    bool            // the first list was fetched
	announced map[string]bool // requests in the list already notified (or there at start)
}

// SetPendingDevices stores the list and returns the requests not notified
// yet. A request counts as notified only once MarkPendingAnnounced says so
// (a notification held back by the daily budget is tried again on the next
// change), and one that leaves the list (accepted, dismissed, ignored) is
// forgotten, so asking again later is news again.
func (s *State) SetPendingDevices(list []syncthing.PendingDevice) (fresh []syncthing.PendingDevice) {
	s.mu.Lock()
	if s.dev.announced == nil {
		s.dev.announced = map[string]bool{}
	}
	in := map[string]bool{}
	for _, p := range list {
		in[p.DeviceID] = true
		if s.dev.announced[p.DeviceID] {
			continue
		}
		if !s.dev.loaded {
			s.dev.announced[p.DeviceID] = true // there at start: not news
			continue
		}
		fresh = append(fresh, p)
	}
	for id := range s.dev.announced {
		if !in[id] {
			delete(s.dev.announced, id)
		}
	}
	s.dev.pending = list
	s.dev.loaded = true
	s.mu.Unlock()
	s.notify()
	return fresh
}

// MarkPendingAnnounced records requests as notified.
func (s *State) MarkPendingAnnounced(list []syncthing.PendingDevice) {
	s.mu.Lock()
	for _, p := range list {
		if s.dev.announced != nil {
			s.dev.announced[p.DeviceID] = true
		}
	}
	s.mu.Unlock()
}

var (
	pendingOnce sync.Once
	pendingKick = make(chan struct{}, 1)
)

// RequestPendingDevices asks for the list of devices asking to connect to be
// fetched again (coalesced: bursts of events make one request).
func (a *trayApp) RequestPendingDevices() {
	if a.demo {
		return
	}
	pendingOnce.Do(func() { go a.pendingRefresher() })
	select {
	case pendingKick <- struct{}{}:
	default:
	}
}

func (a *trayApp) pendingRefresher() {
	// A waiting device asks again about once a minute; a notification the
	// daily budget held back is retried at most hourly.
	tried := map[string]time.Time{}
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-pendingKick:
		}
		time.Sleep(500 * time.Millisecond)
		c := a.getClient()
		if c == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		list, err := c.PendingDevices(ctx)
		cancel()
		if err != nil {
			log.Println("pending devices:", err)
			continue
		}
		in := map[string]bool{}
		for _, p := range list {
			in[p.DeviceID] = true
		}
		for id := range tried {
			if !in[id] {
				delete(tried, id) // gone (accepted, dismissed): asking again is news at once
			}
		}
		var fresh []syncthing.PendingDevice
		for _, p := range a.st.SetPendingDevices(list) {
			if time.Since(tried[p.DeviceID]) > time.Hour {
				fresh = append(fresh, p)
			}
		}
		if len(fresh) == 0 || !a.Settings().NotifyDevices {
			continue
		}
		for _, p := range fresh {
			tried[p.DeviceID] = time.Now()
		}
		// Once per request, within the shared notification budget.
		p := fresh[0]
		title := pendingName(p) + " wants to connect"
		msg := "A device (ID " + syncthing.ShortID(p.DeviceID) + ") asks to connect to this PC. Open " + appName + " › Devices to accept or ignore it."
		if len(fresh) > 1 {
			title = "Devices want to connect"
			msg = "Several devices ask to connect to this PC. Open " + appName + " › Devices to accept or ignore them."
		}
		if a.notify("device request", title, msg) {
			a.st.MarkPendingAnnounced(fresh)
			a.ui.SetBalloonPage(pageDevices)
		}
	}
}

func pendingName(p syncthing.PendingDevice) string {
	if p.Name != "" {
		return p.Name
	}
	return "Device " + syncthing.ShortID(p.DeviceID)
}
