// Recording implements FR-B7-1 (terminal session recording audit):
// session output is persisted as asciicast v2 (JSONL: one header line +
// one event line per output block, each with a monotonic timestamp), with
// a configurable directory and retention period. Integrity is verifiable
// per recording: the finalized file SHA-256 is pinned in the index and
// rec_verify recomputes it, so any tampering is detectable. The recording
// file hash then enters the EXISTING server-side audit hash chain
// (server/Audit/AuditStore) via the replay/verify endpoints — this module
// never builds a second chain.
package term

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ReadChunkCap limits how many raw bytes one rec_read op returns. The
// dispatch bridge caps merged output at 1MB; base64 inflates by 4/3, so
// 512KB raw keeps the encoded page safely under the cap.
const ReadChunkCap int64 = 512 << 10

// RecordingEntry is one session recording in the index. SHA256 is pinned
// when the recording is finalized (session closed); ClosedMs == 0 means
// the session is still open and the hash is not yet pinned.
type RecordingEntry struct {
	ID        string `json:"id"`
	Session   string `json:"session"`
	Container string `json:"container,omitempty"`
	File      string `json:"file"`
	CreatedMs int64  `json:"created_ms"`
	ClosedMs  int64  `json:"closed_ms,omitempty"`
	Events    int    `json:"events"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256,omitempty"`
}

// asciicast v2 header (first line of the .cast file). Extra keys are
// tolerated by players; session/container keep the audit context.
type castHeader struct {
	Version   int               `json:"version"`
	Width     int               `json:"width"`
	Height    int               `json:"height"`
	Timestamp int64             `json:"timestamp"`
	Env       map[string]string `json:"env"`
	Session   string            `json:"session"`
	Container string            `json:"container,omitempty"`
}

// asciicast v2 output event line.
type castEvent struct {
	Time      float64 `json:"time"`
	EventType string  `json:"event_type"` // "o" (output); "i"/"m" reserved
	EventData string  `json:"event_data"`
}

type recWriter struct {
	entryID string
	file    *os.File
	start   time.Time
}

// RecordingStore persists terminal session recordings as asciicast v2
// files plus an index (index.json) in Dir. Nil-recording managers
// (NewManager) keep the pre-B7-1 behavior of no persistence.
type RecordingStore struct {
	mu            sync.Mutex
	Dir           string
	RetentionDays int // <= 0 disables retention cleanup
	Now           func() time.Time

	entries []RecordingEntry
	open    map[string]*recWriter // session id → open writer
}

// NewRecordingStore opens (or initializes) the recording directory and
// loads the index. A missing index starts empty; a corrupt index is an
// error — silently rebuilding would orphan pinned hashes.
func NewRecordingStore(dir string, retentionDays int) (*RecordingStore, error) {
	s := &RecordingStore{
		Dir:           dir,
		RetentionDays: retentionDays,
		Now:           time.Now,
		open:          make(map[string]*recWriter),
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("term: recording dir: %w", err)
	}
	if err := s.loadIndex(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *RecordingStore) indexPath() string { return filepath.Join(s.Dir, "index.json") }

func (s *RecordingStore) loadIndex() error {
	data, err := os.ReadFile(s.indexPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("term: recording index: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	var entries []RecordingEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("term: recording index corrupt: %w", err)
	}
	s.entries = entries
	return nil
}

func (s *RecordingStore) saveIndexLocked() error {
	data, err := json.MarshalIndent(s.entries, "", " ")
	if err != nil {
		return fmt.Errorf("term: recording index marshal: %w", err)
	}
	tmp := s.indexPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("term: recording index write: %w", err)
	}
	if err := os.Rename(tmp, s.indexPath()); err != nil {
		return fmt.Errorf("term: recording index rename: %w", err)
	}
	return nil
}

// Start begins recording a session: creates the cast file and writes the
// asciicast v2 header. An existing open recording for the same session
// (reconnect after transport drop) is finalized first so output never
// interleaves into two live files.
func (s *RecordingStore) Start(sessionID, container string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	if w, ok := s.open[sessionID]; ok {
		_ = w.file.Close()
		delete(s.open, sessionID)
		if err := s.finalizeLocked(w.entryID); err != nil {
			return err
		}
	}
	now := s.Now()
	id := fmt.Sprintf("%s-%d", sessionID, now.UnixNano())
	name := id + ".cast"
	f, err := os.OpenFile(filepath.Join(s.Dir, name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("term: recording create: %w", err)
	}
	header := castHeader{
		Version:   2,
		Width:     80,
		Height:    24,
		Timestamp: now.Unix(),
		Env:       map[string]string{"TERM": "xterm-256color"},
		Session:   sessionID,
		Container: container,
	}
	line, err := json.Marshal(header)
	if err != nil {
		f.Close()
		return fmt.Errorf("term: recording header: %w", err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return fmt.Errorf("term: recording header write: %w", err)
	}
	s.entries = append(s.entries, RecordingEntry{
		ID:        id,
		Session:   sessionID,
		Container: container,
		File:      name,
		CreatedMs: now.UnixMilli(),
	})
	s.open[sessionID] = &recWriter{entryID: id, file: f, start: now}
	return s.saveIndexLocked()
}

// Append records one output block with its elapsed timestamp. Output is
// JSON-escaped, so newlines and control bytes stay inside one line.
func (s *RecordingStore) Append(sessionID, output string) error {
	if output == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.open[sessionID]
	if !ok {
		return fmt.Errorf("term: no open recording for session %q", sessionID)
	}
	ev, err := json.Marshal(castEvent{
		Time:      s.Now().Sub(w.start).Seconds(),
		EventType: "o",
		EventData: output,
	})
	if err != nil {
		return fmt.Errorf("term: recording event marshal: %w", err)
	}
	if _, err := w.file.Write(append(ev, '\n')); err != nil {
		return fmt.Errorf("term: recording event write: %w", err)
	}
	for i := range s.entries {
		if s.entries[i].ID == w.entryID {
			s.entries[i].Events++
		}
	}
	return nil
}

// Close finalizes the session recording: pins the file SHA-256 in the
// index. Unknown sessions are a no-op (session may never have recorded).
func (s *RecordingStore) Close(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.open[sessionID]
	if !ok {
		return nil
	}
	_ = w.file.Close()
	delete(s.open, sessionID)
	return s.finalizeLocked(w.entryID)
}

func (s *RecordingStore) finalizeLocked(entryID string) error {
	idx := -1
	for i := range s.entries {
		if s.entries[i].ID == entryID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("term: recording %q not in index", entryID)
	}
	path := filepath.Join(s.Dir, s.entries[idx].File)
	sum, err := fileSHA256(path)
	if err != nil {
		return fmt.Errorf("term: recording hash: %w", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("term: recording stat: %w", err)
	}
	s.entries[idx].SHA256 = sum
	s.entries[idx].Bytes = fi.Size()
	s.entries[idx].ClosedMs = s.Now().UnixMilli()
	return s.saveIndexLocked()
}

// List returns all recordings, newest first.
func (s *RecordingStore) List() []RecordingEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RecordingEntry, len(s.entries))
	copy(out, s.entries)
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs > out[j].CreatedMs })
	return out
}

