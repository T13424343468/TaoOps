package term

import (
	"path/filepath"
	"testing"

	"taoops/agent/internal/modules/registry"
)

// extRegistry builds a registry with the delegating handler (same wiring
// as modules.register.go) and returns it plus the manager.
func extRegistry(t *testing.T) (*registry.Registry, *Manager, *PortFwdManager, *CmdLib) {
	t.Helper()
	dir := t.TempDir()
	r := registry.New()
	m := NewManager()
	pf := NewPortFwdManager(filepath.Join(dir, "portfwd", "rules.json"))
	cl := NewCmdLib(filepath.Join(dir, "cmdlib", "snippets.json"))
	if err := RegisterExt(r, m, pf, cl); err != nil {
		t.Fatal(err)
	}
	return r, m, pf, cl
}

func TestExtPortFwdOps(t *testing.T) {
	r, _, _, _ := extRegistry(t)
	h, ok := r.Get("term.manage")
	if !ok {
		t.Fatal("term.manage not registered")
	}
	// pf_add validation error.
	if _, err := h(map[string]any{"op": "pf_add", "name": "", "mode": "local", "listen": "127.0.0.1:8080", "target": "127.0.0.1:3306"}); err == nil {
		t.Fatal("pf_add empty name should fail")
	}
	// pf_add ok.
	res, err := h(map[string]any{"op": "pf_add", "name": "web", "mode": "local", "listen": "127.0.0.1:8080", "target": "127.0.0.1:3306"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("pf_add: %v %v", res, err)
	}
	// pf_set enable (listen may fail to bind in sandbox → error path covered).
	_, _ = h(map[string]any{"op": "pf_set", "id": "pf-1", "enabled": "true"})
	// pf_set unknown id.
	if _, err := h(map[string]any{"op": "pf_set", "id": "pf-404", "enabled": "true"}); err == nil {
		t.Fatal("pf_set unknown should fail")
	}
	// pf_status.
	res, err = h(map[string]any{"op": "pf_status"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("pf_status: %v %v", res, err)
	}
	// pf_remove unknown.
	if _, err := h(map[string]any{"op": "pf_remove", "id": "pf-404"}); err == nil {
		t.Fatal("pf_remove unknown should fail")
	}
	// pf_remove ok.
	if _, err := h(map[string]any{"op": "pf_remove", "id": "pf-1"}); err != nil {
		t.Fatalf("pf_remove: %v", err)
	}
}

func TestExtCmdLibOps(t *testing.T) {
	r, _, _, _ := extRegistry(t)
	h, _ := r.Get("term.manage")
	// cmd_add validation.
	if _, err := h(map[string]any{"op": "cmd_add", "name": "", "command": "ls"}); err == nil {
		t.Fatal("cmd_add empty name should fail")
	}
	// cmd_add ok.
	res, err := h(map[string]any{"op": "cmd_add", "name": "disk", "command": "df -h", "description": "d", "tags": "ops"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("cmd_add: %v %v", res, err)
	}
	// cmd_list.
	res, err = h(map[string]any{"op": "cmd_list"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("cmd_list: %v %v", res, err)
	}
	// cmd_run unknown snippet.
	if _, err := h(map[string]any{"op": "cmd_run", "id": "snip-404"}); err == nil {
		t.Fatal("cmd_run unknown should fail")
	}
	// cmd_run real execution (echo through the session exec pipeline).
	res, err = h(map[string]any{"op": "cmd_run", "id": "snip-1"})
	if err != nil {
		t.Fatalf("cmd_run: %v", err)
	}
	if res.ExitCode != 0 || res.Output == "" {
		t.Fatalf("cmd_run output: %+v", res)
	}
	// cmd_update unknown.
	if _, err := h(map[string]any{"op": "cmd_update", "id": "snip-404", "name": "n", "command": "c"}); err == nil {
		t.Fatal("cmd_update unknown should fail")
	}
	// cmd_update ok.
	if _, err := h(map[string]any{"op": "cmd_update", "id": "snip-1", "name": "disk2", "command": "df -hT"}); err != nil {
		t.Fatalf("cmd_update: %v", err)
	}
	// cmd_remove ok.
	if _, err := h(map[string]any{"op": "cmd_remove", "id": "snip-1"}); err != nil {
		t.Fatalf("cmd_remove: %v", err)
	}
	// cmd_remove unknown.
	if _, err := h(map[string]any{"op": "cmd_remove", "id": "snip-1"}); err == nil {
		t.Fatal("cmd_remove twice should fail")
	}
}

func TestExtDisabledStores(t *testing.T) {
	// RegisterExt with nil stores: every ext op must fail cleanly.
	r := registry.New()
	if err := RegisterExt(r, NewManager(), nil, nil); err != nil {
		t.Fatal(err)
	}
	h, _ := r.Get("term.manage")
	for _, op := range []string{"pf_add", "pf_remove", "pf_set", "pf_status", "cmd_add", "cmd_update", "cmd_remove", "cmd_list", "cmd_run"} {
		if _, err := h(map[string]any{"op": op}); err == nil {
			t.Fatalf("op %q with nil store should fail", op)
		}
	}
	// Base ops still delegate through the ext handler.
	res, err := h(map[string]any{"op": "create"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("base create through ext: %v %v", res, err)
	}
	// Unknown op still reaches the base unknown branch.
	if _, err := h(map[string]any{"op": "nope"}); err == nil {
		t.Fatal("unknown op should fail")
	}
}

func TestRegisterExtDuplicateName(t *testing.T) {
	r := registry.New()
	m := NewManager()
	if err := RegisterExt(r, m, NewPortFwdManager(filepath.Join(t.TempDir(), "pf.json")), NewCmdLib(filepath.Join(t.TempDir(), "cl.json"))); err != nil {
		t.Fatal(err)
	}
	// Registry semantics: re-registering the same name overwrites (no error).
	// The overwritten handler must still work for base ops.
	if err := RegisterExt(r, m, nil, nil); err != nil {
		t.Fatalf("re-register: %v", err)
	}
	h, _ := r.Get("term.manage")
	if _, err := h(map[string]any{"op": "create"}); err != nil {
		t.Fatalf("overwritten handler should still serve base ops: %v", err)
	}
}
