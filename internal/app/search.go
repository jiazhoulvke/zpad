package app

import (
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
	"unsafe"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/helloxz/zpad/internal/encoding"
	"github.com/helloxz/zpad/internal/files"
	"github.com/helloxz/zpad/locales"
)

// Search across the documents open in either pane. MyGo's find bar lives
// in one buffer, so the panel and its matches are the app's own: the scan
// reads buffer snapshots, which editor.Buffer allows from any goroutine,
// and the results jump back into the tab that shows the document.

const (
	// searchMaxPerFile and searchMaxTotal bound what one search keeps: the
	// list is for finding a place, not for reading every occurrence.
	searchMaxPerFile = 200
	searchMaxTotal   = 2000
)

// searchOptions are the toggles of the search panel.
type searchOptions struct {
	caseSensitive bool
	wholeWord     bool
	regex         bool
}

// textMatch is one match of a query in a text, in byte offsets.
type textMatch struct {
	start, end int
}

// searchHit is one match in one file. doc is set for an open document, whose
// start and end are buffer offsets; otherwise path names a file on disk that
// had no tab when the scan ran, and line/col locate the match. version says
// which text it was found in, so a jump after an edit can look the match up
// again. preview is the line around it, with matchAt and matchLen marking the
// match in preview.
type searchHit struct {
	doc      *Document
	path     string // absolute; set for both open and disk files
	version  uint64
	start    int
	end      int
	line     int
	col      int
	preview  string
	matchAt  int
	matchLen int
}

// searchRow is one row of the results list: a file's header, or a match.
type searchRow struct {
	header bool
	doc    *Document
	path   string
	count  int
	hit    searchHit
}

// key gives a list row a stable identity. A path is present for every row
// after a workspace scan, so the key is never empty and never collides
// between two files with the same name in different folders.
func (r searchRow) key() string {
	path := r.path
	if path == "" && r.doc != nil {
		path = r.doc.Path
	}
	if r.header {
		return "file:" + path
	}
	return "match:" + path + ":" + strconv.Itoa(r.hit.line) + ":" + strconv.Itoa(r.hit.col)
}

// searchInput is one file's text at the moment the scan started. An open
// document contributes a snapshot, which stays as it was while the buffer
// changes; a disk file contributes decoded text. Both are safe to scan off
// the main thread.
type searchInput struct {
	doc  *Document
	path string
	snap editor.Snapshot
	text string // set only for disk files
}

// compiledSearch holds a precompiled query so scanning many open documents
// compiles a regular expression or folds an ASCII needle only once.
type compiledSearch struct {
	query     string
	needle    string
	opt       searchOptions
	re        *regexp.Regexp
	asciiFold bool
	lineSafe  bool
}

func compileSearch(query string, opt searchOptions) (*compiledSearch, error) {
	if query == "" {
		return &compiledSearch{}, nil
	}
	cs := &compiledSearch{query: query, opt: opt}
	if opt.regex {
		// A query with no regex metacharacters is just a literal. Running
		// it through RE2 with (?i) costs ~40x more than the byte-scanning
		// literal path on an ASCII haystack, so take the fast path when
		// the semantics are identical. The caller's opt.regex stays set:
		// only the scanning implementation changes.
		if isRegexMetaFree(query) && (opt.caseSensitive || isASCII(query)) {
			cs.lineSafe = true
			if opt.caseSensitive {
				cs.needle = query
			} else {
				cs.needle = asciiLower(query)
				cs.asciiFold = true
			}
			return cs, nil
		}
		pat := "(?m)" + query
		if !opt.caseSensitive {
			pat = "(?m)(?i)" + query
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, err
		}
		cs.re = re
		cs.lineSafe = regexLineSafe(pat)
		return cs, nil
	}
	cs.lineSafe = !strings.ContainsRune(query, '\n')
	if opt.caseSensitive {
		cs.needle = query
		return cs, nil
	}
	if isASCII(query) {
		cs.needle = asciiLower(query)
		cs.asciiFold = true
		return cs, nil
	}
	// Other letters have no simple byte fold: quote them into a
	// case-insensitive expression, which RE2 matches by Unicode case.
	cs.re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(query))
	return cs, nil
}

