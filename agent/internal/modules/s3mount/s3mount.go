// Package s3mount implements FR-B2-4② (object-storage mount): persist mount
// configs (mountpoint, remote bucket, credential reference — never plaintext),
// build the FUSE mount command for the available tool (goofys / s3fs), and
// expose mount/umount/status actions. Without /dev/fuse the config plane and
// command assembly still work; the live mount is marked restricted.
package s3mount

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"taoops/agent/internal/modules/registry"
)

// Runner executes external commands; tests inject fakes.
type Runner func(bin string, args []string) (stdout, stderr string, err error)

// HasFuse reports whether /dev/fuse exists (mount actually possible).
type HasFuse func() bool

// Manager owns mount configs under DataDir/s3mount/mounts.json.
type Manager struct {
	Run     Runner
	DataDir string
	Fuse    HasFuse
}

// NewManager wires a Manager with the real runner and /dev/fuse probe.
func NewManager(dataDir string) *Manager {
	return &Manager{
		Run: func(bin string, args []string) (string, string, error) {
			return runCmd(bin, args...)
		},
		DataDir: dataDir,
		Fuse:    func() bool { _, err := os.Stat("/dev/fuse"); return err == nil },
	}
}

// Mount is one persisted mount config. Credentials are referenced by the
// S3 backup-target ID (server side unseals and passes them per-invocation);
// they are never stored here.
type Mount struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	MountPoint  string `json:"mount_point"`
	Bucket      string `json:"bucket"`
	TargetRefID int    `json:"target_ref_id"`
	Tool        string `json:"tool"` // goofys | s3fs | auto
	CreatedAt   int64  `json:"created_at"`
}

type mountFile struct {
	NextID int      `json:"next_id"`
	Mounts []Mount  `json:"mounts"`
}

func (m *Manager) filePath() string {
	return filepath.Join(m.DataDir, "s3mount", "mounts.json")
}

func (m *Manager) load() (*mountFile, error) {
	raw, err := os.ReadFile(m.filePath())
	if err != nil {
		if os.IsNotExist(err) {
			return &mountFile{NextID: 1}, nil
		}
		return nil, err
	}
	var f mountFile
	if err := json.Unmarshal(raw, &f); err != nil {
		// Corrupt file: start clean rather than failing the config plane.
		return &mountFile{NextID: 1}, nil
	}
	return &f, nil
}

func (m *Manager) save(f *mountFile) error {
	if err := os.MkdirAll(filepath.Dir(m.filePath()), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.filePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.filePath())
}

// sanitizePath validates a mountpoint: absolute, no traversal, no shell
// metacharacters. Returns the cleaned path.
func sanitizePath(p string) (string, error) {
	if p == "" || !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("s3mount: mount point must be absolute")
	}
	if strings.ContainsAny(p, ";&|`$\\\n") {
		return "", fmt.Errorf("s3mount: mount point contains forbidden characters")
	}
	clean := filepath.Clean(p)
	if strings.Contains(clean, "..") {
		return "", fmt.Errorf("s3mount: mount point must not traverse")
	}
	if clean != p {
		return "", fmt.Errorf("s3mount: mount point must be canonical")
	}
	return clean, nil
}

var toolNames = map[string]bool{"goofys": true, "s3fs": true, "auto": true}

// Add persists a mount config. Bucket and name are sanitized; credentials
// are only referenced by TargetRefID.
func (m *Manager) Add(name, mountPoint, bucket string, targetRefID int, tool string) (Mount, error) {
	if name == "" || strings.ContainsAny(name, ";&|`$\\\n") {
		return Mount{}, fmt.Errorf("s3mount: invalid mount name")
	}
	mp, err := sanitizePath(mountPoint)
	if err != nil {
		return Mount{}, err
	}
	if bucket == "" || strings.ContainsAny(bucket, ";&|`$\\\n") {
		return Mount{}, fmt.Errorf("s3mount: invalid bucket name")
	}
	if tool == "" {
		tool = "auto"
	}
	if !toolNames[tool] {
		return Mount{}, fmt.Errorf("s3mount: unknown tool %q", tool)
	}
	if targetRefID <= 0 {
		return Mount{}, fmt.Errorf("s3mount: target_ref_id must reference an S3 backup target")
	}
	f, err := m.load()
	if err != nil {
		return Mount{}, err
	}
	for _, e := range f.Mounts {
		if e.MountPoint == mp {
			return Mount{}, fmt.Errorf("s3mount: mount point %q already configured", mp)
		}
	}
	mt := Mount{ID: f.NextID, Name: name, MountPoint: mp, Bucket: bucket,
		TargetRefID: targetRefID, Tool: tool, CreatedAt: time.Now().Unix()}
	f.NextID++
	f.Mounts = append(f.Mounts, mt)
	return mt, m.save(f)
}

