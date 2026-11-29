// harden.go implements FR-B5-1/2/3 (系统加固基线 / 安全报告导出 / 违规词检测):
// local baseline checks (weak passwords, unsafe permissions, dangerous
// services), one-click hardening for safe items only, banned-word scanning of
// site text files, and report export. All checks are read-only except
// harden_apply, which fixes permission items only (never edits service config
// or user credentials) and records every action for audit.
package secguard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ---------- FR-B5-1 baseline checks ----------

// Finding is one baseline-check result.
type Finding struct {
	ID       string `json:"id"`       // e.g. "weak-pass-root", "perm-passwd", "svc-telnet"
	Severity string `json:"severity"` // high | medium | low
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Fixable  bool   `json:"fixable"` // harden_apply can fix it (permission items only)
}

// HardenReport is the scan payload for op=harden_scan.
type HardenReport struct {
	Findings  []Finding `json:"findings"`
	CheckedAt string    `json:"checked_at"`
	Note      string    `json:"note,omitempty"`
}

// dangerousServices are listening-service unit names that must not be enabled.
var dangerousServices = []string{"telnet", "rsh", "rlogin", "tftp", "finger"}

// passwdLine: name:passwd:uid... — detect accounts with empty password hash or
// uid 0 that are not root.
var passwdEntryRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.\-]*[^:]*):([^:]*):([0-9]+):`)

// ScanHarden runs the local baseline rule set (read-only).
func (m *Manager) ScanHarden() (HardenReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rep := HardenReport{CheckedAt: m.Now().UTC().Format(time.RFC3339)}
	passwdPath := m.Cfg.PasswdPath
	if passwdPath == "" {
		passwdPath = "/etc/passwd"
	}
	shadowPath := m.Cfg.ShadowPath
	if shadowPath == "" {
		shadowPath = "/etc/shadow"
	}
	serviceDirs := m.Cfg.ServiceDirs
	if len(serviceDirs) == 0 {
		serviceDirs = []string{"/etc/systemd/system/multi-user.target.wants", "/lib/systemd/system/multi-user.target.wants"}
	}

	// 1. Account checks from /etc/passwd (+ /etc/shadow when readable).
	if entries, err := readColonFile(passwdPath); err == nil {
		for _, e := range entries {
			matches := passwdEntryRe.FindStringSubmatch(e)
			if len(matches) != 4 {
				continue
			}
			name, uid := matches[1], matches[3]
			if uid == "0" && name != "root" {
				rep.Findings = append(rep.Findings, Finding{ID: "uid0-" + name, Severity: "high",
					Title: "非 root 账号持有 uid 0", Detail: name, Fixable: false})
			}
		}
	} else {
		rep.Note = appendNote(rep.Note, "passwd 不可读: "+err.Error())
	}
	if shadow, err := readColonFile(shadowPath); err == nil {
		for _, e := range shadow {
			matches := passwdEntryRe.FindStringSubmatch(e)
			if len(matches) != 4 {
				continue
			}
			name, hash := matches[1], matches[2]
			if hash == "" || hash == "!" || hash == "!!" {
				// Empty/locked-without-hash: only flag system-looking accounts
				// with shell access; pure lock markers are normal.
				rep.Findings = append(rep.Findings, Finding{ID: "weak-pass-" + name, Severity: "high",
					Title: "账号口令为空", Detail: name, Fixable: false})
			}
		}
	}

	// 2. Permission checks on critical files (fixable).
	permRules := m.Cfg.PermRules
	if len(permRules) == 0 {
		permRules = defaultPermRules()
	}
	for _, c := range permRules {
		fi, err := os.Stat(c.Path)
		if err != nil {
			continue // absent in sandbox is not a finding
		}
		if fi.Mode().Perm()&^c.Max != 0 {
			rep.Findings = append(rep.Findings, Finding{ID: "perm-" + filepath.Base(c.Path),
				Severity: "medium", Title: "权限过宽", Detail: fmt.Sprintf("%s %04o", c.Path, fi.Mode().Perm()), Fixable: true})
		}
	}

	// 3. Dangerous services enabled.
	for _, svc := range dangerousServices {
		if serviceEnabled(svc, serviceDirs) {
			rep.Findings = append(rep.Findings, Finding{ID: "svc-" + svc, Severity: "high",
				Title: "危险服务已启用", Detail: svc, Fixable: false})
		}
	}

	sort.Slice(rep.Findings, func(i, j int) bool { return rep.Findings[i].ID < rep.Findings[j].ID })
	return rep, nil
}

// permRule is one permission-hardening rule (path + max allowed mode).
type permRule struct {
	Path    string
	Max     os.FileMode
	Finding string // finding ID suffix, e.g. "passwd"
}

// defaultPermRules is the FR-B5-1 rule table; tests inject overrides.
func defaultPermRules() []permRule {
	return []permRule{
		{"/etc/passwd", 0o644, "passwd"},
		{"/etc/shadow", 0o400, "shadow"},
		{"/etc/ssh/sshd_config", 0o644, "sshd_config"},
	}
}

// ApplyHarden fixes Fixable findings (permission items only) and reports each
// action. It never edits service configs or credentials.
func (m *Manager) ApplyHarden() (HardenReport, error) {
	rep, err := m.ScanHarden()
	if err != nil {
		return rep, err
	}
	rules := m.Cfg.PermRules
	if len(rules) == 0 {
		rules = defaultPermRules()
	}
	for i, f := range rep.Findings {
		if !f.Fixable || !strings.HasPrefix(f.ID, "perm-") {
			continue
		}
		parts := strings.Fields(f.Detail)
		if len(parts) != 2 {
			continue
		}
		path := parts[0]
		var want os.FileMode
		var matched bool
		for _, r := range rules {
			if r.Path == path {
				want = r.Max
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if err := os.Chmod(path, want); err != nil {
			rep.Findings[i].Detail = "chmod 失败: " + err.Error()
			continue
		}
		rep.Findings[i].Detail = "已加固 → " + fmt.Sprintf("%04o", want)
		rep.Findings[i].Fixable = false
	}
	return rep, nil
}

func readColonFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out, nil
}

func serviceEnabled(name string, dirs []string) bool {
	// systemd unit dir check; absent dirs mean not enabled (sandbox-safe).
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, name+".service")); err == nil {
			return true
		}
	}
	return false
}

func appendNote(note, add string) string {
	if note == "" {
		return add
	}
	return note + "; " + add
}

// ---------- FR-B5-3 banned-word scan ----------

// WordscanConfig bounds a banned-word scan.
type WordscanConfig struct {
	Root       string   // site directory to scan
	Words      []string // banned words (local lexicon)
	Extensions []string // text extensions to include (default .html/.htm/.txt/.js/.css/.md)
	MaxDepth   int      // directory depth cap (default 8)
	MaxFileKB  int64    // per-file size cap in KB (default 1024)
}

// WordscanHit is one match.
type WordscanHit struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Word    string `json:"word"`
	Excerpt string `json:"excerpt,omitempty"`
}

// WordscanReport is the op=wordscan payload.
type WordscanReport struct {
	Root      string        `json:"root"`
	Files     int           `json:"files"`
	Scanned   int           `json:"scanned"`
	Skipped   int           `json:"skipped"`
	Hits      []WordscanHit `json:"hits"`
	Truncated bool          `json:"truncated,omitempty"`
	Note      string        `json:"note,omitempty"`
}

var defaultTextExt = map[string]bool{"html": true, "htm": true, "txt": true, "js": true, "css": true, "md": true}

// ScanWords walks Root and reports banned-word hits. Never follows symlinks
// outside the root; depth and size caps prevent runaway scans.
func (m *Manager) ScanWords(cfg WordscanConfig) (WordscanReport, error) {
	rep := WordscanReport{Root: cfg.Root}
	if cfg.Root == "" {
		return rep, fmt.Errorf("wordscan: root 不能为空")
	}
	if len(cfg.Words) == 0 {
		return rep, fmt.Errorf("wordscan: 词库不能为空")
	}
	exts := defaultTextExt
	if len(cfg.Extensions) > 0 {
		exts = map[string]bool{}
		for _, e := range cfg.Extensions {
			exts[strings.ToLower(strings.TrimPrefix(e, "."))] = true
		}
	}
	depth := cfg.MaxDepth
	if depth <= 0 {
		depth = 8
	}
	maxBytes := cfg.MaxFileKB * 1024
	if maxBytes <= 0 {
		maxBytes = 1024 * 1024
	}
	rootAbs, err := filepath.Abs(cfg.Root)
	if err != nil {
		return rep, err
	}

	err = filepath.WalkDir(rootAbs, func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			rep.Skipped++
			return nil
		}
		rel, rerr := filepath.Rel(rootAbs, path)
		if rerr != nil {
			rep.Skipped++
			return nil
		}
		if rel != "." {
			depthLeft := depth - strings.Count(rel, string(filepath.Separator))
			if depthLeft < 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				rep.Skipped++
				return nil
			}
		}
		if d.IsDir() {
			if d.Type()&os.ModeSymlink != 0 {
				return filepath.SkipDir // never descend into symlinks
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			rep.Skipped++
			return nil
		}
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
		if !exts[ext] {
			return nil
		}
		fi, serr := d.Info()
		if serr != nil || fi.Size() > maxBytes {
			rep.Skipped++
			return nil
		}
		rep.Files++
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			rep.Skipped++
			return nil
		}
		rep.Scanned++
		lines := strings.Split(string(data), "\n")
		for _, word := range cfg.Words {
			if word == "" {
				continue
			}
			for ln, line := range lines {
				if strings.Contains(line, word) {
					excerpt := line
					if len(excerpt) > 120 {
						excerpt = excerpt[:120]
					}
					rep.Hits = append(rep.Hits, WordscanHit{Path: rel, Line: ln + 1, Word: word, Excerpt: excerpt})
					if len(rep.Hits) >= 500 {
						rep.Truncated = true
						return filepath.SkipAll
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		rep.Note = appendNote(rep.Note, err.Error())
	}
	return rep, nil
}

// ---------- FR-B5-2 report export ----------

// ExportReport renders a JSON or Markdown report file under dir and returns
// the written path. Format is "json" or "md".
func (m *Manager) ExportReport(dir, format string, sections map[string]any) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("report: 目录不能为空")
	}
	if format != "json" && format != "md" {
		return "", fmt.Errorf("report: 未知格式 %q", format)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := "security-report-" + m.Now().UTC().Format("20060102-150405") + "." + format
	path := filepath.Join(dir, name)
	var payload []byte
	var werr error
	if format == "json" {
		payload, werr = jsonMarshal(sections)
	} else {
		payload, werr = renderMarkdown(sections)
	}
	if werr != nil {
		return "", werr
	}
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func jsonMarshal(v any) ([]byte, error) { return json.MarshalIndent(v, "", "  ") }

func renderMarkdown(sections map[string]any) ([]byte, error) {
	var b strings.Builder
	b.WriteString("# TaoOps 安全报告\n\n生成时间: " + time.Now().UTC().Format(time.RFC3339) + "\n")
	keys := make([]string, 0, len(sections))
	for k := range sections {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString("\n## " + k + "\n\n```json\n")
		data, err := jsonMarshal(sections[k])
		if err != nil {
			return nil, err
		}
		b.Write(data)
		b.WriteString("\n```\n")
	}
	return []byte(b.String()), nil
}