// isRegexMetaFree reports whether q contains none of the metacharacters
// regexp.QuoteMeta escapes. Such a query is a literal string even when the
// user asked for a regex search, so it can use the literal scan path.
func isRegexMetaFree(q string) bool {
	for i := 0; i < len(q); i++ {
		switch q[i] {
		case '\\', '.', '+', '*', '?', '(', ')', '|', '[', ']', '{', '}', '^', '$':
			return false
		}
	}
	return true
}

// regexLineSafe reports whether pat cannot match across a '\n' boundary and
// uses no whole-text anchors (\A, \z), so scanning line-bounded chunks gives
// the exact same matches as scanning the concatenated document.
func regexLineSafe(pat string) bool {
	ast, err := syntax.Parse(pat, syntax.Perl)
	if err != nil {
		return false
	}
	var ok func(r *syntax.Regexp) bool
	ok = func(r *syntax.Regexp) bool {
		switch r.Op {
		case syntax.OpAnyChar, syntax.OpBeginText, syntax.OpEndText:
			return false
		case syntax.OpLiteral:
			for _, ch := range r.Rune {
				if ch == '\n' {
					return false
				}
			}
		case syntax.OpCharClass:
			for i := 0; i+1 < len(r.Rune); i += 2 {
				if r.Rune[i] <= '\n' && '\n' <= r.Rune[i+1] {
					return false
				}
			}
		}
		for _, sub := range r.Sub {
			if !ok(sub) {
				return false
			}
		}
		return true
	}
	return ok(ast)
}

// acceptRegexMatch applies the filters shared by scan and scanCancel:
// skip empty matches, optionally require whole words, and stop at limit.
func (cs *compiledSearch) acceptRegexMatch(out []textMatch, m []int, text string, limit int) ([]textMatch, bool) {
	if m[1] == m[0] {
		return out, false
	}
	if cs.opt.wholeWord && !wholeWordAt(text, m[0], m[1]) {
		return out, false
	}
	out = append(out, textMatch{m[0], m[1]})
	return out, len(out) >= limit
}

func (cs *compiledSearch) scan(text string, limit int) []textMatch {
	if cs.query == "" || limit <= 0 {
		return nil
	}
	if cs.re != nil {
		var out []textMatch
		for _, m := range cs.re.FindAllStringIndex(text, limit) {
			var full bool
			out, full = cs.acceptRegexMatch(out, m, text, limit)
			if full {
				break
			}
		}
		return out
	}
	if cs.asciiFold {
		return plainMatches(text, cs.query, cs.needle, cs.opt.wholeWord, limit, indexFoldASCII)
	}
	return plainMatches(text, cs.query, cs.needle, cs.opt.wholeWord, limit, strings.Index)
}

// regexMaxWidth returns an upper bound on the number of bytes a match of
// pat can span, or -1 when it is unbounded (a repetition with no upper
// limit, a \w* etc). A bounded width lets scanCancel run the regexp over
// overlapping windows so it can observe cancel between them.
func regexMaxWidth(pat string) int {
	ast, err := syntax.Parse(pat, syntax.Perl)
	if err != nil {
		return -1
	}
	var width func(*syntax.Regexp) int
	width = func(r *syntax.Regexp) int {
		switch r.Op {
		case syntax.OpNoMatch, syntax.OpEmptyMatch:
			return 0
		case syntax.OpLiteral:
			n := 0
			for _, c := range r.Rune {
				n += utf8.RuneLen(c)
			}
			return n
		case syntax.OpAnyChar, syntax.OpAnyCharNotNL, syntax.OpCharClass:
			return 4 // a rune, at most 4 bytes
		case syntax.OpConcat, syntax.OpAlternate:
			m := 0
			for _, sub := range r.Sub {
				w := width(sub)
				if w < 0 {
					return -1
				}
				m += w
			}
			return m
		case syntax.OpCapture:
			return width(r.Sub[0])
		case syntax.OpQuest:
			return width(r.Sub[0])
		case syntax.OpStar, syntax.OpPlus:
			return -1 // unbounded
		case syntax.OpRepeat:
			if r.Max < 0 {
				return -1
			}
			return width(r.Sub[0]) * r.Max
		}
		return -1
	}
	return width(ast)
}

