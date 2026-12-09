// Package procreg tracks child processes spawned by the app so a later launch
// can stop the ones a crash left behind. State lives in one JSON file shared by
// every running instance; a lock file serialises updates across processes.
package procreg

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const version = 1

// Entry is one tracked child process. Created and OwnerCreated are Windows
// process creation times (FILETIME); comparing them with the live process
// avoids acting on a recycled PID.
type Entry struct {
	PID          int       `json:"pid"`
	PluginID     string    `json:"pluginId,omitempty"`
	Label        string    `json:"label,omitempty"`
	Exe          string    `json:"exe,omitempty"`
	Args         []string  `json:"args,omitempty"`
	Dir          string    `json:"dir,omitempty"`
	Created      uint64    `json:"created"`
	StartedAt    time.Time `json:"startedAt"`
	OwnerPID     int       `json:"ownerPid"`
	OwnerCreated uint64    `json:"ownerCreated"`
}

type file struct {
	Version   int     `json:"version"`
	Processes []Entry `json:"processes"`
}

// Registry is a process-tracking file. It is safe for concurrent use within
// one process and across processes sharing the same data directory.
type Registry struct {
	path         string
	lockPath     string
	ownerPID     int
	ownerCreated uint64
	mu           sync.Mutex
}

// Open prepares the registry at path, creating its directory when needed.
func Open(path string) (*Registry, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	r := &Registry{path: path, lockPath: path + ".lock", ownerPID: os.Getpid()}
	if info, err := query(r.ownerPID); err == nil {
		r.ownerCreated = info.created
	}
	return r, nil
}

// Track records pid as a child of this process. It is a no-op when the process
// has already exited. A tracking failure must not stop the child.
func (r *Registry) Track(pid int, e Entry) error {
	if pid <= 0 {
		return fmt.Errorf("invalid pid %d", pid)
	}
	info, err := query(pid)
	if err != nil {
		return nil
	}
	e.PID = pid
	e.Created = info.created
	if e.Exe == "" {
		e.Exe = info.exe
	}
	e.OwnerPID = r.ownerPID
	e.OwnerCreated = r.ownerCreated
	if e.StartedAt.IsZero() {
		e.StartedAt = time.Now()
	}
	_, err = r.update(func(f *file) {
		kept := f.Processes[:0]
		for _, old := range f.Processes {
			if old.PID != pid {
				kept = append(kept, old)
			}
		}
		f.Processes = append(kept, e)
	}, false)
	return err
}

// TrackChild records pid only when its parent is parentPID. Plugin backends
// use it for the processes they start, so a plugin cannot register an
// unrelated process for the app to kill later.
func (r *Registry) TrackChild(parent, pid int, e Entry) error {
	actual, err := parentPID(pid)
	if err != nil {
		return nil // already exited or not inspectable; nothing to track
	}
	if actual != parent {
		return fmt.Errorf("process %d is not a child of %d", pid, parent)
	}
	return r.Track(pid, e)
}

// Untrack forgets pid. It is safe to call for a process that was never tracked.
func (r *Registry) Untrack(pid int) error {
	_, err := r.update(func(f *file) {
		kept := f.Processes[:0]
		for _, e := range f.Processes {
			if e.PID != pid {
				kept = append(kept, e)
			}
		}
		f.Processes = kept
	}, false)
	return err
}

// Reap stops tracked processes whose owning app instance is gone, then drops
// their entries. Entries owned by another live instance are left untouched.
// Call it before starting new plugin backends.
func (r *Registry) Reap() ([]int, error) {
	var killed []int
	_, err := r.update(func(f *file) {
		kept := f.Processes[:0]
		for _, e := range f.Processes {
			if r.ownerAlive(e) {
				kept = append(kept, e)
				continue
			}
			switch kill(e) {
			case killKilled:
				killed = append(killed, e.PID)
			case killAlive:
				kept = append(kept, e) // retry next launch
			}
		}
		f.Processes = kept
	}, false)
	return killed, err
}

// Close stops the processes owned by this instance and drops their entries.
// Entries owned by another live instance are kept. Call it after the host has
// stopped its plugins, as a backstop for anything that survived.
func (r *Registry) Close() ([]int, error) {
	var killed []int
	_, err := r.update(func(f *file) {
		kept := f.Processes[:0]
		for _, e := range f.Processes {
			if !r.ownedByUs(e) {
				kept = append(kept, e)
				continue
			}
			switch kill(e) {
			case killKilled:
				killed = append(killed, e.PID)
			case killAlive:
				kept = append(kept, e) // retry next launch
			}
		}
		f.Processes = kept
	}, true)
	return killed, err
}

