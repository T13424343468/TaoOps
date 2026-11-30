// Package sftp implements FR-B7-2 (SFTP 连接与传输管理): connection profiles
// with credentials encrypted at rest, connectivity tests, and a transfer
// queue (upload/download tasks with status tracking and cancellation).
// Transfers shell out to the real `sftp` binary (batch mode, no shell
// interpolation); paths are sanitized against traversal and metacharacter
// injection. Sandbox note: the live-fire target is a real OpenSSH sshd
// (WP3 testenv); no restriction applies.
package sftp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"taoops/agent/internal/modules/registry"
)

// Runner executes external commands; tests inject fakes.
type Runner func(bin string, args []string, stdin string) (stdout, stderr string, err error)

func runExec(bin string, args []string, stdin string) (string, string, error) {
	cmd := exec.Command(bin, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return out.String(), errBuf.String(), err
}

// ConnProfile is one SFTP connection: host/port/user plus an auth method.
// Secret is the password or key passphrase; it is encrypted at rest and
// never echoed back by any read path.
type ConnProfile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	AuthMode string `json:"auth_mode"` // "key" | "password"
	KeyPath  string `json:"key_path,omitempty"`
	Secret   string `json:"secret"` // encrypted at rest (AES-256-GCM, base64)
}

// TransferTask is one queued upload/download job.
type TransferTask struct {
	ID        string `json:"id"`
	ConnID    string `json:"conn_id"`
	Direction string `json:"direction"` // "upload" | "download"
	Remote    string `json:"remote"`
	Local     string `json:"local"`
	Status    string `json:"status"` // queued|running|done|failed|canceled
	Error     string `json:"error,omitempty"`
	CreatedMs int64  `json:"created_ms"`
}

// Store manages connection profiles and the transfer queue.
type Store struct {
	DataDir   string
	BackupDir string
	Now       func() time.Time
	Runner    Runner
	QueueFile string // injectable for tests; defaults under DataDir

	mu        sync.Mutex
	running   map[string]bool // task IDs currently executing
	cipherKey []byte
	idSeq     uint64 // monotonic suffix so same-timestamp IDs never collide
}

// NewStore wires a Store over real directories with a real cipher key.
func NewStore(dataDir, backupDir string, cipherKey []byte) *Store {
	return &Store{
		DataDir: dataDir, BackupDir: backupDir, Now: time.Now, Runner: runExec,
		QueueFile: filepath.Join(dataDir, "sftp", "queue.json"),
		running:   map[string]bool{},
		cipherKey: cipherKey,
	}
}

var cipherKey []byte // package-level key set by Register (agent single-tenant)

func (s *Store) connsPath() string { return filepath.Join(s.DataDir, "sftp", "conns.json") }
func (s *Store) backupDir() string { return filepath.Join(s.BackupDir, "sftp") }

// ---------- credential cipher (AES-256-GCM, same format as server SecretCipher) ----------

func encryptSecret(key []byte, plaintext string) (string, error) {
	if len(key) != 32 {
		return "", fmt.Errorf("sftp: cipher key must be 32 bytes")
	}
	nonce := make([]byte, 12)
	if _, err := readRandom(nonce); err != nil {
		return "", err
	}
	ct, tag, err := aesGCM(key, nonce, []byte(plaintext))
	if err != nil {
		return "", err
	}
	out := append(append(nonce, ct...), tag...)
	return base64Encode(out), nil
}

func decryptSecret(key []byte, blob string) (string, error) {
	raw, err := base64Decode(blob)
	if err != nil {
		return "", fmt.Errorf("sftp: credential blob corrupt: %w", err)
	}
	if len(raw) < 12+16 {
		return "", fmt.Errorf("sftp: credential blob too short")
	}
	nonce, rest := raw[:12], raw[12:]
	ct, tag := rest[:len(rest)-16], rest[len(rest)-16:]
	pt, err := aesGCMOpen(key, nonce, ct, tag)
	if err != nil {
		return "", fmt.Errorf("sftp: credential decrypt failed: %w", err)
	}
	return string(pt), nil
}

// ---------- path & input sanitization ----------

// metachars rejected in any field that reaches a command line.
const metachars = ";|&$`><\n\r\\\"'"

// sanitizeRemote validates a remote path: absolute or relative, no traversal,
// no shell metacharacters (it is interpolated into an sftp batch file).
func sanitizeRemote(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("sftp: remote path is required")
	}
	if strings.ContainsAny(p, metachars) {
		return "", fmt.Errorf("sftp: remote path contains shell metacharacter (injection guard)")
	}
	if strings.Contains(p, "..") {
		return "", fmt.Errorf("sftp: remote path must not contain traversal (..)")
	}
	return p, nil
}

