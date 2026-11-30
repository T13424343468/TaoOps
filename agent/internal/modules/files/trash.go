// Trash implements FR-B4-2: delete-to-trash with restore, purge and
// retention-based cleanup. Deleted entries are renamed into the trash
// root (same filesystem, atomic) and recorded in a metadata journal so
// the original path survives for restore.
package files

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// DefaultRetention matches PRD FR-B4-2: trash items expire after 30 days.
const DefaultRetention = 30 * 24 * time.Hour

// TrashItem is one recycled entry.
type TrashItem struct {
	ID           string `json:"id"`
	OriginalPath string `json:"original_path"`
	Name         string `json:"name"`
	IsDir        bool   `json:"is_dir"`
	Size         int64  `json:"size"`
	DeletedAt    int64  `json:"deleted_at"` // unix seconds
}

// Trash manages the recycle bin.
type Trash struct {
	Root      string // directory holding recycled entries
	MetaPath  string // metadata journal (JSON array)
	Retention time.Duration
	Now       func() time.Time // injectable clock for tests
}

// NewTrash builds a Trash over root; metadata lives beside it.
func NewTrash(root string) *Trash {
	return &Trash{
		Root:      root,
		MetaPath:  filepath.Join(root, "trash.json"),
		Retention: DefaultRetention,
		Now:       time.Now,
	}
}

// Delete moves path into the trash (rename, atomic on the same
// filesystem) and records its origin. The source path must pass the
// same anti-escape validation as online edit (absolute, clean, no
// symlink components).
func (t *Trash) Delete(path string) (string, error) {
	p, err := validateEditPath(path)
	if err != nil {
		return "", err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(t.Root, 0o700); err != nil {
		return "", err
	}
	id := fmt.Sprintf("%s.%d", sanitizeID(filepath.Base(p)), t.Now().UnixNano())
	if err := os.Rename(p, filepath.Join(t.Root, id)); err != nil {
		return "", err
	}
	items, err := t.readMeta()
	if err != nil {
		return "", err
	}
	items = append(items, TrashItem{
		ID:           id,
		OriginalPath: p,
		Name:         filepath.Base(p),
		IsDir:        fi.IsDir(),
		Size:         fi.Size(),
		DeletedAt:    t.Now().Unix(),
	})
	if err := t.writeMeta(items); err != nil {
		return "", err
	}
	return id, nil
}

// List returns recycled entries oldest first.
func (t *Trash) List() ([]TrashItem, error) {
	items, err := t.readMeta()
	if err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].DeletedAt < items[j].DeletedAt })
	return items, nil
}

// Restore moves a recycled entry back to its original path. The
// original location must be free (no silent overwrite).
func (t *Trash) Restore(id string) error {
	items, err := t.readMeta()
	if err != nil {
		return err
	}
	idx := -1
	for i, it := range items {
		if it.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("files: trash item %q not found", id)
	}
	it := items[idx]
	if _, err := os.Lstat(it.OriginalPath); err == nil {
		return fmt.Errorf("files: restore target %s already exists", it.OriginalPath)
	}
	if err := os.MkdirAll(filepath.Dir(it.OriginalPath), 0o755); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(t.Root, id), it.OriginalPath); err != nil {
		return err
	}
	items = append(items[:idx], items[idx+1:]...)
	return t.writeMeta(items)
}

// Purge permanently removes a recycled entry and its record.
func (t *Trash) Purge(id string) error {
	items, err := t.readMeta()
	if err != nil {
		return err
	}
	kept := items[:0]
	found := false
	for _, it := range items {
		if it.ID == id {
			found = true
			continue
		}
		kept = append(kept, it)
	}
	if !found {
		return fmt.Errorf("files: trash item %q not found", id)
	}
	if err := os.RemoveAll(filepath.Join(t.Root, id)); err != nil {
		return err
	}
	return t.writeMeta(kept)
}

// Clean removes entries older than the retention window and returns
// how many were removed.
func (t *Trash) Clean() (int, error) {
	items, err := t.readMeta()
	if err != nil {
		return 0, err
	}
	cutoff := t.Now().Add(-t.Retention).Unix()
	kept := items[:0]
	removed := 0
	for _, it := range items {
		if it.DeletedAt < cutoff {
			if err := os.RemoveAll(filepath.Join(t.Root, it.ID)); err != nil {
				return removed, err
			}
			removed++
			continue
		}
		kept = append(kept, it)
	}
	if removed > 0 {
		if err := t.writeMeta(kept); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (t *Trash) readMeta() ([]TrashItem, error) {
	data, err := os.ReadFile(t.MetaPath)
	if err != nil {
		if os.IsNotExist(err) {
			return []TrashItem{}, nil
		}
		return nil, err
	}
	if len(data) == 0 {
		return []TrashItem{}, nil
	}
	var items []TrashItem
	if err := json.Unmarshal(data, &items); err != nil {
		// Corrupted journal: keep the bin usable, start empty rather
		// than failing every later operation.
		return []TrashItem{}, nil
	}
	if items == nil {
		items = []TrashItem{}
	}
	return items, nil
}

func (t *Trash) writeMeta(items []TrashItem) error {
	if err := os.MkdirAll(t.Root, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	tmp := t.MetaPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, t.MetaPath)
}
