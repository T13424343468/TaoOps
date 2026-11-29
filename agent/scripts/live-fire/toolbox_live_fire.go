//go:build ignore

// FR-B9-4 live-fire: real toolbox actions against the sandbox system —
// swap status, IP listing, timezone list/get/set (round-trip), DNS
// get/set (backup + restore). Run:
//   go run scripts/live-fire/toolbox_live_fire.go
package main

import (
	"fmt"
	"os"
	"os/exec"

	"taoops/agent/internal/modules/apps"
)

func main() {
	fail := func(format string, args ...any) {
		fmt.Printf("LIVE-FIRE-FAIL: "+format+"\n", args...)
		os.Exit(1)
	}
	tb := apps.NewToolboxManager()

	// Swap pane: real swapon query (empty is a valid state here).
	st, err := tb.SwapStatus()
	if err != nil {
		fail("swap status: %v", err)
	}
	fmt.Printf("LIVE-FIRE swap devices=%d totalKB=%d\n", len(st.Devices), st.TotalKB)

	// IP pane: real `ip -o addr`.
	rows, err := tb.IPList()
	if err != nil {
		fail("ip list: %v", err)
	}
	if len(rows) == 0 {
		fail("ip pane empty")
	}
	fmt.Printf("LIVE-FIRE ip rows=%d first=%s:%s\n", len(rows), rows[0].Iface, rows[0].Addr)

	// Timezone: real zoneinfo walk + round-trip set.
	zones, err := tb.TimezoneList()
	if err != nil || len(zones) < 10 {
		fail("tz list: %v (%d zones)", err, len(zones))
	}
	cur, err := tb.TimezoneGet()
	if err != nil {
		fail("tz get: %v", err)
	}
	fmt.Printf("LIVE-FIRE tz current=%s zones=%d\n", cur, len(zones))
	if err := tb.TimezoneSet(cur); err != nil {
		fail("tz set round-trip: %v", err)
	}
	again, _ := tb.TimezoneGet()
	if again != cur {
		fail("tz round-trip mismatch: %s -> %s", cur, again)
	}
	fmt.Println("LIVE-FIRE tz round-trip ok")

	// DNS: backup current resolv.conf, set a nameserver, verify, restore.
	raw, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		fail("read resolv.conf: %v", err)
	}
	backup := string(raw)
	defer os.WriteFile("/etc/resolv.conf", []byte(backup), 0644)
	before, _ := tb.DNSGet()
	if err := tb.DNSSet([]string{"9.9.9.9", "149.112.112.112"}); err != nil {
		fail("dns set: %v", err)
	}
	after, _ := tb.DNSGet()
	if len(after) != 2 || after[0] != "9.9.9.9" {
		fail("dns after set: %+v", after)
	}
	fmt.Printf("LIVE-FIRE dns before=%v after=%v (restored on exit)\n", before, after)

	// Guard: invalid nameserver refused on the real manager.
	if err := tb.DNSSet([]string{"not-an-ip"}); err == nil {
		fail("guard: invalid nameserver accepted")
	}
	if err := tb.SwapToggle(true, "/etc/../etc/passwd"); err == nil {
		fail("guard: traversal device accepted")
	}
	fmt.Println("LIVE-FIRE guards: bad-ip and traversal refused")

	_ = exec.Command // keep import if needed
	fmt.Println("LIVE-FIRE-OK toolbox")
}
