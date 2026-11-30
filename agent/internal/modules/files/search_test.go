package files

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taoops/agent/internal/modules/registry"
)

func mkTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mk := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("a.txt", "hello world")
	mk("b.go", "package main\nfunc Hello() {}\n")
	mk("sub/c.txt", "needle in haystack\nsecond line\n")
	mk("sub/d.log", "binary\x00data")
	mk("e.md", "# Title\nfind the NEEDLE here\n")
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestSearchByName(t *testing.T) {
	root := mkTree(t)
	hits, truncated, err := Search(context.Background(), SearchOpts{Root: root, Name: ".txt"})
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Fatal("unexpected truncation")
	}
	got := map[string]bool{}
	for _, h := range hits {
		if h.Kind != "name" {
			t.Fatalf("kind = %q, want name", h.Kind)
		}
		got[h.Path] = true
	}
	if !got["a.txt"] || !got[filepath.Join("sub", "c.txt")] {
		t.Fatalf("missing name hits: %v", hits)
	}
	if got["b.go"] {
		t.Fatalf("unexpected hit b.go")
	}
}

func TestSearchByNameCaseInsensitive(t *testing.T) {
	root := mkTree(t)
	hits, _, err := Search(context.Background(), SearchOpts{Root: root, Name: "A.TXT"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Path != "a.txt" {
		t.Fatalf("case-insensitive name match failed: %v", hits)
	}
}

func TestSearchByContent(t *testing.T) {
	root := mkTree(t)
	hits, _, err := Search(context.Background(), SearchOpts{Root: root, Content: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("want 2 content hits, got %d: %v", len(hits), hits)
	}
	byPath := map[string]SearchHit{}
	for _, h := range hits {
		if h.Kind != "content" {
			t.Fatalf("kind = %q, want content", h.Kind)
		}
		byPath[h.Path] = h
	}
	c := byPath[filepath.Join("sub", "c.txt")]
	if c.Line != 1 || !strings.Contains(c.Preview, "needle in haystack") {
		t.Fatalf("c.txt hit wrong: %+v", c)
	}
	e := byPath["e.md"]
	if e.Line != 2 || !strings.Contains(e.Preview, "NEEDLE") {
		t.Fatalf("e.md hit wrong: %+v", e)
	}
	// 二进制文件必须跳过
	for _, h := range hits {
		if strings.HasSuffix(h.Path, "d.log") {
			t.Fatalf("binary file must be skipped: %+v", h)
		}
	}
}

func TestSearchExtFilter(t *testing.T) {
	root := mkTree(t)
	hits, _, err := Search(context.Background(), SearchOpts{Root: root, Name: "", Content: "hello", Ext: ".txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Path != "a.txt" {
		t.Fatalf("ext filter failed: %v", hits)
	}
	// 无点写法等价
	hits, _, err = Search(context.Background(), SearchOpts{Root: root, Content: "hello", Ext: "txt"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("ext without dot failed: %v err=%v", hits, err)
	}
	// 非法扩展名（路径分隔符）归一为不过滤——hello 命中 a.txt 与 b.go（Hello）
	hits, _, err = Search(context.Background(), SearchOpts{Root: root, Content: "hello", Ext: "../evil"})
	if err != nil || len(hits) != 2 {
		t.Fatalf("malicious ext must be neutralized: %v err=%v", hits, err)
	}
}

func TestSearchLimitTruncates(t *testing.T) {
	root := mkTree(t)
	hits, truncated, err := Search(context.Background(), SearchOpts{Root: root, Name: "a", LimitFiles: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Fatal("want truncated=true when limit hit")
	}
	if len(hits) == 0 {
		t.Fatal("want at least one hit before truncation")
	}
}

func TestSearchContextCancel(t *testing.T) {
	root := mkTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Search(ctx, SearchOpts{Root: root, Name: "a"}); err == nil {
		t.Fatal("want error on canceled context")
	}
}

func TestSearchValidation(t *testing.T) {
	if _, _, err := Search(context.Background(), SearchOpts{Name: "x"}); err == nil {
		t.Fatal("want error when root empty")
	}
	if _, _, err := Search(context.Background(), SearchOpts{Root: "/nonexistent-dir-xyz", Name: "x"}); err == nil {
		t.Fatal("want error when root missing")
	}
	f := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Search(context.Background(), SearchOpts{Root: f, Name: "x"}); err == nil {
		t.Fatal("want error when root is a file")
	}
	if _, _, err := Search(context.Background(), SearchOpts{Root: t.TempDir()}); err == nil {
		t.Fatal("want error when both name and content empty")
	}
}

func TestSearchSkipsSymlinks(t *testing.T) {
	root := mkTree(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("hello secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	hits, _, err := Search(context.Background(), SearchOpts{Root: root, Content: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("symlinked content must not leak: %v", hits)
	}
}

func TestSearchHandler(t *testing.T) {
	root := mkTree(t)
	h := SearchHandler()
	res, err := h(map[string]any{"op": "search", "root": root, "name": ".txt"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || !strings.Contains(res.Output, `"hits"`) {
		t.Fatalf("handler output wrong: %+v", res)
	}
	if _, err := h(map[string]any{"op": "search", "root": ""}); err == nil {
		t.Fatal("want error for missing root")
	}
	if _, err := h(map[string]any{"op": "search", "root": root}); err == nil {
		t.Fatal("want error for missing query")
	}
}

func TestSearchMaxResultsCap(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < MaxResults+10; i++ {
		if err := os.WriteFile(filepath.Join(root, strings.Repeat("x", 8)+string(rune('a'+i%26))+itoa(i)+".txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hits, truncated, err := Search(context.Background(), SearchOpts{Root: root, Name: ".txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != MaxResults || !truncated {
		t.Fatalf("want cap %d truncated, got %d truncated=%v", MaxResults, len(hits), truncated)
	}
}

func TestSearchContentMaxResultsCap(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < MaxResults+5; i++ {
		if err := os.WriteFile(filepath.Join(root, itoa(i)+".txt"), []byte("needle"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hits, truncated, err := Search(context.Background(), SearchOpts{Root: root, Content: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != MaxResults || !truncated {
		t.Fatalf("content cap: want %d truncated, got %d truncated=%v", MaxResults, len(hits), truncated)
	}
}

func TestSearchDepthLimit(t *testing.T) {
	root := t.TempDir()
	// 深层目录（超过 MaxDepth）：目录被剪枝，其下文件不可达
	deep := root
	for i := 0; i < MaxDepth+3; i++ {
		deep = filepath.Join(deep, "d")
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "deep.txt"), []byte("deep needle"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 恰好在 MaxDepth 深度的文件（父目录 MaxDepth-1 层未被剪枝）：文件自身被跳过
	atLimit := root
	for i := 0; i < MaxDepth; i++ {
		atLimit = filepath.Join(atLimit, "d")
	}
	if err := os.MkdirAll(atLimit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(atLimit, "atlimit.txt"), []byte("limit needle"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 浅层对照
	if err := os.WriteFile(filepath.Join(root, "shallow.txt"), []byte("shallow needle"), 0o644); err != nil {
		t.Fatal(err)
	}
	hits, _, err := Search(context.Background(), SearchOpts{Root: root, Content: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Path != "shallow.txt" {
		t.Fatalf("want only shallow hit: %v", hits)
	}
}

func TestMatchContentPreviewTruncated(t *testing.T) {
	long := strings.Repeat("n", 300) + " needle " + strings.Repeat("x", 300)
	f := filepath.Join(t.TempDir(), "long.txt")
	if err := os.WriteFile(f, []byte(long), 0o644); err != nil {
		t.Fatal(err)
	}
	line, preview, ok := matchContent(f, "needle")
	if !ok {
		t.Fatal("want hit")
	}
	if line != 1 {
		t.Fatalf("line = %d, want 1", line)
	}
	if len(preview) != 200 {
		t.Fatalf("preview len = %d, want 200", len(preview))
	}
}

func TestMatchContentLargeBinarySkipped(t *testing.T) {
	// >8KB 且头部含 NUL：走 min(n,8192) 的 a>=b 分支，二进制判定仍生效
	big := make([]byte, 9000)
	big[0] = 1
	big[1] = 0 // NUL in first 8KB
	f := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(f, big, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := matchContent(f, "anything"); ok {
		t.Fatal("large binary file must be skipped")
	}
}

func TestRegisterSearch(t *testing.T) {
	r := registry.New()
	if err := RegisterSearch(r); err != nil {
		t.Fatal(err)
	}
	h, ok := r.Get("files.search")
	if !ok || h == nil {
		t.Fatal("files.search not registered")
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}
