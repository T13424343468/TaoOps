//go:build ignore

// FR-B4-1/2/6 live-fire: real chunked upload with resume (interrupt mid-way,
// query received chunks, finish the rest, assemble, byte-compare), real
// trash delete→list→restore→purge→clean, online editor large-text + markdown
// roundtrip with backup assert. Run: go run scripts/live-fire/files_extra_live_fire.go
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"taoops/agent/internal/modules/files"
)

func main() {
	fail := func(format string, args ...any) {
		fmt.Printf("LIVE-FIRE-FAIL: "+format+"\n", args...)
		os.Exit(1)
	}
	tmp, err := os.MkdirTemp("", "taoops-files-live-*")
	if err != nil {
		fail("tmp: %v", err)
	}
	defer os.RemoveAll(tmp)

	// ── FR-B4-1 chunked upload with real resume ──
	asm := files.NewAssembler(filepath.Join(tmp, "sessions"))
	uploadID := "live-upload-1"
	chunk1 := make([]byte, 1024*1024) // 1MB real payload
	chunk2 := make([]byte, 1024*1024)
	chunk3 := []byte("taoops-tail-chunk")
	for i := range chunk1 {
		chunk1[i] = byte('a' + i%26)
	}
	for i := range chunk2 {
		chunk2[i] = byte('A' + i%26)
	}
	if _, err := asm.PutChunk(uploadID, 0, chunk1, 3); err != nil {
		fail("chunk 0: %v", err)
	}
	// Simulate disconnect: only 1 of 3 chunks landed. Resume query must report it.
	got, err := asm.ReceivedChunks(uploadID)
	if err != nil || len(got) != 1 || got[0] != 0 {
		fail("resume state after interrupt: got=%v err=%v", got, err)
	}
	fmt.Println("LIVE-FIRE resume: interrupted after chunk 0, state verified")
	if _, err := asm.PutChunk(uploadID, 2, chunk3, 3); err != nil {
		fail("chunk 2: %v", err)
	}
	if _, err := asm.PutChunk(uploadID, 1, chunk2, 3); err != nil {
		fail("chunk 1: %v", err)
	}
	dest := filepath.Join(tmp, "assembled.bin")
	if err := asm.Finish(uploadID, dest); err != nil {
		fail("finish: %v", err)
	}
	onDisk, err := os.ReadFile(dest)
	if err != nil {
		fail("read assembled: %v", err)
	}
	want := append(append(append([]byte{}, chunk1...), chunk2...), chunk3...)
	if !bytes.Equal(onDisk, want) {
		fail("assembled bytes mismatch: got %d want %d", len(onDisk), len(want))
	}
	fmt.Printf("LIVE-FIRE chunked upload assembled+verified: %d bytes\n", len(onDisk))

	// ── FR-B4-2 trash: delete → list → restore → purge → clean ──
	trashRoot := filepath.Join(tmp, "work")
	if err := os.MkdirAll(trashRoot, 0o755); err != nil {
		fail("workdir: %v", err)
	}
	tr := files.NewTrash(filepath.Join(tmp, "trash"))
	doc := filepath.Join(trashRoot, "report.txt")
	if err := os.WriteFile(doc, []byte("important content"), 0o644); err != nil {
		fail("seed file: %v", err)
	}
	id, err := tr.Delete(doc)
	if err != nil {
		fail("trash delete: %v", err)
	}
	if _, err := os.Stat(doc); !os.IsNotExist(err) {
		fail("file still at origin after trash delete")
	}
	items, err := tr.List()
	if err != nil || len(items) != 1 || items[0].OriginalPath != doc {
		fail("trash list: items=%v err=%v", items, err)
	}
	if err := tr.Restore(id); err != nil {
		fail("trash restore: %v", err)
	}
	b, err := os.ReadFile(doc)
	if err != nil || string(b) != "important content" {
		fail("restored content: %v %q", err, string(b))
	}
	fmt.Println("LIVE-FIRE trash delete→restore PASS (content intact)")

	id2, err := tr.Delete(doc)
	if err != nil {
		fail("trash delete 2: %v", err)
	}
	if err := tr.Purge(id2); err != nil {
		fail("trash purge: %v", err)
	}
	for i := 0; i < 3; i++ {
		p := filepath.Join(trashRoot, fmt.Sprintf("bulk-%d.log", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("log %d", i)), 0o644); err != nil {
			fail("seed bulk: %v", err)
		}
		if _, err := tr.Delete(p); err != nil {
			fail("trash delete bulk: %v", err)
		}
	}
	// Expire retention so Clean purges everything (30-day default bypassed
	// deterministically by moving the cutoff into the future).
	tr.Retention = -time.Minute
	n, err := tr.Clean()
	if err != nil || n != 3 {
		fail("trash clean: n=%d err=%v", n, err)
	}
	if left, _ := tr.List(); len(left) != 0 {
		fail("trash not empty after clean: %d left", len(left))
	}
	fmt.Println("LIVE-FIRE trash purge + clean PASS")

	// ── FR-B4-6 editor: large text + markdown roundtrip with backup ──
	var large strings.Builder
	for i := 0; i < 25*1024; i++ {
		large.WriteString(fmt.Sprintf("line-%06d taoops editor live fire\n", i))
	}
	big := large.String() // ~1.4MB, well over one chunk, under EditMaxBytes
	bigPath := filepath.Join(trashRoot, "big.txt")
	now := time.Now()
	if err := files.WriteTextFile(bigPath, big, now); err != nil {
		fail("editor write: %v", err)
	}
	gotBig, err := files.ReadTextFile(bigPath)
	if err != nil || gotBig != big {
		fail("editor roundtrip: err=%v len=%d", err, len(gotBig))
	}
	// Overwrite → backup must appear.
	if err := files.WriteTextFile(bigPath, "v2\n", now.Add(time.Second)); err != nil {
		fail("editor overwrite: %v", err)
	}
	matches, _ := filepath.Glob(bigPath + ".bak.*")
	if len(matches) == 0 {
		fail("editor backup missing after overwrite")
	}
	mdPath := filepath.Join(trashRoot, "notes.md")
	md := "# TaoOps\n\n- **bold** works\n- 中文 Markdown 预览内容\n"
	if err := files.WriteTextFile(mdPath, md, now); err != nil {
		fail("markdown write: %v", err)
	}
	if got, _ := files.ReadTextFile(mdPath); got != md {
		fail("markdown roundtrip mismatch")
	}
	fmt.Printf("LIVE-FIRE editor large(%d bytes)+backup+markdown PASS\n", len(big))

	fmt.Println("==== files-extra live-fire: ALL PASS ====")
}
