// agent 包补测：伪造 gRPC 客户端桩覆盖 PumpTerms / PumpLogs / tailFile /
// tailContainer 校验分支，以及 Worker.Run 退避重连、TOFU PinStore、ID 生成。
package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	pb "taoops/agent/pb"
)

// ---- 伪造双向流 ----

type fakeBidi[S, R any] struct {
	mu      sync.Mutex
	sends   []*S
	recvCh  chan *R
	done    chan struct{}
	recvErr error
}

func newFakeBidi[S, R any]() *fakeBidi[S, R] {
	return &fakeBidi[S, R]{recvCh: make(chan *R, 64), done: make(chan struct{})}
}

func (f *fakeBidi[S, R]) Send(m *S) error {
	f.mu.Lock()
	f.sends = append(f.sends, m)
	f.mu.Unlock()
	return nil
}

func (f *fakeBidi[S, R]) deliver(m *R) { f.recvCh <- m }

func (f *fakeBidi[S, R]) closeWith(err error) {
	f.recvErr = err
	close(f.done)
}

func (f *fakeBidi[S, R]) Recv() (*R, error) {
	select {
	case m := <-f.recvCh:
		return m, nil
	case <-f.done:
		return nil, f.recvErr
	}
}

func (f *fakeBidi[S, R]) sentCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sends)
}

func (f *fakeBidi[S, R]) sentData() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	for _, s := range f.sends {
		if d, ok := any(s).(interface{ GetData() []byte }); ok {
			b.Write(d.GetData())
		}
	}
	return b.String()
}

func (f *fakeBidi[S, R]) CloseSend() error { return nil }
func (f *fakeBidi[S, R]) Context() context.Context {
	return context.Background() // 桩实现：真实流上下文由调用方 streamCtx 承载
}
func (f *fakeBidi[S, R]) Header() (metadata.MD, error) {
	return nil, errors.New("no header")
}
func (f *fakeBidi[S, R]) Trailer() metadata.MD { return nil }
func (f *fakeBidi[S, R]) SendMsg(any) error    { return errors.New("unsupported") }
func (f *fakeBidi[S, R]) RecvMsg(any) error    { return errors.New("unsupported") }

// ---- 伪造 AgentServiceClient ----

type fakeClient struct {
	term *fakeBidi[pb.TermData, pb.TermData]
	logs *fakeBidi[pb.LogChunk, pb.LogControl]
}

func newFakeClient() *fakeClient {
	return &fakeClient{
		term: newFakeBidi[pb.TermData, pb.TermData](),
		logs: newFakeBidi[pb.LogChunk, pb.LogControl](),
	}
}

func (c *fakeClient) Register(ctx context.Context, in *pb.RegisterRequest, opts ...grpc.CallOption) (*pb.RegisterResponse, error) {
	return nil, errors.New("not implemented")
}
func (c *fakeClient) Heartbeat(ctx context.Context, opts ...grpc.CallOption) (grpc.BidiStreamingClient[pb.HeartbeatMsg, pb.HeartbeatAck], error) {
	return nil, errors.New("not implemented")
}
func (c *fakeClient) Dispatch(ctx context.Context, in *pb.DispatchRequest, opts ...grpc.CallOption) (*pb.DispatchResult, error) {
	return nil, errors.New("not implemented")
}
func (c *fakeClient) CommandStream(ctx context.Context, opts ...grpc.CallOption) (grpc.BidiStreamingClient[pb.DispatchResult, pb.DispatchRequest], error) {
	return nil, errors.New("not implemented")
}
func (c *fakeClient) TermStream(ctx context.Context, opts ...grpc.CallOption) (grpc.BidiStreamingClient[pb.TermData, pb.TermData], error) {
	return c.term, nil
}
func (c *fakeClient) LogStream(ctx context.Context, opts ...grpc.CallOption) (grpc.BidiStreamingClient[pb.LogChunk, pb.LogControl], error) {
	return c.logs, nil
}
func (c *fakeClient) BackupRelay(ctx context.Context, opts ...grpc.CallOption) (grpc.BidiStreamingClient[pb.RelayChunk, pb.RelayAck], error) {
	return nil, errors.New("not implemented")
}

