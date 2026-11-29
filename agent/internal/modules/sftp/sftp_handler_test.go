package sftp

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func jsonUnmarshal(data string, v any) {
	_ = json.Unmarshal([]byte(data), v)
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// handler tests: exercise the dispatch layer (SftpHandler) directly so the
// registry-facing branches are covered (statement coverage per module gate).

func hStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	s := NewStore(filepath.Join(dir, "data"), filepath.Join(dir, "backup"), testKey32())
	s.Now = func() time.Time { return time.Unix(1700000000, 0) }
	s.Runner = fakeRunner("")
	return s
}

func TestHandlerSetViaB64Channel(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	res, err := h(map[string]any{"op": "set", "name": "b64", "host": "h", "port": 22,
		"user": "u", "auth_mode": "key",
		"secret_b64": base64.StdEncoding.EncodeToString([]byte("sekret"))})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit=%d out=%s", res.ExitCode, res.Output)
	}
	conns, _ := s.LoadConns()
	got, _ := s.unseal(&conns[0])
	if got != "sekret" {
		t.Fatalf("b64 secret lost: %q", got)
	}
}

func TestHandlerSetBadB64(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "set", "name": "x", "host": "h", "port": 22,
		"user": "u", "auth_mode": "key", "secret_b64": "!!not-b64!!"}); err == nil {
		t.Fatal("expected bad b64 error")
	}
}

func TestHandlerSetValidationFailure(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "set", "name": "", "host": "h", "port": 22,
		"user": "u", "auth_mode": "key"}); err == nil {
		t.Fatal("expected validation error")
	}
}

func TestHandlerSetUpdateExisting(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	res, _ := h(map[string]any{"op": "set", "name": "a", "host": "h", "port": 22, "user": "u", "auth_mode": "key"})
	var out struct {
		ID string `json:"id"`
	}
	jsonUnmarshal(res.Output, &out)
	if _, err := h(map[string]any{"op": "set", "id": out.ID, "name": "a", "host": "h2", "port": 22, "user": "u", "auth_mode": "key"}); err != nil {
		t.Fatalf("update: %v", err)
	}
}

func TestHandlerSetUpdateMissing(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "set", "id": "c-none", "name": "a", "host": "h", "port": 22, "user": "u", "auth_mode": "key"}); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestHandlerDeleteMissing(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "delete", "id": "nope"}); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestHandlerTestOkAndFail(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	res, err := h(map[string]any{"op": "set", "name": "ok", "host": "good", "port": 22, "user": "u", "auth_mode": "key"})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID string `json:"id"`
	}
	jsonUnmarshal(res.Output, &out)
	// good host passes fake runner
	if _, err := h(map[string]any{"op": "test", "id": out.ID}); err != nil {
		t.Fatalf("test ok: %v", err)
	}
	// missing profile
	if _, err := h(map[string]any{"op": "test", "id": "c-none"}); err == nil {
		t.Fatal("expected not-found")
	}
}

func TestHandlerEnqueueAndRunAndCancel(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	res, _ := h(map[string]any{"op": "set", "name": "a", "host": "good", "port": 22, "user": "u", "auth_mode": "key"})
	var out struct {
		ID string `json:"id"`
	}
	jsonUnmarshal(res.Output, &out)
	local := filepath.Join(t.TempDir(), "f.txt")
	writeFile(t, local)

	if _, err := h(map[string]any{"op": "enqueue", "conn_id": out.ID, "direction": "upload",
		"remote": "/r", "local": local}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	// enqueue validation failure path
	if _, err := h(map[string]any{"op": "enqueue", "conn_id": out.ID, "direction": "upload",
		"remote": "/r;id", "local": local}); err == nil {
		t.Fatal("expected injection rejection")
	}
	// queue listing
	if _, err := h(map[string]any{"op": "queue"}); err != nil {
		t.Fatalf("queue: %v", err)
	}
	// run
	runRes, err := h(map[string]any{"op": "run"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(runRes.Output, "done") {
		t.Fatalf("run output: %s", runRes.Output)
	}
	// run on empty queue
	empty, err := h(map[string]any{"op": "run"})
	if err != nil || empty.Output != "queue empty" {
		t.Fatalf("empty run: %v %s", err, empty.Output)
	}
	// cancel: enqueue then cancel
	cRes, _ := h(map[string]any{"op": "enqueue", "conn_id": out.ID, "direction": "upload",
		"remote": "/r2", "local": local})
	var cOut struct {
		ID string `json:"id"`
	}
	jsonUnmarshal(cRes.Output, &cOut)
	if _, err := h(map[string]any{"op": "cancel", "task_id": cOut.ID}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := h(map[string]any{"op": "cancel", "task_id": "t-none"}); err == nil {
		t.Fatal("expected cancel not-found")
	}
}

func TestHandlerRunFailure(t *testing.T) {
	s := hStore(t)
	s.Runner = fakeRunner("refused-host")
	h := SftpHandler(s)
	res, _ := h(map[string]any{"op": "set", "name": "bad", "host": "refused-host", "port": 22, "user": "u", "auth_mode": "key"})
	var out struct {
		ID string `json:"id"`
	}
	jsonUnmarshal(res.Output, &out)
	local := filepath.Join(t.TempDir(), "f.txt")
	writeFile(t, local)
	if _, err := h(map[string]any{"op": "enqueue", "conn_id": out.ID, "direction": "upload",
		"remote": "/r", "local": local}); err != nil {
		t.Fatal(err)
	}
	if _, err := h(map[string]any{"op": "run"}); err == nil {
		t.Fatal("expected run failure")
	}
}

// 收活补测：handler delete 成功臂 + test 错误臂（覆盖率定性时发现的两个可达漏臂）。
func TestHandlerDeleteOkAndTestFail(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	res, err := h(map[string]any{"op": "set", "name": "d", "host": "good", "port": 22, "user": "u", "auth_mode": "key"})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID string `json:"id"`
	}
	jsonUnmarshal(res.Output, &out)
	// delete 已存在连接 → 成功臂
	if _, err := h(map[string]any{"op": "delete", "id": out.ID}); err != nil {
		t.Fatalf("delete ok: %v", err)
	}
	// 重建连接并让 fakeRunner 对该 host 失败 → test 错误臂
	res, err = h(map[string]any{"op": "set", "name": "bad", "host": "refused-host", "port": 22, "user": "u", "auth_mode": "key"})
	if err != nil {
		t.Fatal(err)
	}
	jsonUnmarshal(res.Output, &out)
	s.Runner = fakeRunner("refused-host")
	if _, err := h(map[string]any{"op": "test", "id": out.ID}); err == nil {
		t.Fatal("expected test failure")
	}
}

func TestArgIntVariants(t *testing.T) {
	if argInt(42) != 42 || argInt(int64(43)) != 43 || argInt(float64(44)) != 44 || argInt("45") != 45 {
		t.Fatal("argInt variants")
	}
	if argInt(nil) != 0 {
		t.Fatal("argInt nil")
	}
}
