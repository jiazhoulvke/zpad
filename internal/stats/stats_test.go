package stats

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testReporter(t *testing.T, dir, endpoint string) *Reporter {
	t.Helper()
	r := New(Options{
		Dir:       dir,
		ProductID: "zpad",
		Version:   "1.2.3",
		Endpoint:  endpoint,
		OSVersion: "15.3",
		Logf:      func(string, ...any) {},
	})
	r.allowed.Store(true)
	r.startWait = 0
	r.jitter = 0
	r.retryWait = 0
	return r
}

func stopReporter(t *testing.T, r *Reporter) {
	t.Helper()
	r.Close()
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
		t.Fatal("reporter worker did not stop")
	}
}

func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func tryReadState(dir string) (state, bool) {
	data, err := os.ReadFile(filepath.Join(dir, fileName))
	if err != nil {
		return state{}, false
	}
	var s state
	if err := json.Unmarshal(data, &s); err != nil {
		return state{}, false
	}
	return s, true
}

func readState(t *testing.T, dir string) state {
	t.Helper()
	s, ok := tryReadState(dir)
	if !ok {
		t.Fatalf("no readable %s in %s", fileName, dir)
	}
	return s
}

func TestSendsAndPersists(t *testing.T) {
	dir := t.TempDir()
	seen := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method %s, want POST", r.Method)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content type %q, want application/json", got)
		}
		var p map[string]any
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Errorf("decode payload: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		seen <- p
		io.WriteString(w, `{"code":200,"msg":"success","data":{"accepted":1}}`)
	}))
	defer srv.Close()

	r := testReporter(t, dir, srv.URL)
	r.client = srv.Client()
	r.Start(true)
	defer stopReporter(t, r)

	var p map[string]any
	select {
	case p = <-seen:
	case <-time.After(2 * time.Second):
		t.Fatal("no request arrived")
	}

	if got := p["product_id"]; got != "zpad" {
		t.Errorf("product_id %v, want zpad", got)
	}
	if got := p["app_version"]; got != "1.2.3" {
		t.Errorf("app_version %v, want 1.2.3", got)
	}
	if got := p["os"]; got != runtime.GOOS {
		t.Errorf("os %v, want %s", got, runtime.GOOS)
	}
	if got := p["arch"]; got != runtime.GOARCH {
		t.Errorf("arch %v, want %s", got, runtime.GOARCH)
	}
	if got := p["os_version"]; got != "15.3" {
		t.Errorf("os_version %v, want 15.3", got)
	}
	id, _ := p["install_id"].(string)
	if !uuidV4.MatchString(id) {
		t.Errorf("install_id %q is not a UUID v4", id)
	}
	if len(p) != 6 {
		t.Errorf("payload has %d fields, want 6: %v", len(p), p)
	}

	waitFor(t, "saved success", func() bool {
		s, ok := tryReadState(dir)
		return ok && s.LastSuccess != 0
	})
	s := readState(t, dir)
	if s.InstallID != id {
		t.Errorf("persisted install id %q, want %q", s.InstallID, id)
	}
	if s.LastVersion != "1.2.3" || s.LastOSVersion != "15.3" {
		t.Errorf("persisted versions %q/%q", s.LastVersion, s.LastOSVersion)
	}
	info, err := os.Stat(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("state permissions %o, want 0600", perm)
	}
}

func TestRetriesOnceOnTransient(t *testing.T) {
	dir := t.TempDir()
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if count.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, `{"code":200}`)
	}))
	defer srv.Close()

	r := testReporter(t, dir, srv.URL)
	r.client = srv.Client()
	r.Start(true)
	defer stopReporter(t, r)

	waitFor(t, "second request", func() bool { return count.Load() == 2 })
	waitFor(t, "saved success", func() bool {
		s, ok := tryReadState(dir)
		return ok && s.LastSuccess != 0
	})
	time.Sleep(50 * time.Millisecond)
	if got := count.Load(); got != 2 {
		t.Fatalf("%d requests, want 2", got)
	}
}

