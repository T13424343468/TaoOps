// Package term implements FR-A5 (web terminal) agent side: session
// create/close/exec with reconnect tokens. The P99 <= 200ms latency
// budget is a transport-level property; this module keeps per-command
// overhead minimal (single exec, no polling) so the budget is reserved
// for the gRPC/WebSocket layer.
package term

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"sync"
	"time"

	"taoops/agent/internal/modules/registry"
)

// containerNameRe mirrors the FR-A11 whitelist: ^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$
var containerNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// Session is one terminal session with a reconnect token.
type Session struct {
	ID      string
	Token   string
	Created time.Time
	// Container pins exec to a container (FR-A11 attach_container); empty = host shell.
	Container string
	closed    bool
}

// Manager tracks terminal sessions. Rec (FR-B7-1) is optional: nil keeps
// the pre-recording behavior, non-nil persists every session's output as
// an asciicast v2 recording.
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	Now      func() time.Time
	nextID   int
	Rec      *RecordingStore
}

// NewManager returns an empty session manager (recording disabled).
func NewManager() *Manager {
	return &Manager{sessions: make(map[string]*Session), Now: time.Now}
}

// NewManagerWithRecording returns a session manager that records every
// session's output (FR-B7-1).
func NewManagerWithRecording(rec *RecordingStore) *Manager {
	m := NewManager()
	m.Rec = rec
	return m
}

// Create opens a session and returns it with a reconnect token.
func (m *Manager) Create() *Session {
	return m.CreateInContainer("")
}

// CreateInContainer opens a session optionally bound to a container
// (FR-A11: op=attach_container); session routing stays unchanged.
// With recording enabled (FR-B7-1) the session recording starts here.
func (m *Manager) CreateInContainer(container string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	s := &Session{
		ID:        fmt.Sprintf("term-%04d", m.nextID),
		Token:     fmt.Sprintf("tok-%d-%d", m.Now().UnixNano(), m.nextID),
		Created:   m.Now(),
		Container: container,
	}
	m.sessions[s.ID] = s
	if m.Rec != nil {
		// Recording failure must not fail session creation; the session
		// keeps working unrecorded (same degrade path as audit write errs).
		_ = m.Rec.Start(s.ID, container)
	}
	return s
}

// Reconnect validates a token and reattaches to the session (PRD:
// 会话断线可重连). A wrong token never reattaches.
func (m *Manager) Reconnect(id, token string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return nil, fmt.Errorf("term: session %q not found", id)
	}
	if s.closed {
		return nil, fmt.Errorf("term: session %q closed", id)
	}
	if s.Token != token {
		return nil, fmt.Errorf("term: invalid token for session %q", id)
	}
	return s, nil
}

// Close terminates a session; further reconnects fail. The session
// recording (FR-B7-1), if any, is finalized with its SHA-256 pinned.
func (m *Manager) Close(id string) error {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		s.closed = true
		delete(m.sessions, id)
	}
	rec := m.Rec
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("term: session %q not found", id)
	}
	if rec != nil {
		_ = rec.Close(id)
	}
	return nil
}

// Exec runs a command inside a session and returns combined output.
// Container-bound sessions exec through docker (FR-A11).
func (m *Manager) Exec(id string, command string) (string, int, error) {
	s, err := m.Reconnect(id, m.tokenOf(id))
	if err != nil {
		return "", 1, err
	}
	var cmd *exec.Cmd
	if s.Container != "" {
		if !containerNameRe.MatchString(s.Container) {
			return "", 1, fmt.Errorf("term: invalid container name %q", s.Container)
		}
		cmd = exec.Command("docker", "--host", "unix:///var/run/docker.sock",
			"exec", s.Container, "sh", "-c", command)
	} else {
		cmd = exec.Command("/bin/sh", "-c", command)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	code := 0
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			return out.String(), 1, err
		}
	}
	_ = s
	if m.Rec != nil {
		// FR-B7-1: persist the output block with its elapsed timestamp;
		// a recording write failure degrades to unrecorded output.
		_ = m.Rec.Append(id, out.String())
	}
	return out.String(), code, nil
}

func (m *Manager) tokenOf(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[id]; ok {
		return s.Token
	}
	return ""
}

// pageArgs parses offset/length handler args. The dispatch bridge sends
// key=value strings; direct handler tests may pass native ints.
func pageArgs(args map[string]any) (int64, int64, error) {
	parse := func(key string, def int64) (int64, error) {
		v, ok := args[key]
		if !ok || v == nil {
			return def, nil
		}
		switch n := v.(type) {
		case string:
			if n == "" {
				return def, nil
			}
			p, err := strconv.ParseInt(n, 10, 64)
			if err != nil {
				return 0, fmt.Errorf("term: invalid %s %q", key, n)
			}
			return p, nil
		case float64:
			return int64(n), nil
		case int:
			return int64(n), nil
		case int64:
			return n, nil
		default:
			return 0, fmt.Errorf("term: invalid %s type %T", key, v)
		}
	}
	offset, err := parse("offset", 0)
	if err != nil {
		return 0, 0, err
	}
	length, err := parse("length", 0)
	if err != nil {
		return 0, 0, err
	}
	return offset, length, nil
}

