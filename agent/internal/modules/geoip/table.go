package geoip

import (
	"net/netip"
)

// FR-B5-5: offline IP library. No cloud dependency, no online updates —
// a built-in table classifies special-purpose ranges (private/reserved),
// user rules (rules.json) carry region CIDRs, and lookups use
// longest-prefix match so the most specific rule wins.

// builtinEntry is one built-in classification: a CIDR plus its region and
// the action the GEO gate applies to it.
type builtinEntry struct {
	prefix netip.Prefix
	region string
	action string // "deny" or "allow"
}

// builtinTable classifies special-purpose ranges. Private and reserved
// space is never a legitimate GEO region, so it is pinned here and cannot
// be overridden by user rules (user rules only see public IPs).
var builtinTable = []builtinEntry{
	{mustPrefix("127.0.0.0/8"), "环回", "deny"},
	{mustPrefix("10.0.0.0/8"), "内网", "deny"},
	{mustPrefix("172.16.0.0/12"), "内网", "deny"},
	{mustPrefix("192.168.0.0/16"), "内网", "deny"},
	{mustPrefix("169.254.0.0/16"), "链路本地", "deny"},
	{mustPrefix("100.64.0.0/10"), "运营商NAT", "deny"},
	{mustPrefix("192.0.2.0/24"), "文档段", "deny"},
	{mustPrefix("198.51.100.0/24"), "文档段", "deny"},
	{mustPrefix("203.0.113.0/24"), "文档段", "deny"},
	{mustPrefix("198.18.0.0/15"), "基准测试", "deny"},
	{mustPrefix("224.0.0.0/4"), "组播", "deny"},
	{mustPrefix("240.0.0.0/4"), "保留", "deny"},
	{mustPrefix("0.0.0.0/8"), "未指定", "deny"},
	{mustPrefix("::1/128"), "环回", "deny"},
	{mustPrefix("fc00::/7"), "内网", "deny"},
	{mustPrefix("fe80::/10"), "链路本地", "deny"},
}

func mustPrefix(s string) netip.Prefix {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		panic("geoip: bad builtin prefix " + s)
	}
	return p.Masked()
}

// matchBuiltin returns the built-in classification for ip, if any.
func matchBuiltin(ip netip.Addr) (builtinEntry, bool) {
	for _, e := range builtinTable {
		if e.prefix.Contains(ip) {
			return e, true
		}
	}
	return builtinEntry{}, false
}