// ---- PumpTerms ----

func TestPumpTermsEchoesShellOutput(t *testing.T) {
	fc := newFakeClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- PumpTerms(ctx, fc, "n1", func(string, ...any) {}) }()

	// 下发一条 echo，等待终端输出回流。
	fc.term.deliver(&pb.TermData{Data: []byte("echo taoops_probe_42\n")})

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(fc.term.sentData(), "taoops_probe_42") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(fc.term.sentData(), "taoops_probe_42") {
		t.Fatalf("terminal output not echoed back, got: %q", fc.term.sentData())
	}

	// 流结束（EOF）→ PumpTerms 收尾返回。
	fc.term.closeWith(io.EOF)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PumpTerms returned error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("PumpTerms did not return after stream EOF")
	}
}

// ---- PumpLogs ----

func TestPumpLogsSubscribeReplayAndUnsubscribe(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	if err := os.WriteFile(logPath, []byte("l1\nl2\nl3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	fc := newFakeClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- PumpLogs(ctx, fc, "n1", func(string, ...any) {}) }()

	// 订阅并回放尾部 2 行。
	fc.logs.deliver(&pb.LogControl{Action: "subscribe", Path: logPath, TailLines: 2})
	waitFor(t, 5*time.Second, func() bool {
		return strings.Contains(fc.logs.sentData(), "l3")
	}, "tail replay not received")

	// 追加增量，轮询推送。
	f := mustOpenAppend(t, logPath)
	f.WriteString("l4\n")
	f.Close()
	waitFor(t, 5*time.Second, func() bool {
		return strings.Contains(fc.logs.sentData(), "l4")
	}, "incremental chunk not received")

	// 退订后关闭流，PumpLogs 以 EOF 返回。
	fc.logs.deliver(&pb.LogControl{Action: "unsubscribe", Path: logPath})
	fc.logs.closeWith(io.EOF)
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("PumpLogs returned %v, want io.EOF", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("PumpLogs did not return after stream EOF")
	}
}

func TestPumpLogsRejectsRelativePath(t *testing.T) {
	fc := newFakeClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- PumpLogs(ctx, fc, "n1", func(string, ...any) {}) }()

	fc.logs.deliver(&pb.LogControl{Action: "subscribe", Path: "relative/path.log", TailLines: 10})
	waitFor(t, 5*time.Second, func() bool {
		return strings.Contains(fc.logs.sentData(), "path must be absolute")
	}, "relative path not rejected")

	fc.logs.closeWith(io.EOF)
	<-done
}

func TestPumpLogsRejectsInvalidContainerName(t *testing.T) {
	fc := newFakeClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- PumpLogs(ctx, fc, "n1", func(string, ...any) {}) }()

	fc.logs.deliver(&pb.LogControl{Action: "subscribe", Path: "bad name; rm -rf", Target: "container", TailLines: 10})
	waitFor(t, 5*time.Second, func() bool {
		return strings.Contains(fc.logs.sentData(), "invalid container name")
	}, "invalid container name not rejected")

	fc.logs.closeWith(io.EOF)
	<-done
}

// ---- tailFile 直测：增量与轮转 ----

func TestTailFileIncrementAndRotation(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "rotate.log")
	if err := os.WriteFile(logPath, []byte("a\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	chunks := make(chan string, 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go tailFile(ctx, func(c *pb.LogChunk) error { chunks <- string(c.Data); return nil },
		"n1", logPath, 0, func(string, ...any) {})

	// 等 tailFile 完成 offset 计算（越过首个 500ms ticker），再增量追加，
	// 避免追加先于 Stat 导致 offset 计成追加后大小的竞态。
	time.Sleep(700 * time.Millisecond)
	f := mustOpenAppend(t, logPath)
	f.WriteString("c\n")
	f.Close()
	waitFor(t, 5*time.Second, func() bool { return containsChunk(chunks, "c\n") }, "increment not pushed")

	// 轮转：截断重写，应从头重读。
	if err := os.WriteFile(logPath, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return containsChunk(chunks, "x\n") }, "rotation not detected")
}

