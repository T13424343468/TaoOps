package files

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"taoops/agent/internal/modules/registry"
)

// FR-B4-3: 文件搜索（按名/内容）。纯 Go 实现（技术选型 T12）：
// 不依赖外部 grep 二进制，复用安全路径校验；大目录限流（MaxScanFiles）与取消（context）。

const (
	// MaxScanFiles 单次搜索最多扫描的文件数（限流，防大目录拖垮被控端）。
	MaxScanFiles = 20000
	// MaxContentMatch 单文件内容搜索最多读取的字节数（默认读头部 1MB）。
	MaxContentMatch = 1 << 20
	// MaxDepth 目录遍历最大深度（从根起算）。
	MaxDepth = 32
	// MaxResults 最多返回的命中条数。
	MaxResults = 500
)

// SearchHit 单条命中。
type SearchHit struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // name | content
	Line    int64  `json:"line,omitempty"`
	Preview string `json:"preview,omitempty"`
}

// SearchOpts 搜索参数。
type SearchOpts struct {
	Root       string // 搜索根目录
	Name       string // 按名匹配（大小写不敏感子串；空=不按名）
	Content    string // 按内容匹配（大小写不敏感子串；空=不搜内容）
	Ext        string // 扩展名过滤（如 ".go"；空=不过滤）
	LimitFiles int64  // 覆盖默认限流（<=0 用 MaxScanFiles）
}

// sanitizeExt 规范扩展名过滤参数：补点、去空白、拒绝路径分隔符。
func sanitizeExt(ext string) string {
	ext = strings.TrimSpace(ext)
	if ext == "" {
		return ""
	}
	ext = strings.TrimPrefix(ext, ".")
	if ext == "" || strings.ContainsAny(ext, "/\\") || strings.Contains(ext, "..") {
		return ""
	}
	return "." + ext
}

// Search 在 root 下按名称/内容搜索，返回命中与是否被限流截断。
// 安全性：root 必须存在且为目录；结果路径均为 root 下的相对路径，防穿越外泄。
func Search(ctx context.Context, opts SearchOpts) ([]SearchHit, bool, error) {
	if opts.Root == "" {
		return nil, false, fmt.Errorf("search: root required")
	}
	info, err := os.Stat(opts.Root)
	if err != nil {
		return nil, false, fmt.Errorf("search: %w", err)
	}
	if !info.IsDir() {
		return nil, false, fmt.Errorf("search: root is not a directory")
	}
	nameQ := strings.ToLower(strings.TrimSpace(opts.Name))
	contentQ := strings.ToLower(strings.TrimSpace(opts.Content))
	if nameQ == "" && contentQ == "" {
		return nil, false, fmt.Errorf("search: name or content required")
	}
	ext := sanitizeExt(opts.Ext)
	limit := opts.LimitFiles
	if limit <= 0 {
		limit = MaxScanFiles
	}

	var hits []SearchHit
	truncated := false
	scanned := int64(0)

	err = filepath.WalkDir(opts.Root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // 单项不可达跳过，不中断整树
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if scanned >= limit {
			truncated = true
			return filepath.SkipAll
		}
		rel, relErr := filepath.Rel(opts.Root, path)
		if relErr != nil || rel == "." {
			return nil
		}
		// 深度限制
		if strings.Count(rel, string(filepath.Separator)) >= MaxDepth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// 跳过符号链接（防穿越与循环）
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		scanned++
		if ext != "" && !strings.EqualFold(filepath.Ext(d.Name()), ext) {
			return nil
		}
		if nameQ != "" && strings.Contains(strings.ToLower(d.Name()), nameQ) {
			hits = append(hits, SearchHit{Path: rel, Kind: "name"})
			if len(hits) >= MaxResults {
				truncated = true
				return filepath.SkipAll
			}
		}
		if contentQ != "" {
			line, preview, ok := matchContent(path, contentQ)
			if ok {
				hits = append(hits, SearchHit{Path: rel, Kind: "content", Line: line, Preview: preview})
				if len(hits) >= MaxResults {
					truncated = true
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil {
		return hits, truncated, err
	}
	return hits, truncated, nil
}

// matchContent 在文件头部 MaxContentMatch 字节内按行找首个大小写不敏感命中。
// 二进制文件（含 NUL 字节）直接跳过。
func matchContent(path, needle string) (int64, string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", false
	}
	defer f.Close()
	buf := make([]byte, MaxContentMatch)
	n, _ := f.Read(buf)
	if n == 0 {
		return 0, "", false
	}
	data := buf[:n]
	if strings.ContainsRune(string(data[:min(n, 8192)]), 0) {
		return 0, "", false // 二进制文件跳过
	}
	lower := strings.ToLower(string(data))
	idx := strings.Index(lower, needle)
	if idx < 0 {
		return 0, "", false
	}
	lineStart := strings.LastIndex(lower[:idx], "\n") + 1
	lineEnd := strings.Index(lower[idx:], "\n")
	if lineEnd < 0 {
		lineEnd = len(lower)
	} else {
		lineEnd += idx
	}
	lineNo := int64(1 + strings.Count(lower[:lineStart], "\n"))
	preview := strings.TrimSpace(string(data[lineStart:lineEnd]))
	if len(preview) > 200 {
		preview = preview[:200]
	}
	return lineNo, preview, true
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// SearchHandler 返回搜索命令处理器（files.search op）。
func SearchHandler() registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		root, _ := args["root"].(string)
		name, _ := args["name"].(string)
		content, _ := args["content"].(string)
		ext, _ := args["ext"].(string)
		limit, _ := toInt64(args["limit_files"])
		hits, truncated, err := Search(context.Background(), SearchOpts{
			Root: root, Name: name, Content: content, Ext: ext, LimitFiles: limit,
		})
		if err != nil {
			return registry.Result{ExitCode: 1}, err
		}
		b, _ := json.Marshal(map[string]any{"hits": hits, "truncated": truncated})
		return registry.Result{ExitCode: 0, Output: string(b), Data: map[string]any{"hits": len(hits), "truncated": truncated}}, nil
	}
}

// RegisterSearch 注册搜索命令到模块表。
func RegisterSearch(r *registry.Registry) error {
	return r.Register("files.search", SearchHandler())
}