// scanCancel is scan with a cancellation check. The regexp path runs over
// overlapping windows when the pattern has a bounded match width, so cancel
// is observed between windows; an unbounded pattern is scanned in one call
// but still checks cancel before it starts.
func (cs *compiledSearch) scanCancel(text string, limit int, cancel <-chan struct{}) ([]textMatch, bool) {
	if cs.re == nil || cancel == nil {
		return cs.scan(text, limit), false
	}
	if cs.query == "" || limit <= 0 {
		return nil, false
	}
	if cancelled(cancel) {
		return nil, true
	}
	var out []textMatch
	// FindAllStringIndex is bounded at limit, so the whole-text path is
	// already capped; windowing only helps when the text is large enough.
	const windowSize = 256 << 10
	width := regexMaxWidth(cs.re.String())
	if width < 0 || len(text) <= windowSize+width {
		for _, m := range cs.re.FindAllStringIndex(text, limit) {
			if cancelled(cancel) {
				return out, true
			}
			var full bool
			out, full = cs.acceptRegexMatch(out, m, text, limit)
			if full {
				break
			}
		}
		return out, false
	}

	// Scan overlapping windows. A match may start before a window and end
	// inside it; the overlap of width bytes covers that. Offset comparisons
	// keep only matches that begin before the window's end, so each match
	// is emitted once.
	seen := -1
	for begin := 0; begin < len(text); begin += windowSize {
		if cancelled(cancel) {
			return out, true
		}
		end := min(begin+windowSize+width, len(text))
		seg := text[begin:end]
		cut := end - begin // matches starting at/after cut belong to a later window
		if width > 0 && end < len(text) {
			cut = windowSize
		}
		for _, m := range cs.re.FindAllStringIndex(seg, limit) {
			absStart := begin + m[0]
			if absStart <= seen || m[0] >= cut {
				continue
			}
			seen = absStart
			var full bool
			out, full = cs.acceptRegexMatch(out, []int{absStart, begin + m[1]}, text, limit)
			if full {
				return out, false
			}
		}
	}
	return out, false
}

// scanSnapshot scans line-bounded slices directly from snap's 4 KB rope chunks
// without materializing snap.String(), keeping only the trailing partial line
// across chunk boundaries in carry.
func (cs *compiledSearch) scanSnapshot(snap editor.Snapshot, limit int, cancel <-chan struct{}, carry []byte) ([]textMatch, bool, []byte) {
	if cs.query == "" || limit <= 0 || snap.Len() == 0 {
		return nil, false, carry[:0]
	}
	var out []textMatch
	emitFrom := func(seg string, segStart int) bool {
		for _, m := range cs.scan(seg, limit-len(out)) {
			out = append(out, textMatch{segStart + m.start, segStart + m.end})
			if len(out) >= limit {
				return false
			}
		}
		return true
	}

	carry = carry[:0]
	carryStart := 0
	chunkOff := 0
	chunks := 0
	done := false
	wasCancelled := false

	snap.Chunks(0, snap.Len(), func(chunk string) bool {
		if chunks++; chunks&63 == 0 && cancelled(cancel) {
			wasCancelled = true
			return false
		}
		rest := chunk
		restStart := chunkOff
		chunkOff += len(chunk)

		if len(carry) > 0 {
			nl := strings.IndexByte(rest, '\n')
			if nl < 0 {
				carry = append(carry, rest...)
				return true
			}
			carry = append(carry, rest[:nl]...)
			if len(carry) > 0 && !emitFrom(unsafe.String(unsafe.SliceData(carry), len(carry)), carryStart) {
				done = true
				return false
			}
			carry = carry[:0]
			rest = rest[nl+1:]
			restStart += nl + 1
		}

		if len(rest) == 0 {
			return true
		}
		lastNL := strings.LastIndexByte(rest, '\n')
		if lastNL < 0 {
			carryStart = restStart
			carry = append(carry[:0], rest...)
			return true
		}
		if lastNL > 0 {
			if !emitFrom(rest[:lastNL], restStart) {
				done = true
				return false
			}
		}
		if tail := rest[lastNL+1:]; len(tail) > 0 {
			carryStart = restStart + lastNL + 1
			carry = append(carry[:0], tail...)
		}
		return true
	})

	if wasCancelled {
		return out, true, carry[:0]
	}
	if !done && len(carry) > 0 {
		emitFrom(unsafe.String(unsafe.SliceData(carry), len(carry)), carryStart)
	}
	return out, false, carry[:0]
}

// scanText finds the matches of query in text. It is pure, so the search
// rules are tested without a window. limit bounds the matches returned;
// one more than the caller keeps lets it tell that there were more.
func scanText(text, query string, opt searchOptions, limit int) ([]textMatch, error) {
	if query == "" || limit <= 0 {
		return nil, nil
	}
	cs, err := compileSearch(query, opt)
	if err != nil {
		return nil, err
	}
	return cs.scan(text, limit), nil
}