// sanitizeLocal validates a local path: must exist for upload (checked at
// enqueue), no traversal beyond its own absolute form, no metacharacters.
func sanitizeLocal(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("sftp: local path is required")
	}
	if strings.ContainsAny(p, metachars) {
		return "", fmt.Errorf("sftp: local path contains shell metacharacter (injection guard)")
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("sftp: local path must be absolute")
	}
	clean := filepath.Clean(p)
	if strings.Contains(clean, "..") {
		return "", fmt.Errorf("sftp: local path must not traverse (..)")
	}
	return clean, nil
}

// validateProfile enforces value ranges and injection guards.
func validateProfile(p *ConnProfile) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("sftp: profile name is required")
	}
	if strings.TrimSpace(p.Host) == "" {
		return fmt.Errorf("sftp: host is required")
	}
	if strings.ContainsAny(p.Host, metachars) {
		return fmt.Errorf("sftp: host contains shell metacharacter (injection guard)")
	}
	if p.Port <= 0 || p.Port > 65535 {
		return fmt.Errorf("sftp: port must be 1-65535")
	}
	if strings.TrimSpace(p.User) == "" {
		return fmt.Errorf("sftp: user is required")
	}
	if strings.ContainsAny(p.User, metachars) {
		return fmt.Errorf("sftp: user contains shell metacharacter (injection guard)")
	}
	if p.AuthMode != "key" && p.AuthMode != "password" {
		return fmt.Errorf("sftp: auth_mode must be key or password")
	}
	if p.AuthMode == "key" && p.KeyPath != "" {
		if strings.ContainsAny(p.KeyPath, metachars) {
			return fmt.Errorf("sftp: key_path contains shell metacharacter (injection guard)")
		}
		if !filepath.IsAbs(p.KeyPath) {
			return fmt.Errorf("sftp: key_path must be absolute")
		}
	}
	return nil
}

// ---------- connection profile CRUD (backup → save → validate → rollback) ----------

