package app

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/helloxz/zpad/internal/settings"
)

func matchStrings(t *testing.T, text, query string, opt searchOptions, limit int) []string {
	t.Helper()
	ms, err := scanText(text, query, opt, limit)
	if err != nil {
		t.Fatalf("scanText(%q): %v", query, err)
	}
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = text[m.start:m.end]
	}
	return out
}

func TestScanTextPlainMatchesCase(t *testing.T) {
	text := "Needle needle NEEDLE"
	if got := matchStrings(t, text, "needle", searchOptions{caseSensitive: true}, 10); !slices.Equal(got, []string{"needle"}) {
		t.Fatalf("case sensitive: %q", got)
	}
	if got := matchStrings(t, text, "needle", searchOptions{}, 10); !slices.Equal(got, []string{"Needle", "needle", "NEEDLE"}) {
		t.Fatalf("case insensitive: %q", got)
	}
}

func TestScanTextUnicodeCaseInsensitive(t *testing.T) {
	text := "Ärger ärger ÄRGER"
	if got := matchStrings(t, text, "ärger", searchOptions{}, 10); len(got) != 3 {
		t.Fatalf("matches %q, want 3", got)
	}
}

func TestScanTextWholeWord(t *testing.T) {
	text := "cat scatter cat_ cat. cat"
	got := matchStrings(t, text, "cat", searchOptions{caseSensitive: true, wholeWord: true}, 10)
	if len(got) != 3 {
		t.Fatalf("whole word matches %d, want 3: %q", len(got), got)
	}
}

func TestScanTextRegex(t *testing.T) {
	text := "cat cot cut"
	if got := matchStrings(t, text, `c[ao]t`, searchOptions{regex: true}, 10); !slices.Equal(got, []string{"cat", "cot"}) {
		t.Fatalf("regex matches %q", got)
	}
	if got := matchStrings(t, "CAT cat", "cat", searchOptions{regex: true}, 10); len(got) != 2 {
		t.Fatalf("case-insensitive regex matches %q, want 2", got)
	}
	if _, err := scanText(text, `(`, searchOptions{regex: true}, 10); err == nil {
		t.Fatal("an invalid regular expression did not fail")
	}
}

func TestScanTextDoesNotOverlap(t *testing.T) {
	text := "aaaa"
	if got := matchStrings(t, text, "aa", searchOptions{}, 10); len(got) != 2 {
		t.Fatalf("matches %d, want 2", len(got))
	}
	if got := matchStrings(t, text, "aa", searchOptions{}, 2); len(got) != 2 {
		t.Fatalf("limit: matches %d, want 2", len(got))
	}
}

func TestPreviewLineClipsAroundMatch(t *testing.T) {
	line := strings.Repeat("x", 200) + "needle" + strings.Repeat("y", 200)
	preview, at, n := previewLine(line, 200, len("needle"))
	if n != len("needle") {
		t.Fatalf("match length %d", n)
	}
	if !strings.HasPrefix(preview, "…") || !strings.HasSuffix(preview, "…") {
		t.Fatalf("preview not clipped: %q", preview)
	}
	if preview[at:at+n] != "needle" {
		t.Fatalf("match at %d is %q", at, preview[at:at+n])
	}
}

func TestPreviewLineExpandsTabs(t *testing.T) {
	preview, at, n := previewLine("\tneedle", 1, len("needle"))
	if preview[at:at+n] != "needle" {
		t.Fatalf("match at %d is %q", at, preview[at:at+n])
	}
	if !strings.HasPrefix(preview, "    ") {
		t.Fatalf("tab not expanded: %q", preview)
	}
}

func TestSearchScansEachOpenDocumentOnce(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	doc := docAt("/tmp/a.txt", "needle and needle")
	a.addDocument(doc)
	a.toggleSplit() // the same document in both panes
	a.searchQuery = "needle"
	a.startSearch()

	if a.searchFiles != 1 {
		t.Fatalf("files %d, want 1", a.searchFiles)
	}
	hits := 0
	for _, row := range a.searchRows {
		if !row.header {
			hits++
		}
	}
	if hits != 2 {
		t.Fatalf("hits %d, want 2 (the document is open in both panes)", hits)
	}
}

func TestSearchGroupsByDocument(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "needle"))
	a.addDocument(docAt("/tmp/b.txt", "no match"))
	untitled := newUntitled(1, "UTF-8")
	untitled.Buffer.Set("needle in an untitled document")
	a.addDocument(untitled)
	a.searchQuery = "needle"
	a.startSearch()

	var headers []string
	for _, row := range a.searchRows {
		if row.header {
			headers = append(headers, row.doc.Name())
		}
	}
	want := []string{"a.txt", untitled.Name()}
	if !slices.Equal(headers, want) {
		t.Fatalf("headers %q, want %q", headers, want)
	}
}