func TestTailFileInvalidPath(t *testing.T) {
	chunks := make(chan string, 16)
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		tailFile(ctx, func(c *pb.LogChunk) error { chunks <- string(c.Data); return nil },
			"n1", "not/absolute", 0, func(string, ...any) {})
		close(done)
	}()
	waitFor(t, 5*time.Second, func() bool { return containsChunk(chunks, "path must be absolute") },
		"invalid path not rejected")
	<-done
}

// ---- Worker.Run：断链退避重连，ctx 取消后干净返回 ----

func TestWorkerRunReconnectsUntilCancel(t *testing.T) {
	t.Setenv("TAOOPS_INSECURE", "1")
	w := NewWorker("127.0.0.1:1", "agent-test", nil, nil, func(string, ...any) {})

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(1600 * time.Millisecond) // 越过首轮 1s 退避
		cancel()
	}()
	if err := w.Run(ctx); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

// ---- PinStore TOFU ----

func TestPinStoreTOFUAndPersistence(t *testing.T) {
	pinPath := filepath.Join(t.TempDir(), "known_hosts")
	ps := NewPinStore(pinPath)

	if !ps.Verify("ctrl.example.com", "fp-a") {
		t.Fatal("first verify should pin and return true")
	}
	if ps.Verify("ctrl.example.com", "fp-b") {
		t.Fatal("fingerprint mismatch should be rejected")
	}
	if !ps.Verify("ctrl.example.com", "fp-a") {
		t.Fatal("pinned fingerprint should still verify")
	}

	// 重新加载，固化结果应持久化。
	ps2 := NewPinStore(pinPath)
	if ps2.Verify("ctrl.example.com", "fp-b") {
		t.Fatal("reloaded store should reject mismatched fingerprint")
	}
}

func TestPinnedTLSCredentialsEmptyHost(t *testing.T) {
	if _, err := PinnedTLSCredentials(""); err == nil {
		t.Fatal("empty serverURL should error")
	}
}

func TestDialCredentialsInsecure(t *testing.T) {
	t.Setenv("TAOOPS_INSECURE", "1")
	if _, err := DialCredentials("127.0.0.1:9000"); err != nil {
		t.Fatalf("insecure dial credentials: %v", err)
	}
}

// ---- ID 与指纹 ----

func TestNewAgentIDFormat(t *testing.T) {
	id := NewAgentID()
	if len(id) != 36 || id[8] != '-' {
		t.Fatalf("bad uuid format: %s", id)
	}
	for _, pos := range []int{4, 8, 10} {
		_ = pos
	}
	if id[13] != '-' || id[18] != '-' || id[23] != '-' {
		t.Fatalf("bad uuid dashes: %s", id)
	}
	if id[14] != '4' {
		t.Fatalf("uuid version should be 4: %s", id)
	}
	if id[19] != '8' && id[19] != '9' && id[19] != 'a' && id[19] != 'b' {
		t.Fatalf("uuid variant should be 8/9/a/b: %s", id)
	}
	if id == NewAgentID() {
		t.Fatal("agent ids should be unique")
	}
}

func TestFingerprintKnownVector(t *testing.T) {
	sum := sha256.Sum256([]byte("abc"))
	want := hex.EncodeToString(sum[:])
	if got := Fingerprint([]byte("abc")); got != want {
		t.Fatalf("Fingerprint = %s, want %s", got, want)
	}
}

func TestNewSessionIDUnique(t *testing.T) {
	a, b := newSessionID(), newSessionID()
	if a == b {
		t.Fatalf("session ids should be unique: %s", a)
	}
	if len(a) < 10 {
		t.Fatalf("session id too short: %s", a)
	}
}

// ---- 辅助 ----

func waitFor(t *testing.T, d time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal(msg)
}

func containsChunk(ch <-chan string, want string) bool {
	for {
		select {
		case c := <-ch:
			if strings.Contains(c, want) {
				return true
			}
		default:
			return false
		}
	}
}

func mustOpenAppend(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	return f
}
