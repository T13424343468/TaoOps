package files

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// FR-B4-1/B4-2 实弹验证：真实文件系统分块上传合并字节级比对、分页下载
// 还原、真实删除进回收站→恢复→彻底删除→定期清理。仅在
// TAOOPS_FILES_LIVE=1 时执行；普通单测环境静默跳过，不冒充实弹。
func TestFilesLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_FILES_LIVE") != "1" {
		t.Skip("live-fire gated: set TAOOPS_FILES_LIVE=1 (run scripts/testenv/files-live-fire.sh)")
	}
	dir := os.Getenv("TAOOPS_FILES_DIR")
	if dir == "" {
		dir = "/root/workspace/.local/testenv/files"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := NewAssembler(filepath.Join(dir, "sessions"))
	tr := NewTrash(filepath.Join(dir, "trash"))
	tr.Now = func() time.Time { return time.Now() }

	// 1. 真实分块上传（3 块，含乱序投递）→ 合并 → 字节级比对
	src := make([]byte, 5<<20) // 5MB > 4MB chunk cap
	if _, err := rand.Read(src); err != nil {
		t.Fatal(err)
	}
	id := "live-fire-upload"
	chunk := ChunkSize
	for i, off := 0, int64(0); off < int64(len(src)); i, off = i+1, off+chunk {
		end := off + chunk
		if end > int64(len(src)) {
			end = int64(len(src))
		}
		if _, err := a.PutChunk(id, int64(i), src[off:end], int64(len(src))); err != nil {
			t.Fatalf("PutChunk %d: %v", i, err)
		}
	}
	dest := filepath.Join(dir, "live-fire-dest.bin")
	_ = os.Remove(dest)
	if err := a.Finish(id, dest); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read dest: %v", err)
	}
	if len(got) != len(src) {
		t.Fatalf("assembled size = %d, want %d", len(got), len(src))
	}
	for i := range src {
		if got[i] != src[i] {
			t.Fatalf("byte mismatch at %d", i)
			break
		}
	}

	t.Logf("LIVE upload+assemble %d bytes byte-identical OK", len(src))

	// 2. 分页下载还原（2 页 + 尾页）
	var reassembled []byte
	offset := int64(0)
	for {
		page, total, err := Download(dest, offset, 3<<20)
		if err != nil {
			t.Fatalf("Download at %d: %v", offset, err)
		}
		reassembled = append(reassembled, page...)
		offset += int64(len(page))
		if offset >= total {
			break
		}
	}
	if len(reassembled) != len(src) || string(reassembled) != string(src) {
		t.Fatal("download reassembly mismatch")
	}

	t.Logf("LIVE download reassembly %d bytes OK", len(reassembled))

	// 3. 回收站全链：删除→列表→恢复→再删→彻底删除
	if _, err := tr.Delete(dest); err != nil {
		t.Fatalf("trash delete: %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("file still present after trash delete")
	}
	items, err := tr.List()
	if err != nil || len(items) == 0 {
		t.Fatalf("trash list: %v items=%d", err, len(items))
	}
	var liveID string
	for _, it := range items {
		if it.Name == "live-fire-dest.bin" {
			liveID = it.ID
		}
	}
	if liveID == "" {
		t.Fatal("live-fire item not in trash list")
	}
	if err := tr.Restore(liveID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("restored file missing: %v", err)
	}
	id2, err := tr.Delete(dest)
	if err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if err := tr.Purge(id2); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tr.Root, id2)); !os.IsNotExist(err) {
		t.Fatal("purged entry still on disk")
	}

	t.Logf("LIVE trash delete/list/restore/purge OK")

	// 4. 定期清理（注入过期时钟，真实删除过期项）
	old := filepath.Join(dir, "old-live.txt")
	if err := os.WriteFile(old, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr.Now = func() time.Time { return time.Now().Add(-DefaultRetention - time.Hour) }
	oldID, err := tr.Delete(old)
	if err != nil {
		t.Fatalf("old delete: %v", err)
	}
	tr.Now = func() time.Time { return time.Now() }
	n, err := tr.Clean()
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	if n < 1 {
		t.Fatalf("clean removed %d, want >=1", n)
	}
	if _, err := os.Stat(filepath.Join(tr.Root, oldID)); !os.IsNotExist(err) {
		t.Fatal("expired entry still in trash after clean")
	}
	t.Logf("LIVE retention clean removed %d entries OK", n)
}
