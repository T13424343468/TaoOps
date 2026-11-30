package files

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTrashDeleteListRestore(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "work")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(src, "note.txt")
	if err := os.WriteFile(orig, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := NewTrash(filepath.Join(root, "trash"))
	base := time.Unix(1_700_000_000, 0)
	tr.Now = func() time.Time { return base }

	id, err := tr.Delete(orig)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(orig); !os.IsNotExist(err) {
		t.Fatal("source still exists after trash delete")
	}
	items, err := tr.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("List = %v err=%v", items, err)
	}
	if items[0].OriginalPath != orig || items[0].Name != "note.txt" || items[0].IsDir {
		t.Fatalf("item = %+v", items[0])
	}
	if items[0].DeletedAt != base.Unix() {
		t.Fatalf("deleted_at = %d", items[0].DeletedAt)
	}

	// Restore puts it back byte-identical.
	if err := tr.Restore(id); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	data, err := os.ReadFile(orig)
	if err != nil || string(data) != "hello" {
		t.Fatalf("restored = %q err=%v", string(data), err)
	}
	items, _ = tr.List()
	if len(items) != 0 {
		t.Fatalf("items after restore = %v", items)
	}
}

func TestTrashRestoreTargetExistsFails(t *testing.T) {
	root := t.TempDir()
	orig := filepath.Join(root, "a.txt")
	if err := os.WriteFile(orig, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := NewTrash(filepath.Join(root, "trash"))
	id, err := tr.Delete(orig)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	// Recreate the target so restore must refuse (no silent overwrite).
	if err := os.WriteFile(orig, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tr.Restore(id); err == nil {
		t.Fatal("restore onto existing target should fail")
	}
}

func TestTrashPurge(t *testing.T) {
	root := t.TempDir()
	orig := filepath.Join(root, "gone.txt")
	if err := os.WriteFile(orig, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := NewTrash(filepath.Join(root, "trash"))
	id, err := tr.Delete(orig)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := tr.Purge(id); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tr.Root, id)); !os.IsNotExist(err) {
		t.Fatal("purged entry still in trash dir")
	}
	if _, err := tr.List(); err != nil {
		t.Fatalf("List after purge: %v", err)
	}
	if err := tr.Purge(id); err == nil {
		t.Fatal("purge of unknown id should fail")
	}
}

func TestTrashCleanRetention(t *testing.T) {
	root := t.TempDir()
	tr := NewTrash(filepath.Join(root, "trash"))
	now := time.Unix(1_700_000_000, 0)
	tr.Now = func() time.Time { return now }

	// Two files, one old one fresh (via meta surgery on the clock).
	f1 := filepath.Join(root, "old.txt")
	f2 := filepath.Join(root, "new.txt")
	if err := os.WriteFile(f1, []byte("o"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Delete(f1); err != nil {
		t.Fatal(err)
	}
	tr.Now = func() time.Time { return now.Add(DefaultRetention + time.Hour) }
	if _, err := tr.Delete(f2); err != nil {
		t.Fatal(err)
	}
	removed, err := tr.Clean()
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	items, _ := tr.List()
	if len(items) != 1 || items[0].Name != "new.txt" {
		t.Fatalf("items after clean = %v", items)
	}
}

func TestTrashRejectsPathEscape(t *testing.T) {
	tr := NewTrash(t.TempDir())
	if _, err := tr.Delete(""); err == nil {
		t.Fatal("empty path should fail")
	}
	if _, err := tr.Delete("relative.txt"); err == nil {
		t.Fatal("relative path should fail")
	}
	if _, err := tr.Delete("/a/../b.txt"); err == nil {
		t.Fatal(".. segment should fail")
	}
	if err := tr.Restore("ghost"); err == nil {
		t.Fatal("restore unknown id should fail")
	}
}

func TestTrashCorruptedMetaStartsEmpty(t *testing.T) {
	root := t.TempDir()
	tr := NewTrash(root)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tr.MetaPath, []byte("not-json{"), 0o600); err != nil {
		t.Fatal(err)
	}
	items, err := tr.List()
	if err != nil || len(items) != 0 {
		t.Fatalf("corrupted meta should degrade to empty, got %v err=%v", items, err)
	}
}

func TestTrashMetaAsDirFails(t *testing.T) {
	root := t.TempDir()
	tr := NewTrash(root)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	// 元数据路径是目录：读失败（非 NotExist）、写 tmp 失败，均应报错不静默
	if err := os.MkdirAll(tr.MetaPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.List(); err == nil {
		t.Fatal("List with dir-as-meta should fail")
	}
	orig := filepath.Join(root, "x.txt")
	if err := os.WriteFile(orig, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Delete(orig); err == nil {
		t.Fatal("Delete with unwritable meta should fail")
	}
	// 清理失败：RemoveAll 前写元数据失败
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("k"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr2 := NewTrash(filepath.Join(root, "trash2"))
	if err := os.MkdirAll(tr2.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tr2.MetaPath+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := tr2.Delete(filepath.Join(root, "keep.txt")); err == nil {
		t.Fatal("Delete with blocked tmp should fail")
	}
}

func TestTrashDeleteNonexistent(t *testing.T) {
	tr := NewTrash(t.TempDir())
	if _, err := tr.Delete("/nonexistent/path/file.txt"); err == nil {
		t.Fatal("delete of nonexistent path should fail")
	}
}

func TestTrashErrorBranches(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.txt")
	if err := os.WriteFile(src, []byte("v"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Delete: MkdirAll(Root) fails when the trash root sits under a
	// dangling symlink.
	dangling := filepath.Join(root, "dangling")
	if err := os.Symlink(filepath.Join(root, "no-such-target"), dangling); err != nil {
		t.Fatal(err)
	}
	tr1 := NewTrash(filepath.Join(dangling, "trash"))
	if _, err := tr1.Delete(src); err == nil {
		t.Fatal("delete with dangling trash-root parent should fail")
	}

	// Delete: Rename fails when moving a directory into its own
	// subtree (the trash root lives inside the deleted directory).
	workDir := filepath.Join(root, "workdir")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tr2 := NewTrash(filepath.Join(workDir, "trash"))
	if _, err := tr2.Delete(workDir); err == nil {
		t.Fatal("rename of a dir into its own subdir should fail")
	}

	// List: the sort closure runs once the bin holds two entries.
	tr3 := NewTrash(filepath.Join(root, "trash3"))
	if err := os.MkdirAll(tr3.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal([]TrashItem{
		{ID: "b.2", OriginalPath: "/b", Name: "b", DeletedAt: 200},
		{ID: "a.1", OriginalPath: "/a", Name: "a", DeletedAt: 100},
	})
	if err := os.WriteFile(tr3.MetaPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := tr3.List()
	if err != nil || len(got) != 2 || got[0].ID != "a.1" || got[1].ID != "b.2" {
		t.Fatalf("list sort = %v err=%v", got, err)
	}

	// Restore / Purge / Clean: readMeta failure (meta path is a dir).
	tr4 := NewTrash(filepath.Join(root, "trash4"))
	if err := os.MkdirAll(tr4.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tr4.MetaPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := tr4.Restore("x"); err == nil {
		t.Fatal("restore with unreadable meta should fail")
	}
	if err := tr4.Purge("x"); err == nil {
		t.Fatal("purge with unreadable meta should fail")
	}
	if _, err := tr4.Clean(); err == nil {
		t.Fatal("clean with unreadable meta should fail")
	}

	// Purge: unknown id over a non-empty bin (kept-append branch).
	tr5 := NewTrash(filepath.Join(root, "trash5"))
	if err := os.MkdirAll(tr5.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ = json.Marshal([]TrashItem{{ID: "real.1", OriginalPath: "/r", Name: "r", DeletedAt: 1}})
	if err := os.WriteFile(tr5.MetaPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tr5.Purge("ghost.9"); err == nil {
		t.Fatal("purge of unknown id should fail")
	}

	// Clean: expired entry removed, then the metadata write-back is
	// blocked because the tmp path is occupied by a directory.
	tr6 := NewTrash(filepath.Join(root, "trash6"))
	now := time.Unix(1_700_000_000, 0)
	tr6.Now = func() time.Time { return now }
	old6 := filepath.Join(root, "old6.txt")
	if err := os.WriteFile(old6, []byte("o"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tr6.Delete(old6); err != nil {
		t.Fatal(err)
	}
	tr6.Now = func() time.Time { return now.Add(DefaultRetention + time.Hour) }
	if err := os.MkdirAll(tr6.MetaPath+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	n, err := tr6.Clean()
	if err == nil || n != 1 {
		t.Fatalf("clean with blocked tmp: n=%d err=%v", n, err)
	}

	// readMeta: empty journal degrades to an empty bin.
	tr7 := NewTrash(filepath.Join(root, "trash7"))
	if err := os.MkdirAll(tr7.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tr7.MetaPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := tr7.List(); err != nil || len(got) != 0 {
		t.Fatalf("empty meta: %v err=%v", got, err)
	}
	// readMeta: JSON null unmarshals to a nil slice and is patched up.
	if err := os.WriteFile(tr7.MetaPath, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := tr7.List(); err != nil || len(got) != 0 {
		t.Fatalf("null meta: %v err=%v", got, err)
	}
}

func TestDownloadNonexistentFile(t *testing.T) {
	if _, _, err := Download("/nonexistent/file.bin", 0, 10); err == nil {
		t.Fatal("download of nonexistent file should fail")
	}
}

func TestTrashRestoreMissingEntryAndBadParent(t *testing.T) {
	root := t.TempDir()
	tr := NewTrash(filepath.Join(root, "trash"))
	if err := os.MkdirAll(tr.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	// 手工构造元数据：条目文件已从回收站目录丢失 → Rename 失败
	items := []TrashItem{{ID: "ghost.1", OriginalPath: filepath.Join(root, "g.txt"), Name: "g.txt", DeletedAt: 1}}
	data, _ := json.Marshal(items)
	if err := os.WriteFile(tr.MetaPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tr.Restore("ghost.1"); err == nil {
		t.Fatal("restore of missing trash file should fail")
	}
	// 原路径父目录是悬空符号链接 → MkdirAll 失败
	f := filepath.Join(root, "real.txt")
	if err := os.WriteFile(f, []byte("v"), 0o644); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(root, "dangling")
	if err := os.Symlink(filepath.Join(root, "no-such-target"), dangling); err != nil {
		t.Fatal(err)
	}
	id, err := tr.Delete(f)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	items2 := []TrashItem{{ID: id, OriginalPath: filepath.Join(dangling, "sub", "real.txt"), Name: "real.txt", DeletedAt: 1}}
	data2, _ := json.Marshal(items2)
	if err := os.WriteFile(tr.MetaPath, data2, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tr.Restore(id); err == nil {
		t.Fatal("restore under dangling-symlink parent should fail")
	}
}

func TestDownloadPaging(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "blob.bin")
	content := []byte(strings.Repeat("ABCDEF", 1000)) // 6000 bytes
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	// Page 1
	data, total, err := Download(p, 0, 2500)
	if err != nil || total != 6000 {
		t.Fatalf("page1: len=%d total=%d err=%v", len(data), total, err)
	}
	if string(data) != string(content[:2500]) {
		t.Fatal("page1 bytes mismatch")
	}
	// Page 2 (offset mid-file)
	data, _, err = Download(p, 2500, 2500)
	if err != nil || string(data) != string(content[2500:5000]) {
		t.Fatalf("page2: err=%v", err)
	}
	// Tail page (short read)
	data, _, err = Download(p, 5000, 2500)
	if err != nil || len(data) != 1000 || string(data) != string(content[5000:]) {
		t.Fatalf("tail: len=%d err=%v", len(data), err)
	}
	// Default length caps at DownloadChunkCap (needs a file larger than the cap)
	big := filepath.Join(root, "big.bin")
	if err := os.WriteFile(big, make([]byte, DownloadChunkCap+100), 0o644); err != nil {
		t.Fatal(err)
	}
	data, _, err = Download(big, 0, 0)
	if err != nil || int64(len(data)) != DownloadChunkCap {
		t.Fatalf("default cap: len=%d err=%v", len(data), err)
	}
	// Out-of-range offset
	if _, _, err := Download(p, 6001, 10); err == nil {
		t.Fatal("offset beyond total should fail")
	}
	if _, _, err := Download(p, -1, 10); err == nil {
		t.Fatal("negative offset should fail")
	}
	// Relative path rejected
	if _, _, err := Download("rel.bin", 0, 10); err == nil {
		t.Fatal("relative path should fail")
	}
}

func TestEncodeDownloadRoundTrip(t *testing.T) {
	payload := []byte{0x00, 0x01, 0xFE, 0xFF, 'h', 'i'}
	out := EncodeDownload(payload, 6)
	var v struct {
		Total   int64  `json:"total"`
		Size    int    `json:"size"`
		DataB64 string `json:"data_b64"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if v.Total != 6 || v.Size != len(payload) {
		t.Fatalf("v = %+v", v)
	}
	got, err := base64.StdEncoding.DecodeString(v.DataB64)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("roundtrip = %q err=%v", got, err)
	}
}

func TestHandlerDownloadAndTrashOps(t *testing.T) {
	root := t.TempDir()
	a := NewAssembler(filepath.Join(root, "sessions"))
	tr := NewTrash(filepath.Join(root, "trash"))
	filesH := Handler(a)
	trashH := TrashHandler(tr)

	p := filepath.Join(root, "doc.txt")
	if err := os.WriteFile(p, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}

	// download op
	res, err := filesH(map[string]any{"op": "download", "path": p, "offset": int64(0), "length": int64(0)})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("download: %v %+v", err, res)
	}
	if !strings.Contains(res.Output, `"total":7`) || !strings.Contains(res.Output, "cGF5bG9hZA==") {
		t.Fatalf("download output = %q", res.Output)
	}

	// chunk_b64 op (binary-safe upload path)
	b64 := base64.StdEncoding.EncodeToString([]byte("BIN\x00ARY"))
	res, err = filesH(map[string]any{"op": "chunk_b64", "id": "b64u", "index": int64(0), "total": int64(7), "data": b64})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("chunk_b64: %v %+v", err, res)
	}
	res, err = filesH(map[string]any{"op": "finish", "id": "b64u", "dest": filepath.Join(root, "bin-out.bin")})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("finish b64: %v %+v", err, res)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "bin-out.bin")); string(got) != "BIN\x00ARY" {
		t.Fatalf("b64 assembled = %q", got)
	}
	// invalid base64 rejected
	if _, err := filesH(map[string]any{"op": "chunk_b64", "id": "bad", "index": int64(0), "total": int64(1), "data": "!!!"}); err == nil {
		t.Fatal("invalid base64 chunk should fail")
	}

	// trash_delete via handler
	res, err = trashH(map[string]any{"op": "trash_delete", "path": p})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("trash_delete: %v %+v", err, res)
	}
	id := res.Output
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("file still present after trash_delete")
	}

	// trash_list
	res, err = trashH(map[string]any{"op": "trash_list"})
	if err != nil || !strings.Contains(res.Output, `"doc.txt"`) {
		t.Fatalf("trash_list: %v %q", err, res.Output)
	}

	// trash_restore
	res, err = trashH(map[string]any{"op": "trash_restore", "id": id})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("trash_restore: %v %+v", err, res)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("restored file missing: %v", err)
	}

	// unknown trash op
	if _, err := trashH(map[string]any{"op": "nope"}); err == nil {
		t.Fatal("unknown trash op should fail")
	}
	// clean on empty bin
	res, err = trashH(map[string]any{"op": "trash_clean"})
	if err != nil || !strings.Contains(res.Output, "removed 0") {
		t.Fatalf("trash_clean: %v %q", err, res.Output)
	}
}