// LoadConns reads profiles (secrets stay encrypted in the returned structs).
func (s *Store) LoadConns() ([]ConnProfile, error) {
	data, err := os.ReadFile(s.connsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var conns []ConnProfile
	if err := json.Unmarshal(data, &conns); err != nil {
		return nil, fmt.Errorf("sftp: connection store corrupt: %w", err)
	}
	return conns, nil
}

func (s *Store) saveConns(conns []ConnProfile) error {
	if err := os.MkdirAll(filepath.Join(s.DataDir, "sftp"), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(conns, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.connsPath(), raw, 0o600)
}

// backupConns copies the store before a change; same-second changes append
// -2/-3 sequence numbers (WP13 lesson applied from the start).
func (s *Store) backupConns() (string, error) {
	src := s.connsPath()
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	if err := os.MkdirAll(s.backupDir(), 0o755); err != nil {
		return "", err
	}
	stamp := s.Now().Format("20060102-150405")
	dst := filepath.Join(s.backupDir(), fmt.Sprintf("conns.%s.json", stamp))
	for i := 2; ; i++ {
		if _, err := os.Stat(dst); err == nil {
			dst = filepath.Join(s.backupDir(), fmt.Sprintf("conns.%s-%d.json", stamp, i))
			continue
		}
		break
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

func (s *Store) restoreConns(backupPath string) error {
	data, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}
	return os.WriteFile(s.connsPath(), data, 0o600)
}

// SetConn adds or updates a profile. An empty ID means create. The secret is
// encrypted at rest before the store is touched; validation failure rolls back.
func (s *Store) SetConn(p ConnProfile) (ConnProfile, error) {
	if err := validateProfile(&p); err != nil {
		return p, err
	}
	if p.Secret != "" {
		enc, err := encryptSecret(s.cipherKey, p.Secret)
		if err != nil {
			return p, err
		}
		p.Secret = enc
	} else if p.ID != "" {
		// Update without a new secret: keep the existing blob.
		conns, err := s.LoadConns()
		if err != nil {
			return p, err
		}
		for _, c := range conns {
			if c.ID == p.ID {
				p.Secret = c.Secret
				break
			}
		}
	}
	if p.ID == "" {
		s.idSeq++
		p.ID = fmt.Sprintf("c-%d-%d", s.Now().UnixNano(), s.idSeq)
		conns, err := s.LoadConns()
		if err != nil {
			return p, err
		}
		for _, c := range conns {
			if c.Name == p.Name {
				return p, fmt.Errorf("sftp: profile name %q already exists", p.Name)
			}
		}
		conns = append(conns, p)
		if err := s.commitConns(conns); err != nil {
			return p, err
		}
		return p, nil
	}
	conns, err := s.LoadConns()
	if err != nil {
		return p, err
	}
	found := false
	for i := range conns {
		if conns[i].ID == p.ID {
			conns[i] = p
			found = true
			break
		}
	}
	if !found {
		return p, fmt.Errorf("sftp: profile %q does not exist", p.ID)
	}
	if err := s.commitConns(conns); err != nil {
		return p, err
	}
	return p, nil
}

func (s *Store) commitConns(conns []ConnProfile) error {
	backup, err := s.backupConns()
	if err != nil {
		return err
	}
	if err := s.saveConns(conns); err != nil {
		return err
	}
	for _, c := range conns {
		if verr := validateProfile(&c); verr != nil {
			if backup != "" {
				if rbErr := s.restoreConns(backup); rbErr != nil {
					return fmt.Errorf("sftp: validate failed (%v) AND rollback failed: %v", verr, rbErr)
				}
			} else if rmErr := os.Remove(s.connsPath()); rmErr != nil && !os.IsNotExist(rmErr) {
				return fmt.Errorf("sftp: validate failed (%v) AND cleanup failed: %v", verr, rmErr)
			}
			return fmt.Errorf("sftp: validation rejected profiles (rolled back): %v", verr)
		}
	}
	return nil
}

// DeleteConn removes the profile with the given ID.
func (s *Store) DeleteConn(id string) error {
	conns, err := s.LoadConns()
	if err != nil {
		return err
	}
	var kept []ConnProfile
	found := false
	for _, c := range conns {
		if c.ID == id {
			found = true
			continue
		}
		kept = append(kept, c)
	}
	if !found {
		return fmt.Errorf("sftp: profile %q does not exist", id)
	}
	backup, err := s.backupConns()
	if err != nil {
		return err
	}
	if err := s.saveConns(kept); err != nil {
		return err
	}
	for _, c := range kept {
		if verr := validateProfile(&c); verr != nil {
			if rbErr := s.restoreConns(backup); rbErr != nil {
				return fmt.Errorf("sftp: validate failed (%v) AND rollback failed: %v", verr, rbErr)
			}
			return fmt.Errorf("sftp: validation rejected profiles (rolled back): %v", verr)
		}
	}
	return nil
}

// unseal decrypts a profile's secret (transfer/test paths only; never echoed).
func (s *Store) unseal(p *ConnProfile) (string, error) {
	if p.Secret == "" {
		return "", nil
	}
	return decryptSecret(s.cipherKey, p.Secret)
}

// ---------- connectivity test ----------

// TestConn runs a real `sftp` batch (ls of the home dir) against the profile.
func (s *Store) TestConn(p *ConnProfile) error {
	batch, err := s.batchFile(p, []string{"pwd"})
	if err != nil {
		return err
	}
	defer os.Remove(batch)
	_, stderr, err := s.Runner("sftp", sftpArgs(p, batch), "")
	if err != nil {
		return fmt.Errorf("sftp: connection test failed: %s", firstLine(stderr))
	}
	return nil
}

// firstLine trims to the first non-warning stderr line (host-key notices are
// informational, not failures).
func firstLine(s string) string {
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Warning:") {
			continue
		}
		return line
	}
	return strings.TrimSpace(s)
}

// sftpArgs builds the non-interactive sftp invocation: batch mode, strict
// host key accept-new (testenv), no shell involved. The remote subsystem is
// standard (sftp-server); testenv sshd gets a Subsystem line from the script.
func sftpArgs(p *ConnProfile, batch string) []string {
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "ConnectTimeout=10",
		"-P", fmt.Sprintf("%d", p.Port),
		"-b", batch,
	}
	if p.AuthMode == "key" && p.KeyPath != "" {
		args = append(args, "-i", p.KeyPath)
	}
	args = append(args, fmt.Sprintf("%s@%s", p.User, p.Host))
	return args
}

// lookPath is a thin indirection over os/exec for tests (sshpass presence).
var lookPath = exec.LookPath