func (r *Registry) update(fn func(*file), removeIfEmpty bool) (*file, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	unlock, err := r.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	f := r.load()
	fn(f)
	if removeIfEmpty && len(f.Processes) == 0 {
		_ = os.Remove(r.path)
		return f, nil
	}
	if err := r.save(f); err != nil {
		return f, err
	}
	return f, nil
}

func (r *Registry) load() *file {
	f := &file{Version: version, Processes: []Entry{}}
	b, err := os.ReadFile(r.path)
	if err != nil {
		return f
	}
	var parsed file
	if err := json.Unmarshal(b, &parsed); err != nil {
		return f // corrupt registry: start clean rather than trust it
	}
	if parsed.Processes != nil {
		f.Processes = parsed.Processes
	}
	return f
}

func (r *Registry) save(f *file) error {
	f.Version = version
	if f.Processes == nil {
		f.Processes = []Entry{}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, r.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// lock takes an exclusive cross-process lock for one byte of the lock file.
// The handle is closed by unlock, which releases the lock even on crash.
func (r *Registry) lock() (func(), error) {
	f, err := os.OpenFile(r.lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	var ol windows.Overlapped
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = windows.UnlockFileEx(h, 0, 1, 0, &ol)
		_ = f.Close()
	}, nil
}

func (r *Registry) ownedByUs(e Entry) bool {
	if e.OwnerPID != r.ownerPID {
		return false
	}
	if r.ownerCreated == 0 || e.OwnerCreated == 0 {
		return true
	}
	return e.OwnerCreated == r.ownerCreated
}

func (r *Registry) ownerAlive(e Entry) bool {
	if r.ownedByUs(e) {
		return true // our own live entry; Close stops it
	}
	if e.OwnerPID <= 0 {
		return false
	}
	info, err := query(e.OwnerPID)
	if err != nil {
		// An inaccessible owner is probably alive (e.g. running elevated);
		// never kill its child on a guess.
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	if e.OwnerCreated != 0 && info.created != e.OwnerCreated {
		return false
	}
	return true
}

type procInfo struct {
	created uint64
	exe     string
}

func query(pid int) (procInfo, error) {
	if pid <= 0 {
		return procInfo{}, errors.New("invalid pid")
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return procInfo{}, err
	}
	defer windows.CloseHandle(h)

	event, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		return procInfo{}, err
	}
	if event == windows.WAIT_OBJECT_0 {
		return procInfo{}, errors.New("process exited")
	}
	if event != uint32(windows.WAIT_TIMEOUT) {
		return procInfo{}, fmt.Errorf("wait returned %d", event)
	}

	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return procInfo{}, err
	}
	info := procInfo{created: filetime(creation)}
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err == nil {
		info.exe = windows.UTF16ToString(buf[:size])
	}
	return info, nil
}

type killResult int

const (
	killGone   killResult = iota // the tracked process no longer exists
	killKilled                   // terminated now
	killAlive                    // still running and could not be terminated
)

func kill(e Entry) killResult {
	if e.PID <= 0 || e.PID == os.Getpid() || e.Created == 0 {
		return killGone
	}
	info, err := query(e.PID)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return killAlive
		}
		return killGone
	}
	if info.created != e.Created {
		return killGone // PID was recycled
	}
	if e.Exe != "" && info.exe != "" && !strings.EqualFold(filepath.Base(info.exe), filepath.Base(e.Exe)) {
		return killGone
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(e.PID))
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return killAlive
		}
		return killGone
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 1); err != nil {
		return killAlive
	}
	_, _ = windows.WaitForSingleObject(h, 2000)
	return killKilled
}

type processBasicInformation struct {
	ExitStatus                   uint32
	PebBaseAddress               uintptr
	AffinityMask                 uintptr
	BasePriority                 int32
	UniqueProcessID              uintptr
	InheritedFromUniqueProcessID uintptr
}

func parentPID(pid int) (int, error) {
	if pid <= 0 {
		return 0, errors.New("invalid pid")
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	var pbi processBasicInformation
	if err := windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&pbi), uint32(unsafe.Sizeof(pbi)), nil); err != nil {
		return 0, err
	}
	return int(pbi.InheritedFromUniqueProcessID), nil
}

func filetime(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}
