package main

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
	pending   []PendingDevice
	loaded    bool            // the first list was fetched
	announced map[string]bool // requests already notified (or there at start)
}

func (s *State) SetPendingDevices(list []PendingDevice) (fresh []PendingDevice) {
	s.mu.Lock()
	if s.dev.announced == nil {
		s.dev.announced = map[string]bool{}
	}
	for _, p := range list {
		if !s.dev.announced[p.DeviceID] {
			s.dev.announced[p.DeviceID] = true
			if s.dev.loaded {
				fresh = append(fresh, p)
			}
		}
	}
	s.dev.pending = list
	s.dev.loaded = true
	s.mu.Unlock()
	s.notify()
	return fresh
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
		fresh := a.st.SetPendingDevices(list)
		if len(fresh) == 0 || !a.Settings().NotifyDevices {
			continue
		}
		// Once per request, within the shared notification budget.
		p := fresh[0]
		title := pendingName(p) + " wants to connect"
		msg := "A device (ID " + shortID(p.DeviceID) + ") asks to connect to this PC. Open Syncthing Tray › Devices to accept or ignore it."
		if len(fresh) > 1 {
			title = "Devices want to connect"
			msg = "Several devices ask to connect to this PC. Open Syncthing Tray › Devices to accept or ignore them."
		}
		if a.notify("device request", title, msg) {
			a.ui.SetBalloonPage(pageDevices)
		}
	}
}

func pendingName(p PendingDevice) string {
	if p.Name != "" {
		return p.Name
	}
	return "Device " + shortID(p.DeviceID)
}
