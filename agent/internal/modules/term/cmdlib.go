package term

// FR-B7-4 常用命令库：可复用命令片段 CRUD + 一键运行。
// 片段持久化 cmdlib/snippets.json（0600），运行复用既有 exec 管道
// （超时、输出截断与 term.exec 同口径）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Snippet is one reusable command fragment.
type Snippet struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Command     string `json:"command"`
	Description string `json:"description,omitempty"`
	Tags        string `json:"tags,omitempty"` // comma-separated, free-form
	CreatedAt   int64  `json:"created_at"`
}

// CmdLib owns the snippet store.
type CmdLib struct {
	Path string

	mu    sync.Mutex
	items []Snippet
}

// NewCmdLib binds a library to path (file may not exist yet).
func NewCmdLib(path string) *CmdLib {
	return &CmdLib{Path: path}
}

// Load reads snippets.json; a missing file means an empty library.
func (l *CmdLib) Load() error {
	raw, err := os.ReadFile(l.Path)
	if err != nil {
		if os.IsNotExist(err) {
			l.items = nil
			return nil
		}
		return fmt.Errorf("cmdlib: read snippets: %w", err)
	}
	var items []Snippet
	if err := json.Unmarshal(raw, &items); err != nil {
		return fmt.Errorf("cmdlib: corrupt snippets: %w", err)
	}
	l.items = items
	return nil
}

func (l *CmdLib) save() error {
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o755); err != nil {
		return fmt.Errorf("cmdlib: mkdir: %w", err)
	}
	raw, err := json.MarshalIndent(l.items, "", "  ")
	if err != nil {
		return fmt.Errorf("cmdlib: marshal: %w", err)
	}
	return os.WriteFile(l.Path, raw, 0o600)
}

// Add stores a new snippet; name and command are required.
func (l *CmdLib) Add(name, command, description, tags string) (*Snippet, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("cmdlib: name required")
	}
	if strings.TrimSpace(command) == "" {
		return nil, fmt.Errorf("cmdlib: command required")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s := &Snippet{
		ID:          fmt.Sprintf("snip-%d", len(l.items)+1),
		Name:        name,
		Command:     command,
		Description: description,
		Tags:        tags,
		CreatedAt:   time.Now().Unix(),
	}
	l.items = append(l.items, *s)
	if err := l.save(); err != nil {
		return nil, err
	}
	return s, nil
}

// Update rewrites name/command/description/tags of one snippet.
func (l *CmdLib) Update(id string, name, command, description, tags string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.items {
		if l.items[i].ID == id {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("cmdlib: name required")
			}
			if strings.TrimSpace(command) == "" {
				return fmt.Errorf("cmdlib: command required")
			}
			l.items[i].Name = name
			l.items[i].Command = command
			l.items[i].Description = description
			l.items[i].Tags = tags
			return l.save()
		}
	}
	return fmt.Errorf("cmdlib: snippet %q not found", id)
}

// Remove deletes one snippet by id.
func (l *CmdLib) Remove(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.items {
		if l.items[i].ID == id {
			l.items = append(l.items[:i], l.items[i+1:]...)
			return l.save()
		}
	}
	return fmt.Errorf("cmdlib: snippet %q not found", id)
}

// List returns all snippets sorted by id for stable output.
func (l *CmdLib) List() []Snippet {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Snippet, len(l.items))
	copy(out, l.items)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
