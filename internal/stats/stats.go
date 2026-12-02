// Package stats reports anonymous installation and platform statistics to
// the collector at stats.node.mba.
//
// It is deliberately small and isolated: one goroutine, one request at a
// time, no UI, no callbacks into the app. Every failure is written to the
// diagnostic log and otherwise ignored, so statistics can never keep the
// editor from starting, saving, or quitting.
package stats

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/netproxy"
	"github.com/helloxz/zpad/internal/atomicfile"
)

// fileName holds the installation id and the throttle state. It is not a
// preference: deleting it makes the next launch a new installation, which
// is exactly what uninstalling and clearing the user data should mean.
const fileName = "stats.json"

const (
	// Endpoint is the production collector. It needs no authentication.
	Endpoint = "https://stats.node.mba/v1/collect"

	// DefaultProduct is the product_id the collector expects for ZPad.
	DefaultProduct = "zpad"

	// interval is how often an active installation reports. A startup is
	// only a moment to check it, never a reason to report by itself.
	interval = 12 * time.Hour
	// minGap is the least time between two attempts, so a version change
	// or a restart after a failure cannot report again at once.
	minGap = 30 * time.Minute
	// retryDelay is the one retry of a request that failed in a way a
	// moment may mend.
	retryDelay = 5 * time.Second
	// requestTimeout covers the whole request, body included.
	requestTimeout = 20 * time.Second
	// headerTimeout gives up on a server that accepted the connection and
	// then stopped answering, well within the request timeout.
	headerTimeout = 8 * time.Second
	// startDelay lets the window's first frame and the session restore
	// finish before the network is touched.
	startDelay = 5 * time.Second
	// startJitter spreads installations that all launch after an update.
	startJitter = 20 * time.Second
	// maxRetryAfter caps a server's Retry-After. A day without reports is
	// no worse than a day offline.
	maxRetryAfter = 24 * time.Hour
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Options configures a Reporter. Tests replace the client, clock and
// platform version; the app leaves them at their defaults.
type Options struct {
	Dir       string
	ProductID string
	Version   string
	Endpoint  string
	Client    *http.Client
	Now       func() time.Time
	Logf      func(format string, args ...any)
	OSVersion string
}

// state is what must survive a restart: the identity of the installation,
// when it last reported, and when it may next try. Timestamps are Unix
// seconds, so a restart, a sleeping laptop or a frozen process does not
// reset the interval.
type state struct {
	InstallID     string `json:"installId,omitempty"`
	LastSuccess   int64  `json:"lastSuccess,omitempty"`
	LastAttempt   int64  `json:"lastAttempt,omitempty"`
	RetryAfter    int64  `json:"retryAfter,omitempty"`
	LastVersion   string `json:"lastVersion,omitempty"`
	LastOSVersion string `json:"lastOSVersion,omitempty"`
}

type payload struct {
	ProductID  string `json:"product_id"`
	AppVersion string `json:"app_version"`
	OS         string `json:"os,omitempty"`
	OSVersion  string `json:"os_version,omitempty"`
	Arch       string `json:"arch,omitempty"`
	InstallID  string `json:"install_id"`
}

// Reporter sends the statistics of one installation. Its zero value is not
// usable; New prepares it and Start runs the single worker.
type Reporter struct {
	dir       string
	productID string
	version   string
	endpoint  string
	client    *http.Client
	now       func() time.Time
	logf      func(string, ...any)
	osVersion string
	allowed   atomic.Bool

	interval  time.Duration
	minGap    time.Duration
	retryWait time.Duration
	startWait time.Duration
	jitter    time.Duration

	enabled atomic.Bool

	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	done   chan struct{}

	started bool

	stateMu  sync.Mutex
	state    state
	failedAt time.Time // the last failed attempt, to keep a version change from retrying all day

	attemptMu     sync.Mutex
	attemptCancel context.CancelFunc
}

// New prepares a reporter and reads its state. It never sends anything and
// never fails: a missing or corrupt state file only means a new id.
func New(opts Options) *Reporter {
	if opts.ProductID == "" {
		opts.ProductID = DefaultProduct
	}
	if opts.Endpoint == "" {
		opts.Endpoint = Endpoint
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logf == nil {
		opts.Logf = log.Printf
	}
	if opts.OSVersion == "" {
		opts.OSVersion = OSVersion()
	}

	r := &Reporter{
		dir:       opts.Dir,
		productID: opts.ProductID,
		version:   opts.Version,
		endpoint:  opts.Endpoint,
		client:    opts.Client,
		now:       opts.Now,
		logf:      opts.Logf,
		osVersion: sanitizeVersion(opts.OSVersion),

		interval:  interval,
		minGap:    minGap,
		retryWait: retryDelay,
		startWait: startDelay,
		jitter:    startJitter,

		wake: make(chan struct{}, 1),
		done: make(chan struct{}),
	}
	r.state = loadState(opts.Dir, opts.Logf)
	if r.client == nil {
		r.client = defaultClient()
	}
	if !validEndpoint(r.endpoint) {
		opts.Logf("stats: refusing endpoint %q", r.endpoint)
		r.allowed.Store(false)
	} else {
		r.allowed.Store(Allowed(opts.Version))
	}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	return r
}

// Start runs the worker. enabled is the user's setting; the environment
// can still turn reporting off.
func (r *Reporter) Start(enabled bool) {
	r.enabled.Store(enabled)
	if r.started {
		r.wakeUp()
		return
	}
	r.started = true
	go r.run()
}

// SetEnabled applies the settings switch. Turning it off cancels a request
// already in flight, so nothing is sent after the user has said no.
func (r *Reporter) SetEnabled(on bool) {
	r.enabled.Store(on)
	if !on {
		r.cancelAttempt()
	}
	r.wakeUp()
}

// Close stops the worker and its in-flight request. It does not wait: the
// process is quitting, and a report is never worth a delay.
func (r *Reporter) Close() {
	if r.cancel != nil {
		r.cancel()
	}
	r.cancelAttempt()
	if t, ok := r.client.Transport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
}

func (r *Reporter) run() {
	defer close(r.done)
	// A panic here must not take the editor down. The worker stops, the app
	// keeps running, and the log says why statistics went quiet.
	defer func() {
		if v := recover(); v != nil {
			r.logf("stats: worker panic: %v", v)
		}
	}()

	if d := r.startWait; d > 0 || r.jitter > 0 {
		if r.jitter > 0 {
			d += mathrand.N(r.jitter)
		}
		if d > 0 && !r.wait(r.ctx, d) {
			return
		}
	}

	for {
		if !r.active() {
			select {
			case <-r.ctx.Done():
				return
			case <-r.wake:
			}
			continue
		}
		now := r.now()
		due := r.next(now)
		if !due.After(now) {
			r.attempt()
			continue
		}
		if !r.waitUntil(due) {
			return
		}
	}
}

func (r *Reporter) active() bool {
	return r.allowed.Load() && r.enabled.Load()
}

func (r *Reporter) wakeUp() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *Reporter) wait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (r *Reporter) waitUntil(due time.Time) bool {
	d := due.Sub(r.now())
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-r.ctx.Done():
		return false
	case <-r.wake:
		return true
	case <-t.C:
		return true
	}
}

