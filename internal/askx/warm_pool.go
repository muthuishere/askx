package askx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// warmPool is where askx serve keeps the processes of ACP and stream-json CLI sessions between
// calls (spec section 11). A process belongs to one askx session: its conversation is the
// session's, so two sessions never share one, and a call with no session starts its own process
// as it always did. One call at a time uses a process, and the process is closed when it has been
// idle for the TTL, when a call on it fails or is cancelled, and when the server stops.
//
// A process is started before the call it serves, so it cannot be given that call's variables
// (spec section 16.5). It is given ASKX_CALL_FILE instead, the file the pool rewrites with the
// variables of each call before the call starts and removes when it ends.
type warmPool struct {
	home string
	ttl  time.Duration
	now  func() time.Time

	mu     sync.Mutex
	items  map[string]*warmItem
	closed bool

	stop chan struct{}
	done chan struct{}
}

// warmItem is one warm session.
type warmItem struct {
	key     string
	profile string
	style   string
	file    string // the call file of its process

	sem chan struct{} // held by the call that uses it: one at a time

	mu       sync.Mutex // guards what follows
	backend  warmSessionBackend
	label    string
	calls    int64
	lastUsed time.Time
}

// warmInfo is what a test, or a person, can see of a warm session.
type warmInfo struct {
	Key     string
	Profile string
	Style   string
	PID     int
	Calls   int64
	Alive   bool
}

func newWarmPool(home string, ttl time.Duration) *warmPool {
	if ttl <= 0 {
		ttl = defaultWarmTTL
	}
	p := &warmPool{home: home, ttl: ttl, now: time.Now, items: map[string]*warmItem{},
		stop: make(chan struct{}), done: make(chan struct{})}
	go p.janitor()
	return p
}

// warmable says whether a backend is one the pool can keep: an ACP agent, or a CLI that streams.
func warmable(b backend) bool {
	switch strings.ToLower(strings.TrimSpace(b.Style)) {
	case "acp":
		return true
	case "cli":
		return isWarmCLIProfile(b) && !b.Own
	}
	return false
}

// janitor closes the sessions that nobody has used for the TTL.
func (p *warmPool) janitor() {
	defer close(p.done)
	every := p.ttl / 4
	if every < 25*time.Millisecond {
		every = 25 * time.Millisecond
	}
	if every > time.Second {
		every = time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
			p.expire()
		}
	}
}

func (p *warmPool) expire() {
	p.mu.Lock()
	items := make([]*warmItem, 0, len(p.items))
	for _, it := range p.items {
		items = append(items, it)
	}
	p.mu.Unlock()
	for _, it := range items {
		select {
		case it.sem <- struct{}{}: // a session in use is not idle
		default:
			continue
		}
		it.mu.Lock()
		idle := it.backend != nil && p.now().Sub(it.lastUsed) >= p.ttl
		it.mu.Unlock()
		if idle {
			p.evict(it)
		}
		<-it.sem
	}
}

// evict closes a session and forgets it. The caller holds its sem or is shutting down.
func (p *warmPool) evict(it *warmItem) {
	p.mu.Lock()
	if p.items[it.key] == it {
		delete(p.items, it.key)
	}
	p.mu.Unlock()
	it.mu.Lock()
	b := it.backend
	it.backend = nil
	it.mu.Unlock()
	if b != nil {
		_ = b.Close()
	}
	_ = os.Remove(it.file)
}

// close stops the pool and closes every session in it.
func (p *warmPool) close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	items := make([]*warmItem, 0, len(p.items))
	for _, it := range p.items {
		items = append(items, it)
	}
	p.mu.Unlock()
	close(p.stop)
	<-p.done
	for _, it := range items {
		p.evict(it)
	}
}

// sessions lists the warm sessions, by profile.
func (p *warmPool) sessions() []warmInfo {
	p.mu.Lock()
	items := make([]*warmItem, 0, len(p.items))
	for _, it := range p.items {
		items = append(items, it)
	}
	p.mu.Unlock()
	out := make([]warmInfo, 0, len(items))
	for _, it := range items {
		it.mu.Lock()
		info := warmInfo{Key: it.key, Profile: it.profile, Style: it.style, Calls: it.calls, Alive: it.backend != nil}
		if it.backend != nil {
			info.PID = it.backend.PID()
		}
		it.mu.Unlock()
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Profile < out[j].Profile })
	return out
}

// warmLease is a warm session held by one call. The call gives it back with release.
type warmLease struct {
	pool *warmPool
	item *warmItem
	ctx  context.Context

	Label          string
	Generate       func(tn.InProcessRequest) (tn.InProcessResponse, error)
	GenerateStream func(context.Context, tn.InProcessRequest, func(tn.StreamEvent)) (tn.InProcessResponse, error) // nil for a CLI

	failed atomic.Bool
}