func TestRevealHitSelectsTheMatch(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	doc := docAt("/tmp/a.txt", "first\nneedle here\nlast")
	a.addDocument(doc)
	a.searchQuery = "needle"
	a.startSearch()

	a.openSearchPanel()
	hit, ok := a.selectedSearchHit()
	if !ok {
		t.Fatalf("no hit; rows %#v", a.searchRows)
	}
	a.revealHit(hit)

	if a.searchOpen {
		t.Fatal("the panel stayed open after a jump")
	}
	tab := a.tabForDocument(doc)
	if tab == nil {
		t.Fatal("no tab for the document")
	}
	if got := tab.state.SelectedText(); got != "needle" {
		t.Fatalf("selected %q, want needle", got)
	}
}

func TestRevealHitFindsTheMatchAgainAfterAnEdit(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	doc := docAt("/tmp/a.txt", "first\nneedle here")
	a.addDocument(doc)
	a.searchQuery = "needle"
	a.startSearch()
	hit, ok := a.selectedSearchHit()
	if !ok {
		t.Fatal("no hit")
	}

	doc.Buffer.Set("an edit\nfirst\nneedle moved\nlast")
	a.openSearchPanel()
	a.revealHit(hit)

	tab := a.tabForDocument(doc)
	if got := tab.state.SelectedText(); got != "needle" {
		t.Fatalf("selected %q after the edit, want needle", got)
	}
}

func TestRevealHitLeavesPreviewForTheSource(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	doc := docAt("/tmp/a.md", "# needle")
	a.addDocument(doc)
	a.ToggleMarkdownPreview()
	if !a.activeTab().preview {
		t.Fatal("the tab is not in preview")
	}
	a.searchQuery = "needle"
	a.startSearch()
	hit, ok := a.selectedSearchHit()
	if !ok {
		t.Fatal("no hit")
	}

	a.openSearchPanel()
	a.revealHit(hit)
	tab := a.tabForDocument(doc)
	if tab.preview {
		t.Fatal("the tab stayed in preview")
	}
	if got := tab.state.SelectedText(); got != "needle" {
		t.Fatalf("selected %q", got)
	}
}

func TestPruneSearchDocumentDropsAClosedTab(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "needle"))
	a.addDocument(docAt("/tmp/b.txt", "needle"))
	a.searchQuery = "needle"
	a.startSearch()
	a.openSearchPanel()

	a.removeTab(0, 0)
	if a.searchFiles != 1 {
		t.Fatalf("files %d after closing a tab, want 1", a.searchFiles)
	}
	for _, row := range a.searchRows {
		if row.header && row.doc.Path == "/tmp/a.txt" {
			t.Fatal("a closed tab still heads results")
		}
	}
}

func TestSearchPanelEmptyQueryHasNoRows(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "needle"))
	a.searchQuery = "needle"
	a.startSearch()
	if len(a.searchRows) == 0 {
		t.Fatal("no rows before clearing")
	}

	a.searchQuery = ""
	a.startSearch()
	if len(a.searchRows) != 0 || a.searchBusy {
		t.Fatalf("rows %d busy %v after clearing", len(a.searchRows), a.searchBusy)
	}
}

func TestScanDocumentsCapsMatches(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	doc := docAt("/tmp/a.txt", strings.Repeat("needle ", searchMaxPerFile+50))
	a.addDocument(doc)
	inputs := []searchInput{{doc: doc, snap: doc.Buffer.Snapshot()}}

	rows, files, err, truncated := scanDocuments(inputs, "needle", searchOptions{}, make(chan struct{}))
	if err != nil {
		t.Fatal(err)
	}
	if files != 1 {
		t.Fatalf("files %d", files)
	}
	hits := 0
	for _, row := range rows {
		if !row.header {
			hits++
		}
	}
	if hits != searchMaxPerFile {
		t.Fatalf("hits %d, want %d", hits, searchMaxPerFile)
	}
	if !truncated {
		t.Fatal("the cap did not report that it left matches out")
	}
}

