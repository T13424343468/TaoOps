// Share implements FR-B4-4: time-limited local share links. Tokens are
// generated from crypto/rand, stored only as SHA-256 hashes, validated
// against expiry and revocable at any time. Links are local-only per
// PRD (no third-party relay); public reachability is a deployment
// property and is not exercised here.
package files

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"taoops/agent/internal/modules/registry"
)

// ShareTokenBytes is the raw entropy per token (32 bytes = 256 bits).
const ShareTokenBytes = 32

// ShareMaxTTL caps how long a share link may live (PRD: time-limited).
const ShareMaxTTL = 7 * 24 * time.Hour

// ShareRecord is the persisted (hashed) form of one share link.
type ShareRecord struct {
	ID        string `json:"id"`         // share id (public, safe for listing)
	TokenHash string `json:"token_hash"` // sha256 hex of the raw token
	Path      string `json:"path"`       // shared absolute file path
	ExpiresAt int64  `json:"expires_at"` // unix seconds
	CreatedAt int64  `json:"created_at"` // unix seconds
	Revoked   bool   `json:"revoked"`    // active revocation
}

// ShareManager owns the share store.
type ShareManager struct {
	MetaPath string
	Now      func() time.Time
}

// NewShareManager builds a manager over metaPath.
func NewShareManager(metaPath string) *ShareManager {
	return &ShareManager{MetaPath: metaPath, Now: time.Now}
}

// randomToken returns a crypto/rand token as hex.
func randomToken() (string, error) {
	buf := make([]byte, ShareTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("files: token entropy unavailable: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (m *ShareManager) readMeta() ([]ShareRecord, error) {
	b, err := os.ReadFile(m.MetaPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var recs []ShareRecord
	if err := json.Unmarshal(b, &recs); err != nil {
		return nil, fmt.Errorf("files: share meta corrupted: %w", err)
	}
	return recs, nil
}

func (m *ShareManager) writeMeta(recs []ShareRecord) error {
	if err := os.MkdirAll(filepath.Dir(m.MetaPath), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	tmp := m.MetaPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.MetaPath)
}

// Create makes a new share link for path with the given TTL (capped at
// ShareMaxTTL). Returns the public id and the raw token (shown once).
func (m *ShareManager) Create(path string, ttl time.Duration) (id, token string, err error) {
	p, err := validateEditPath(path)
	if err != nil {
		return "", "", err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return "", "", err
	}
	if fi.IsDir() {
		return "", "", fmt.Errorf("files: cannot share a directory")
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	if ttl > ShareMaxTTL {
		ttl = ShareMaxTTL
	}
	token, err = randomToken()
	if err != nil {
		return "", "", err
	}
	recs, err := m.readMeta()
	if err != nil {
		return "", "", err
	}
	id = fmt.Sprintf("s%d", m.Now().UnixNano())
	recs = append(recs, ShareRecord{
		ID:        id,
		TokenHash: hashToken(token),
		Path:      p,
		ExpiresAt: m.Now().Add(ttl).Unix(),
		CreatedAt: m.Now().Unix(),
	})
	if err := m.writeMeta(recs); err != nil {
		return "", "", err
	}
	return id, token, nil
}

// Resolve validates id+token and returns the shared path. Expired,
// revoked, unknown-id and token-mismatch all fail closed.
func (m *ShareManager) Resolve(id, token string) (string, error) {
	if id == "" || token == "" {
		return "", fmt.Errorf("files: share id and token required")
	}
	recs, err := m.readMeta()
	if err != nil {
		return "", err
	}
	for _, r := range recs {
		if r.ID != id {
			continue
		}
		if r.Revoked {
			return "", fmt.Errorf("files: share link revoked")
		}
		if m.Now().Unix() >= r.ExpiresAt {
			return "", fmt.Errorf("files: share link expired")
		}
		if hashToken(token) != r.TokenHash {
			return "", fmt.Errorf("files: share token mismatch")
		}
		if _, err := os.Stat(r.Path); err != nil {
			return "", fmt.Errorf("files: shared file unavailable: %w", err)
		}
		return r.Path, nil
	}
	return "", fmt.Errorf("files: share link not found")
}

// Revoke marks a share link revoked by id.
func (m *ShareManager) Revoke(id string) error {
	recs, err := m.readMeta()
	if err != nil {
		return err
	}
	found := false
	for i := range recs {
		if recs[i].ID == id {
			recs[i].Revoked = true
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("files: share link not found: %s", id)
	}
	return m.writeMeta(recs)
}

// List returns all share records (hashed; never exposes raw tokens).
func (m *ShareManager) List() ([]ShareRecord, error) {
	return m.readMeta()
}

// ShareHandler returns the files.share handler (op=create/resolve/revoke/list).
func ShareHandler(m *ShareManager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "share_create":
			path, _ := args["path"].(string)
			ttlSec, _ := toInt64(args["ttl_seconds"])
			id, token, err := m.Create(path, time.Duration(ttlSec)*time.Second)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			b, _ := json.Marshal(map[string]any{"id": id, "token": token})
			return registry.Result{ExitCode: 0, Output: string(b), Data: map[string]any{"id": id}}, nil
		case "share_resolve":
			id, _ := args["id"].(string)
			token, _ := args["token"].(string)
			p, err := m.Resolve(id, token)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: p, Data: map[string]any{"path": p}}, nil
		case "share_revoke":
			id, _ := args["id"].(string)
			if err := m.Revoke(id); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "revoked " + id}, nil
		case "share_list":
			recs, err := m.List()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			b, _ := json.Marshal(map[string]any{"shares": recs})
			return registry.Result{ExitCode: 0, Output: string(b), Data: map[string]any{"count": len(recs)}}, nil
		default:
			return registry.Result{ExitCode: 1}, fmt.Errorf("files: unknown share op %q", op)
		}
	}
}

// RegisterShare registers files.share into the registry.
func RegisterShare(r *registry.Registry, m *ShareManager) error {
	return r.Register("files.share", ShareHandler(m))
}