// lease takes the warm session for key, starting its process when it has none, and waits while
// another call is using it. vars are the variables of this call: they go to the call file of the
// process, which the process reads when something it started runs askx.
func (p *warmPool) lease(ctx context.Context, key, profile string, b backend, cwd string, vars []string) (*warmLease, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errors.New("the server is stopping")
	}
	it := p.items[key]
	if it == nil {
		it = &warmItem{key: key, profile: profile, style: strings.ToLower(strings.TrimSpace(b.Style)),
			file: callFilePath(p.home, key), sem: make(chan struct{}, 1)}
		p.items[key] = it
	}
	p.mu.Unlock()

	select {
	case it.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	it.mu.Lock()
	have := it.backend != nil
	it.mu.Unlock()
	if !have {
		wb, label, err := startWarmBackend(ctx, b, cwd, []string{envHome + "=" + p.home, envCallFile + "=" + it.file})
		if err != nil {
			p.evict(it)
			<-it.sem
			return nil, err
		}
		it.mu.Lock()
		it.backend, it.label = wb, label
		it.mu.Unlock()
	}
	if err := writeCallFile(it.file, vars); err != nil {
		p.evict(it)
		<-it.sem
		return nil, fmt.Errorf("call file: %w", err)
	}
	it.mu.Lock()
	backend, label := it.backend, it.label
	it.mu.Unlock()

	l := &warmLease{pool: p, item: it, ctx: ctx, Label: label}
	// A CLI that streams has no way to be told to stop a turn, so a call that is cancelled
	// returns at once and leaves the turn to end when release closes the process.
	l.Generate = func(req tn.InProcessRequest) (tn.InProcessResponse, error) {
		type turn struct {
			resp tn.InProcessResponse
			err  error
		}
		done := make(chan turn, 1)
		go func() {
			resp, err := backend.Generate(req)
			done <- turn{resp, err}
		}()
		select {
		case t := <-done:
			if t.err != nil {
				l.failed.Store(true)
			}
			return t.resp, t.err
		case <-ctx.Done():
			l.failed.Store(true)
			return tn.InProcessResponse{}, ctx.Err()
		}
	}
	if st, ok := backend.(warmStreamer); ok {
		l.GenerateStream = func(c context.Context, req tn.InProcessRequest, emit func(tn.StreamEvent)) (tn.InProcessResponse, error) {
			resp, err := st.GenerateStream(c, req, emit)
			if err != nil {
				l.failed.Store(true)
			}
			return resp, err
		}
	}
	return l, nil
}

// release gives the session back. The process stays when the call went well; one that failed, or
// whose call was cancelled in the middle of a turn, would hand its next call a conversation that
// is not where the session thinks it is, so it is closed and the next call starts a new one.
func (l *warmLease) release() {
	it := l.item
	_ = os.Remove(it.file)
	if l.failed.Load() || l.ctx.Err() != nil {
		l.pool.evict(it)
	} else {
		it.mu.Lock()
		it.calls++
		it.lastUsed = l.pool.now()
		it.mu.Unlock()
	}
	<-it.sem
}

// startWarmBackend starts the process of a warm session with vars in its environment.
func startWarmBackend(ctx context.Context, p backend, cwd string, vars []string) (warmSessionBackend, string, error) {
	switch strings.ToLower(strings.TrimSpace(p.Style)) {
	case "acp":
		acp, label, err := buildACPClient(ctx, p, cwd, io.Discard, vars)
		if err != nil {
			return nil, "", err
		}
		return &warmACPBackend{adapter: acp}, label, nil
	case "cli":
		if !isWarmCLIProfile(p) {
			return nil, "", fmt.Errorf("a cli profile keeps its process warm only with the claude preset or stream-json in its args")
		}
		cli, label, err := buildWarmStreamCLIAdapter(p, cwd, vars)
		if err != nil {
			return nil, "", err
		}
		return cli, label, nil
	}
	return nil, "", fmt.Errorf("style %q has no warm session", p.Style)
}

// warmLease takes the warm session of this call's askx session from the server's pool. It is nil
// for a call that does not use one: any call that did not come to askx serve, a call with no
// session, and a profile that is not an ACP agent or a stream-json CLI.
func (r *run) warmLease(ctx context.Context, profile string, b backend, cwd string, vars []string) (*warmLease, error) {
	pool := r.o.warm
	if pool == nil || r.o.session == "" || !warmable(b) {
		return nil, nil
	}
	key := warmSessionKey(warmName(r.o.home, profile, r.o.session), b, cwd)
	return pool.lease(ctx, key, profile, b, cwd, vars)
}