func TestScanDocumentsStopsWhenCancelled(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	doc := docAt("/tmp/a.txt", "needle")
	a.addDocument(doc)
	inputs := []searchInput{{doc: doc, snap: doc.Buffer.Snapshot()}}
	cancel := make(chan struct{})
	close(cancel)

	rows, _, _, _ := scanDocuments(inputs, "needle", searchOptions{}, cancel)
	if len(rows) != 0 {
		t.Fatalf("rows %d after a cancel, want 0", len(rows))
	}
}

func TestFilterOpenRowsDropsAClosedDocument(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	aDoc := docAt("/tmp/a.txt", "needle")
	bDoc := docAt("/tmp/b.txt", "needle")
	a.addDocument(aDoc)
	a.addDocument(bDoc)
	a.searchQuery = "needle"
	a.startSearch()

	rows := a.filterOpenRows(append([]searchRow(nil), a.searchRows...))
	if len(rows) == 0 {
		t.Fatal("all rows were dropped")
	}
	a.removeTab(0, 0)
	rows = a.filterOpenRows(append([]searchRow(nil), a.searchRows...))
	for _, row := range rows {
		if row.doc == aDoc || (!row.header && row.hit.doc == aDoc) {
			t.Fatal("a closed document still has a row")
		}
	}
}

func TestPruneSearchDocumentRunsWhileClosed(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	aDoc := docAt("/tmp/a.txt", "needle")
	a.addDocument(aDoc)
	a.addDocument(docAt("/tmp/b.txt", "needle"))
	a.searchQuery = "needle"
	a.startSearch()
	a.closeSearchPanel()
	if a.searchOpen {
		t.Fatal("the panel did not close")
	}

	// Results are kept while closed, but the document that closes must
	// not stay referenced by them: its buffer could be large.
	a.removeTab(0, 0)
	if a.searchFiles != 1 {
		t.Fatalf("files %d after closing a tab while closed, want 1", a.searchFiles)
	}
	for _, row := range a.searchRows {
		if row.header && row.doc == aDoc {
			t.Fatal("a closed document still heads results")
		}
		if !row.header && row.hit.doc == aDoc {
			t.Fatal("a closed document still has a result")
		}
	}
}

// scanCancel must produce exactly the same matches as the plain scan for
// every regex shape, including whole-word filtering and empty matches.
func TestScanCancelMatchesScanSemantics(t *testing.T) {
	cases := []struct {
		text string
		q    string
		opt  searchOptions
	}{
		{"alpha beta alpha", "alpha", searchOptions{}},
		{"alpha beta alpha", "alpha", searchOptions{wholeWord: true}},
		{"aXa aXa", "a.a", searchOptions{regex: true}},
		{"aXa aXa", "a.a", searchOptions{regex: true, wholeWord: true}},
		{"aaa", "a*", searchOptions{regex: true}}, // empty matches
		{"foo\nbar\nfoo", "foo", searchOptions{}},
		{"Ärger äRGER", "ärger", searchOptions{regex: true}},
		{"one two one", "one", searchOptions{caseSensitive: true}},
	}
	for _, tc := range cases {
		cs, err := compileSearch(tc.q, tc.opt)
		if err != nil {
			t.Fatalf("compile %q: %v", tc.q, err)
		}
		want := cs.scan(tc.text, 100)
		got, cancelled := cs.scanCancel(tc.text, 100, make(chan struct{}))
		if cancelled {
			t.Fatalf("unexpected cancel for %q", tc.q)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("scanCancel(%q) = %v, want %v", tc.q, got, want)
		}
	}
}

// A regex search over a large text must stop when cancel closes instead of
// running FindAllStringIndex over the whole buffer.
func TestScanCancelStopsRegexOnLargeText(t *testing.T) {
	// Use a real regex (with a metacharacter): a meta-free query now takes
	// the literal fast path, whose cancellation is handled by scanSnapshot.
	cs, err := compileSearch("needle.*", searchOptions{regex: true})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("no match here\n", 200_000)
	cancel := make(chan struct{})
	close(cancel)
	start := time.Now()
	got, cancelled := cs.scanCancel(text, 10, cancel)
	if !cancelled {
		t.Fatal("closed cancel did not stop the regex scan")
	}
	if len(got) != 0 {
		t.Fatalf("matches after cancel: %v", got)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("cancel took %v, expected a prompt stop", elapsed)
	}
}

// scanDocuments with a cancelled context returns no rows for a regex query.
func TestScanDocumentsRegexStopsWhenCancelled(t *testing.T) {
	doc := docAt("/tmp/a.txt", strings.Repeat("needle\n", 100_000))
	inputs := []searchInput{{doc: doc, snap: doc.Buffer.Snapshot()}}
	cancel := make(chan struct{})
	close(cancel)
	rows, _, _, _ := scanDocuments(inputs, "needle", searchOptions{regex: true}, cancel)
	if len(rows) != 0 {
		t.Fatalf("rows %d after a regex cancel, want 0", len(rows))
	}
}

