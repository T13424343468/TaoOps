//go:build ignore

// FR-B7-4 + FR-B9-6 live-fire: command library CRUD + persistence reload +
// one-click run through the real term exec pipeline; cron script library
// save/get/run/list/delete with a real executed script and run log.
// Run: go run scripts/live-fire/cmdlib_cronlib_live_fire.go
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"taoops/agent/internal/modules/cron"
	"taoops/agent/internal/modules/term"
)

func main() {
	fail := func(format string, args ...any) {
		fmt.Printf("LIVE-FIRE-FAIL: "+format+"\n", args...)
		os.Exit(1)
	}
	tmp, err := os.MkdirTemp("", "taoops-cmdlib-live-*")
	if err != nil {
		fail("tmp: %v", err)
	}
	defer os.RemoveAll(tmp)

	// ── FR-B7-4 command library: add → list → update → run → reload → remove ──
	lib := term.NewCmdLib(filepath.Join(tmp, "cmdlib", "snippets.json"))
	s1, err := lib.Add("disk-usage", "df -h /", "查看根分区用量", "disk,ops")
	if err != nil {
		fail("cmdlib add: %v", err)
	}
	if _, err := lib.Add("", "echo x", "", ""); err == nil {
		fail("cmdlib accepted empty name")
	}
	if _, err := lib.Add("ok-name", "", "", ""); err == nil {
		fail("cmdlib accepted empty command")
	}
	if err := lib.Update(s1.ID, "disk-usage-v2", "df -h / && free -m", "更新后的描述", "disk"); err != nil {
		fail("cmdlib update: %v", err)
	}
	items := lib.List()
	if len(items) != 1 || items[0].Name != "disk-usage-v2" || items[0].Command != "df -h / && free -m" {
		fail("cmdlib list after update: %+v", items)
	}
	// Persistence: a fresh CmdLib over the same path must see the update.
	reloaded := term.NewCmdLib(filepath.Join(tmp, "cmdlib", "snippets.json"))
	if err := reloaded.Load(); err != nil {
		fail("cmdlib reload: %v", err)
	}
	if got := reloaded.List(); len(got) != 1 || got[0].ID != s1.ID {
		fail("cmdlib persistence: %+v", got)
	}
	fmt.Println("LIVE-FIRE cmdlib add/update/persist PASS")

	// One-click run through the real term exec pipeline.
	tm := term.NewManager()
	session := tm.Create()
	defer func() { _ = tm.Close(session.ID) }()
	out, code, err := tm.Exec(session.ID, items[0].Command)
	if err != nil || code != 0 {
		fail("cmdlib run: code=%d err=%v out=%q", code, err, out)
	}
	if !strings.Contains(out, "Filesystem") || !strings.Contains(out, "/") {
		fail("cmdlib run output missing df header: %q", out)
	}
	fmt.Printf("LIVE-FIRE cmdlib one-click run PASS (exit=%d)\n", code)

	if err := lib.Remove(s1.ID); err != nil {
		fail("cmdlib remove: %v", err)
	}
	if got := lib.List(); len(got) != 0 {
		fail("cmdlib not empty after remove")
	}
	fmt.Println("LIVE-FIRE cmdlib remove PASS")

	// ── FR-B9-6 cron script library: save → get → run → list → delete ──
	cm := cron.NewManager(filepath.Join(tmp, "cron-logs"), filepath.Join(tmp, "cron-scripts"))
	script := "#!/usr/bin/env bash\necho taoops-script-lib-$((40+2))\n"
	if err := cm.ScriptSave("live-fire-hello.sh", script); err != nil {
		fail("script save: %v", err)
	}
	got, err := cm.ScriptGet("live-fire-hello.sh")
	if err != nil || got != script {
		fail("script get: err=%v content=%q", err, got)
	}
	runLog, err := cm.ScriptRun("live-fire-hello.sh")
	if err != nil {
		fail("script run: %v (%s)", err, runLog)
	}
	// ScriptRun returns the run-log path; the real output lives in the log.
	logData, err := os.ReadFile(runLog)
	if err != nil {
		fail("script run log read: %v", err)
	}
	if !strings.Contains(string(logData), "taoops-script-lib-42") {
		fail("script run log missing marker: %q", string(logData))
	}
	metas, err := cm.ScriptsList()
	if err != nil {
		fail("scripts list: %v", err)
	}
	found := false
	for _, meta := range metas {
		if b, _ := json.Marshal(meta); strings.Contains(string(b), "live-fire-hello") {
			found = true
		}
	}
	if !found {
		fail("script not in library list")
	}
	if err := cm.ScriptDelete("live-fire-hello.sh"); err != nil {
		fail("script delete: %v", err)
	}
	if _, err := cm.ScriptGet("live-fire-hello.sh"); err == nil {
		fail("script still readable after delete")
	}
	fmt.Println("LIVE-FIRE cron script lib save/get/run/list/delete PASS (real exec)")

	fmt.Println("==== cmdlib-cronlib live-fire: ALL PASS ====")
}