// indexFoldASCII finds the first case-insensitive match of lower (an ASCII
// lowercased needle) in text, jumping with SIMD strings.IndexByte on the
// first byte's lower/upper pair rather than checking every byte offset.
func indexFoldASCII(text, lower string) int {
	n := len(lower)
	if n == 0 {
		return 0
	}
	if len(text) < n {
		return -1
	}
	limit := len(text) - n + 1
	lo := lower[0]
	if lo < 'a' || lo > 'z' {
		if n == 1 {
			return strings.IndexByte(text, lo)
		}
		tail := lower[1:]
		for off := 0; off < limit; {
			i := strings.IndexByte(text[off:limit], lo)
			if i < 0 {
				return -1
			}
			pos := off + i
			if equalFoldASCII(text[pos+1:pos+n], tail) {
				return pos
			}
			off = pos + 1
		}
		return -1
	}

	hi := lo - 32
	if n == 1 {
		i := strings.IndexByte(text, lo)
		if i == 0 {
			return 0
		}
		end := len(text)
		if i > 0 {
			end = i
		}
		if j := strings.IndexByte(text[:end], hi); j >= 0 {
			return j
		}
		return i
	}

	tail := lower[1:]
	nextLo := -2 // -2 unknown, -1 absent
	for off := 0; off < limit; {
		if nextLo != -1 && nextLo < off {
			if i := strings.IndexByte(text[off:limit], lo); i < 0 {
				nextLo = -1
			} else {
				nextLo = off + i
			}
		}
		pos := nextLo
		end := limit
		if pos >= 0 {
			end = pos
		}
		if j := strings.IndexByte(text[off:end], hi); j >= 0 {
			pos = off + j
		}
		if pos < 0 {
			return -1
		}
		if equalFoldASCII(text[pos+1:pos+n], tail) {
			return pos
		}
		off = pos + 1
	}
	return -1
}

// plainMatches walks text with index, which finds needle in a text, and
// keeps the matches that are whole words when opt asks.
func plainMatches(text, query, needle string, wholeWords bool, limit int, index func(text, needle string) int) []textMatch {
	var out []textMatch
	for at := 0; at+len(needle) <= len(text); {
		i := index(text[at:], needle)
		if i < 0 {
			break
		}
		a := at + i
		b := a + len(query)
		if !wholeWords || wholeWordAt(text, a, b) {
			out = append(out, textMatch{a, b})
			if len(out) >= limit {
				break
			}
		}
		at = b
		if b == a {
			at++
		}
	}
	return out
}