func TestDoesNotRetryOn429(t *testing.T) {
	dir := t.TempDir()
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"code":429,"msg":"rate limit exceeded","data":null}`)
	}))
	defer srv.Close()

	r := testReporter(t, dir, srv.URL)
	r.client = srv.Client()
	r.Start(true)
	defer stopReporter(t, r)

	waitFor(t, "saved failure", func() bool { s, ok := tryReadState(dir); return ok && s.LastAttempt != 0 })
	time.Sleep(50 * time.Millisecond)
	if got := count.Load(); got != 1 {
		t.Fatalf("%d requests, want 1", got)
	}
	s := readState(t, dir)
	if got := s.RetryAfter - s.LastAttempt; got != 60 {
		t.Fatalf("retry after %d seconds, want 60", got)
	}
}

func TestDoesNotRetryOn400(t *testing.T) {
	dir := t.TempDir()
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"code":400,"msg":"unknown product","data":null}`)
	}))
	defer srv.Close()

	r := testReporter(t, dir, srv.URL)
	r.client = srv.Client()
	r.Start(true)
	defer stopReporter(t, r)

	waitFor(t, "saved failure", func() bool { s, ok := tryReadState(dir); return ok && s.LastAttempt != 0 })
	waitFor(t, "stop after a permanent refusal", func() bool { return !r.active() })
	time.Sleep(50 * time.Millisecond)
	if got := count.Load(); got != 1 {
		t.Fatalf("%d requests, want 1", got)
	}
	if got := readState(t, dir).RetryAfter; got != 0 {
		t.Fatalf("retry after %d, want 0", got)
	}
}

// Turning the switch off while a request is in flight cancels it and
// leaves no state behind.
func TestDisableCancelsInFlight(t *testing.T) {
	dir := t.TempDir()
	started := make(chan struct{})
	canceled := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Read the body first: until it is read, the server does not notice
		// that the client went away.
		_, _ = io.Copy(io.Discard, r.Body)
		once.Do(func() { close(started) })
		<-r.Context().Done()
		close(canceled)
	}))
	defer srv.Close()

	r := testReporter(t, dir, srv.URL)
	r.client = srv.Client()
	r.Start(true)
	defer stopReporter(t, r)

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not start")
	}
	r.SetEnabled(false)
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("request was not canceled")
	}
	if _, err := os.Stat(filepath.Join(dir, fileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state written for a canceled request: %v", err)
	}
}

func TestNext(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r := testReporter(t, t.TempDir(), "https://example.com")

	set := func(s state) {
		r.stateMu.Lock()
		r.state = s
		r.failedAt = time.Time{}
		r.stateMu.Unlock()
	}

	// Eleven hours since the last success: one hour left.
	set(state{InstallID: "x", LastSuccess: now.Add(-11 * time.Hour).Unix(), LastAttempt: now.Add(-11 * time.Hour).Unix()})
	if due := r.next(now); !due.After(now) {
		t.Fatalf("due %v, want after %v", due, now)
	}

	// Thirteen hours: due now.
	set(state{InstallID: "x", LastSuccess: now.Add(-13 * time.Hour).Unix(), LastAttempt: now.Add(-13 * time.Hour).Unix()})
	if due := r.next(now); due.After(now) {
		t.Fatalf("due %v, want not after %v", due, now)
	}

	// This run already failed: wait a full twelve hours, whatever the last
	// success was.
	set(state{InstallID: "x", LastSuccess: now.Add(-48 * time.Hour).Unix(), LastAttempt: now.Unix()})
	r.stateMu.Lock()
	r.failedAt = now
	r.stateMu.Unlock()
	if due := r.next(now); !due.After(now.Add(11 * time.Hour)) {
		t.Fatalf("due %v after a failure, want about 12 hours", due)
	}

	// A previous run failed an hour ago: the minimum gap has passed, so the
	// next launch may try again.
	set(state{InstallID: "x", LastSuccess: now.Add(-48 * time.Hour).Unix(), LastAttempt: now.Add(-1 * time.Hour).Unix()})
	if due := r.next(now); due.After(now) {
		t.Fatalf("due %v after an older failure, want now", due)
	}

	// A previous run failed five minutes ago: wait out the minimum gap.
	set(state{InstallID: "x", LastSuccess: now.Add(-48 * time.Hour).Unix(), LastAttempt: now.Add(-5 * time.Minute).Unix()})
	if due := r.next(now); !due.After(now.Add(20 * time.Minute)) {
		t.Fatalf("due %v after a recent failure, want about 25 minutes", due)
	}

	// A changed version reports after the minimum gap, not after twelve
	// hours.
	set(state{
		InstallID:     "x",
		LastSuccess:   now.Add(-2 * time.Hour).Unix(),
		LastAttempt:   now.Add(-2 * time.Hour).Unix(),
		LastVersion:   "1.0.0",
		LastOSVersion: "15.3",
	})
	if due := r.next(now); due.After(now) {
		t.Fatalf("due %v after a version change, want now", due)
	}

	// But a failure in this run suppresses that shortcut for twelve hours.
	r.stateMu.Lock()
	r.failedAt = now
	r.stateMu.Unlock()
	if due := r.next(now); !due.After(now) {
		t.Fatalf("due %v after a failed version report, want after now", due)
	}

	// The same version and system do not trigger it.
	set(state{
		InstallID:     "x",
		LastSuccess:   now.Add(-2 * time.Hour).Unix(),
		LastAttempt:   now.Add(-2 * time.Hour).Unix(),
		LastVersion:   "1.2.3",
		LastOSVersion: "15.3",
	})
	if due := r.next(now); !due.After(now.Add(9 * time.Hour)) {
		t.Fatalf("due %v without a version change, want about 10 hours", due)
	}

	// A rate limit moves the next attempt past it.
	r.stateMu.Lock()
	r.state.RetryAfter = now.Add(20 * time.Hour).Unix()
	r.stateMu.Unlock()
	if due := r.next(now); !due.After(now.Add(19 * time.Hour)) {
		t.Fatalf("due %v with Retry-After, want after 20 hours", due)
	}
}