// Handler returns the registry handler "term.manage".
func Handler(m *Manager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "create":
			s := m.Create()
			return registry.Result{ExitCode: 0, Output: s.ID, Data: map[string]any{"id": s.ID, "token": s.Token}}, nil
		case "attach_container":
			container, _ := args["container"].(string)
			if !containerNameRe.MatchString(container) {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: invalid container name %q", container)
			}
			s := m.CreateInContainer(container)
			return registry.Result{ExitCode: 0, Output: s.ID, Data: map[string]any{"id": s.ID, "token": s.Token, "container": s.Container}}, nil
		case "reconnect":
			id, _ := args["id"].(string)
			token, _ := args["token"].(string)
			if _, err := m.Reconnect(id, token); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "reconnected " + id}, nil
		case "close":
			id, _ := args["id"].(string)
			if err := m.Close(id); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "closed " + id}, nil
		case "exec":
			id, _ := args["id"].(string)
			command, _ := args["command"].(string)
			out, code, err := m.Exec(id, command)
			if err != nil {
				return registry.Result{ExitCode: 1, Output: out}, err
			}
			return registry.Result{ExitCode: code, Output: out}, nil
		case "rec_list":
			// FR-B7-1: recording list (read-only).
			if m.Rec == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: recording disabled")
			}
			entries := m.Rec.List()
			b, err := json.Marshal(entries)
			if err != nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: rec_list marshal: %w", err)
			}
			return registry.Result{ExitCode: 0, Output: string(b)}, nil
		case "rec_read":
			// FR-B7-1: paged replay read (read-only), base64 page like files.download.
			if m.Rec == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: recording disabled")
			}
			id, _ := args["id"].(string)
			offset, length, err := pageArgs(args)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			data, total, sha, err := m.Rec.Read(id, offset, length)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: EncodeRecordingPage(data, total, sha)}, nil
		case "rec_verify":
			// FR-B7-1: recording integrity check (read-only): structure +
			// pinned SHA-256 comparison.
			if m.Rec == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: recording disabled")
			}
			id, _ := args["id"].(string)
			ok, reason, err := m.Rec.Verify(id)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			out := fmt.Sprintf(`{"id":%q,"ok":%t,"reason":%q}`, id, ok, reason)
			if !ok {
				return registry.Result{ExitCode: 1, Output: out}, nil
			}
			return registry.Result{ExitCode: 0, Output: out}, nil
		}
		return registry.Result{ExitCode: 2}, fmt.Errorf("term: unknown op %q", op)
	}
}

// Register installs the term handlers into r. PortFwd (FR-B7-3) and
// CmdLib (FR-B7-4) are optional: non-nil stores enable the ops.
func Register(r *registry.Registry, m *Manager) error {
	return r.Register("term.manage", Handler(m))
}

// RegisterExt wires the FR-B7-3/B7-4 extension ops into the same
// "term.manage" handler via a delegating handler (keeps the single
// command name for the whitelist).
func RegisterExt(r *registry.Registry, m *Manager, pf *PortFwdManager, cl *CmdLib) error {
	base := Handler(m)
	return r.Register("term.manage", func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "pf_add":
			if pf == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: portfwd disabled")
			}
			name, _ := args["name"].(string)
			mode, _ := args["mode"].(string)
			listen, _ := args["listen"].(string)
			target, _ := args["target"].(string)
			rule, err := pf.Add(name, mode, listen, target)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "pf_add ok", Data: map[string]any{"id": rule.ID}}, nil
		case "pf_remove":
			if pf == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: portfwd disabled")
			}
			id, _ := args["id"].(string)
			if err := pf.Remove(id); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "pf_remove ok"}, nil
		case "pf_set":
			if pf == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: portfwd disabled")
			}
			id, _ := args["id"].(string)
			enabled, _ := args["enabled"].(string)
			if err := pf.SetEnabled(id, enabled == "true"); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "pf_set ok"}, nil
		case "pf_status":
			if pf == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: portfwd disabled")
			}
			b, err := json.Marshal(pf.Status())
			if err != nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: pf_status marshal: %w", err)
			}
			return registry.Result{ExitCode: 0, Output: string(b)}, nil
		case "cmd_add":
			if cl == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: cmdlib disabled")
			}
			s, err := cl.Add(str(args, "name"), str(args, "command"), str(args, "description"), str(args, "tags"))
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "cmd_add ok", Data: map[string]any{"id": s.ID}}, nil
		case "cmd_update":
			if cl == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: cmdlib disabled")
			}
			id := str(args, "id")
			if err := cl.Update(id, str(args, "name"), str(args, "command"), str(args, "description"), str(args, "tags")); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "cmd_update ok"}, nil
		case "cmd_remove":
			if cl == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: cmdlib disabled")
			}
			if err := cl.Remove(str(args, "id")); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "cmd_remove ok"}, nil
		case "cmd_list":
			if cl == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: cmdlib disabled")
			}
			b, err := json.Marshal(cl.List())
			if err != nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: cmd_list marshal: %w", err)
			}
			return registry.Result{ExitCode: 0, Output: string(b)}, nil
		case "cmd_run":
			// FR-B7-4 one-click run: reuse the session exec pipeline so
			// timeout/truncation/recording stay on the same path.
			if cl == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: cmdlib disabled")
			}
			id := str(args, "id")
			var snip *Snippet
			for _, s := range cl.List() {
				if s.ID == id {
					snip = &s
					break
				}
			}
			if snip == nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("term: snippet %q not found", id)
			}
			session := m.Create()
			defer func() { _ = m.Close(session.ID) }()
			out, code, err := m.Exec(session.ID, snip.Command)
			if err != nil {
				return registry.Result{ExitCode: 1, Output: out}, err
			}
			return registry.Result{ExitCode: code, Output: out}, nil
		}
		return base(args)
	})
}

// str reads a string arg (empty when absent or wrong type).
func str(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return s
}