// List returns all mount configs.
func (m *Manager) List() ([]Mount, error) {
	f, err := m.load()
	if err != nil {
		return nil, err
	}
	return f.Mounts, nil
}

// Remove deletes a mount config by ID.
func (m *Manager) Remove(id int) error {
	f, err := m.load()
	if err != nil {
		return err
	}
	for i, e := range f.Mounts {
		if e.ID == id {
			f.Mounts = append(f.Mounts[:i], f.Mounts[i+1:]...)
			return m.save(f)
		}
	}
	return fmt.Errorf("s3mount: mount %d not found", id)
}

// pickTool resolves "auto" to the first available FUSE tool binary.
func (m *Manager) pickTool(tool string) (string, error) {
	if tool != "auto" {
		if !toolNames[tool] {
			return "", fmt.Errorf("s3mount: unknown tool %q", tool)
		}
		return tool, nil
	}
	for _, c := range []string{"goofys", "s3fs"} {
		if _, _, err := m.Run(c, []string{"--version"}); err == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("s3mount: no FUSE tool (goofys/s3fs) installed")
}

// buildMountCmd assembles the mount command for the chosen tool. AK/SK are
// passed via args (s3fs needs a passwd-file; goofys takes env) — callers
// must not log them. endpoint overrides the S3 API base for self-hosted
// object stores (SeaweedFS/MinIO); empty means AWS S3 default. Returns bin+args.
func buildMountCmd(tool, bucket, mountPoint, endpoint string) (string, []string, error) {
	switch tool {
	case "goofys":
		args := []string{"--dir-mode", "0755", "--file-mode", "0644"}
		if endpoint != "" {
			args = append(args, "--endpoint", endpoint)
		}
		args = append(args, bucket, mountPoint)
		return "goofys", args, nil
	case "s3fs":
		opts := "allow_other,_netdev,use_path_request_style"
		if endpoint != "" {
			opts += ",url=" + endpoint
		}
		return "s3fs", []string{bucket, mountPoint, "-o", opts}, nil
	default:
		return "", nil, fmt.Errorf("s3mount: unknown tool %q", tool)
	}
}

// MountOp mounts the bucket at the configured point. Requires /dev/fuse and
// the chosen tool binary; otherwise returns a clear restricted error.
// endpoint is the S3 API base for self-hosted stores; empty means AWS default.
func (m *Manager) MountOp(id int, accessKey, secretKey, endpoint string) error {
	if !m.Fuse() {
		return fmt.Errorf("s3mount: /dev/fuse not available on this host; mount restricted")
	}
	f, err := m.load()
	if err != nil {
		return err
	}
	var mt *Mount
	for i := range f.Mounts {
		if f.Mounts[i].ID == id {
			mt = &f.Mounts[i]
			break
		}
	}
	if mt == nil {
		return fmt.Errorf("s3mount: mount %d not found", id)
	}
	tool, err := m.pickTool(mt.Tool)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(mt.MountPoint, 0o755); err != nil {
		return fmt.Errorf("s3mount: create mount point: %w", err)
	}
	bin, args, err := buildMountCmd(tool, mt.Bucket, mt.MountPoint, endpoint)
	if err != nil {
		return err
	}
	if tool == "s3fs" {
		// s3fs reads credentials from a 0600 passwd file next to the config.
		pw := filepath.Join(m.DataDir, "s3mount", fmt.Sprintf(".pw-%d", id))
		if err := os.WriteFile(pw, []byte(accessKey+":"+secretKey), 0o600); err != nil {
			return err
		}
		args = append(args, "-o", "passwd_file="+pw)
		defer os.Remove(pw)
	}
	if _, stderr, err := m.Run(bin, args); err != nil {
		return fmt.Errorf("s3mount: mount failed: %s", stderr)
	}
	return nil
}

// UmountOp unmounts the configured point (lazy if busy).
func (m *Manager) UmountOp(id int) error {
	f, err := m.load()
	if err != nil {
		return err
	}
	var mt *Mount
	for i := range f.Mounts {
		if f.Mounts[i].ID == id {
			mt = &f.Mounts[i]
			break
		}
	}
	if mt == nil {
		return fmt.Errorf("s3mount: mount %d not found", id)
	}
	if _, stderr, err := m.Run("fusermount3", []string{"-u", mt.MountPoint}); err != nil {
		// Fall back to fusermount (v2) then lazy unmount.
		if _, stderr2, err2 := m.Run("fusermount", []string{"-u", mt.MountPoint}); err2 != nil {
			if _, stderr3, err3 := m.Run("umount", []string{"-l", mt.MountPoint}); err3 != nil {
				return fmt.Errorf("s3mount: umount failed: %s / %s / %s", stderr, stderr2, stderr3)
			}
		}
	}
	return nil
}

// Status reports one mount's live state: config presence, mountpoint
// existence, /dev/fuse availability and a read-write probe result.
func (m *Manager) Status(id int) (map[string]any, error) {
	f, err := m.load()
	if err != nil {
		return nil, err
	}
	for _, e := range f.Mounts {
		if e.ID != id {
			continue
		}
		st := map[string]any{
			"id": e.ID, "name": e.Name, "mount_point": e.MountPoint,
			"bucket": e.Bucket, "tool": e.Tool,
			"fuse_available": m.Fuse(),
		}
		if _, err := os.Stat(e.MountPoint); err == nil {
			st["mount_point_exists"] = true
		} else {
			st["mount_point_exists"] = false
		}
		// Read-write probe only when fuse is actually available.
		if m.Fuse() {
			probe := filepath.Join(e.MountPoint, ".taoops-probe")
			if werr := os.WriteFile(probe, []byte("probe"), 0o600); werr == nil {
				_ = os.Remove(probe)
				st["rw_probe"] = "ok"
			} else {
				st["rw_probe"] = "fail"
			}
		} else {
			st["rw_probe"] = "restricted"
		}
		return st, nil
	}
	return nil, fmt.Errorf("s3mount: mount %d not found", id)
}

// Handler returns the registry handler "s3mount.manage".
func Handler(m *Manager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "add":
			name, _ := args["name"].(string)
			mp, _ := args["mount_point"].(string)
			bucket, _ := args["bucket"].(string)
			refF, _ := args["target_ref_id"].(float64)
			tool, _ := args["tool"].(string)
			mt, err := m.Add(name, mp, bucket, int(refF), tool)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(mt)
			return registry.Result{ExitCode: 0, Output: string(raw)}, nil
		case "list":
			list, err := m.List()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(list)
			return registry.Result{ExitCode: 0, Output: string(raw)}, nil
		case "remove":
			idF, _ := args["id"].(float64)
			if err := m.Remove(int(idF)); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("removed %d", int(idF))}, nil
		case "mount":
			idF, _ := args["id"].(float64)
			ak, _ := args["access_key"].(string)
			sk, _ := args["secret_key"].(string)
			endpoint, _ := args["endpoint"].(string)
			if err := m.MountOp(int(idF), ak, sk, endpoint); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("mounted %d", int(idF))}, nil
		case "umount":
			idF, _ := args["id"].(float64)
			if err := m.UmountOp(int(idF)); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("unmounted %d", int(idF))}, nil
		case "status":
			idF, _ := args["id"].(float64)
			st, err := m.Status(int(idF))
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(st)
			return registry.Result{ExitCode: 0, Output: string(raw), Data: st}, nil
		}
		return registry.Result{ExitCode: 2}, fmt.Errorf("s3mount: unknown op %q", op)
	}
}

// Register installs the s3mount handler into r.
func Register(r *registry.Registry, m *Manager) error {
	return r.Register("s3mount.manage", Handler(m))
}
