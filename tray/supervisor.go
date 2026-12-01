package main

import (
	"context"
	"errors"
	"github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Supervisor runs syncthing.exe hidden, restarts it if it crashes, and stops
// it cleanly. Syncthing writes and rotates its own log file; the tray never
// reads its output (SyncTrayzor parses every line, which costs CPU).
//
// Each started process belongs to one generation. Stop and Restart bump the
// generation and wait for that process's own done channel, so a requested
// stop is never mistaken for a crash and a restart can never leave two loops
// (and two syncthing.exe) running (review 2026-11-30, 4.1).
type Supervisor struct {
	mu       sync.Mutex
	settings Settings
	gen      int
	cur      *svProc // the process this supervisor started, if running
	onExit   func(unexpected bool, err error)
	client   func() *syncthing.Client
}

type svProc struct {
	cmd  *exec.Cmd
	done chan struct{} // closed when the process has exited
	err  error
}

const (
	createNoWindow = 0x08000000
	exitRestart    = 3 // Syncthing's "restart me" (we run it with --no-restart)
)

func newSupervisor(s Settings, client func() *syncthing.Client, onExit func(bool, error)) *Supervisor {
	return &Supervisor{settings: s, client: client, onExit: onExit}
}

// reachable reports whether a Syncthing answers, ours or not. Start-up and
// database migrations can keep the API silent for a while, so it retries.
func (sv *Supervisor) reachable(tries int) bool {
	for i := 0; i < tries; i++ {
		if c := sv.client(); c != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := c.Ping(ctx)
			cancel()
			if err == nil {
				return true
			}
		}
		if i < tries-1 {
			time.Sleep(2 * time.Second)
		}
	}
	return false
}

// PID is the process the tray started, or 0 when attached to another one.
func (sv *Supervisor) PID() int {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if sv.cur != nil && sv.cur.cmd.Process != nil {
		return sv.cur.cmd.Process.Pid
	}
	return 0
}

func (sv *Supervisor) getSettings() Settings {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	return sv.settings
}

// Start launches Syncthing unless one is already answering (then the tray
// only attaches to it), and keeps it running until Stop.
func (sv *Supervisor) Start() {
	if !sv.getSettings().StartSyncthing {
		return
	}
	if sv.reachable(3) {
		log.Println("supervisor: Syncthing already running; attaching")
		return
	}
	sv.mu.Lock()
	gen := sv.gen
	sv.mu.Unlock()
	go sv.loop(gen)
}

func (sv *Supervisor) loop(gen int) {
	backoff := []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, time.Minute}
	fails := 0
	for {
		started := time.Now()
		p, err := sv.startProc(gen)
		if err != nil {
			log.Println("supervisor: start:", err)
		} else {
			<-p.done
			err = p.err
		}
		sv.mu.Lock()
		if sv.cur == p {
			sv.cur = nil
		}
		current := sv.gen == gen
		sv.mu.Unlock()
		if !current {
			return // stopped or restarted on purpose
		}

		code := exitCode(err)
		switch {
		case p != nil && code == exitRestart:
			log.Println("supervisor: Syncthing asked to restart")
			continue
		case p != nil && err == nil && code == 0:
			// "Shut down" from Syncthing's web page: leave it stopped.
			log.Println("supervisor: Syncthing shut down on request; not restarting")
			if sv.onExit != nil {
				sv.onExit(false, nil)
			}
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
		sv.mu.Lock()
		current = sv.gen == gen
		sv.mu.Unlock()
		if !current || sv.reachable(1) { // stopped meanwhile, or someone else started one
			return
		}
	}
}

func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return 0
}

func (sv *Supervisor) startProc(gen int) (*svProc, error) {
	s := sv.getSettings()
	_ = os.MkdirAll(logsDir(), 0o755)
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

	sv.mu.Lock()
	if sv.gen != gen {
		sv.mu.Unlock()
		return nil, errors.New("stopped")
	}
	if err := cmd.Start(); err != nil {
		sv.mu.Unlock()
		return nil, err
	}
	p := &svProc{cmd: cmd, done: make(chan struct{})}
	sv.cur = p
	sv.mu.Unlock()
	log.Printf("supervisor: started %s (pid %d)", s.syncthingExe(), cmd.Process.Pid)
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// Stop asks the Syncthing this supervisor started to shut down and waits up
// to timeout before killing it. A Syncthing the tray only attached to is
// left running.
func (sv *Supervisor) Stop(timeout time.Duration) {
	sv.mu.Lock()
	sv.gen++
	p := sv.cur
	sv.mu.Unlock()
	if p == nil {
		return
	}
	if c := sv.client(); c != nil {
		ctx, cancel := context.WithTimeout(context.Background(), min(5*time.Second, timeout))
		_ = c.Shutdown(ctx)
		cancel()
	}
	select {
	case <-p.done:
	case <-time.After(timeout):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// Restart stops Syncthing and starts it with the given settings. When the
// tray is only attached, it asks that Syncthing to restart itself.
func (sv *Supervisor) Restart(s Settings) {
	sv.mu.Lock()
	attached := sv.cur == nil
	sv.mu.Unlock()
	if attached && sv.reachable(1) {
		if c := sv.client(); c != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = c.Post(ctx, "/rest/system/restart", nil, nil)
			cancel()
		}
		sv.mu.Lock()
		sv.settings = s
		sv.mu.Unlock()
		return
	}
	sv.Stop(30 * time.Second)
	sv.mu.Lock()
	sv.settings = s
	sv.mu.Unlock()
	sv.Start()
}
