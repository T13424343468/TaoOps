package files

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taoops/agent/internal/modules/registry"
)

func TestShareCreateAndResolve(t *testing.T) {
	dir := t.TempDir()
	m := NewShareManager(filepath.Join(dir, "shares.json"))
	src := filepath.Join(dir, "data.txt")
	if err := os.WriteFile(src, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	id, token, err := m.Create(src, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if id == "" || len(token) != ShareTokenBytes*2 {
		t.Fatalf("id/token wrong: %q %q", id, token)
	}
	got, err := m.Resolve(id, token)
	if err != nil || got != src {
		t.Fatalf("resolve: %v %q", err, got)
	}
	// 落盘的是哈希，不是明文 token
	b, _ := os.ReadFile(m.MetaPath)
	if strings.Contains(string(b), token) {
		t.Fatal("raw token must not be persisted")
	}
}

func TestShareTokenUnpredictable(t *testing.T) {
	dir := t.TempDir()
	m := NewShareManager(filepath.Join(dir, "s.json"))
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		_, token, err := m.Create(src, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if seen[token] {
			t.Fatal("token repeated — entropy failure")
		}
		seen[token] = true
	}
}

func TestShareExpiry(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1700000000, 0)
	m := NewShareManager(filepath.Join(dir, "s.json"))
	m.Now = func() time.Time { return now }
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	id, token, err := m.Create(src, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// 过期前可取
	if _, err := m.Resolve(id, token); err != nil {
		t.Fatalf("before expiry: %v", err)
	}
	// 时钟前进 61 秒
	m.Now = func() time.Time { return now.Add(61 * time.Second) }
	if _, err := m.Resolve(id, token); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("want expired error, got %v", err)
	}
}

func TestShareRevoke(t *testing.T) {
	dir := t.TempDir()
	m := NewShareManager(filepath.Join(dir, "s.json"))
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	id, token, err := m.Create(src, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Revoke(id); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Resolve(id, token); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("want revoked error, got %v", err)
	}
	// 未知 id 撤销报错
	if err := m.Revoke("nope"); err == nil {
		t.Fatal("want error revoking unknown id")
	}
}

func TestShareTokenMismatchAndUnknown(t *testing.T) {
	dir := t.TempDir()
	m := NewShareManager(filepath.Join(dir, "s.json"))
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	id, token, err := m.Create(src, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Resolve(id, token+"x"); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("want mismatch error, got %v", err)
	}
	if _, err := m.Resolve("ghost", token); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("want not-found error, got %v", err)
	}
	if _, err := m.Resolve("", ""); err == nil {
		t.Fatal("want error for empty id/token")
	}
}

func TestShareValidation(t *testing.T) {
	dir := t.TempDir()
	m := NewShareManager(filepath.Join(dir, "s.json"))
	// 相对路径拒绝
	if _, _, err := m.Create("relative.txt", time.Hour); err == nil {
		t.Fatal("want error for relative path")
	}
	// 穿越拒绝
	if _, _, err := m.Create(dir+"/../escape.txt", time.Hour); err == nil {
		t.Fatal("want error for .. traversal")
	}
	// 目录拒绝
	if _, _, err := m.Create(dir, time.Hour); err == nil {
		t.Fatal("want error for directory")
	}
	// 不存在拒绝
	if _, _, err := m.Create(filepath.Join(dir, "ghost.txt"), time.Hour); err == nil {
		t.Fatal("want error for missing file")
	}
	// TTL 封顶
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	id, _, err := m.Create(src, 365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	recs, _ := m.List()
	for _, r := range recs {
		if r.ID == id && r.ExpiresAt-r.CreatedAt > int64(ShareMaxTTL/time.Second) {
			t.Fatalf("TTL not capped: %d", r.ExpiresAt-r.CreatedAt)
		}
	}
	// 共享文件被删后不可取
	id2, token2, err := m.Create(src, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Resolve(id2, token2); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("want unavailable error, got %v", err)
	}
}

func TestShareListNeverExposesToken(t *testing.T) {
	dir := t.TempDir()
	m := NewShareManager(filepath.Join(dir, "s.json"))
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, token, err := m.Create(src, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(recs)
	// 明文 token 绝不出现；哈希仅允许出现在其归属记录的 token_hash 字段内
	if strings.Contains(string(b), token) {
		t.Fatal("list must not leak raw token")
	}
	// 哈希只允许作为 token_hash 字段值出现（JSON 键值对），不允许出现在其他任何位置
	hash := hashToken(token)
	idx := strings.Index(string(b), hash)
	if idx < 0 {
		t.Fatal("expected token_hash persisted")
	}
	rest := string(b)[:idx] + string(b)[idx+len(hash):]
	if strings.Contains(rest, hash) {
		t.Fatal("hash must appear only once (its own token_hash field)")
	}
}

func TestShareHandler(t *testing.T) {
	dir := t.TempDir()
	m := NewShareManager(filepath.Join(dir, "s.json"))
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := ShareHandler(m)
	res, err := h(map[string]any{"op": "share_create", "path": src, "ttl_seconds": int64(60)})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("create: %v %+v", err, res)
	}
	var created struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(res.Output), &created); err != nil {
		t.Fatal(err)
	}
	res, err = h(map[string]any{"op": "share_resolve", "id": created.ID, "token": created.Token})
	if err != nil || res.Output != src {
		t.Fatalf("resolve: %v %q", err, res.Output)
	}
	if _, err := h(map[string]any{"op": "share_resolve", "id": created.ID, "token": "bad"}); err == nil {
		t.Fatal("want error for bad token")
	}
	if _, err := h(map[string]any{"op": "share_revoke", "id": created.ID}); err != nil {
		t.Fatal(err)
	}
	res, err = h(map[string]any{"op": "share_list"})
	if err != nil || !strings.Contains(res.Output, `"shares"`) {
		t.Fatalf("list: %v %q", err, res.Output)
	}
	if _, err := h(map[string]any{"op": "share_nope"}); err == nil {
		t.Fatal("want error for unknown op")
	}
	if _, err := h(map[string]any{"op": "share_create", "path": "relative"}); err == nil {
		t.Fatal("want error for relative path")
	}
}

