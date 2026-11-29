//go:build ignore

// FR-B2-4② live-fire (restricted): sandbox has no /dev/fuse, so the live
// mount path is marked restricted by design. This script live-fires the
// config plane (add/list/status/remove against the real filesystem) and
// verifies the restricted-mount guard refuses with a clear error.
//   go run scripts/live-fire/s3mount_live_fire.go
package main

import (
	"fmt"
	"os"

	"taoops/agent/internal/modules/s3mount"
)

func main() {
	fail := func(format string, args ...any) {
		fmt.Printf("LIVE-FIRE-FAIL: "+format+"\n", args...)
		os.Exit(1)
	}
	dataDir, err := os.MkdirTemp("", "s3mount-live-*")
	if err != nil {
		fail("tempdir: %v", err)
	}
	defer os.RemoveAll(dataDir)

	m := s3mount.NewManager(dataDir)

	// Config plane against the real filesystem.
	mt, err := m.Add("media", "/mnt/taoops-live", "taoops-live-bucket", 1, "goofys")
	if err != nil {
		fail("add: %v", err)
	}
	list, err := m.List()
	if err != nil || len(list) != 1 || list[0].Name != "media" {
		fail("list: %v %+v", err, list)
	}
	st, err := m.Status(mt.ID)
	if err != nil || st["fuse_available"] != false || st["rw_probe"] != "restricted" {
		fail("status: %v %+v", err, st)
	}
	fmt.Printf("LIVE-FIRE config-plane ok: id=%d status=%v\n", mt.ID, st)

	// Restricted guard: mount must refuse clearly without /dev/fuse.
	if err := m.MountOp(mt.ID, "AKIA-LIVE", "SECRET-LIVE"); err == nil {
		fail("mount without /dev/fuse must fail")
	} else {
		fmt.Printf("LIVE-FIRE restricted guard: %v\n", err)
	}

	// Injection guards on the real manager.
	if _, err := m.Add("evil", "/mnt/x;rm -rf /", "b", 1, ""); err == nil {
		fail("injected mount point must be refused")
	}
	if _, err := m.Add("evil2", "/mnt/../../etc", "b", 1, ""); err == nil {
		fail("traversal mount point must be refused")
	}
	fmt.Println("LIVE-FIRE injection guards: injection/traversal refused")

	// Cleanup plane.
	if err := m.Remove(mt.ID); err != nil {
		fail("remove: %v", err)
	}
	if list, _ := m.List(); len(list) != 0 {
		fail("list after remove not empty")
	}
	fmt.Println("LIVE-FIRE-OK config plane + restricted guard + injection guards all passed (mount live path restricted: no /dev/fuse)")
}
