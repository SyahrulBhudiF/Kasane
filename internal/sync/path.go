package sync

import (
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/syahrulbhudif/kasane/internal/storage"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const downloadTempPrefix = ".kasane-download-"

var foldPath = cases.Fold()

func portablePathKey(rel string) string {
	return norm.NFC.String(foldPath.String(norm.NFC.String(rel)))
}

// A transfer path must already consist of literal, portable components. Do
// not clean it: cleaning could map two different names onto one destination.
func validTransferPath(rel string) bool {
	for part := range strings.SplitSeq(rel, "/") {
		if !storage.ValidName(part) || !utf8.ValidString(part) ||
			strings.ContainsAny(part, `:<>"|?*`) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
		for _, r := range part {
			if r < 32 {
				return false
			}
		}
		if len(part) >= len(downloadTempPrefix) && strings.EqualFold(part[:len(downloadTempPrefix)], downloadTempPrefix) {
			return false
		}
		stem, _, _ := strings.Cut(part, ".")
		stem = strings.ToUpper(strings.TrimRight(stem, " "))
		switch stem {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return false
		}
		if strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT") {
			switch stem[3:] {
			case "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
				return false
			}
		}
	}
	return true
}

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
