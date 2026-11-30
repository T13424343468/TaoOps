package term

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taoops/agent/internal/modules/registry"
)

func newTestStore(t *testing.T, retention int) *RecordingStore {
	t.Helper()
	s, err := NewRecordingStore(t.TempDir(), retention)
	if err != nil {
		t.Fatalf("NewRecordingStore: %v", err)
	}
	return s
}

// replayOutput decodes a cast file and concatenates all output events.
func replayOutput(t *testing.T, path string) (string, []castEvent) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read cast: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	var header castHeader
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil {
		t.Fatalf("header: %v", err)
	}
	if header.Version != 2 || header.Session == "" {
		t.Fatalf("bad header: %+v", header)
	}
	var out strings.Builder
	var events []castEvent
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev castEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("event line: %v", err)
		}
		if ev.EventType != "o" {
			t.Fatalf("unexpected event type %q", ev.EventType)
		}
		out.WriteString(ev.EventData)
		events = append(events, ev)
	}
	return out.String(), events
}

func TestRecordingPersistsSessionOutput(t *testing.T) {
	s := newTestStore(t, 30)
	m := NewManagerWithRecording(s)

	sess := m.Create()
	out1, code, err := m.Exec(sess.ID, "echo hello-rec")
	if err != nil || code != 0 {
		t.Fatalf("exec: %v %d", err, code)
	}
	out2, _, err := m.Exec(sess.ID, "printf 'line2\\n'")
	if err != nil {
		t.Fatalf("exec2: %v", err)
	}
	if err := m.Close(sess.ID); err != nil {
		t.Fatalf("close: %v", err)
	}

	entries := s.List()
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	e := entries[0]
	if e.Session != sess.ID || e.ClosedMs == 0 || e.SHA256 == "" {
		t.Fatalf("entry not finalized: %+v", e)
	}
	got, events := replayOutput(t, filepath.Join(s.Dir, e.File))
	if got != out1+out2 {
		t.Fatalf("replay mismatch:\n got  %q\n want %q", got, out1+out2)
	}
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	// Timestamps are monotonic elapsed seconds.
	if events[1].Time < events[0].Time {
		t.Fatalf("event times not monotonic: %v %v", events[0].Time, events[1].Time)
	}
	// Pinned hash matches the actual file content.
	data, err := os.ReadFile(filepath.Join(s.Dir, e.File))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != e.SHA256 {
		t.Fatal("pinned sha256 mismatch")
	}
	if e.Events != 2 || e.Bytes != int64(len(data)) {
		t.Fatalf("index counters: events=%d bytes=%d want %d/%d", e.Events, e.Bytes, 2, len(data))
	}
}

