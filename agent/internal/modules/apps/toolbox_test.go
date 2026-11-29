package apps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taoops/agent/internal/modules/registry"
)

func newTestTB(files map[string]string, cmds map[string]string, links map[string]string) *ToolboxManager {
	tb := &ToolboxManager{
		Run: func(bin string, args []string, stdin string) (string, string, error) {
			key := bin
			if out, ok := cmds[key]; ok {
				return out, "", nil
			}
			return "", "", &fakeExecError{bin}
		},
		ReadFile:     fakeFS(files),
		TimezoneDir:  "/etc/zoneinfo-fake",
		TimezoneFile: "/etc/timezone-fake",
		ResolvConf:   "/etc/resolv-fake.conf",
	}
	return tb
}

type fakeExecError struct{ bin string }

func (e *fakeExecError) Error() string { return "exec: " + e.bin }

func TestSwapStatusParsing(t *testing.T) {
	tb := newTestTB(nil, map[string]string{
		"swapon": "/dev/sda2 4G 1.5G\n/swapfile 512M 0K\n",
	}, nil)
	st, err := tb.SwapStatus()
	if err != nil {
		t.Fatalf("swap status: %v", err)
	}
	if len(st.Devices) != 2 || st.Devices[0] != "/dev/sda2" {
		t.Fatalf("devices wrong: %+v", st)
	}
	if st.TotalKB != 4*1024*1024+512*1024 || st.UsedKB != 1536*1024 {
		t.Fatalf("sizes wrong: total=%d used=%d", st.TotalKB, st.UsedKB)
	}
}

func TestSwapStatusEmpty(t *testing.T) {
	tb := newTestTB(nil, nil, nil) // swapon unavailable → exec error path
	st, err := tb.SwapStatus()
	if err != nil {
		t.Fatalf("empty swap should not error: %v", err)
	}
	if len(st.Devices) != 0 {
		t.Fatalf("want empty devices, got %+v", st)
	}
}

func TestSwapToggleGuards(t *testing.T) {
	var calls []string
	tb := newTestTB(nil, nil, nil)
	tb.Run = func(bin string, args []string, stdin string) (string, string, error) {
		calls = append(calls, bin+" "+strings.Join(args, " "))
		return "", "", nil
	}
	if err := tb.SwapToggle(true, ""); err == nil {
		t.Fatal("empty device refused")
	}
	if err := tb.SwapToggle(true, "dev/sda"); err == nil {
		t.Fatal("relative path refused")
	}
	if err := tb.SwapToggle(true, "/dev/../etc"); err == nil {
		t.Fatal("traversal refused")
	}
	if err := tb.SwapToggle(false, "/swapfile"); err != nil {
		t.Fatalf("swapoff ok: %v", err)
	}
	if err := tb.SwapToggle(true, "/dev/sda3"); err != nil {
		t.Fatalf("swapon ok: %v", err)
	}
	if len(calls) != 2 || calls[0] != "swapoff /swapfile" || calls[1] != "swapon /dev/sda3" {
		t.Fatalf("calls wrong: %v", calls)
	}
}

func TestDNSGetSet(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "resolv.conf")
	os.WriteFile(conf, []byte("nameserver 1.1.1.1\nnameserver 8.8.8.8\nsearch lan\n"), 0644)
	tb := newTestTB(nil, nil, nil)
	tb.ReadFile = os.ReadFile
	tb.ResolvConf = conf
	servers, err := tb.DNSGet()
	if err != nil || len(servers) != 2 || servers[1] != "8.8.8.8" {
		t.Fatalf("dns get: %v %+v", err, servers)
	}
	if err := tb.DNSSet([]string{"9.9.9.9"}); err != nil {
		t.Fatalf("dns set: %v", err)
	}
	got, _ := tb.DNSGet()
	if len(got) != 1 || got[0] != "9.9.9.9" {
		t.Fatalf("after set: %+v", got)
	}
	// guards
	if err := tb.DNSSet(nil); err == nil {
		t.Fatal("empty list refused")
	}
	if err := tb.DNSSet([]string{"not-an-ip"}); err == nil {
		t.Fatal("invalid ip refused")
	}
	if err := tb.DNSSet([]string{"1.1.1.1", "2.2.2.2", "3.3.3.3", "4.4.4.4"}); err == nil {
		t.Fatal(">3 refused")
	}
	// atomic: no temp files left
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".taoops-toolbox-") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func TestTimezoneGetSetList(t *testing.T) {
	dir := t.TempDir()
	zdir := filepath.Join(dir, "zoneinfo")
	os.MkdirAll(filepath.Join(zdir, "Asia"), 0755)
	os.WriteFile(filepath.Join(zdir, "Asia", "Shanghai"), []byte("tz"), 0644)
	os.WriteFile(filepath.Join(zdir, "UTC"), []byte("tz"), 0644)
	tzFile := filepath.Join(dir, "timezone")
	localtime := filepath.Join(dir, "localtime")

	tb := newTestTB(nil, nil, nil)
	tb.TimezoneDir, tb.TimezoneFile, tb.LocaltimePath = zdir, tzFile, localtime

	// set valid zone
	if err := tb.TimezoneSet("Asia/Shanghai"); err != nil {
		t.Fatalf("tz set: %v", err)
	}
	if got, _ := tb.TimezoneGet(); got != "Asia/Shanghai" {
		t.Fatalf("tz get: %q", got)
	}
	// localtime symlink points into zoneinfo
	dest, _ := os.Readlink(localtime)
	if !strings.HasSuffix(dest, "Asia/Shanghai") {
		t.Fatalf("localtime link: %q", dest)
	}
	// guards
	if err := tb.TimezoneSet("Asia/../../etc"); err == nil {
		t.Fatal("traversal refused")
	}
	if err := tb.TimezoneSet("Nowhere/Nothing"); err == nil {
		t.Fatal("unknown zone refused")
	}
	if err := tb.TimezoneSet(""); err == nil {
		t.Fatal("empty refused")
	}
	// list
	zones, err := tb.TimezoneList()
	if err != nil {
		t.Fatalf("tz list: %v", err)
	}
	found := false
	for _, z := range zones {
		if z == "Asia/Shanghai" {
			found = true
		}
	}
	if !found {
		t.Fatalf("zones missing Shanghai: %v", zones)
	}
}