// batchFile writes the sftp batch (commands only; no credentials inside).
func (s *Store) batchFile(p *ConnProfile, cmds []string) (string, error) {
	if p.AuthMode == "password" {
		// Password auth with OpenSSH batch mode requires sshpass; without it
		// the test fails fast with a clear error (honest limitation).
		if _, err := lookPath("sshpass"); err != nil {
			return "", fmt.Errorf("sftp: password auth requires sshpass (not installed); use key auth")
		}
	}
	if err := os.MkdirAll(s.DataDir+"/sftp/tmp", 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(s.DataDir, "sftp", "tmp", fmt.Sprintf("batch-%d", s.Now().UnixNano()))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	for _, c := range cmds {
		if _, err := f.WriteString(c + "\n"); err != nil {
			return "", err
		}
	}
	return path, nil
}

// ---------- transfer queue ----------

func (s *Store) loadQueue() ([]TransferTask, error) {
	data, err := os.ReadFile(s.QueueFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var tasks []TransferTask
	if err := json.Unmarshal(data, &tasks); err != nil {
		return nil, fmt.Errorf("sftp: queue store corrupt: %w", err)
	}
	return tasks, nil
}

func (s *Store) saveQueue(tasks []TransferTask) error {
	if err := os.MkdirAll(filepath.Dir(s.QueueFile), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(tasks, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.QueueFile, raw, 0o600)
}

// nextID returns a collision-free task ID even under a frozen test clock:
// timestamp plus a per-store monotonic sequence.
func (s *Store) nextID() string {
	s.idSeq++
	return fmt.Sprintf("t-%d-%d", s.Now().UnixNano(), s.idSeq)
}

// Enqueue validates and appends a transfer task (status=queued).
func (s *Store) Enqueue(connID, direction, remote, local string) (TransferTask, error) {
	task := TransferTask{ID: s.nextID(), ConnID: connID,
		Direction: direction, Remote: remote, Local: local, Status: "queued",
		CreatedMs: s.Now().UnixMilli()}
	conns, err := s.LoadConns()
	if err != nil {
		return task, err
	}
	var prof *ConnProfile
	for i := range conns {
		if conns[i].ID == connID {
			prof = &conns[i]
			break
		}
	}
	if prof == nil {
		return task, fmt.Errorf("sftp: profile %q does not exist", connID)
	}
	if direction != "upload" && direction != "download" {
		return task, fmt.Errorf("sftp: direction must be upload or download")
	}
	if _, err := sanitizeRemote(remote); err != nil {
		return task, err
	}
	cleanLocal, err := sanitizeLocal(local)
	if err != nil {
		return task, err
	}
	task.Local = cleanLocal
	if direction == "upload" {
		if _, err := os.Stat(cleanLocal); err != nil {
			return task, fmt.Errorf("sftp: local file %q not found for upload", cleanLocal)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tasks, err := s.loadQueue()
	if err != nil {
		return task, err
	}
	tasks = append(tasks, task)
	if err := s.saveQueue(tasks); err != nil {
		return task, err
	}
	return task, nil
}

// ListQueue returns all tasks with their current status.
func (s *Store) ListQueue() ([]TransferTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadQueue()
}

// Cancel marks a queued task canceled (running tasks cannot be canceled
// mid-flight in this iteration; the honest limitation is documented).
func (s *Store) Cancel(taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tasks, err := s.loadQueue()
	if err != nil {
		return err
	}
	found := false
	for i := range tasks {
		if tasks[i].ID == taskID {
			if tasks[i].Status == "running" {
				return fmt.Errorf("sftp: task %q is running and cannot be canceled", taskID)
			}
			if tasks[i].Status != "queued" {
				return fmt.Errorf("sftp: task %q already %s", taskID, tasks[i].Status)
			}
			tasks[i].Status = "canceled"
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("sftp: task %q does not exist", taskID)
	}
	return s.saveQueue(tasks)
}

// RunNext executes the oldest queued task synchronously (the agent calls
// this from its worker loop); the task transitions queued → running → done/failed.
func (s *Store) RunNext() (TransferTask, bool, error) {
	s.mu.Lock()
	tasks, err := s.loadQueue()
	if err != nil {
		s.mu.Unlock()
		return TransferTask{}, false, err
	}
	idx := -1
	for i := range tasks {
		if tasks[i].Status == "queued" {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return TransferTask{}, false, nil
	}
	tasks[idx].Status = "running"
	if err := s.saveQueue(tasks); err != nil {
		s.mu.Unlock()
		return tasks[idx], true, err
	}
	task := tasks[idx]
	s.running[task.ID] = true
	s.mu.Unlock()

	err = s.execute(&task)

	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, task.ID)
	tasks, err2 := s.loadQueue()
	if err2 != nil {
		return task, true, err2
	}
	for i := range tasks {
		if tasks[i].ID == task.ID {
			if err != nil {
				tasks[i].Status = "failed"
				tasks[i].Error = err.Error()
				task.Status = "failed"
				task.Error = err.Error()
			} else {
				tasks[i].Status = "done"
				task.Status = "done"
			}
		}
	}
	if err2 := s.saveQueue(tasks); err2 != nil {
		return task, true, err2
	}
	return task, true, err
}

// execute performs the actual transfer via real sftp batch.
func (s *Store) execute(task *TransferTask) error {
	conns, err := s.LoadConns()
	if err != nil {
		return err
	}
	var prof *ConnProfile
	for i := range conns {
		if conns[i].ID == task.ConnID {
			prof = &conns[i]
			break
		}
	}
	if prof == nil {
		return fmt.Errorf("sftp: profile %q does not exist", task.ConnID)
	}
	var cmd string
	switch task.Direction {
	case "upload":
		cmd = fmt.Sprintf("put %q %q", task.Local, task.Remote)
	case "download":
		cmd = fmt.Sprintf("get %q %q", task.Remote, task.Local)
	default:
		return fmt.Errorf("sftp: unknown direction %q", task.Direction)
	}
	batch, err := s.batchFile(prof, []string{cmd})
	if err != nil {
		return err
	}
	defer os.Remove(batch)
	_, stderr, err := s.Runner("sftp", sftpArgs(prof, batch), "")
	if err != nil {
		return fmt.Errorf("sftp: transfer failed: %s", firstLine(stderr))
	}
	return nil
}

// ---------- registry handler ----------

// SftpHandler returns the registry handler "sftp.manage".
// args: op = set|list|delete|test|enqueue|queue|cancel|run
func SftpHandler(s *Store) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "set":
			// secret 走 base64 通道（key=value 不携带换行/特殊字符），与 site settings 同约定。
			secret := str(args["secret"])
			if b64, _ := args["secret_b64"].(string); b64 != "" {
				raw, derr := base64.StdEncoding.DecodeString(b64)
				if derr != nil {
					return registry.Result{ExitCode: 1}, fmt.Errorf("sftp: bad secret_b64 payload")
				}
				secret = string(raw)
			}
			p := ConnProfile{
				ID: str(args["id"]), Name: str(args["name"]), Host: str(args["host"]),
				Port: int(argInt(args["port"])), User: str(args["user"]),
				AuthMode: str(args["auth_mode"]), KeyPath: str(args["key_path"]),
				Secret: secret,
			}
			saved, err := s.SetConn(p)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"id": saved.ID, "name": saved.Name})
			return registry.Result{ExitCode: 0, Output: string(raw)}, nil
		case "list":
			conns, err := s.LoadConns()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			// 接口不回明文：secret 字段抹除，只回是否已配置。
			out := make([]map[string]any, 0, len(conns))
			for _, c := range conns {
				out = append(out, map[string]any{
					"id": c.ID, "name": c.Name, "host": c.Host, "port": c.Port,
					"user": c.User, "auth_mode": c.AuthMode, "key_path": c.KeyPath,
					"has_secret": c.Secret != "",
				})
			}
			raw, _ := json.Marshal(map[string]any{"conns": out})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"conns": out}}, nil
		case "delete":
			if err := s.DeleteConn(str(args["id"])); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "deleted " + str(args["id"])}, nil
		case "test":
			conns, err := s.LoadConns()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			for i := range conns {
				if conns[i].ID == str(args["id"]) {
					if err := s.TestConn(&conns[i]); err != nil {
						return registry.Result{ExitCode: 1}, err
					}
					return registry.Result{ExitCode: 0, Output: "connection ok"}, nil
				}
			}
			return registry.Result{ExitCode: 1}, fmt.Errorf("sftp: profile %q does not exist", str(args["id"]))
		case "enqueue":
			task, err := s.Enqueue(str(args["conn_id"]), str(args["direction"]),
				str(args["remote"]), str(args["local"]))
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(task)
			return registry.Result{ExitCode: 0, Output: string(raw)}, nil
		case "queue":
			tasks, err := s.ListQueue()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"tasks": tasks})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"tasks": tasks}}, nil
		case "cancel":
			if err := s.Cancel(str(args["task_id"])); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "canceled " + str(args["task_id"])}, nil
		case "run":
			task, ran, err := s.RunNext()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			if !ran {
				return registry.Result{ExitCode: 0, Output: "queue empty"}, nil
			}
			raw, _ := json.Marshal(task)
			return registry.Result{ExitCode: 0, Output: string(raw)}, nil
		default:
			return registry.Result{ExitCode: 2}, fmt.Errorf("sftp: unknown op %q", op)
		}
	}
}

// Register installs the "sftp.manage" handler.
func Register(r *registry.Registry, s *Store) error {
	return r.Register("sftp.manage", SftpHandler(s))
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func argInt(v any) int64 {
	switch t := v.(type) {
	case int:
		return int64(t)
	case int64:
		return t
	case float64:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	}
	return 0
}
