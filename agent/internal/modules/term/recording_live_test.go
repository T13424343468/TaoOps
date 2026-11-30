package term

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FR-B7-1 实弹验证：真实 shell 会话（/bin/sh 管道执行真实命令）输出落盘
// 为 asciicast v2 录像，回放逐字节比对，完整性校验与哈希钉扎复核。
// 仅在 TAOOPS_TERMREC_LIVE=1 时执行；普通单测环境静默跳过，不冒充实弹。
func TestTermRecordingLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_TERMREC_LIVE") != "1" {
		t.Skip("live-fire gated: set TAOOPS_TERMREC_LIVE=1 (run scripts/testenv/termrec-live-fire.sh)")
	}
	dir := os.Getenv("TAOOPS_TERMREC_DIR")
	if dir == "" {
		dir = "/root/workspace/.local/testenv/termrec"
	}
	store, err := NewRecordingStore(dir, 30)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	m := NewManagerWithRecording(store)

	// 1. 真实 shell 会话：三条真实命令经 /bin/sh 管道执行，输出实时落盘。
	sess := m.Create()
	t.Logf("[1] session=%s recording started at %s", sess.ID, store.Dir)

	cmds := []string{
		"echo 'live-fire termrec begin'",
		"seq 1 200 | md5sum",
		"printf 'binary\\x00bytes\\n' | od -c | head -2; uname -srm; date +'%F %T'",
	}
	var want strings.Builder
	for i, c := range cmds {
		out, code, err := m.Exec(sess.ID, c)
		if err != nil || code != 0 {
			t.Fatalf("exec %d (%s): code=%d err=%v out=%q", i, c, code, err, out)
		}
		want.WriteString(out)
		t.Logf("[2] exec #%d exit=0 bytes=%d", i, len(out))
	}
	if err := m.Close(sess.ID); err != nil {
		t.Fatalf("close: %v", err)
	}

	entries := store.List()
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	e := entries[0]
	t.Logf("[3] recording finalized: id=%s file=%s events=%d bytes=%d sha256=%s",
		e.ID, e.File, e.Events, e.Bytes, e.SHA256)

	// 2. 回放：rec_read 分页（128B 页）拼回完整 cast，逐字节与磁盘文件比对。
	path := filepath.Join(store.Dir, e.File)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read cast: %v", err)
	}
	var paged []byte
	var offset int64
	pages := 0
	for {
		page, total, sha, err := store.Read(e.ID, offset, 128)
		if err != nil {
			t.Fatalf("read page: %v", err)
		}
		paged = append(paged, page...)
		offset += int64(len(page))
		pages++
		if offset >= total {
			if sha != e.SHA256 {
				t.Fatalf("replay sha256 %s != pinned %s", sha, e.SHA256)
			}
			break
		}
	}
	if string(paged) != string(raw) {
		t.Fatalf("paged replay %d bytes != raw %d bytes", len(paged), len(raw))
	}
	t.Logf("[4] paged replay: %d pages, %d bytes, byte-identical to cast file", pages, len(paged))

	// 3. 回放内容逐字节比对：解码 asciicast 事件流 == 真实命令输出拼接。
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	var header castHeader
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil {
		t.Fatalf("header: %v", err)
	}
	if header.Version != 2 || header.Session != sess.ID {
		t.Fatalf("bad header: %+v", header)
	}
	var got strings.Builder
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev castEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("event: %v", err)
		}
		got.WriteString(ev.EventData)
	}
	if got.String() != want.String() {
		t.Fatalf("replay mismatch:\n got  %q\n want %q", got.String(), want.String())
	}
	t.Logf("[5] event-stream byte-compare: %d events, %d bytes, identical to live shell output",
		e.Events, want.Len())

	// 4. 完整性校验：原始通过；篡改输出块后必须判破。
	if ok, reason, err := store.Verify(e.ID); err != nil || !ok {
		t.Fatalf("verify fresh: ok=%v reason=%q err=%v", ok, reason, err)
	}
	t.Logf("[6] integrity verify: PASS (pinned sha256=%s)", e.SHA256)

	data, _ := os.ReadFile(path)
	idx := strings.Index(string(data), "live-fire termrec begin")
	data[idx] = 'L'
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("tamper write: %v", err)
	}
	ok, reason, err := store.Verify(e.ID)
	if err != nil || ok || !strings.Contains(reason, "sha256 mismatch") {
		t.Fatalf("tampered verify: ok=%v reason=%q err=%v", ok, reason, err)
	}
	t.Logf("[7] tamper detection: PASS (flipped 1 byte → %s)", reason)

	// 5. rec_read 输出形状（桥口径）：base64 页可解码还原。
	page, total, sha, err := store.Read(e.ID, 0, 0)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	shape := EncodeRecordingPage(page, total, sha)
	var dec struct {
		Total   int64  `json:"total"`
		Size    int    `json:"size"`
		DataB64 string `json:"data_b64"`
		SHA256  string `json:"sha256"`
	}
	if err := json.Unmarshal([]byte(shape), &dec); err != nil {
		t.Fatalf("shape: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(dec.DataB64)
	if err != nil {
		t.Fatalf("b64: %v", err)
	}
	if len(decoded) != dec.Size || dec.Total != int64(len(raw)) {
		t.Fatalf("shape mismatch: %+v", dec)
	}
	t.Logf("[8] bridge output shape: total=%d size=%d b64-decode OK", dec.Total, dec.Size)

	t.Logf("LIVE-FIRE-OK: real shell session recorded, replayed byte-identical, integrity enforced")
}