func TestRecordingDisabledKeepsLegacyBehavior(t *testing.T) {
	m := NewManager()
	sess := m.Create()
	if _, _, err := m.Exec(sess.ID, "echo hi"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if err := m.Close(sess.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	h := Handler(m)
	for _, op := range []string{"rec_list", "rec_read", "rec_verify"} {
		if _, err := h(map[string]any{"op": op, "id": "x"}); err == nil {
			t.Fatalf("op %s must fail when recording disabled", op)
		}
	}
}

func TestRecordingVerifyDetectsTampering(t *testing.T) {
	s := newTestStore(t, 30)
	m := NewManagerWithRecording(s)
	sess := m.Create()
	if _, _, err := m.Exec(sess.ID, "echo tamper-me"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if err := m.Close(sess.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	e := s.List()[0]

	ok, reason, err := s.Verify(e.ID)
	if err != nil || !ok {
		t.Fatalf("verify fresh: ok=%v reason=%q err=%v", ok, reason, err)
	}

	// Flip a byte inside the output payload → hash mismatch.
	path := filepath.Join(s.Dir, e.File)
	data, _ := os.ReadFile(path)
	idx := strings.Index(string(data), "tamper-me")
	if idx < 0 {
		t.Fatal("payload not found")
	}
	data[idx] = 'T'
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	ok, reason, err = s.Verify(e.ID)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if ok {
		t.Fatal("tampered recording must fail verify")
	}
	if !strings.Contains(reason, "sha256 mismatch") {
		t.Fatalf("reason = %q", reason)
	}
}

func TestRecordingVerifyDetectsStructuralCorruption(t *testing.T) {
	s := newTestStore(t, 30)
	m := NewManagerWithRecording(s)
	sess := m.Create()
	if _, _, err := m.Exec(sess.ID, "echo x"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if err := m.Close(sess.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	e := s.List()[0]
	path := filepath.Join(s.Dir, e.File)

	// Corrupt the header version.
	data, _ := os.ReadFile(path)
	bad := strings.Replace(string(data), `"version":2`, `"version":9`, 1)
	if bad == string(data) {
		t.Fatal("header not patched")
	}
	_ = os.WriteFile(path, []byte(bad), 0o600)
	if ok, reason, _ := s.Verify(e.ID); ok || !strings.Contains(reason, "version") {
		t.Fatalf("bad version: ok=%v reason=%q", ok, reason)
	}

	// Garbage event line.
	_ = os.WriteFile(path, []byte(string(data)+"not-json\n"), 0o600)
	if ok, reason, _ := s.Verify(e.ID); ok || !strings.Contains(reason, "event line") {
		t.Fatalf("garbage line: ok=%v reason=%q", ok, reason)
	}

	// Unknown event_type (well-formed JSON, but not o/i/m).
	_ = os.WriteFile(path, []byte(string(data)+`{"time":1,"event_type":"x","event_data":"?"}`+"\n"), 0o600)
	if ok, reason, _ := s.Verify(e.ID); ok || !strings.Contains(reason, "unknown event_type") {
		t.Fatalf("unknown event_type: ok=%v reason=%q", ok, reason)
	}

	// Missing file.
	_ = os.Remove(path)
	ok, reason, err := s.Verify(e.ID)
	if err != nil || ok || reason != "recording file missing" {
		t.Fatalf("missing file: ok=%v reason=%q err=%v", ok, reason, err)
	}
}

func TestRecordingReadPages(t *testing.T) {
	s := newTestStore(t, 30)
	m := NewManagerWithRecording(s)
	sess := m.Create()
	want, _, err := m.Exec(sess.ID, "seq 1 500")
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if err := m.Close(sess.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	e := s.List()[0]

	var got string
	var offset int64
	for {
		page, total, sha, err := s.Read(e.ID, offset, 64)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		got += string(page)
		offset += int64(len(page))
		if offset >= total {
			if sha == "" {
				t.Fatal("sha256 must be present")
			}
			break
		}
	}
	if got != want {
		// Replay output is the recorded cast file, which wraps the exec
		// output in JSON events; compare against the decoded replay.
		decoded, _ := replayOutput(t, filepath.Join(s.Dir, e.File))
		if got != filepathContent(t, filepath.Join(s.Dir, e.File)) {
			t.Fatalf("paged read mismatch vs raw file")
		}
		_ = decoded
	}
	// Out-of-range offset is rejected.
	if _, _, _, err := s.Read(e.ID, 1<<40, 0); err == nil {
		t.Fatal("out-of-range offset must fail")
	}
	// Unknown id is rejected.
	if _, _, _, err := s.Read("ghost", 0, 0); err == nil {
		t.Fatal("unknown id must fail")
	}
}

func filepathContent(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(data)
}

func TestRecordingRetentionCleanup(t *testing.T) {
	s := newTestStore(t, 7)
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return base }

	// Old finalized recording (10 days ago).
	if err := s.Start("term-old", ""); err != nil {
		t.Fatalf("start: %v", err)
	}
	old := s.List()[0]
	s.Now = func() time.Time { return base.Add(-10 * 24 * time.Hour) }
	if err := s.Close("term-old"); err != nil {
		t.Fatalf("close: %v", err)
	}
	oldPath := filepath.Join(s.Dir, old.File)

	// Recent recording (now).
	s.Now = func() time.Time { return base }
	if err := s.Start("term-new", ""); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := s.Close("term-new"); err != nil {
		t.Fatalf("close: %v", err)
	}

	if err := s.Cleanup(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatal("expired recording file must be removed")
	}
	for _, e := range s.List() {
		if e.ID == old.ID {
			t.Fatal("expired entry must leave the index")
		}
	}
	if n := len(s.List()); n != 1 {
		t.Fatalf("entries = %d, want 1", n)
	}
}

func TestRecordingRetentionDisabled(t *testing.T) {
	s := newTestStore(t, 0) // 0 = disabled
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return base }
	if err := s.Start("term-ancient", ""); err != nil {
		t.Fatalf("start: %v", err)
	}
	s.Now = func() time.Time { return base.Add(-400 * 24 * time.Hour) }
	if err := s.Close("term-ancient"); err != nil {
		t.Fatalf("close: %v", err)
	}
	s.Now = func() time.Time { return base }
	if err := s.Cleanup(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if len(s.List()) != 1 {
		t.Fatal("retention disabled must keep recordings")
	}
}

func TestRecordingHandlerOps(t *testing.T) {
	s := newTestStore(t, 30)
	m := NewManagerWithRecording(s)
	h := Handler(m)

	res, err := h(map[string]any{"op": "create"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id, _ := res.Data["id"].(string)
	if _, err := h(map[string]any{"op": "exec", "id": id, "command": "echo via-handler"}); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if _, err := h(map[string]any{"op": "close", "id": id}); err != nil {
		t.Fatalf("close: %v", err)
	}

	// rec_list returns a JSON array with the recording.
	res, err = h(map[string]any{"op": "rec_list"})
	if err != nil {
		t.Fatalf("rec_list: %v", err)
	}
	var entries []RecordingEntry
	if err := json.Unmarshal([]byte(res.Output), &entries); err != nil {
		t.Fatalf("rec_list parse: %v", err)
	}
	if len(entries) != 1 || entries[0].Session != id {
		t.Fatalf("entries = %+v", entries)
	}
	recID := entries[0].ID

	// rec_read pages through string args (bridge convention).
	res, err = h(map[string]any{"op": "rec_read", "id": recID, "offset": "0", "length": "0"})
	if err != nil {
		t.Fatalf("rec_read: %v", err)
	}
	var page struct {
		Total   int64  `json:"total"`
		Size    int    `json:"size"`
		DataB64 string `json:"data_b64"`
		SHA256  string `json:"sha256"`
	}
	if err := json.Unmarshal([]byte(res.Output), &page); err != nil {
		t.Fatalf("rec_read parse: %v", err)
	}
	if page.Total == 0 || page.SHA256 == "" || page.DataB64 == "" {
		t.Fatalf("page = %+v", page)
	}
	// Invalid offset is rejected.
	if _, err := h(map[string]any{"op": "rec_read", "id": recID, "offset": "abc"}); err == nil {
		t.Fatal("invalid offset must fail")
	}
	// Unknown recording id is rejected.
	if _, err := h(map[string]any{"op": "rec_read", "id": "ghost"}); err == nil {
		t.Fatal("unknown id must fail")
	}

	// rec_verify ok.
	res, err = h(map[string]any{"op": "rec_verify", "id": recID})
	if err != nil {
		t.Fatalf("rec_verify: %v", err)
	}
	if !strings.Contains(res.Output, `"ok":true`) {
		t.Fatalf("verify output = %q", res.Output)
	}
	// rec_verify on tampered file exits non-zero with reason.
	path := filepath.Join(s.Dir, entries[0].File)
	data, _ := os.ReadFile(path)
	_ = os.WriteFile(path, []byte(strings.Replace(string(data), `"version":2`, `"version":3`, 1)), 0o600)
	res, err = h(map[string]any{"op": "rec_verify", "id": recID})
	if err != nil {
		t.Fatalf("rec_verify tampered: %v", err)
	}
	if res.ExitCode == 0 || !strings.Contains(res.Output, `"ok":false`) {
		t.Fatalf("tampered verify = %+v", res)
	}
}

func TestRecordingIndexSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	s1, err := NewRecordingStore(dir, 30)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	m := NewManagerWithRecording(s1)
	sess := m.Create()
	if _, _, err := m.Exec(sess.ID, "echo persist"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if err := m.Close(sess.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	want := s1.List()[0]

	// Reopen: index reloads, entries and pinned hash survive.
	s2, err := NewRecordingStore(dir, 30)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got := s2.List()
	if len(got) != 1 || got[0].ID != want.ID || got[0].SHA256 != want.SHA256 {
		t.Fatalf("reloaded = %+v want %+v", got, want)
	}
	if ok, _, _ := s2.Verify(want.ID); !ok {
		t.Fatal("verify must pass after restart")
	}
}

func TestRecordingCorruptIndexIsError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := NewRecordingStore(dir, 30); err == nil {
		t.Fatal("corrupt index must be an error, not silent rebuild")
	}
}

func TestRecordingReconnectFinalizesPreviousCast(t *testing.T) {
	// A transport drop recreates the session recording on reconnect: the
	// previous open cast must be finalized, never interleaved.
	s := newTestStore(t, 30)
	m := NewManagerWithRecording(s)
	sess := m.Create()
	if _, _, err := m.Exec(sess.ID, "echo first"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	// Simulate reconnect: same session id starts a new recording.
	if err := s.Start(sess.ID, ""); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if _, _, err := m.Exec(sess.ID, "echo second"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if err := m.Close(sess.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	entries := s.List()
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	for _, e := range entries {
		if e.ClosedMs == 0 || e.SHA256 == "" {
			t.Fatalf("entry not finalized: %+v", e)
		}
		if ok, reason, _ := s.Verify(e.ID); !ok {
			t.Fatalf("verify %s: %s", e.ID, reason)
		}
	}
}

// ---- 可达臂清账补用例（WP30：term.go 既有未覆盖臂 + recording.go 边界）----

func TestRecordingEdgeArms(t *testing.T) {
	s := newTestStore(t, 30)

	// 空索引文件：打开为空库，不报错（loadIndex 空文件臂）。
	if err := os.WriteFile(filepath.Join(s.Dir, "index.json"), []byte("   \n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	s2, err := NewRecordingStore(s.Dir, 30)
	if err != nil {
		t.Fatalf("empty index: %v", err)
	}
	if len(s2.List()) != 0 {
		t.Fatal("empty index must load as empty")
	}

	// Append 空输出：no-op 返回 nil（Exec 空输出命令路径）。
	m := NewManagerWithRecording(s)
	sess := m.Create()
	if _, _, err := m.Exec(sess.ID, "true"); err != nil {
		t.Fatalf("exec true: %v", err)
	}
	if err := m.Close(sess.ID); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Append 未知会话：报错（no open recording 臂）。
	if err := s.Append("ghost", "x"); err == nil {
		t.Fatal("append on unknown session must fail")
	}
	// Close 未知会话：no-op 返回 nil。
	if err := s.Close("ghost"); err != nil {
		t.Fatalf("close unknown: %v", err)
	}

	// Read 录像文件被删：报错（open err 臂）。
	sess2 := m.Create()
	if _, _, err := m.Exec(sess2.ID, "echo gone"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if err := m.Close(sess2.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	e := s.List()[0]
	_ = os.Remove(filepath.Join(s.Dir, e.File))
	if _, _, _, err := s.Read(e.ID, 0, 0); err == nil {
		t.Fatal("read with missing file must fail")
	}

	// Verify 未知 id：报错。
	if _, _, err := s.Verify("ghost"); err == nil {
		t.Fatal("verify unknown id must fail")
	}
	// rec_verify 未知 id 经 handler：错误臂（rec_verify Verify err 路径）。
	h2 := Handler(NewManagerWithRecording(s))
	if _, err := h2(map[string]any{"op": "rec_verify", "id": "ghost"}); err == nil {
		t.Fatal("handler verify unknown id must fail")
	}

	// validateCast 空文件与坏头行（经 Verify 路径）。
	sess3 := m.Create()
	if _, _, err := m.Exec(sess3.ID, "echo x"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if err := m.Close(sess3.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	e3 := s.List()[0]
	p3 := filepath.Join(s.Dir, e3.File)
	_ = os.WriteFile(p3, []byte(""), 0o600)
	if ok, reason, _ := s.Verify(e3.ID); ok || !strings.Contains(reason, "empty") {
		t.Fatalf("empty cast: ok=%v reason=%q", ok, reason)
	}
	_ = os.WriteFile(p3, []byte("garbage\n"), 0o600)
	if ok, reason, _ := s.Verify(e3.ID); ok || !strings.Contains(reason, "header") {
		t.Fatalf("bad header: ok=%v reason=%q", ok, reason)
	}
}

func TestPageArgsParsing(t *testing.T) {
	// 空字符串 → 默认值（桥下发 offset= 空值臂）。
	off, length, err := pageArgs(map[string]any{"offset": "", "length": ""})
	if err != nil || off != 0 || length != 0 {
		t.Fatalf("empty args: %d %d %v", off, length, err)
	}
	// 原生数值类型（直连 handler 测试口径）。
	off, length, err = pageArgs(map[string]any{"offset": float64(5), "length": int(6)})
	if err != nil || off != 5 || length != 6 {
		t.Fatalf("numeric args: %d %d %v", off, length, err)
	}
	off, length, err = pageArgs(map[string]any{"offset": int64(7), "length": int64(8)})
	if err != nil || off != 7 || length != 8 {
		t.Fatalf("int64 args: %d %d %v", off, length, err)
	}
	// 非法类型与非法字符串。
	if _, _, err := pageArgs(map[string]any{"offset": true}); err == nil {
		t.Fatal("bool offset must fail")
	}
	if _, _, err := pageArgs(map[string]any{"length": "abc"}); err == nil {
		t.Fatal("non-numeric length must fail")
	}
}

func TestHandlerErrorArmsAndRegister(t *testing.T) {
	m := NewManager()
	h := Handler(m)
	// reconnect 错臂（错 token）。
	if _, err := h(map[string]any{"op": "reconnect", "id": "ghost", "token": "t"}); err == nil {
		t.Fatal("reconnect unknown must fail")
	}
	// close 错臂（未知会话）。
	if _, err := h(map[string]any{"op": "close", "id": "ghost"}); err == nil {
		t.Fatal("close unknown must fail")
	}
	// exec 错臂（未知会话）。
	if _, err := h(map[string]any{"op": "exec", "id": "ghost", "command": "true"}); err == nil {
		t.Fatal("exec unknown must fail")
	}
	// Register 正常注册。
	r := registry.New()
	if err := Register(r, m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, ok := r.Get("term.manage"); !ok {
		t.Fatal("term.manage must be registered")
	}
}

func TestExecClosedSessionArmAndContainerExec(t *testing.T) {
	// Reconnect closed 臂不可经公共 API 达（Close 即删会话），但
	// 容器会话 exec 路径可达：容器名合法 → docker 不存在 → 非 ExitError 臂。
	if _, err := exec.LookPath("docker"); err == nil {
		t.Skip("docker 在位时容器 exec 会成功，本测试只验 docker 缺位臂（实弹覆盖在位臂）")
	}
	m := NewManager()
	h := Handler(m)
	res, err := h(map[string]any{"op": "attach_container", "container": "web"})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	id, _ := res.Data["id"].(string)
	if _, _, err := m.Exec(id, "echo hi"); err == nil {
		t.Fatal("container exec without docker must fail")
	}
}
