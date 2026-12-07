package sync

import (
	"fmt"
	"path"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// Rules is the persisted include/exclude configuration for one root. Patterns
// are slash-separated, relative globs. A pattern that matches a directory also
// covers its descendants. Excludes win over includes. If Include is empty,
// every non-excluded path is included. Negation with a leading "!" is not
// supported; use Exclude instead.
type Rules struct {
	Include []string `json:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

// Validate reports whether every pattern is well formed.
func (r Rules) Validate() error {
	_, err := CompileRules(r)
	return err
}

// Matcher is an immutable compiled rule set. Build it once with CompileRules
// and reuse it for scans and event filtering.
type Matcher struct {
	include []string
	exclude []string
}

// CompileRules validates and normalizes a rule set.
func CompileRules(r Rules) (*Matcher, error) {
	m := &Matcher{}
	for _, p := range r.Include {
		np, err := normalizePattern(p)
		if err != nil {
			return nil, err
		}
		m.include = append(m.include, np)
	}
	for _, p := range r.Exclude {
		np, err := normalizePattern(p)
		if err != nil {
			return nil, err
		}
		m.exclude = append(m.exclude, np)
	}
	return m, nil
}

func normalizePattern(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, `\`, "/")
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimSuffix(p, "/")
	if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "!") {
		return "", fmt.Errorf("%w: %q", ErrInvalidRules, p)
	}
	for _, segment := range strings.Split(p, "/") {
		if segment == ".." {
			return "", fmt.Errorf("%w: parent segment in %q", ErrInvalidRules, p)
		}
	}
	if !doublestar.ValidatePattern(p) {
		return "", fmt.Errorf("%w: invalid glob %q", ErrInvalidRules, p)
	}
	return p, nil
}

// Excluded reports whether rel is excluded by the rule set.
func (m *Matcher) Excluded(rel string) bool {
	rel, err := NormalizeRel(rel)
	if err != nil {
		return false
	}
	return matchAny(m.exclude, rel)
}

// Match reports whether rel is included. Directories and files are filtered the
// same way; use IncludeDir while walking to decide whether to descend.
func (m *Matcher) Match(rel string, isDir bool) bool {
	rel, err := NormalizeRel(rel)
	if err != nil {
		return false
	}
	if matchAny(m.exclude, rel) {
		return false
	}
	if len(m.include) == 0 {
		return true
	}
	return matchAny(m.include, rel)
}

// IncludeDir reports whether the scanner should add this directory and descend
// into it. A directory may be a container for an included file without being
// included itself.
func (m *Matcher) IncludeDir(rel string) bool {
	rel, err := NormalizeRel(rel)
	if err != nil {
		return false
	}
	if matchAny(m.exclude, rel) {
		return false
	}
	if len(m.include) == 0 {
		return true
	}
	return matchAny(m.include, rel) || m.mayInclude(rel)
}

// Includes reports whether an entry of the given kind is part of the inventory.
func (m *Matcher) Includes(rel string, kind EntryKind) bool {
	if kind == EntryDir {
		return m.IncludeDir(rel)
	}
	return m.Match(rel, false)
}

func matchAny(patterns []string, rel string) bool {
	for _, p := range patterns {
		if matchesOrAncestor(p, rel) {
			return true
		}
	}
	return false
}

func matchesOrAncestor(pattern, rel string) bool {
	if ok, _ := doublestar.Match(pattern, rel); ok {
		return true
	}
	for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if ok, _ := doublestar.Match(pattern, dir); ok {
			return true
		}
	}
	return false
}

// mayInclude reports whether rel could contain a path matched by an include
// pattern. It is conservative: a false result is safe to skip, while a true
// result only means the scanner should descend.
func (m *Matcher) mayInclude(rel string) bool {
	for _, p := range m.include {
		prefix := literalPrefix(p)
		if prefix == "" {
			return true
		}
		if under(rel, prefix) || under(prefix, rel) {
			return true
		}
	}
	return false
}

// literalPrefix returns the part of a glob before its first metacharacter.
func literalPrefix(pattern string) string {
	i := strings.IndexAny(pattern, "*?[{")
	if i < 0 {
		return strings.TrimSuffix(pattern, "/")
	}
	return strings.TrimSuffix(pattern[:i], "/")
}
