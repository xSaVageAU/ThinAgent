package procreg

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestMain doubles as a long-lived child process when PROCREG_HELPER is set.
func TestMain(m *testing.M) {
	if os.Getenv("PROCREG_HELPER") == "1" {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func spawnHelper(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
	cmd.Env = append(os.Environ(), "PROCREG_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd
}

func readRegistry(t *testing.T, path string) file {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func writeRegistry(t *testing.T, path string, f file) {
	t.Helper()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustQuery(t *testing.T, pid int) procInfo {
	t.Helper()
	info, err := query(pid)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := query(pid); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process %d is still running", pid)
}

func TestTrackAndUntrack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "processes.json")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := spawnHelper(t)
	if err := r.Track(cmd.Process.Pid, Entry{PluginID: "test.tracked", Exe: cmd.Path}); err != nil {
		t.Fatal(err)
	}

	f := readRegistry(t, path)
	if len(f.Processes) != 1 {
		t.Fatalf("tracked %d processes, want 1", len(f.Processes))
	}
	e := f.Processes[0]
	if e.PID != cmd.Process.Pid || e.PluginID != "test.tracked" || e.Created == 0 || e.OwnerPID != os.Getpid() {
		t.Fatalf("unexpected entry: %+v", e)
	}

	if err := r.Untrack(cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if f := readRegistry(t, path); len(f.Processes) != 0 {
		t.Fatalf("untracked process still recorded: %+v", f.Processes)
	}
}

func TestReapKillsOrphan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "processes.json")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := spawnHelper(t)
	info := mustQuery(t, cmd.Process.Pid)
	writeRegistry(t, path, file{Version: version, Processes: []Entry{{
		PID:          cmd.Process.Pid,
		PluginID:     "test.orphan",
		Exe:          info.exe,
		Created:      info.created,
		OwnerPID:     0x7ffffff0,
		OwnerCreated: 1,
	}}})

	killed, err := r.Reap()
	if err != nil {
		t.Fatal(err)
	}
	if len(killed) != 1 || killed[0] != cmd.Process.Pid {
		t.Fatalf("killed %v, want [%d]", killed, cmd.Process.Pid)
	}
	waitGone(t, cmd.Process.Pid)
	if f := readRegistry(t, path); len(f.Processes) != 0 {
		t.Fatalf("orphan entry survived: %+v", f.Processes)
	}
}

func TestReapKeepsLiveOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "processes.json")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := spawnHelper(t)
	info := mustQuery(t, cmd.Process.Pid)
	writeRegistry(t, path, file{Version: version, Processes: []Entry{{
		PID:          cmd.Process.Pid,
		PluginID:     "test.live",
		Exe:          info.exe,
		Created:      info.created,
		OwnerPID:     os.Getpid(),
		OwnerCreated: r.ownerCreated,
	}}})

	killed, err := r.Reap()
	if err != nil {
		t.Fatal(err)
	}
	if len(killed) != 0 {
		t.Fatalf("reaped a live instance's child: %v", killed)
	}
	if _, err := query(cmd.Process.Pid); err != nil {
		t.Fatal("child died while its owner is alive")
	}

	killed, err = r.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(killed) != 1 || killed[0] != cmd.Process.Pid {
		t.Fatalf("close killed %v, want [%d]", killed, cmd.Process.Pid)
	}
	waitGone(t, cmd.Process.Pid)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("registry file still exists after close: %v", err)
	}
}

func TestReapIgnoresRecycledPID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "processes.json")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := spawnHelper(t)
	info := mustQuery(t, cmd.Process.Pid)
	writeRegistry(t, path, file{Version: version, Processes: []Entry{{
		PID:          cmd.Process.Pid,
		PluginID:     "test.reused",
		Exe:          info.exe,
		Created:      info.created + 1,
		OwnerPID:     0x7ffffff0,
		OwnerCreated: 1,
	}}})

	killed, err := r.Reap()
	if err != nil {
		t.Fatal(err)
	}
	if len(killed) != 0 {
		t.Fatalf("killed a process whose creation time did not match: %v", killed)
	}
	if _, err := query(cmd.Process.Pid); err != nil {
		t.Fatal("process with a recycled PID was killed")
	}
}

func TestTrackChildChecksParent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "processes.json")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := spawnHelper(t)
	if err := r.TrackChild(os.Getpid(), cmd.Process.Pid, Entry{PluginID: "test.child", Label: "run_shell"}); err != nil {
		t.Fatal(err)
	}
	f := readRegistry(t, path)
	if len(f.Processes) != 1 || f.Processes[0].Label != "run_shell" {
		t.Fatalf("unexpected registry: %+v", f.Processes)
	}
	if err := r.Untrack(cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if err := r.TrackChild(0x7ffffff0, cmd.Process.Pid, Entry{PluginID: "test.child"}); err == nil {
		t.Fatal("tracked a process whose parent did not match")
	}
}