// next says when the next request is due. An attempt that failed in this
// run waits a full twelve hours, so a launch loop cannot hammer the
// collector. A failure from an earlier run only enforces minGap, so
// restarting can recover from a temporary outage. A changed app or system
// version may report after minGap instead, but not again for twelve hours
// after a failure.
func (r *Reporter) next(now time.Time) time.Time {
	r.stateMu.Lock()
	s := r.state
	failedAt := r.failedAt
	r.stateMu.Unlock()

	due := time.Unix(s.LastSuccess, 0).Add(r.interval)
	if !failedAt.IsZero() {
		// This run already used its retry: wait a full interval, whatever
		// the last success was, so a launch loop cannot hammer the
		// collector.
		if v := time.Unix(s.LastAttempt, 0).Add(r.interval); v.After(due) {
			due = v
		}
	} else if v := time.Unix(s.LastAttempt, 0).Add(r.minGap); v.After(due) {
		// A previous run may have failed a moment ago; do not try again
		// within the minimum gap.
		due = v
	}

	if r.versionsChanged(s) && (failedAt.IsZero() || now.Sub(failedAt) >= r.interval) {
		if v := time.Unix(s.LastAttempt, 0).Add(r.minGap); v.Before(due) {
			due = v
		}
	}
	if s.RetryAfter > 0 {
		if v := time.Unix(s.RetryAfter, 0); v.After(due) {
			due = v
		}
	}
	return due
}

func (r *Reporter) versionsChanged(s state) bool {
	if s.LastVersion != "" && s.LastVersion != r.version {
		return true
	}
	if r.osVersion != "" && s.LastOSVersion != "" && s.LastOSVersion != r.osVersion {
		return true
	}
	return false
}

type result struct {
	ok         bool
	transient  bool
	canceled   bool
	status     int
	retryAfter time.Duration
	err        error
}

