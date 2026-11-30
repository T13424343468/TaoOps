package term

// FR-B7-3 端口转发：本地/远程转发规则管理 + Go 原生 TCP 双向转发。
// 规则持久化 portfwd/rules.json（0600），启停状态内存管理；转发引擎
// 每条规则一个监听 goroutine，连接进来即双向 io.Copy，无外部依赖。

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// PortFwdRule is one forwarding rule: listen side → target side.
// Mode "local" binds ListenAddr and forwards to TargetAddr; "remote"
// is the same engine (the distinction is which side the panel runs on,
// the agent always binds ListenAddr locally).
type PortFwdRule struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Mode       string `json:"mode"`             // local | remote
	ListenAddr string `json:"listen_addr"`      // e.g. 0.0.0.0:8080
	TargetAddr string `json:"target_addr"`      // e.g. 127.0.0.1:3306
	Enabled    bool   `json:"enabled"`
}

// PortFwdStatus is the runtime view of one rule.
type PortFwdStatus struct {
	PortFwdRule
	Running bool   `json:"running"`
	LastErr string `json:"last_err,omitempty"`
}

// PortFwdManager owns the rule set and the running forwarders.
type PortFwdManager struct {
	RulesPath string

	mu       sync.Mutex
	rules    []PortFwdRule
	listener net.Listener
	// running rule id → close func (stops the accept loop).
	active map[string]chan struct{}
	conns  sync.WaitGroup
}

// NewPortFwdManager binds a manager to rulesPath (file may not exist yet).
func NewPortFwdManager(rulesPath string) *PortFwdManager {
	return &PortFwdManager{RulesPath: rulesPath, active: make(map[string]chan struct{})}
}

// Load reads rules.json; a missing file means an empty rule set.
func (m *PortFwdManager) Load() error {
	raw, err := os.ReadFile(m.RulesPath)
	if err != nil {
		if os.IsNotExist(err) {
			m.rules = nil
			return nil
		}
		return fmt.Errorf("portfwd: read rules: %w", err)
	}
	var rules []PortFwdRule
	if err := json.Unmarshal(raw, &rules); err != nil {
		return fmt.Errorf("portfwd: corrupt rules: %w", err)
	}
	m.rules = rules
	return nil
}

func (m *PortFwdManager) save() error {
	if err := os.MkdirAll(filepath.Dir(m.RulesPath), 0o755); err != nil {
		return fmt.Errorf("portfwd: mkdir: %w", err)
	}
	raw, err := json.MarshalIndent(m.rules, "", "  ")
	if err != nil {
		return fmt.Errorf("portfwd: marshal: %w", err)
	}
	return os.WriteFile(m.RulesPath, raw, 0o600)
}

func validAddr(a string) bool {
	_, port, err := net.SplitHostPort(a)
	if err != nil {
		return false
	}
	p, err := strconv.Atoi(port)
	return err == nil && p > 0 && p < 65536
}

// Add validates and persists a new rule (disabled by default).
func (m *PortFwdManager) Add(name, mode, listen, target string) (*PortFwdRule, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("portfwd: name required")
	}
	if mode != "local" && mode != "remote" {
		return nil, fmt.Errorf("portfwd: mode must be local or remote")
	}
	if !validAddr(listen) {
		return nil, fmt.Errorf("portfwd: bad listen addr %q", listen)
	}
	if !validAddr(target) {
		return nil, fmt.Errorf("portfwd: bad target addr %q", target)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := PortFwdRule{
		ID:         fmt.Sprintf("pf-%d", len(m.rules)+1),
		Name:       name,
		Mode:       mode,
		ListenAddr: listen,
		TargetAddr: target,
		Enabled:    false,
	}
	m.rules = append(m.rules, r)
	if err := m.save(); err != nil {
		return nil, err
	}
	return &r, nil
}

// Remove deletes a rule by id; a running rule is stopped first.
func (m *PortFwdManager) Remove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i, r := range m.rules {
		if r.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("portfwd: rule %q not found", id)
	}
	m.stopLocked(id)
	m.rules = append(m.rules[:idx], m.rules[idx+1:]...)
	return m.save()
}

// SetEnabled flips a rule on/off; enabling starts the forwarder.
func (m *PortFwdManager) SetEnabled(id string, enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rules {
		if m.rules[i].ID == id {
			m.rules[i].Enabled = enabled
			if enabled {
				if err := m.startLocked(&m.rules[i]); err != nil {
					m.rules[i].Enabled = false
					m.save()
					return err
				}
			} else {
				m.stopLocked(id)
			}
			return m.save()
		}
	}
	return fmt.Errorf("portfwd: rule %q not found", id)
}

func (m *PortFwdManager) startLocked(r *PortFwdRule) error {
	if _, ok := m.active[r.ID]; ok {
		return nil // already running
	}
	ln, err := net.Listen("tcp", r.ListenAddr)
	if err != nil {
		return fmt.Errorf("portfwd: listen %s: %w", r.ListenAddr, err)
	}
	stop := make(chan struct{})
	m.active[r.ID] = stop
	m.listener = ln
	go m.acceptLoop(ln, r.TargetAddr, stop)
	return nil
}

func (m *PortFwdManager) stopLocked(id string) {
	stop, ok := m.active[id]
	if !ok {
		return
	}
	close(stop)
	delete(m.active, id)
	if m.listener != nil {
		_ = m.listener.Close()
		m.listener = nil
	}
}

func (m *PortFwdManager) acceptLoop(ln net.Listener, target string, stop chan struct{}) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-stop:
				return
			default:
				return
			}
		}
		m.conns.Add(1)
		go func(c net.Conn) {
			defer m.conns.Done()
			m.pipe(c, target)
		}(conn)
	}
}

// pipe dials the target and copies both directions until either side
// closes; dial errors close the inbound conn immediately.
func (m *PortFwdManager) pipe(inbound net.Conn, target string) {
	defer inbound.Close()
	out, err := net.Dial("tcp", target)
	if err != nil {
		return
	}
	defer out.Close()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(out, inbound); done <- struct{}{} }()
	go func() { _, _ = io.Copy(inbound, out); done <- struct{}{} }()
	<-done
}

// Status returns all rules with their runtime state.
func (m *PortFwdManager) Status() []PortFwdStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PortFwdStatus, 0, len(m.rules))
	for _, r := range m.rules {
		_, running := m.active[r.ID]
		out = append(out, PortFwdStatus{PortFwdRule: r, Running: running})
	}
	return out
}

// StopAll shuts every forwarder down (process exit path).
func (m *PortFwdManager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.active {
		m.stopLocked(id)
	}
	m.conns.Wait()
}
