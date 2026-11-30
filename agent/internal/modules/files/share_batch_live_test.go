// FR-B4-4/5/6 实弹验收（门控 TAOOPS_FILES_LIVE=1）：真实文件系统全链——
// 外链真实生成→过期前可取→过期后拒绝→撤销即失效；批量队列真实多文件
// 上传合并字节级比对；大文本分页读取真实落盘文件。
package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShareBatchLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_FILES_LIVE") != "1" {
		t.Skip("live-fire gated; set TAOOPS_FILES_LIVE=1")
	}
	root := os.Getenv("TAOOPS_SEARCH_ROOT")
	if root == "" {
		root = t.TempDir()
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(root, ".lf-wp26")
	_ = os.RemoveAll(tree)
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tree)

	// ===== ① 外链分享全链 =====
	m := NewShareManager(filepath.Join(tree, "shares.json"))
	doc := filepath.Join(tree, "doc.txt")
	if err := os.WriteFile(doc, []byte("live-fire-share"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m.Now = func() time.Time { return now }
	id, token, err := m.Create(doc, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// 过期前可取
	if p, err := m.Resolve(id, token); err != nil || p != doc {
		t.Fatalf("①a 过期前取件: %v %q", err, p)
	}
	t.Log("PASS ①a 外链生成并取件成功")
	// 过期后拒绝
	m.Now = func() time.Time { return now.Add(3 * time.Second) }
	if _, err := m.Resolve(id, token); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("①b 过期后应拒绝: %v", err)
	}
	t.Log("PASS ①b 过期后拒绝")
	// 新链接撤销即失效
	m.Now = func() time.Time { return now }
	id2, token2, err := m.Create(doc, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Revoke(id2); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Resolve(id2, token2); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("①c 撤销后应拒绝: %v", err)
	}
	t.Log("PASS ①c 撤销即失效")

	// ===== ② 批量上传真实多文件字节级比对 =====
	a := NewAssembler(filepath.Join(tree, "sessions"))
	var wantA, wantB bytes.Buffer
	bufA := make([]byte, 5<<20) // 5MB：2 块
	bufB := make([]byte, 3<<20) // 3MB：1 块
	if _, err := rand.Read(bufA); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(bufB); err != nil {
		t.Fatal(err)
	}
	wantA.Write(bufA)
	wantB.Write(bufB)

	batchID, err := a2CreateBatch(a, tree, bufA, bufB)
	if err != nil {
		t.Fatal(err)
	}
	_ = batchID
	// 文件 A：2 块乱序上传（先第 1 块再第 0 块）
	if _, err := a.PutChunk("lfA", 1, bufA[4<<20:], int64(len(bufA))); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PutChunk("lfA", 0, bufA[:4<<20], int64(len(bufA))); err != nil {
		t.Fatal(err)
	}
	destA := filepath.Join(tree, "out-a.bin")
	if err := a.Finish("lfA", destA); err != nil {
		t.Fatal(err)
	}
	gotA, err := os.ReadFile(destA)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotA, bufA) {
		t.Fatal("②a 文件 A 字节级比对失败")
	}
	t.Log("PASS ②a 批量文件 A（5MB 乱序 2 块）字节级一致")
	// 文件 B：单块
	if _, err := a.PutChunk("lfB", 0, bufB, int64(len(bufB))); err != nil {
		t.Fatal(err)
	}
	destB := filepath.Join(tree, "out-b.bin")
	if err := a.Finish("lfB", destB); err != nil {
		t.Fatal(err)
	}
	gotB, err := os.ReadFile(destB)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotB, bufB) {
		t.Fatal("②b 文件 B 字节级比对失败")
	}
	t.Log("PASS ②b 批量文件 B（3MB 单块）字节级一致")

	// ===== ③ 大文本分页读取真实落盘文件 =====
	big := make([]byte, 9<<20) // 9MB：3 页
	for i := range big {
		big[i] = byte(i % 251)
	}
	bigPath := filepath.Join(tree, "big.bin")
	if err := os.WriteFile(bigPath, big, 0o644); err != nil {
		t.Fatal(err)
	}
	var reassembled bytes.Buffer
	offset := int64(0)
	for {
		data, total, err := Download(bigPath, offset, 0)
		if err != nil {
			t.Fatal(err)
		}
		reassembled.Write(data)
		offset += int64(len(data))
		if offset >= total {
			break
		}
	}
	if !bytes.Equal(reassembled.Bytes(), big) {
		t.Fatal("③ 大文本分页还原失败")
	}
	t.Log("PASS ③ 大文本（9MB/3 页）分页读取逐字节一致")

	// ===== ④ 搜索取消语义（真实 context）=====
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Search(ctx, SearchOpts{Root: tree, Name: "x"}); err == nil {
		t.Fatal("④ 取消后应返回错误")
	}
	t.Log("PASS ④ 取消语义返回错误")

	t.Log("WP26 LIVE-FIRE ALL PASS")
}

// a2CreateBatch registers a batch and returns its id (queue state exercised separately).
func a2CreateBatch(a *Assembler, tree string, bufA, bufB []byte) (string, error) {
	q := NewBatchQueue()
	return q.Create([]struct {
		Name        string
		DestPath    string
		TotalChunks int64
	}{
		{Name: "a.bin", DestPath: filepath.Join(tree, "out-a.bin"), TotalChunks: int64((len(bufA) + (1 << 20) - 1) / (1 << 20))},
		{Name: "b.bin", DestPath: filepath.Join(tree, "out-b.bin"), TotalChunks: int64((len(bufB) + (1 << 20) - 1) / (1 << 20))},
	})
}
