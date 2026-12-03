// Package security implements symlink-safe path jailing and the trust gate
// used by harnessd tool execution.
package security

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// JailPath resolves targetPath inside workspaceRoot and reports whether the
// resolved path remains inside the root.
//
// workspaceRoot is always resolved with filepath.EvalSymlinks. For targetPath,
// existing paths are resolved fully (including a final symlink). For paths that
// do not exist yet (e.g. create_file), the nearest existing ancestor is
// resolved with EvalSymlinks and the remaining clean segments are re-appended.
// Any ".." component in the caller-supplied target is rejected outright.
func JailPath(workspaceRoot, targetPath string) (resolved string, inside bool, err error) {
	if workspaceRoot == "" {
		return "", false, fmt.Errorf("security: empty workspace root")
	}
	if targetPath == "" {
		return "", false, fmt.Errorf("security: empty target path")
	}
	if hasDotDot(targetPath) {
		return "", false, fmt.Errorf("security: '..' is not allowed in target path %q", targetPath)
	}

	rootAbs, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return "", false, fmt.Errorf("security: abs workspace root: %w", err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", false, fmt.Errorf("security: resolve workspace root %q: %w", rootAbs, err)
	}

	target := targetPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(rootAbs, target)
	}
	resolvedTarget, err := resolvePath(target)
	if err != nil {
		return "", false, err
	}

	rel, err := filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil {
		return resolvedTarget, false, fmt.Errorf("security: rel(%q, %q): %w", resolvedRoot, resolvedTarget, err)
	}
	sep := string(os.PathSeparator)
	inside = rel != ".." && !strings.HasPrefix(rel, ".."+sep) && !filepath.IsAbs(rel)
	return resolvedTarget, inside, nil
}

func hasDotDot(p string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// resolvePath walks up to the nearest existing ancestor, resolves symlinks on
// that ancestor, then re-appends the non-existing tail segments.
func resolvePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("security: abs target: %w", err)
	}
	cur := filepath.Clean(abs)
	var tail []string
	for {
		_, statErr := os.Lstat(cur)
		if statErr == nil {
			break
		}
		if !os.IsNotExist(statErr) {
			return "", fmt.Errorf("security: stat %q: %w", cur, statErr)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("security: no existing ancestor for %q", p)
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}

	resolved, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return "", fmt.Errorf("security: resolve ancestor %q: %w", cur, err)
	}
	for _, seg := range tail {
		resolved = filepath.Join(resolved, seg)
	}
	return filepath.Clean(resolved), nil
}