// A regex query with no metacharacters takes the literal fast path and
// produces exactly the same matches as a plain literal query.
func TestPseudoRegexUsesLiteralPath(t *testing.T) {
	text := "Alpha alpha ALPHA\nneedle in haystack\n"
	cases := []struct {
		q   string
		opt searchOptions
	}{
		{"needle", searchOptions{regex: true}},
		{"needle", searchOptions{regex: true, caseSensitive: true}},
		{"alpha", searchOptions{regex: true, wholeWord: true}},
	}
	for _, tc := range cases {
		cs, err := compileSearch(tc.q, tc.opt)
		if err != nil {
			t.Fatal(err)
		}
		if cs.re != nil {
			t.Fatalf("%q took the regexp path; meta-free queries must use the literal path", tc.q)
		}
		plainOpt := tc.opt
		plainOpt.regex = false
		want, err := scanText(text, tc.q, plainOpt, 100)
		if err != nil {
			t.Fatal(err)
		}
		got := cs.scan(text, 100)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("pseudo-regex %q = %v, plain = %v", tc.q, got, want)
		}
	}
}

// A query with real metacharacters must stay on the regexp path.
func TestPseudoRegexWithMetaStaysRegex(t *testing.T) {
	for _, q := range []string{"needle.*", "a|b", "^foo", "[abc]", `a\.b`, "x+y", "a?b", "a{b}"} {
		cs, err := compileSearch(q, searchOptions{regex: true})
		if err != nil {
			t.Fatalf("compile %q: %v", q, err)
		}
		if cs.re == nil {
			t.Errorf("%q should stay on the regexp path", q)
		}
	}
}

