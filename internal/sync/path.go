package sync

import (
	"fmt"
	"path"
	"strings"
)

// NormalizeRel validates and normalizes a slash-separated path relative to a
// root. It rejects absolute paths, parent segments, NUL bytes, and the empty
// path. The returned path has no leading "./" and no trailing slash.
func NormalizeRel(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	s := strings.ReplaceAll(rel, `\`, "/")
	if strings.HasPrefix(s, "/") {
		return "", fmt.Errorf("%w: absolute path %q", ErrInvalidPath, rel)
	}
	for _, segment := range strings.Split(s, "/") {
		if segment == ".." {
			return "", fmt.Errorf("%w: parent segment in %q", ErrInvalidPath, rel)
		}
	}
	s = path.Clean(s)
	if s == "." || s == ".." || strings.HasPrefix(s, "../") {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	return s, nil
}

// isStatePath reports whether rel is the state directory or inside it.
func isStatePath(rel, stateRel string) bool {
	if stateRel == "" {
		return false
	}
	return rel == stateRel || strings.HasPrefix(rel, stateRel+"/")
}

// under reports whether rel is base or inside base.
func under(rel, base string) bool {
	return rel == base || strings.HasPrefix(rel, base+"/")
}
