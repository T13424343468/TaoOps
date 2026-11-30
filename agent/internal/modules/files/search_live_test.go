package files

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FR-B4-3 实弹验收（门控 TAOOPS_FILES_LIVE=1）：真实文件系统目录树全链。
// 根目录取 TAOOPS_SEARCH_ROOT（默认系统临时目录）。

func TestSearchLiveFire(t *testing.T) {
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
	// 幂等清理上次残留
	_ = os.RemoveAll(filepath.Join(root, ".lf-search"))
	tree := filepath.Join(root, ".lf-search")
	mk := func(rel, content string) {
		p := filepath.Join(tree, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("app/main.go", "package main\nfunc LiveFire() { println(\"live-fire-marker\") }\n")
	mk("app/util.go", "helper\n")
	mk("logs/app-2026.log", "2026-11-30 ERROR live-fire-marker in request\n")
	mk("logs/access.log", "GET /health 200\n")
	mk("README.md", "# live-fire search\n")

	// ① 按名命中
	hits, _, err := Search(context.Background(), SearchOpts{Root: tree, Name: "app-2026"})
	if err != nil {
		t.Fatalf("name search: %v", err)
	}
	if len(hits) != 1 || hits[0].Path != filepath.Join("logs", "app-2026.log") {
		t.Fatalf("name hits = %+v", hits)
	}
	t.Logf("PASS ①按名命中: %s", hits[0].Path)

	// ② 按内容命中（行号+预览真实）
	hits, _, err = Search(context.Background(), SearchOpts{Root: tree, Content: "live-fire-marker"})
	if err != nil {
		t.Fatalf("content search: %v", err)
	}
	byPath := map[string]SearchHit{}
	for _, h := range hits {
		byPath[h.Path] = h
	}
	if h, ok := byPath[filepath.Join("logs", "app-2026.log")]; !ok || h.Line != 1 || !strings.Contains(h.Preview, "ERROR live-fire-marker") {
		t.Fatalf("log hit wrong: %+v", h)
	}
	if h, ok := byPath[filepath.Join("app", "main.go")]; !ok || h.Line != 2 {
		t.Fatalf("go hit wrong: %+v", h)
	}
	t.Logf("PASS ②内容命中: %d 处（行号+预览真实）", len(hits))

	// ③ 扩展名过滤
	hits, _, err = Search(context.Background(), SearchOpts{Root: tree, Content: "live-fire-marker", Ext: ".log"})
	if err != nil || len(hits) != 1 || hits[0].Path != filepath.Join("logs", "app-2026.log") {
		t.Fatalf("ext filter: %v %+v", err, hits)
	}
	t.Log("PASS ③扩展名过滤")

	// ④ 二进制文件跳过（真实 NUL 字节落盘）
	if err := os.WriteFile(filepath.Join(tree, "blob.bin"), append([]byte{0, 1, 2}, []byte("live-fire-marker")...), 0o644); err != nil {
		t.Fatal(err)
	}
	hits, _, err = Search(context.Background(), SearchOpts{Root: tree, Content: "live-fire-marker", Ext: ".bin"})
	if err != nil || len(hits) != 0 {
		t.Fatalf("binary must be skipped: %v %+v", err, hits)
	}
	t.Log("PASS ④二进制跳过")

	// ⑤ 限流截断（真实文件数超限）
	hits, truncated, err := Search(context.Background(), SearchOpts{Root: tree, Name: "log", LimitFiles: 2})
	if err != nil || !truncated {
		t.Fatalf("limit: %v truncated=%v", err, truncated)
	}
	t.Log("PASS ⑤限流截断")

	// ⑥ 恶意扩展名归一（不越权、不报错）
	if _, _, err = Search(context.Background(), SearchOpts{Root: tree, Content: "helper", Ext: "../../etc"}); err != nil {
		t.Fatalf("malicious ext: %v", err)
	}
	t.Log("PASS ⑥恶意扩展名归一")

	// ⑦ 真实清理
	if err := os.RemoveAll(tree); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatal("cleanup failed")
	}
	t.Log("PASS ⑦清理")
}