// Non-ASCII meta-free queries still use RE2 for Unicode case folding, and
// match the same way a plain non-ASCII query does.
func TestPseudoRegexUnicodeFallback(t *testing.T) {
	text := "Ärger äRGER ÄRGER\n"
	cs, err := compileSearch("ärger", searchOptions{regex: true})
	if err != nil {
		t.Fatal(err)
	}
	if cs.re == nil {
		t.Fatal("non-ASCII meta-free query should keep RE2")
	}
	plain, err := scanText(text, "ärger", searchOptions{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := cs.scan(text, 100); !reflect.DeepEqual(got, plain) {
		t.Fatalf("pseudo-regex unicode = %v, plain = %v", got, plain)
	}
}

// Parallel scanning must produce byte-identical results to the serial
// reference: same rows, order, file count and truncation flag.
func TestScanDocumentsParallelMatchesSerial(t *testing.T) {
	var inputs []searchInput
	for i := 0; i < 24; i++ {
		text := strings.Repeat("needle on line\n", 3+i)
		if i%5 == 0 {
			text = "no match here\n" + text
		}
		path := fmt.Sprintf("/tmp/doc-%02d.txt", i)
		doc := docAt(path, text)
		inputs = append(inputs, searchInput{doc: doc, snap: doc.Buffer.Snapshot(), path: path})
	}
	queries := []struct {
		q   string
		opt searchOptions
	}{
		{"needle", searchOptions{}},
		{"NEEDLE", searchOptions{}},
		{"needle", searchOptions{caseSensitive: true}},
		{"needle", searchOptions{wholeWord: true}},
		{"needle.*", searchOptions{regex: true}},
	}
	for _, tc := range queries {
		serialRows, serialFiles, serialErr, serialTrunc := scanDocumentsWith(1, inputs, tc.q, tc.opt, make(chan struct{}))
		parallelRows, parallelFiles, parallelErr, parallelTrunc := scanDocumentsWith(4, inputs, tc.q, tc.opt, make(chan struct{}))
		if serialErr != nil || parallelErr != nil {
			t.Fatalf("errors: serial=%v parallel=%v", serialErr, parallelErr)
		}
		if serialFiles != parallelFiles || serialTrunc != parallelTrunc {
			t.Fatalf("q=%q files %d/%d truncated %v/%v", tc.q,
				serialFiles, parallelFiles, serialTrunc, parallelTrunc)
		}
		if len(serialRows) != len(parallelRows) {
			t.Fatalf("q=%q rows %d vs %d", tc.q, len(serialRows), len(parallelRows))
		}
		for i := range serialRows {
			if !reflect.DeepEqual(serialRows[i], parallelRows[i]) {
				t.Fatalf("q=%q row %d: serial %+v, parallel %+v", tc.q, i, serialRows[i], parallelRows[i])
			}
		}
	}
}

// A cancelled parallel scan returns promptly and leaves no rows.
func TestScanDocumentsParallelStopsWhenCancelled(t *testing.T) {
	var inputs []searchInput
	for i := 0; i < 12; i++ {
		path := fmt.Sprintf("/tmp/cancel-%02d.txt", i)
		doc := docAt(path, strings.Repeat("needle\n", 200_000))
		inputs = append(inputs, searchInput{doc: doc, snap: doc.Buffer.Snapshot(), path: path})
	}
	cancel := make(chan struct{})
	close(cancel)
	rows, _, _, _ := scanDocumentsWith(4, inputs, "needle", searchOptions{}, cancel)
	if len(rows) != 0 {
		t.Fatalf("rows %d after cancel", len(rows))
	}
}

// A regex scan over text larger than the window must produce the same
// matches as a whole-text scan, including matches spanning a window edge.
func TestScanCancelWindowedMatchesWholeText(t *testing.T) {
	// Put a match right at a 256KB window boundary (256*1024 = 262144).
	text := strings.Repeat("x", 262140) + "TARGET" + strings.Repeat("y", 100)
	cs, err := compileSearch("TARGE.T", searchOptions{regex: true})
	if err != nil {
		t.Fatal(err)
	}
	want := cs.scan(text, 10)
	got, cancelled := cs.scanCancel(text, 10, make(chan struct{}))
	if cancelled {
		t.Fatal("unexpected cancel")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("windowed = %v, whole = %v", got, want)
	}
	// A bounded-width regex with a quantifier also needs correct width.
	cs2, _ := compileSearch("TARGE.{1,3}T", searchOptions{regex: true})
	want2 := cs2.scan(text, 10)
	got2, _ := cs2.scanCancel(text, 10, make(chan struct{}))
	if !reflect.DeepEqual(got2, want2) {
		t.Fatalf("windowed bounded = %v, whole = %v", got2, want2)
	}
}

// Cancel closes during a long regex scan over windowed text: the scan must
// stop early and report cancelled, not run to completion.
func TestScanCancelWindowedStopsEarly(t *testing.T) {
	text := strings.Repeat("no match here\n", 100_000) + "TARGET\n"
	cs, _ := compileSearch("TARGET.*", searchOptions{regex: true})
	cancel := make(chan struct{})
	close(cancel)
	start := time.Now()
	got, cancelled := cs.scanCancel(text, 10, cancel)
	if !cancelled {
		t.Fatal("closed cancel did not stop the windowed scan")
	}
	if len(got) != 0 {
		t.Fatalf("matches after cancel: %v", got)
	}
	if time.Since(start) > time.Second {
		t.Fatal("windowed cancel was not prompt")
	}
}

// Crossing the global match cap must behave identically in parallel and
// serial mode: same rows, files and truncated flag.
func TestScanDocumentsParallelRespectsGlobalCap(t *testing.T) {
	var inputs []searchInput
	for i := 0; i < 30; i++ {
		path := fmt.Sprintf("/tmp/cap-%02d.txt", i)
		text := strings.Repeat("needle on line\n", searchMaxPerFile+10)
		doc := docAt(path, text)
		inputs = append(inputs, searchInput{doc: doc, snap: doc.Buffer.Snapshot(), path: path})
	}
	serialRows, serialFiles, _, serialTrunc := scanDocumentsWith(1, inputs, "needle", searchOptions{}, make(chan struct{}))
	parallelRows, parallelFiles, _, parallelTrunc := scanDocumentsWith(4, inputs, "needle", searchOptions{}, make(chan struct{}))
	if serialFiles != parallelFiles || serialTrunc != parallelTrunc || len(serialRows) != len(parallelRows) {
		t.Fatalf("serial(files=%d trunc=%v rows=%d) != parallel(files=%d trunc=%v rows=%d)",
			serialFiles, serialTrunc, len(serialRows), parallelFiles, parallelTrunc, len(parallelRows))
	}
	for i := range serialRows {
		if !reflect.DeepEqual(serialRows[i], parallelRows[i]) {
			t.Fatalf("row %d differs: %+v vs %+v", i, serialRows[i], parallelRows[i])
		}
	}
	if !serialTrunc {
		t.Fatal("expected truncation at the global cap")
	}
}
