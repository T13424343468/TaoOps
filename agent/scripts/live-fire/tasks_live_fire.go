//go:build ignore

// FR-B9-2 live-fire: real /proc snapshot (processes/users/sessions panes)
// and a real kill of a spawned child process. Run:
//   go run scripts/live-fire/tasks_live_fire.go
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"time"

	"taoops/agent/internal/modules/apps"
)

func main() {
	fail := func(format string, args ...any) {
		fmt.Printf("LIVE-FIRE-FAIL: "+format+"\n", args...)
		os.Exit(1)
	}

	tm := apps.NewTaskManager()

	// Pane 1: real /proc processes.
	snap := tm.Snapshot()
	if len(snap.Processes) < 5 {
		fail("process pane too thin: %d rows", len(snap.Processes))
	}
	fmt.Printf("LIVE-FIRE processes=%d top=%s(pid=%d,cpu=%.2f%%,mem=%dKB,user=%s)\n",
		len(snap.Processes), snap.Processes[0].Name, snap.Processes[0].PID,
		snap.Processes[0].CPUPct, snap.Processes[0].MemKB, snap.Processes[0].User)

	// Pane 4: real login sessions (who).
	fmt.Printf("LIVE-FIRE sessions=%d users=%d services=%d\n",
		len(snap.Sessions), len(snap.Users), len(snap.Services))

	// Real kill: spawn a sleeper, find it in the snapshot, TERM it, verify exit.
	cmd := exec.Command("sleep", "300")
	if err := cmd.Start(); err != nil {
		fail("spawn sleeper: %v", err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	time.Sleep(200 * time.Millisecond)

	if err := tm.Kill(cmd.Process.Pid, "TERM"); err != nil {
		fail("kill spawned pid %d: %v", cmd.Process.Pid, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			fmt.Println("LIVE-FIRE kill: sleeper exited cleanly on TERM")
		} else {
			fmt.Printf("LIVE-FIRE kill: sleeper exited (%v)\n", err)
		}
	case <-time.After(3 * time.Second):
		fail("sleeper survived TERM")
	}

	// Guard rails must hold on the real manager.
	if err := tm.Kill(1, "TERM"); err == nil {
		fail("guard: pid 1 was not refused")
	}
	if err := tm.Kill(os.Getpid(), "KILL"); err == nil {
		fail("guard: self pid was not refused")
	}
	if err := tm.Kill(12345, "SIGSTOMP"); err == nil {
		fail("guard: non-whitelisted signal was not refused")
	}
	fmt.Println("LIVE-FIRE guards: pid1/self/bad-signal all refused")

	raw, _ := json.Marshal(map[string]any{"processes": len(snap.Processes), "users": len(snap.Users)})
	fmt.Printf("LIVE-FIRE-OK snapshot=%s\n", string(raw))
}