func TestTimezoneGetFromLocaltimeFallback(t *testing.T) {
	dir := t.TempDir()
	zdir := filepath.Join(dir, "zoneinfo")
	os.MkdirAll(zdir, 0755)
	localtime := filepath.Join(dir, "localtime")
	os.Symlink(filepath.Join(zdir, "Europe/Berlin"), localtime)
	tb := newTestTB(nil, nil, nil)
	tb.TimezoneDir, tb.TimezoneFile, tb.LocaltimePath = zdir, filepath.Join(dir, "missing-tz"), localtime
	tz, err := tb.TimezoneGet()
	if err != nil || tz != "Europe/Berlin" {
		t.Fatalf("fallback tz: %q %v", tz, err)
	}
}

func TestTimezoneGetUnresolvable(t *testing.T) {
	tb := newTestTB(nil, nil, nil)
	tb.TimezoneFile = "/nonexistent/tz"
	tb.LocaltimePath = "/nonexistent/localtime"
	if _, err := tb.TimezoneGet(); err == nil {
		t.Fatal("unresolvable tz must error")
	}
}

func TestIPList(t *testing.T) {
	tb := newTestTB(nil, map[string]string{
		"ip": "1: lo    inet 127.0.0.1/8 scope host lo\n1: lo    inet6 ::1/128 scope host\n2: eth0    inet 10.0.0.7/24 brd 10.0.0.255\n",
	}, nil)
	rows, err := tb.IPList()
	if err != nil {
		t.Fatalf("ip list: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("want 3 rows, got %+v", rows)
	}
	if rows[0].Iface != "lo" || rows[0].Addr != "127.0.0.1/8" || rows[2].Kind != "inet" {
		t.Fatalf("rows wrong: %+v", rows)
	}
}

func TestIPListFailure(t *testing.T) {
	tb := newTestTB(nil, nil, nil)
	if _, err := tb.IPList(); err == nil {
		t.Fatal("missing ip binary must error")
	}
}

func TestToolboxHandlerMatrix(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "resolv.conf")
	os.WriteFile(conf, []byte("nameserver 1.1.1.1\n"), 0644)
	zdir := filepath.Join(dir, "zoneinfo")
	os.MkdirAll(zdir, 0755)
	localtime := filepath.Join(dir, "localtime")
	os.Symlink(filepath.Join(zdir, "UTC"), localtime)
	tb := newTestTB(nil, map[string]string{"ip": "1: lo inet 127.0.0.1/8\n", "swapon": "", "swapoff": ""}, nil)
	tb.ReadFile = os.ReadFile
	tb.ResolvConf = conf
	tb.TimezoneDir, tb.TimezoneFile, tb.LocaltimePath = zdir, filepath.Join(dir, "tz"), localtime
	// TimezoneFile doesn't exist, so TimezoneGet falls through to a real
	// readlink on LocaltimePath — the symlink points into zdir which lacks
	// "zoneinfo/" in its path, so resolution fails. Write a real tz file so
	// tz_get resolves deterministically.
	os.WriteFile(filepath.Join(dir, "tz"), []byte("Asia/Shanghai\n"), 0644)
	h := ToolboxHandler(tb)

	for _, op := range []string{"swap_status", "dns_get", "tz_get", "tz_list", "ip_list"} {
		res, err := h(map[string]any{"op": op})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("op %s failed: %v %v", op, res, err)
		}
	}
	// dns_set through handler (comma-separated string convention)
	res, err := h(map[string]any{"op": "dns_set", "servers": "1.0.0.1,8.8.4.4"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("dns_set: %v %v", res, err)
	}
	// swap_toggle through handler (fake runner accepts swapon/swapoff)
	res, err = h(map[string]any{"op": "swap_toggle", "on": true, "device": "/swapfile"})
	if err != nil {
		t.Fatalf("swap_toggle: %v", err)
	}
	// unknown op
	res, err = h(map[string]any{"op": "bogus"})
	if err == nil || res.ExitCode != 2 {
		t.Fatal("unknown op must exit 2")
	}
}

func TestRegisterToolbox(t *testing.T) {
	r := registry.New()
	if err := RegisterToolbox(r, NewToolboxManager()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, ok := r.Get("apps.toolbox"); !ok {
		t.Fatal("apps.toolbox not registered")
	}
}