func TestShareCorruptMeta(t *testing.T) {
	dir := t.TempDir()
	meta := filepath.Join(dir, "s.json")
	m := NewShareManager(meta)
	if err := os.WriteFile(meta, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.List(); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("want corrupted error, got %v", err)
	}
	if _, _, err := m.Create(filepath.Join(dir, "x.txt"), time.Hour); err == nil {
		t.Fatal("want error creating over corrupted meta")
	}
	if err := m.Revoke("any"); err == nil {
		t.Fatal("want error revoking over corrupted meta")
	}
	if _, err := m.Resolve("any", "tok"); err == nil {
		t.Fatal("want error resolving over corrupted meta")
	}
}

func TestShareCreateDefaultTTL(t *testing.T) {
	dir := t.TempDir()
	m := NewShareManager(filepath.Join(dir, "s.json"))
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	id, _, err := m.Create(src, 0)
	if err != nil {
		t.Fatal(err)
	}
	recs, _ := m.List()
	for _, r := range recs {
		if r.ID == id && r.ExpiresAt-r.CreatedAt != int64(time.Hour/time.Second) {
			t.Fatalf("default TTL wrong: %d", r.ExpiresAt-r.CreatedAt)
		}
	}
}

func TestShareWriteMetaTmpFailure(t *testing.T) {
	dir := t.TempDir()
	meta := filepath.Join(dir, "s.json")
	m := NewShareManager(meta)
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// tmp 路径被目录占用 → WriteFile 失败
	if err := os.Mkdir(meta+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Create(src, time.Hour); err == nil {
		t.Fatal("want error when tmp path blocked")
	}
}

func TestShareHandlerErrorArms(t *testing.T) {
	dir := t.TempDir()
	m := NewShareManager(filepath.Join(dir, "s.json"))
	h := ShareHandler(m)
	// share_create：目录拒绝
	if _, err := h(map[string]any{"op": "share_create", "path": dir, "ttl_seconds": int64(60)}); err == nil {
		t.Fatal("want error sharing directory")
	}
	// share_revoke：未知 id
	if _, err := h(map[string]any{"op": "share_revoke", "id": "ghost"}); err == nil {
		t.Fatal("want error revoking unknown")
	}
	// share_list：损坏元数据
	if err := os.WriteFile(m.MetaPath, []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h(map[string]any{"op": "share_list"}); err == nil {
		t.Fatal("want error listing corrupted meta")
	}
}

func TestBatchHandlerErrorArms(t *testing.T) {
	q := NewBatchQueue()
	h := BatchHandler(q)
	if _, err := h(map[string]any{"op": "batch_start", "batch_id": "ghost", "index": int64(0)}); err == nil {
		t.Fatal("want error starting unknown batch")
	}
	if _, err := h(map[string]any{"op": "batch_progress", "batch_id": "ghost", "index": int64(0), "received": int64(1)}); err == nil {
		t.Fatal("want error progressing unknown batch")
	}
	if _, err := h(map[string]any{"op": "batch_complete", "batch_id": "ghost", "index": int64(0)}); err == nil {
		t.Fatal("want error completing unknown batch")
	}
	if _, err := h(map[string]any{"op": "batch_fail", "batch_id": "ghost", "index": int64(0), "reason": "x"}); err == nil {
		t.Fatal("want error failing unknown batch")
	}
	if _, err := h(map[string]any{"op": "batch_create", "files": "[]"}); err == nil {
		t.Fatal("want error for empty batch create")
	}
	// batch_fail 成功臂
	batchID2, _ := q.Create([]struct {
		Name        string
		DestPath    string
		TotalChunks int64
	}{{Name: "a", DestPath: "/a", TotalChunks: 1}})
	if _, err := h(map[string]any{"op": "batch_fail", "batch_id": batchID2, "index": int64(0), "reason": "boom"}); err != nil {
		t.Fatal(err)
	}
}

func TestBatchStartUnknownBatchIndexArm(t *testing.T) {
	q := NewBatchQueue()
	batchID, _ := q.Create([]struct {
		Name        string
		DestPath    string
		TotalChunks int64
	}{{Name: "a", DestPath: "/a", TotalChunks: 1}})
	if _, err := q.Start(batchID, 99); err == nil {
		t.Fatal("want error for out-of-range start index")
	}
}

func TestRegisterShare(t *testing.T) {
	r := registry.New()
	if err := RegisterShare(r, NewShareManager(filepath.Join(t.TempDir(), "s.json"))); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("files.share"); !ok {
		t.Fatal("files.share not registered")
	}
}

func TestBatchQueueLifecycle(t *testing.T) {
	q := NewBatchQueue()
	batchID, err := q.Create([]struct {
		Name        string
		DestPath    string
		TotalChunks int64
	}{
		{Name: "a.txt", DestPath: "/tmp/a.txt", TotalChunks: 2},
		{Name: "b.txt", DestPath: "/tmp/b.txt", TotalChunks: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 初始 queued
	items, err := q.Status(batchID)
	if err != nil || items[0].Status != BatchQueued || items[1].Status != BatchQueued {
		t.Fatalf("initial: %v %+v", err, items)
	}
	// start -> running
	uploadID, err := q.Start(batchID, 0)
	if err != nil || uploadID == "" {
		t.Fatalf("start: %v %q", err, uploadID)
	}
	// 重复 start 拒绝
	if _, err := q.Start(batchID, 0); err == nil {
		t.Fatal("want error re-starting running item")
	}
	// progress
	if err := q.Progress(batchID, 0, 1); err != nil {
		t.Fatal(err)
	}
	// complete
	if err := q.Complete(batchID, 0); err != nil {
		t.Fatal(err)
	}
	// fail 第二个
	if err := q.Fail(batchID, 1, "disk full"); err != nil {
		t.Fatal(err)
	}
	items, _ = q.Status(batchID)
	if items[0].Status != BatchDone || items[1].Status != BatchFailed || items[1].Error != "disk full" {
		t.Fatalf("final: %+v", items)
	}
	// failed 项可重试 start
	if _, err := q.Start(batchID, 1); err != nil {
		t.Fatalf("failed item restart: %v", err)
	}
}

func TestBatchQueueValidation(t *testing.T) {
	q := NewBatchQueue()
	if _, err := q.Create(nil); err == nil {
		t.Fatal("want error for empty batch")
	}
	if _, err := q.Create([]struct {
		Name        string
		DestPath    string
		TotalChunks int64
	}{{Name: "", DestPath: "/x", TotalChunks: 1}}); err == nil {
		t.Fatal("want error for missing name")
	}
	if _, err := q.Status("ghost"); err == nil {
		t.Fatal("want error for unknown batch")
	}
	batchID, _ := q.Create([]struct {
		Name        string
		DestPath    string
		TotalChunks int64
	}{{Name: "a", DestPath: "/a", TotalChunks: 1}})
	if err := q.Progress(batchID, 9, 0); err == nil {
		t.Fatal("want error for out-of-range index")
	}
	if err := q.Complete(batchID, 9); err == nil {
		t.Fatal("want error completing out-of-range index")
	}
	if _, err := q.Start("ghost", 0); err == nil {
		t.Fatal("want error starting unknown batch")
	}
}

func TestBatchHandler(t *testing.T) {
	q := NewBatchQueue()
	h := BatchHandler(q)
	filesJSON := `[{"Name":"a.txt","DestPath":"/tmp/a.txt","TotalChunks":1}]`
	res, err := h(map[string]any{"op": "batch_create", "files": filesJSON})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("create: %v %+v", err, res)
	}
	batchID := res.Output
	if _, err := h(map[string]any{"op": "batch_start", "batch_id": batchID, "index": int64(0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := h(map[string]any{"op": "batch_progress", "batch_id": batchID, "index": int64(0), "received": int64(1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := h(map[string]any{"op": "batch_complete", "batch_id": batchID, "index": int64(0)}); err != nil {
		t.Fatal(err)
	}
	res, err = h(map[string]any{"op": "batch_status", "batch_id": batchID})
	if err != nil || !strings.Contains(res.Output, `"done"`) {
		t.Fatalf("status: %v %q", err, res.Output)
	}
	if _, err := h(map[string]any{"op": "batch_create", "files": "not-json"}); err == nil {
		t.Fatal("want error for invalid files payload")
	}
	if _, err := h(map[string]any{"op": "batch_nope"}); err == nil {
		t.Fatal("want error for unknown op")
	}
	if _, err := h(map[string]any{"op": "batch_status", "batch_id": "ghost"}); err == nil {
		t.Fatal("want error for unknown batch")
	}
}

func TestRegisterBatch(t *testing.T) {
	r := registry.New()
	if err := RegisterBatch(r, NewBatchQueue()); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("files.batch"); !ok {
		t.Fatal("files.batch not registered")
	}
}

func TestEncodeBatch(t *testing.T) {
	s := EncodeBatch([]BatchItem{{BatchID: "b1", Name: "a", Status: BatchDone}})
	if !strings.Contains(s, `"batch"`) || !strings.Contains(s, `"done"`) {
		t.Fatalf("encode: %q", s)
	}
}
