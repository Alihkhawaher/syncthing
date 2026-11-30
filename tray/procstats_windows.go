package main

import (
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProcStats is what the window footer shows about the Syncthing process:
// proof that it is idle and at low priority.
type ProcStats struct {
	PID        int
	CPUPercent float64 // of the whole PC
	MemMB      float64
	IOPriority int // 0 very low, 1 low, 2 normal, -1 unknown
	Class      string
}

type procSampler struct {
	pid      int
	lastCPU  time.Duration
	lastWall time.Time
}

func filetimeDur(ft windows.Filetime) time.Duration {
	return time.Duration((int64(ft.HighDateTime)<<32 | int64(ft.LowDateTime)) * 100)
}

// workerPID returns the syncthing.exe child of pid if there is one. The
// process the tray starts can be a small parent whose child does the work
// (and sets low priority on itself); the engine card must show the worker.
func workerPID(pid int) int {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return pid
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		if int(pe.ParentProcessID) == pid && windows.UTF16ToString(pe.ExeFile[:]) == "syncthing.exe" {
			return int(pe.ProcessID)
		}
	}
	return pid
}

// findSyncthingPID returns the busiest syncthing process (the worker, not
// its small monitor) when the tray did not start one itself.
func findSyncthingPID() int {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	best, bestMem := 0, uint64(0)
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		name := windows.UTF16ToString(pe.ExeFile[:])
		if name != "syncthing.exe" && name != "syncthing-fork.exe" {
			continue
		}
		if m := procMem(int(pe.ProcessID)); m >= bestMem {
			best, bestMem = int(pe.ProcessID), m
		}
	}
	return best
}

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

var procGetProcessMemoryInfo = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

func procMem(pid int) uint64 {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var pmc processMemoryCounters
	pmc.CB = uint32(unsafe.Sizeof(pmc))
	if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.CB)); r == 0 {
		return 0
	}
	return uint64(pmc.WorkingSetSize)
}

var classNames = map[uint32]string{
	windows.IDLE_PRIORITY_CLASS:         "idle",
	windows.BELOW_NORMAL_PRIORITY_CLASS: "below normal",
	windows.NORMAL_PRIORITY_CLASS:       "normal",
	windows.ABOVE_NORMAL_PRIORITY_CLASS: "above normal",
	windows.HIGH_PRIORITY_CLASS:         "high",
}

func (ps *procSampler) sample(pid int) (ProcStats, bool) {
	if pid == 0 {
		return ProcStats{}, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// Some fields need PROCESS_QUERY_INFORMATION; try limited first.
		return ProcStats{}, false
	}
	defer windows.CloseHandle(h)
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return ProcStats{}, false
	}
	cpu := filetimeDur(k) + filetimeDur(u)
	now := time.Now()
	st := ProcStats{PID: pid, IOPriority: -1}
	if ps.pid == pid && !ps.lastWall.IsZero() {
		wall := now.Sub(ps.lastWall)
		if wall > 0 {
			st.CPUPercent = float64(cpu-ps.lastCPU) / float64(wall) / float64(numCPU()) * 100
		}
	}
	ps.pid, ps.lastCPU, ps.lastWall = pid, cpu, now
	st.MemMB = float64(procMem(pid)) / (1 << 20)
	if cls, err := windows.GetPriorityClass(h); err == nil {
		st.Class = classNames[cls]
	}
	if hq, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION, false, uint32(pid)); err == nil {
		var prio, n uint32
		if windows.NtQueryInformationProcess(hq, 33, unsafe.Pointer(&prio), 4, &n) == nil {
			st.IOPriority = int(prio)
		}
		windows.CloseHandle(hq)
	}
	return st, true
}

func numCPU() int { return runtime.NumCPU() }