// wholeWordAt reports whether the match a to b is a whole word: a letter,
// a digit or an underscore on neither side.
func wholeWordAt(text string, a, b int) bool {
	if a > 0 {
		r, _ := utf8.DecodeLastRuneInString(text[:a])
		if isWordRune(r) {
			return false
		}
	}
	if b < len(text) {
		r, _ := utf8.DecodeRuneInString(text[b:])
		if isWordRune(r) {
			return false
		}
	}
	return true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// asciiLower lowers the ASCII letters of s, keeping its length, as the
// scan compares bytes.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func equalFoldASCII(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

// scanDocuments scans the inputs in order, grouping matches by document.
// It uses one worker per input when there are several and no caller asks
// for a fixed worker count; small or single-input scans stay on this
// goroutine to avoid setup cost. Arguments and results are unchanged by
// parallelism: rows, files and truncated match the serial algorithm.
func scanDocuments(inputs []searchInput, query string, opt searchOptions, cancel <-chan struct{}) ([]searchRow, int, error, bool) {
	return scanDocumentsWith(0, inputs, query, opt, cancel)
}

// inputResult is the raw matches of one input, kept with its position so
// the caller can put results back in the original order.
type inputResult struct {
	index     int
	matches   []textMatch
	cancelled bool
}

// scanInput performs the matching half of the old loop: it has no knowledge
// of the global total, which the aggregator applies in input order.
func scanInput(cs *compiledSearch, in searchInput, limit int, cancel <-chan struct{}) inputResult {
	res := inputResult{index: -1}
	if cs.lineSafe && in.doc != nil {
		var wasCancelled bool
		var carry []byte
		res.matches, wasCancelled, carry = cs.scanSnapshot(in.snap, limit, cancel, carry)
		res.cancelled = wasCancelled
		_ = carry
		return res
	}
	var text string
	if in.doc != nil {
		text = in.snap.String()
	} else {
		text = in.text
	}
	res.matches, res.cancelled = cs.scanCancel(text, limit, cancel)
	return res
}

// scanDocumentsWith runs the scan with at most workers goroutines; workers<=1
// forces the serial path, which is also the reference for consistency tests.
func scanDocumentsWith(workers int, inputs []searchInput, query string, opt searchOptions, cancel <-chan struct{}) (rows []searchRow, files int, err error, truncated bool) {
	if len(inputs) == 0 || query == "" {
		return nil, 0, nil, false
	}
	if cancelled(cancel) {
		return nil, 0, nil, false
	}
	cs, compileErr := compileSearch(query, opt)
	if compileErr != nil {
		return nil, 0, compileErr, false
	}

	// Each input is capped per file; the global cap is applied in input
	// order during aggregation, which keeps results identical to the
	// serial algorithm. Workers may scan a little beyond the global cap,
	// but that buys parallelism without changing any result.
	perFile := searchMaxPerFile + 1
	results := make([]inputResult, len(inputs))
	if workers == 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 1 || workers > 8 {
		workers = 8
	}
	if len(inputs) < 2 {
		workers = 1
	} else if workers > len(inputs) {
		workers = len(inputs)
	}

	if workers == 1 {
		for i, in := range inputs {
			if cancelled(cancel) {
				return rows, files, nil, truncated
			}
			res := scanInput(cs, in, perFile, cancel)
			res.index = i
			results[i] = res
			if res.cancelled {
				return rows, files, nil, truncated
			}
		}
	} else {
		jobs := make(chan int)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					if cancelled(cancel) {
						return
					}
					res := scanInput(cs, inputs[i], perFile, cancel)
					res.index = i
					results[i] = res
				}
			}()
		}
		for i := range inputs {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}

	total := 0
	for i, res := range results {
		if cancelled(cancel) {
			return rows, files, nil, truncated
		}
		if res.cancelled {
			return rows, files, nil, truncated
		}
		if res.index < 0 {
			continue
		}
		in := inputs[i]
		matches := res.matches
		remaining := min(searchMaxPerFile, searchMaxTotal-total)
		if len(matches) > remaining {
			matches = matches[:remaining]
			truncated = true
		}
		if len(matches) == 0 {
			continue
		}
		files++
		rows = append(rows, searchRow{header: true, doc: in.doc, path: in.path, count: len(matches)})
		if in.doc != nil {
			for _, m := range matches {
				hit := makeHit(in.doc, in.snap, m)
				rows = append(rows, searchRow{hit: hit, path: hit.path})
			}
		} else {
			for _, m := range matches {
				hit := makeTextHit(in.path, in.text, m)
				rows = append(rows, searchRow{hit: hit, path: hit.path})
			}
		}
		total += len(matches)
		if total >= searchMaxTotal && i < len(inputs)-1 {
			truncated = true
		}
	}
	return rows, files, nil, truncated
}

func cancelled(cancel <-chan struct{}) bool {
	select {
	case <-cancel:
		return true
	default:
		return false
	}
}

// makeHit describes one match of a document: the line it is on, and the
// line clipped around it for the panel.
func makeHit(doc *Document, snap editor.Snapshot, m textMatch) searchHit {
	line := snap.LineOf(m.start)
	lineStart := snap.LineStart(line)
	col := m.start - lineStart
	preview, at, n := previewLine(snap.Line(line), col, m.end-m.start)
	return searchHit{
		doc:      doc,
		path:     doc.Path,
		version:  snap.Version(),
		start:    m.start,
		end:      m.end,
		line:     line,
		col:      col,
		preview:  preview,
		matchAt:  at,
		matchLen: n,
	}
}

// makeTextHit describes a match in a disk file that has no open document.
// Its path is what revealLocation uses to open the file when the user picks
// the hit; start and end are text offsets, unused until a tab exists.
func makeTextHit(path, text string, m textMatch) searchHit {
	line := strings.Count(text[:m.start], "\n")
	lineStart := strings.LastIndexByte(text[:m.start], '\n') + 1
	col := m.start - lineStart
	lineEnd := strings.IndexByte(text[m.start:], '\n')
	if lineEnd < 0 {
		lineEnd = len(text)
	} else {
		lineEnd += m.start
	}
	preview, at, n := previewLine(text[lineStart:lineEnd], col, m.end-m.start)
	return searchHit{
		path:     path,
		line:     line,
		col:      col,
		start:    m.start,
		end:      m.end,
		preview:  preview,
		matchAt:  at,
		matchLen: n,
	}
}

