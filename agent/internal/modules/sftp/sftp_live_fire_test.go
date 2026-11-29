package sftp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestSftpLiveFire runs the FR-B7-2 acceptance chain against a real sshd
// (WP3 testenv). Gated by TAOOPS_SFTP_LIVE=1; skipped silently otherwise.
func TestSftpLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_SFTP_LIVE") != "1" {
		t.Skip("live-fire: set TAOOPS_SFTP_LIVE=1")
	}
	script := os.Getenv("SSHD_TESTENV_SCRIPT")
	if script == "" {
		script = "../../../../../scripts/testenv/sshd-testenv.sh"
	}
	// 靶场端口：WP3 约定 19330（live-fire 不改端口，直接用）。
	const port = 19330
	keyPath := "/root/workspace/.local/testenv/sshd/client_ed25519_key"
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("live-fire: key not found at %s: %v", keyPath, err)
	}

	dir := t.TempDir()
	s := NewStore(filepath.Join(dir, "data"), filepath.Join(dir, "backup"), testKey32())
	s.Now = func() time.Time { return time.Now() }
	// Real runner: the real sftp binary against the real sshd.
	s.Runner = runExec

	// 1) 建连接（key auth）。
	p, err := s.SetConn(ConnProfile{Name: "live", Host: "127.0.0.1", Port: port,
		User: "root", AuthMode: "key", KeyPath: keyPath})
	if err != nil {
		t.Fatalf("SetConn: %v", err)
	}

	// 2) 连接测试（真实 sftp pwd 批处理）。
	if err := s.TestConn(&p); err != nil {
		t.Fatalf("TestConn: %v", err)
	}
	t.Logf("live-fire: connection test ok (real sftp -> real sshd:%d)", port)

	// 3) 真实上传：本地文件字节级比对远端。
	payload := []byte("taoops sftp live-fire " + time.Now().Format(time.RFC3339Nano))
	localUp := filepath.Join(dir, "upload.txt")
	if err := os.WriteFile(localUp, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue(p.ID, "upload", "/tmp/taoops-sftp-live.txt", localUp); err != nil {
		t.Fatalf("Enqueue upload: %v", err)
	}
	task, ran, err := s.RunNext()
	if err != nil || !ran || task.Status != "done" {
		t.Fatalf("upload run: task=%+v ran=%v err=%v", task, ran, err)
	}
	// 远端字节级比对：真实 ssh 回环 cat。
	out, err := exec.Command("ssh", "-i", keyPath, "-p", "19330",
		"-o", "StrictHostKeyChecking=accept-new",
		"root@127.0.0.1", "cat /tmp/taoops-sftp-live.txt").Output()
	if err != nil {
		t.Fatalf("remote cat: %v", err)
	}
	if !bytes.Equal(out, payload) {
		t.Fatalf("upload byte mismatch: got %q want %q", out, payload)
	}
	sum := sha256.Sum256(payload)
	t.Logf("live-fire: upload byte-identical (sha256 %s)", hex.EncodeToString(sum[:8]))

	// 4) 真实下载：远端文件拉回本地比对。
	dlDir := filepath.Join(dir, "dl")
	os.MkdirAll(dlDir, 0o755)
	localDl := filepath.Join(dlDir, "downloaded.txt")
	if _, err := s.Enqueue(p.ID, "download", "/tmp/taoops-sftp-live.txt", localDl); err != nil {
		t.Fatalf("Enqueue download: %v", err)
	}
	task, ran, err = s.RunNext()
	if err != nil || !ran || task.Status != "done" {
		t.Fatalf("download run: task=%+v ran=%v err=%v", task, ran, err)
	}
	got, err := os.ReadFile(localDl)
	if err != nil {
		t.Fatalf("read downloaded: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("download byte mismatch")
	}
	t.Log("live-fire: download byte-identical")

	// 5) 队列状态流转：取消路径（入队后取消，不执行）。
	localCancel := filepath.Join(dir, "cancel.txt")
	os.WriteFile(localCancel, []byte("x"), 0o644)
	taskC, err := s.Enqueue(p.ID, "upload", "/tmp/taoops-sftp-cancel.txt", localCancel)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(taskC.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	tasks, _ := s.ListQueue()
	for _, task := range tasks {
		if task.ID == taskC.ID && task.Status != "canceled" {
			t.Fatalf("cancel status = %q", task.Status)
		}
	}
	t.Log("live-fire: cancel path ok")

	// 6) 注入防护：元字符路径拒绝（不落盘、不执行）。
	if _, err := s.Enqueue(p.ID, "upload", "/tmp/x;id", localUp); err == nil {
		t.Fatal("expected metachar rejection")
	}
	if _, err := s.Enqueue(p.ID, "upload", "/tmp/../etc/passwd", localUp); err == nil {
		t.Fatal("expected traversal rejection")
	}
	t.Log("live-fire: injection guards reject (shell metachar + traversal)")

	// 7) 清理远端。
	exec.Command("ssh", "-i", keyPath, "-p", "19330",
		"-o", "StrictHostKeyChecking=accept-new",
		"root@127.0.0.1", "rm -f /tmp/taoops-sftp-live.txt").Run()
	t.Log("LIVE-FIRE-OK: FR-B7-2 SFTP 全链通过（真实 sftp 对真实 sshd）")
}
