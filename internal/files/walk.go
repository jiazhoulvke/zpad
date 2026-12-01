package files

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// MaxWalkFiles bounds a workspace search: a huge tree is for finding a
// place, not for reading every file. The walk stops once this many regular
// files have been handed to fn.
const MaxWalkFiles = 10000

// WalkTextFiles walks root and calls fn for every regular file that is not
// excluded by the workspace's skip rules or a .gitignore. Safe to call from
// a goroutine. fn returns false to stop the walk.
//
// cancel is checked between entries, so a search replaced by a newer query
// stops its old walk promptly. The skip rules are shared with Tree so the
// explorer and search agree on what is hidden.
func WalkTextFiles(root string, cancel <-chan struct{}, fn func(path string) bool) {
	if root == "" || fn == nil {
		return
	}
	root = filepath.Clean(root)
	state := &walkState{root: root, cancel: cancel, fn: fn}
	state.walkDir(root)
}

type walkState struct {
	root   string
	cancel <-chan struct{}
	fn     func(path string) bool
	rules  []ignoreRule
	count  int
	stop   bool
}

func (s *walkState) walkDir(dir string) {
	if s.stop || walkCancelled(s.cancel) {
		return
	}
	// A .gitignore in this directory applies to everything below it, and
	// to nothing above: push its rules before reading children, pop them
	// after. The index makes the pop exact.
	from := len(s.rules)
	s.loadIgnore(filepath.Join(dir, ".gitignore"), dir)

	entries, err := os.ReadDir(dir)
	if err != nil {
		s.rules = s.rules[:from]
		return
	}
	for _, e := range entries {
		if s.stop || walkCancelled(s.cancel) {
			break
		}
		name := e.Name()
		if shouldSkip(name, false) {
			continue
		}
		path := filepath.Join(dir, name)
		if e.IsDir() {
			if s.excluded(path, true) {
				continue
			}
			s.walkDir(path)
			continue
		}
		if !e.Type().IsRegular() || s.excluded(path, false) {
			continue
		}
		s.count++
		if s.count > MaxWalkFiles || !s.fn(path) {
			s.stop = true
			break
		}
	}
	s.rules = s.rules[:from]
}

func walkCancelled(cancel <-chan struct{}) bool {
	if cancel == nil {
		return false
	}
	select {
	case <-cancel:
		return true
	default:
		return false
	}
}

func (s *walkState) loadIgnore(path, base string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		line := strings.TrimRight(scan.Text(), "\r")
		if rule, ok := parseIgnoreLine(base, line); ok {
			s.rules = append(s.rules, rule)
		}
	}
}

func (s *walkState) excluded(path string, isDir bool) bool {
	excluded := false
	for _, r := range s.rules {
		if r.dirOnly && !isDir {
			continue
		}
		if r.match(path) {
			excluded = !r.negate
		}
	}
	return excluded
}

// ignoreRule is one line of a .gitignore. A pattern without a slash matches
// a name at any depth below its base; one with a slash matches a relative
// path. Only * and ? wildcards are supported, and ** means any depth.
type ignoreRule struct {
	base    string
	pattern string
	dirOnly bool
	negate  bool
}

func parseIgnoreLine(base, line string) (ignoreRule, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return ignoreRule{}, false
	}
	r := ignoreRule{base: base}
	if strings.HasPrefix(line, "!") {
		r.negate = true
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		r.dirOnly = true
		line = strings.TrimSuffix(line, "/")
	}
	if line == "" {
		return ignoreRule{}, false
	}
	r.pattern = strings.TrimPrefix(line, "/")
	return r, true
}

func (r ignoreRule) match(path string) bool {
	rel, err := filepath.Rel(r.base, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	rel = filepath.ToSlash(rel)
	pat := strings.TrimPrefix(r.pattern, "**/")
	if !strings.Contains(pat, "/") {
		for _, part := range strings.Split(rel, "/") {
			if globMatch(part, pat) {
				return true
			}
		}
		return false
	}
	return globMatch(rel, pat)
}

// globMatch matches * and ? inside one path segment. Character classes and
// escapes are deliberately not supported.
func globMatch(name, pattern string) bool {
	for len(pattern) > 0 {
		switch pattern[0] {
		case '*':
			pattern = strings.TrimLeft(pattern, "*")
			if pattern == "" {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if globMatch(name[i:], pattern) {
					return true
				}
			}
			return false
		case '?':
			if len(name) == 0 || name[0] == '/' {
				return false
			}
			name, pattern = name[1:], pattern[1:]
		default:
			if len(name) == 0 || name[0] != pattern[0] {
				return false
			}
			name, pattern = name[1:], pattern[1:]
		}
	}
	return name == ""
}