func (r *Reporter) attempt() {
	if !r.active() {
		return
	}
	now := r.now()

	r.stateMu.Lock()
	if r.state.InstallID == "" {
		if id, err := newUUID(); err == nil {
			r.state.InstallID = id
		} else {
			r.stateMu.Unlock()
			r.logf("stats: generate install id: %v", err)
			return
		}
	}
	p := payload{
		ProductID:  r.productID,
		AppVersion: r.version,
		OS:         runtime.GOOS,
		OSVersion:  r.osVersion,
		Arch:       runtime.GOARCH,
		InstallID:  r.state.InstallID,
	}
	r.stateMu.Unlock()

	body, err := json.Marshal(p)
	if err != nil {
		r.logf("stats: encode payload: %v", err)
		return
	}

	ctx, cancel := context.WithCancel(r.ctx)
	r.attemptMu.Lock()
	r.attemptCancel = cancel
	r.attemptMu.Unlock()
	res := r.send(ctx, body)
	r.attemptMu.Lock()
	r.attemptCancel = nil
	r.attemptMu.Unlock()
	cancel()

	if res.canceled {
		return
	}
	// A failure that ended because the user turned reporting off is not
	// worth remembering: enabling it again should try immediately.
	if !res.ok && !r.active() {
		return
	}

	r.stateMu.Lock()
	r.state.LastAttempt = now.Unix()
	if res.ok {
		r.state.LastSuccess = now.Unix()
		r.state.LastVersion = r.version
		if r.osVersion != "" {
			r.state.LastOSVersion = r.osVersion
		}
		r.state.RetryAfter = 0
		r.failedAt = time.Time{}
	} else {
		r.failedAt = now
		if res.retryAfter > 0 {
			r.state.RetryAfter = now.Add(res.retryAfter).Unix()
		}
	}
	s := r.state
	r.stateMu.Unlock()

	if !res.ok {
		if res.err != nil {
			r.logf("stats: %v", res.err)
		} else {
			r.logf("stats: HTTP %d", res.status)
		}
	}
	r.saveState(s)

	// A refusal that another attempt cannot mend (unknown product, a
	// broken install id, a redirect to a captive portal) stops reporting
	// for this run. The next launch tries once more.
	if !res.ok && !res.transient && res.status != http.StatusTooManyRequests {
		r.allowed.Store(false)
		if res.status > 0 {
			r.logf("stats: stopping for this session after HTTP %d", res.status)
		} else {
			r.logf("stats: stopping for this session")
		}
	}
}

func (r *Reporter) send(ctx context.Context, body []byte) result {
	res := r.sendOnce(ctx, body)
	if res.ok || res.canceled || res.retryAfter > 0 || !res.transient {
		return res
	}
	if !r.wait(ctx, r.retryWait) {
		return result{canceled: true}
	}
	return r.sendOnce(ctx, body)
}

func (r *Reporter) sendOnce(ctx context.Context, body []byte) result {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, bytes.NewReader(body))
	if err != nil {
		return result{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ZPad/"+r.version)

	resp, err := r.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return result{canceled: true}
		}
		return result{transient: true, err: err}
	}
	defer resp.Body.Close()
	// Read a small response before closing: the body carries nothing the
	// app needs, and draining it keeps a slow server from holding the
	// connection while the deferred Close waits.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return result{ok: true, status: resp.StatusCode}
	case resp.StatusCode == http.StatusTooManyRequests:
		return result{
			status:     resp.StatusCode,
			retryAfter: retryAfter(resp.Header.Get("Retry-After"), r.now()),
		}
	case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500:
		return result{
			status:    resp.StatusCode,
			transient: true,
			err:       fmt.Errorf("HTTP %d", resp.StatusCode),
		}
	default:
		return result{
			status: resp.StatusCode,
			err:    fmt.Errorf("HTTP %d", resp.StatusCode),
		}
	}
}

func retryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Hour
	}
	if secs, err := strconv.Atoi(value); err == nil {
		if secs <= 0 {
			return time.Hour
		}
		return min(time.Duration(secs)*time.Second, maxRetryAfter)
	}
	if t, err := http.ParseTime(value); err == nil {
		d := t.Sub(now)
		if d <= 0 {
			return time.Hour
		}
		return min(d, maxRetryAfter)
	}
	return time.Hour
}

func (r *Reporter) cancelAttempt() {
	r.attemptMu.Lock()
	if r.attemptCancel != nil {
		r.attemptCancel()
	}
	r.attemptMu.Unlock()
}

func (r *Reporter) saveState(s state) {
	if r.dir == "" {
		return
	}
	data, err := json.Marshal(s)
	if err != nil {
		r.logf("stats: encode state: %v", err)
		return
	}
	if err := atomicfile.Write(r.dir, fileName, data); err != nil {
		r.logf("stats: save state: %v", err)
	}
}

func loadState(dir string, logf func(string, ...any)) state {
	if dir == "" {
		return state{}
	}
	data, err := os.ReadFile(filepath.Join(dir, fileName))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logf("stats: read state: %v", err)
		}
		return state{}
	}
	var s state
	if err := json.Unmarshal(data, &s); err != nil {
		logf("stats: read state: %v", err)
		return state{}
	}
	if s.InstallID != "" && !uuidV4.MatchString(s.InstallID) {
		logf("stats: install id is not a UUID v4; generating a new one")
		s.InstallID = ""
	}
	return s
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// Allowed reports whether this build may report. A development build has no
// release version, and DO_NOT_TRACK is the user's own answer. ZPAD_STATS=on
// lets a developer see the request; off always wins.
func Allowed(version string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ZPAD_STATS"))) {
	case "off", "0", "false", "no":
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DO_NOT_TRACK"))) {
	case "1", "true", "yes":
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ZPAD_STATS"))) {
	case "on", "1", "true", "yes":
		return true
	}
	return version != "" && version != "dev"
}

func defaultClient() *http.Client {
	transport := netproxy.Transport().Clone()
	transport.DisableKeepAlives = true
	transport.ResponseHeaderTimeout = headerTimeout
	return &http.Client{
		Transport: transport,
		Timeout:   requestTimeout,
		// The collector never redirects. A captive portal or a changed
		// endpoint must not receive the installation id.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}
