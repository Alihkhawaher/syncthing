package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Supervisor runs syncthing.exe hidden, restarts it if it dies, and stops
// it cleanly. Syncthing writes and rotates its own log file; the tray never
// reads its output (SyncTrayzor parses every line, which costs CPU).
type Supervisor struct {
	mut      sync.Mutex
	settings Settings
	cmd      *exec.Cmd
	stopping bool
	pid      int
	onExit   func(unexpected bool, err error) // called after an unexpected exit, before the restart
	client   func() *Client
}

const createNoWindow = 0x08000000

func newSupervisor(s Settings, client func() *Client, onExit func(bool, error)) *Supervisor {
	return &Supervisor{settings: s, client: client, onExit: onExit}
}

// Running reports whether a Syncthing we can talk to is up, ours or not.
func (sv *Supervisor) reachable() bool {
	c := sv.client()
	if c == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return c.Ping(ctx) == nil
}

// PID is the process the tray started, or 0 when attached to another one.
func (sv *Supervisor) PID() int {
	sv.mut.Lock()
	defer sv.mut.Unlock()
	return sv.pid
}

// Start launches Syncthing unless one is already answering, then keeps it
// running until Stop.
func (sv *Supervisor) Start() {
	if !sv.settings.StartSyncthing {
		return
	}
	if sv.reachable() {
		log.Println("supervisor: Syncthing already running; attaching")
		return
	}
	go sv.loop()
}

func (sv *Supervisor) loop() {
	backoff := []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, time.Minute}
	fails := 0
	for {
		started := time.Now()
		err := sv.runOnce()
		sv.mut.Lock()
		stopping := sv.stopping
		sv.pid = 0
		sv.mut.Unlock()
		if stopping {
			return
		}
		if sv.onExit != nil {
			sv.onExit(true, err)
		}
		if time.Since(started) > 5*time.Minute {
			fails = 0
		}
		wait := backoff[min(fails, len(backoff)-1)]
		fails++
		log.Printf("supervisor: Syncthing exited (%v); restarting in %v", err, wait)
		time.Sleep(wait)
		if sv.reachable() { // someone else started one meanwhile
			return
		}
	}
}

func (sv *Supervisor) runOnce() error {
	_ = os.MkdirAll(logsDir(), 0o755)
	s := sv.settings
	args := []string{
		"serve", "--no-browser", "--no-restart",
		"--log-file=" + filepath.Join(logsDir(), "syncthing.log"),
		"--log-max-size=10485760", "--log-max-old-files=3",
	}
	if s.SyncthingHome != "" {
		args = append(args, "--home="+s.SyncthingHome)
	}
	cmd := exec.Command(s.syncthingExe(), args...)
	cmd.Env = os.Environ()
	for k, v := range s.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Env = append(cmd.Env, "STNOUPGRADE=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if err := cmd.Start(); err != nil {
		return err
	}
	sv.mut.Lock()
	sv.cmd = cmd
	sv.pid = cmd.Process.Pid
	sv.mut.Unlock()
	log.Printf("supervisor: started %s (pid %d)", s.syncthingExe(), cmd.Process.Pid)
	return cmd.Wait()
}

// Stop asks Syncthing to shut down and waits up to 30 s before killing it.
// When attached to a Syncthing the tray did not start, it is left running.
func (sv *Supervisor) Stop() {
	sv.mut.Lock()
	sv.stopping = true
	cmd := sv.cmd
	sv.mut.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	if c := sv.client(); c != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = c.Shutdown(ctx)
		cancel()
	}
	done := make(chan struct{})
	go func() { _, _ = cmd.Process.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
	}
}

// Restart restarts Syncthing (ours: stop and start with current settings;
// attached: ask it to restart itself is not possible with --no-restart, so
// it is shut down and started by us).
func (sv *Supervisor) Restart(s Settings) {
	sv.Stop()
	sv.mut.Lock()
	sv.settings = s
	sv.stopping = false
	sv.cmd = nil
	sv.mut.Unlock()
	if !sv.reachable() {
		go sv.loop()
	}
}