// previewLine clips line around the match at col, length bytes long: at
// most about 240 bytes of it, starting a little before the match. It
// replaces tabs with spaces and adds an ellipsis at either cut end. The
// returned offset and length mark the match inside the preview.
func previewLine(line string, col, length int) (preview string, at, n int) {
	const maxBytes = 240
	col = max(0, min(col, len(line)))
	length = max(0, min(length, len(line)-col))
	start := 0
	if col > 80 {
		start = col - 60
		for start > 0 && !utf8.RuneStart(line[start]) {
			start--
		}
	}
	end := min(len(line), start+maxBytes)
	if end < col+length {
		// A match longer than the preview brings its own end.
		end = min(len(line), col+length)
	}
	for end > col+length && end < len(line) && !utf8.RuneStart(line[end]) {
		end--
	}
	before := expandTabs(line[start:col])
	match := expandTabs(line[col : col+length])
	after := expandTabs(line[col+length : end])
	var b strings.Builder
	b.WriteString(before)
	b.WriteString(match)
	b.WriteString(after)
	preview = b.String()
	at = len(before)
	if start > 0 {
		preview = "…" + preview
		at += len("…")
	}
	if end < len(line) {
		preview += "…"
	}
	return preview, at, len(match)
}

func expandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	return strings.ReplaceAll(s, "\t", "    ")
}

// splitPreview cuts a hit's preview into the text before the match, the
// match, and the text after it, for the row to highlight the middle.
func splitPreview(h searchHit) (string, string, string) {
	at := max(0, min(h.matchAt, len(h.preview)))
	end := max(at, min(at+h.matchLen, len(h.preview)))
	return h.preview[:at], h.preview[at:end], h.preview[end:]
}

// openSearchPanel shows the panel, focused. Nothing is searched until the
// user asks, with Enter or the search button.
func (a *App) openSearchPanel() {
	a.openSearchPanelScope(false)
}

// openSearchPanelOpenFiles shows the panel restricted to the documents
// open in either pane, the original ZPad behaviour.
func (a *App) openSearchPanelOpenFiles() {
	a.openSearchPanelScope(true)
}

func (a *App) openSearchPanelScope(openFilesOnly bool) {
	if a.showSettings || a.aboutOpen || a.renameOpen || a.snippetsOpen ||
		a.snippetEditOpen || a.groupEditOpen || a.diffOpen {
		return
	}
	a.searchOpenFilesOnly = openFilesOnly
	a.searchOpen = true
	a.searchFocus = true
	a.update()
}

// closeSearchPanel hides the panel and keeps the query and the results,
// so opening it again shows where the user was. The clear button, not
// Escape, is what forgets them.
func (a *App) closeSearchPanel() {
	if !a.searchOpen {
		return
	}
	a.searchOpen = false
	a.update()
}

// clearSearchInput empties the field and forgets the results, as the clear
// button does; opening the panel again then starts from nothing.
func (a *App) clearSearchInput() {
	a.searchQuery = ""
	a.searchInputChanged()
	a.searchFocus = true
}

// searchOptionsNow returns the toggles as they are now, to compare with
// the ones the rows were found with.
func (a *App) searchOptionsNow() searchOptions {
	return searchOptions{
		caseSensitive: a.searchCase,
		wholeWord:     a.searchWord,
		regex:         a.searchRegex,
	}
}

// searchFresh reports whether the rows stand for the query and toggles
// the panel shows now.
func (a *App) searchFresh() bool {
	return a.searchQuery != "" && a.searchQuery == a.searchRanFor &&
		a.searchOptionsNow() == a.searchRanOptions
}

// searchInputChanged drops results that no longer match what the panel
// shows, as typing or a toggle does, and waits for Enter or the search
// button.
func (a *App) searchInputChanged() {
	a.stopSearch()
	a.searchList = ui.ListState{}
	a.searchRows = nil
	a.searchFiles = 0
	a.searchSel = -1
	a.searchBusy = false
	a.searchErr = ""
	a.searchTruncated = false
	a.searchRanFor = ""
	a.searchRanOptions = searchOptions{}
}

