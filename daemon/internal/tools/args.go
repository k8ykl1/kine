package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// intArg accepts the numeric forms produced by both native JSON and the
// bracket parser.
func intArg(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, err := n.Int64()
		if err == nil {
			return int(i)
		}
	case string:
		if i, err := strconv.Atoi(n); err == nil {
			return i
		}
	}
	return def
}

func boolArg(args map[string]any, key string, def bool) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch b := v.(type) {
	case bool:
		return b
	case string:
		if parsed, err := strconv.ParseBool(b); err == nil {
			return parsed
		}
	}
	return def
}

func timeoutArg(args map[string]any, def time.Duration) time.Duration {
	sec := intArg(args, "timeout_sec", 0)
	if sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if def <= 0 {
		return 60 * time.Second
	}
	return def
}

func stringArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}

func requireString(args map[string]any, key, tool string) (string, error) {
	v := stringArg(args, key)
	if v == "" {
		return "", fmt.Errorf("%s: %s is required", tool, key)
	}
	return v, nil
}

// resolveInside resolves targetPath relative to workDir and rejects paths that
// escape the workspace, including via symlinked ancestors. It mirrors the
// daemon's security.JailPath semantics without importing the security package
// (which imports tools for approval types).
func resolveInside(workDir, targetPath string) (string, error) {
	if workDir == "" {
		return "", fmt.Errorf("workspace directory is empty")
	}
	if targetPath == "" {
		return "", fmt.Errorf("path is empty")
	}
	for _, seg := range strings.Split(filepath.ToSlash(targetPath), "/") {
		if seg == ".." {
			return "", fmt.Errorf("'..' is not allowed in path %q", targetPath)
		}
	}
	root, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve workspace %q: %w", workDir, err)
	}
	target := targetPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	target, err = resolveExistingAncestor(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q escapes workspace %q", targetPath, workDir)
	}
	return target, nil
}

func resolveExistingAncestor(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	cur := filepath.Clean(abs)
	var tail []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("no existing ancestor for %q", path)
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
	resolved, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return "", err
	}
	for _, seg := range tail {
		resolved = filepath.Join(resolved, seg)
	}
	return filepath.Clean(resolved), nil
}