func TestStateLoad(t *testing.T) {
	dir := t.TempDir()
	id, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(state{InstallID: id, LastSuccess: 123, LastAttempt: 456})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, fileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	r := New(Options{Dir: dir, Version: "1.2.3", OSVersion: "15.3", Logf: func(string, ...any) {}})
	if r.state.InstallID != id || r.state.LastSuccess != 123 || r.state.LastAttempt != 456 {
		t.Fatalf("loaded state %+v", r.state)
	}

	corrupt := t.TempDir()
	if err := os.WriteFile(filepath.Join(corrupt, fileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	r = New(Options{Dir: corrupt, Version: "1.2.3", OSVersion: "15.3", Logf: func(string, ...any) {}})
	if r.state.InstallID != "" {
		t.Fatalf("corrupt state kept id %q", r.state.InstallID)
	}

	invalid := t.TempDir()
	if err := os.WriteFile(filepath.Join(invalid, fileName), []byte(`{"installId":"not-a-uuid"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r = New(Options{Dir: invalid, Version: "1.2.3", OSVersion: "15.3", Logf: func(string, ...any) {}})
	if r.state.InstallID != "" {
		t.Fatalf("invalid id kept %q", r.state.InstallID)
	}
}

func TestUUIDv4(t *testing.T) {
	seen := make(map[string]bool)
	for range 100 {
		id, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		if !uuidV4.MatchString(id) {
			t.Fatalf("%q is not a UUID v4", id)
		}
		if seen[id] {
			t.Fatalf("duplicate uuid %q", id)
		}
		seen[id] = true
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		value string
		want  time.Duration
	}{
		{"seconds", "120", 2 * time.Minute},
		{"empty", "", time.Hour},
		{"invalid", "soon", time.Hour},
		{"zero", "0", time.Hour},
		{"negative", "-5", time.Hour},
		{"cap", "999999999", maxRetryAfter},
	} {
		if got := retryAfter(tc.value, now); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	date := now.Add(10 * time.Minute).Format(http.TimeFormat)
	if got := retryAfter(date, now); got < 9*time.Minute || got > 10*time.Minute {
		t.Errorf("date: %v, want about 10 minutes", got)
	}
}

func TestAllowed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stats   string
		dnt     string
		version string
		want    bool
	}{
		{"release", "", "", "0.8.1", true},
		{"dev", "", "", "dev", false},
		{"off", "off", "", "0.8.1", false},
		{"dnt", "", "1", "0.8.1", false},
		{"on overrides dev", "on", "", "dev", true},
		{"dnt beats on", "on", "1", "0.8.1", false},
		{"false", "false", "", "0.8.1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ZPAD_STATS", tc.stats)
			t.Setenv("DO_NOT_TRACK", tc.dnt)
			if got := Allowed(tc.version); got != tc.want {
				t.Fatalf("Allowed(%q) = %v, want %v", tc.version, got, tc.want)
			}
		})
	}
}

func TestEndpointMustBeHTTPSOrLoopback(t *testing.T) {
	t.Setenv("ZPAD_STATS", "")
	t.Setenv("DO_NOT_TRACK", "")
	for _, tc := range []struct {
		endpoint string
		want     bool
	}{
		{"https://stats.node.mba/v1/collect", true},
		{"http://127.0.0.1:3011/v1/collect", true},
		{"http://localhost:3011/v1/collect", true},
		{"http://stats.node.mba/v1/collect", false},
		{"ftp://stats.node.mba/v1/collect", false},
	} {
		r := New(Options{Endpoint: tc.endpoint, Version: "1.2.3", OSVersion: "15.3", Logf: func(string, ...any) {}})
		if r.allowed.Load() != tc.want {
			t.Errorf("endpoint %q allowed %v, want %v", tc.endpoint, r.allowed.Load(), tc.want)
		}
	}
	if validEndpoint("") {
		t.Error("empty endpoint is valid")
	}
}