// submitSearch is Enter: it searches a query or toggles not searched yet,
// and opens the chosen match when the rows are current.
func (a *App) submitSearch() {
	if a.searchQuery == "" {
		return
	}
	if !a.searchFresh() {
		a.startSearch()
		return
	}
	if hit, ok := a.selectedSearchHit(); ok {
		a.revealHit(hit)
		return
	}
	a.startSearch()
}

// searchInputs gathers what to scan: every open document first, so its
// unsaved text is searched, then the files of the workspace that have no
// tab. An open document is never read from disk a second time.
func (a *App) searchOpenInputs() ([]searchInput, map[string]bool) {
	docs := a.openDocuments()
	inputs := make([]searchInput, 0, len(docs))
	open := make(map[string]bool, len(docs))
	for _, doc := range docs {
		if doc.Path != "" {
			open[pathKey(doc.Path)] = true
		}
		inputs = append(inputs, searchInput{doc: doc, path: doc.Path, snap: doc.Buffer.Snapshot()})
	}
	return inputs, open
}

// addWorkspaceInputs appends workspace files with no open tab. It runs off
// the main thread and stops when cancel closes.
func (a *App) addWorkspaceInputs(inputs []searchInput, open map[string]bool, cancel <-chan struct{}) []searchInput {
	if a.root == "" {
		return inputs
	}
	files.WalkTextFiles(a.root, cancel, func(path string) bool {
		abs, err := filepath.Abs(path)
		if err != nil {
			return true
		}
		if open[pathKey(abs)] {
			return true
		}
		info, err := os.Stat(abs)
		if err != nil || info.IsDir() || info.Size() > largeDegradeBytes || isBinaryFile(abs) {
			return true
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return true
		}
		text, _, err := encoding.DetectAndDecodeOwned(data)
		if err != nil {
			return true
		}
		inputs = append(inputs, searchInput{path: abs, text: text})
		return true
	})
	return inputs
}

// isBinaryFile checks the first sniffBytes of path for a NUL byte, as
// isBinary does for a buffer, without reading the whole file twice.
func isBinaryFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	var head [sniffBytes]byte
	n, _ := f.Read(head[:])
	return isBinary(head[:n])
}

// startSearch scans the gathered inputs off the main thread; only the
// newest scan's results are kept.
func (a *App) startSearch() {
	a.stopSearch()
	a.searchGen++
	gen := a.searchGen
	query := a.searchQuery
	opt := a.searchOptionsNow()
	if query == "" {
		a.searchRows = nil
		a.searchFiles = 0
		a.searchErr = ""
		a.searchTruncated = false
		a.searchBusy = false
		a.searchSel = -1
		return
	}
	inputs, open := a.searchOpenInputs()
	cancel := make(chan struct{})
	a.searchCancel = cancel
	a.searchBusy = true
	a.searchErr = ""
	a.searchTruncated = false
	// Results of the query before this one would jump to places that no
	// longer match; show the scan on its way instead.
	a.searchRows = nil
	a.searchFiles = 0
	a.searchSel = -1
	run := func() {
		if !a.searchOpenFilesOnly {
			inputs = a.addWorkspaceInputs(inputs, open, cancel)
		}
		rows, files, err, truncated := scanDocuments(inputs, query, opt, cancel)
		a.onUI(func() {
			if gen != a.searchGen {
				return
			}
			a.searchCancel = nil
			a.searchBusy = false
			rows = a.filterOpenRows(rows)
			files = 0
			for _, row := range rows {
				if row.header {
					files++
				}
			}
			a.searchRows = rows
			a.searchFiles = files
			a.searchTruncated = truncated
			a.searchSel = firstHitRow(rows)
			a.searchRanFor = query
			a.searchRanOptions = opt
			if err != nil {
				a.searchErr = locales.SearchInvalidRegex()
				a.searchRows = nil
				a.searchFiles = 0
				a.searchSel = -1
			}
		})
	}
	if a.win == nil {
		// Tests have no window to marshal through; scan now, so a frame
		// shows the results the click or the key asked for.
		run()
		return
	}
	go run()
}

// stopSearch drops the scan on its way, if any: its generation is old, so
// its results are ignored when they arrive.
func (a *App) stopSearch() {
	a.searchGen++
	if a.searchCancel != nil {
		close(a.searchCancel)
		a.searchCancel = nil
	}
}