// Read returns up to length bytes of the recording file starting at
// offset, plus the total size and the live SHA-256 of the full current
// content (the hash of exactly what is being served into the audit
// chain). length <= 0 means "up to the cap".
func (s *RecordingStore) Read(id string, offset, length int64) ([]byte, int64, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.entries {
		if s.entries[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, 0, "", fmt.Errorf("term: recording %q not found", id)
	}
	path := filepath.Join(s.Dir, s.entries[idx].File)
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, "", fmt.Errorf("term: recording open: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, 0, "", fmt.Errorf("term: recording stat: %w", err)
	}
	total := fi.Size()
	if offset < 0 || offset > total {
		return nil, 0, "", fmt.Errorf("term: offset %d out of range (total %d)", offset, total)
	}
	if length <= 0 || length > ReadChunkCap {
		length = ReadChunkCap
	}
	if remain := total - offset; remain < length {
		length = remain
	}
	if _, err := f.Seek(offset, 0); err != nil {
		return nil, 0, "", fmt.Errorf("term: recording seek: %w", err)
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, 0, "", fmt.Errorf("term: recording read: %w", err)
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return nil, 0, "", fmt.Errorf("term: recording hash: %w", err)
	}
	return data, total, sum, nil
}

// Verify checks recording integrity: the file must exist, parse as
// asciicast v2 (header + event lines), and — once finalized — match the
// SHA-256 pinned at close. Returns (ok, reason).
func (s *RecordingStore) Verify(id string) (bool, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.entries {
		if s.entries[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, "", fmt.Errorf("term: recording %q not found", id)
	}
	entry := s.entries[idx]
	path := filepath.Join(s.Dir, entry.File)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, "recording file missing", nil
		}
		return false, "", fmt.Errorf("term: recording read: %w", err)
	}
	if err := validateCast(data); err != nil {
		return false, err.Error(), nil
	}
	if entry.SHA256 != "" {
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != entry.SHA256 {
			return false, "sha256 mismatch: recording tampered after finalize", nil
		}
	}
	return true, "", nil
}

// validateCast checks asciicast v2 structure: line 1 is a version-2
// header, every following non-empty line is a well-formed event.
func validateCast(data []byte) error {
	lines := strings.Split(string(data), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return fmt.Errorf("cast: empty recording")
	}
	var header castHeader
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil {
		return fmt.Errorf("cast: header: %w", err)
	}
	if header.Version != 2 {
		return fmt.Errorf("cast: unsupported version %d", header.Version)
	}
	for i, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev castEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return fmt.Errorf("cast: event line %d: %w", i+2, err)
		}
		switch ev.EventType {
		case "o", "i", "m":
			_ = ev // valid event type; nothing to check
		default:
			return fmt.Errorf("cast: event line %d: unknown event_type %q", i+2, ev.EventType)
		}
	}
	return nil
}

// Cleanup deletes finalized recordings older than the retention period
// (files + index entries). RetentionDays <= 0 disables it. Open
// recordings are never collected.
func (s *RecordingStore) Cleanup() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	return s.saveIndexLocked()
}

func (s *RecordingStore) cleanupLocked() {
	if s.RetentionDays <= 0 {
		return
	}
	cutoff := s.Now().Add(-time.Duration(s.RetentionDays) * 24 * time.Hour).UnixMilli()
	kept := s.entries[:0]
	for _, e := range s.entries {
		expired := e.ClosedMs > 0 && e.ClosedMs < cutoff
		if !expired {
			kept = append(kept, e)
			continue
		}
		if err := os.Remove(filepath.Join(s.Dir, e.File)); err != nil && !os.IsNotExist(err) {
			// Keep the entry rather than lose track of an undeletable file.
			kept = append(kept, e)
		}
	}
	s.entries = kept
}

func fileSHA256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// EncodeRecordingPage wraps a replay page into the bridge output shape.
func EncodeRecordingPage(data []byte, total int64, sha string) string {
	return fmt.Sprintf(`{"total":%d,"size":%d,"data_b64":"%s","sha256":"%s"}`,
		total, len(data), base64.StdEncoding.EncodeToString(data), sha)
}