// filterOpenRows drops the groups of documents closed since the scan took
// its snapshots, so no result leads to a tab that is gone.
func (a *App) filterOpenRows(rows []searchRow) []searchRow {
	open := make(map[*Document]bool)
	for _, doc := range a.openDocuments() {
		open[doc] = true
	}
	oldLen := len(rows)
	out := rows[:0]
	removing := false
	for _, row := range rows {
		if row.header {
			// A disk hit has no document; it stays until the user picks it.
			removing = row.doc != nil && !open[row.doc]
		}
		if removing {
			continue
		}
		out = append(out, row)
	}
	clear(rows[len(out):oldLen])
	return out
}

func firstHitRow(rows []searchRow) int {
	for i, row := range rows {
		if !row.header {
			return i
		}
	}
	return -1
}

// selectedSearchHit returns the match the list chooses, or the first one
// when the list has no choice.
func (a *App) selectedSearchHit() (searchHit, bool) {
	if a.searchSel >= 0 && a.searchSel < len(a.searchRows) && !a.searchRows[a.searchSel].header {
		return a.searchRows[a.searchSel].hit, true
	}
	for _, row := range a.searchRows {
		if !row.header {
			return row.hit, true
		}
	}
	return searchHit{}, false
}

// revealHit shows the document of a match, selects it, and closes the
// panel. A document edited since the scan is searched again, and the match
// nearest the line the results showed is taken.
func (a *App) revealHit(h searchHit) {
	if h.doc == nil {
		// A workspace hit in a file no tab shows: open it and land where
		// the scan found the match.
		a.closeSearchPanel()
		a.revealLocation(revealRequest{
			path: h.path, line: h.line, col: h.col,
			selLen: h.end - h.start,
		})
		return
	}
	if !a.isOpenDocument(h.doc) {
		a.closeSearchPanel()
		return
	}
	a.activateDocument(h.doc)
	tab := a.tabForDocument(h.doc)
	if tab == nil {
		a.closeSearchPanel()
		return
	}
	if tab.preview {
		tab.preview = false
	}
	start, end, ok := a.matchFor(h)
	if ok {
		tab.state.Select(start, end)
	}
	a.focusEditor = true
	a.closeSearchPanel()
}

func (a *App) isOpenDocument(doc *Document) bool {
	for _, d := range a.openDocuments() {
		if d == doc {
			return true
		}
	}
	return false
}

// tabForDocument returns the tab showing doc, the active pane's first.
func (a *App) tabForDocument(doc *Document) *Tab {
	for _, pane := range []int{a.activePane, 1 - a.activePane} {
		if pane == 1 && !a.split {
			continue
		}
		for _, tab := range a.pane(pane).tabs {
			if tab.doc == doc {
				return tab
			}
		}
	}
	return nil
}

// matchFor returns where a hit is now: as found, when the text is as the
// scan left it, else the nearest match of the query in the text it has.
func (a *App) matchFor(h searchHit) (start, end int, ok bool) {
	snap := h.doc.Buffer.Snapshot()
	if snap.Version() == h.version {
		return h.start, h.end, true
	}
	opt := searchOptions{
		caseSensitive: a.searchCase,
		wholeWord:     a.searchWord,
		regex:         a.searchRegex,
	}
	matches, err := scanText(snap.String(), a.searchQuery, opt, 1000)
	if err != nil || len(matches) == 0 {
		return 0, 0, false
	}
	best, bestDist := matches[0], absInt(snap.LineOf(matches[0].start)-h.line)
	for _, m := range matches[1:] {
		if d := absInt(snap.LineOf(m.start) - h.line); d < bestDist {
			best, bestDist = m, d
		}
	}
	return best.start, best.end, true
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// pruneSearchDocument drops the rows of a document that closed while the
// panel was open, so no result leads to a tab that is gone.
func (a *App) pruneSearchDocument(doc *Document) {
	if doc == nil || len(a.searchRows) == 0 {
		return
	}
	if a.isOpenDocument(doc) {
		return
	}
	oldLen := len(a.searchRows)
	out := a.searchRows[:0]
	removing := false
	for _, row := range a.searchRows {
		if row.header {
			removing = row.doc == doc
		}
		if removing {
			continue
		}
		out = append(out, row)
	}
	clear(a.searchRows[len(out):oldLen])
	a.searchRows = out
	a.searchFiles = 0
	for _, row := range a.searchRows {
		if row.header {
			a.searchFiles++
		}
	}
	a.searchSel = firstHitRow(a.searchRows)
	if a.searchOpen {
		a.update()
	}
}
