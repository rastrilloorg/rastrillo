// Package live is an in-memory hub of per-topic change counters. An app
// declares its topics, calls Notify after a write commits, and renders
// each live region with the versions of its topics (View.Attrs); a
// stream handler (added separately) tells open pages which topics
// moved, and the page fetches those regions again. The stream carries
// topic names and versions, never data.
//
// Two decisions shape the package, and both exist to stop one person's
// activity leaking to another.
//
// Topics are checked per viewer. A topic is a declared name with an
// optional key ("notes/42"), and each name carries an Allow check that
// says whether this request may follow that key. Without keys, one
// person's write to a private list would make every other person's
// page fetch again, and so tell them someone wrote. Declaring names up
// front also means a client cannot grow the hub's maps by asking for
// topics that do not exist.
//
// No shared counter is exposed. Each topic has its own version, so a
// viewer sees only the versions of topics they may follow and learns
// nothing about anyone else's writes from the gaps between numbers.
// The hub does keep one internal sequence, but only to order a topic's
// last change against the start of a request; it never leaves the
// process.
//
// Fragment requests (fragment.go) let one URL answer with a page's
// regions alone. Render (or ui.Pages.Render) answers a page, whole or
// as regions, in the order below, and is the one call an app should
// make: the order is easy to get wrong in ways no error reports, a
// notice lost or a form's errors never shown.
//
// The building blocks stay exported for a renderer that cannot use
// Render, which calls them in this order. Elsewhere first: a form's
// redirect went to another page, so navigate, before anything is
// taken. Then NoStore, then Wanted, then Has, which asks whether the
// page defines any region asked for besides the notice (every layout
// has that one). When it says no, a GET or HEAD is answered by
// navigating (Respond with nothing rendered) and the renderer returns;
// any other method, a form whose error render is another page, falls
// through to the whole page with its status and no Rastrillo-Regions,
// which live.js shows as the browser would. Then TakesFlash decides
// whether to take the flash (always, for a whole page), and
// WriteRegions (or ui.Pages.WriteRegions) answers, or the whole page
// when Wanted was not ok or Has said no. WriteRegions renders into a
// buffer and sets Rastrillo-Regions before the first body byte;
// writing regions straight to the ResponseWriter would lose that
// header. The flash is looked up after Has so a request that ends in a
// navigation leaves it for the page navigated to.
//
// The package imports only the standard library, golang.org/x/net/html
// and three leaf packages, clientip, carlos and internal/onscreen: ui
// and the root package import live, never the reverse.
package live

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Allow says whether the request may follow the topic with this key.
// The key is empty for an unkeyed topic.
type Allow func(r *http.Request, key string) bool

// Config declares the hub. Path is required; zero values elsewhere take
// the defaults noted on each field.
type Config struct {
	// Path is where the app mounts the stream handler. Pages learn it
	// from the meta tag View.Head renders.
	Path string
	// Topics maps each declared topic name to its per-viewer check.
	Topics map[string]Allow
	// MaxStreams caps open streams per process (default 1000).
	MaxStreams int
	// MaxStreamsPerViewer caps one viewer's open streams, so one
	// client cannot take every slot from everyone else (default 32:
	// a person's tabs, or several people behind one address, or half
	// of MaxStreams when that is smaller, at least 1). A value you set
	// is kept as it is. Past it the stream is refused with 429, and
	// live.js tries again later.
	MaxStreamsPerViewer int
	// Viewer names who opened a stream, for MaxStreamsPerViewer.
	// The default is ViewerByAddress, trusting the one proxy in front
	// on CARLOS and none elsewhere. Behind a proxy of your own, set
	// ViewerByAddress with your hop count; to count a signed-in person
	// wherever they connect from, return their session's subject.
	Viewer func(*http.Request) string
	// Lifetime bounds one connection so a revoked session loses its
	// stream at the next reconnect (default 5 minutes). Keep it at 30
	// seconds or more: a CARLOS edge holding the stream closes it
	// after five shorter connections in a row.
	Lifetime time.Duration
	// Heartbeat is the quiet-stream comment interval (default 15s).
	Heartbeat time.Duration
	// WriteDeadline is re-armed per write so a slow client cannot hold
	// a stream, or shutdown, open (default 5s).
	WriteDeadline time.Duration
}

// Hub holds the topic versions and the open streams' wake channels.
type Hub struct {
	cfg  Config
	boot string

	mu sync.Mutex
	// seq orders changes against request starts. It is never exposed:
	// see the package doc.
	seq    uint64
	topics map[string]*topicState
	subs   map[*subscriber]struct{}
	// viewers counts each viewer's open streams, for
	// MaxStreamsPerViewer. A viewer with none has no entry.
	viewers map[string]int
	// closed refuses new streams once Close runs; done tells open ones
	// to end.
	closed bool
	done   chan struct{}
	// warned is the topic names Attrs has logged, so a typo in a
	// template warns once rather than on every render (warnOnce).
	warned map[string]bool

	// pending is NotifyAt's scheduled (time, topic) pairs, a min-heap
	// by time, with scheduled as its set for dedup; timer waits for the
	// earliest (schedule.go).
	pending    pendingHeap
	scheduled  map[pendingKey]bool
	timer      *time.Timer
	warnedFull bool
	maxPending int
	// now is NotifyAt's clock, time.Now outside tests, which set it
	// before any timer exists and drive fire themselves.
	now func() time.Time

	// Copied from cfg so tests can shrink them, as in jobs.Handlers.
	lifetime      time.Duration
	heartbeat     time.Duration
	writeDeadline time.Duration
}

type topicState struct {
	counter   uint64
	changedAt uint64 // seq of the last change
}

// subscriber is one open stream's wake-up. Capacity 1 and a
// non-blocking send mean a stream that has not caught up simply has a
// wake pending, and Notify never waits for it.
type subscriber struct {
	wake chan struct{}
	// viewer is who opened the stream; counted says admit counted it
	// in Hub.viewers, which register, for tests, does not.
	viewer  string
	counted bool
}

// New validates cfg and returns a hub with a fresh boot ID. A new boot
// ID per hub is what tells a client that the process restarted and
// every topic must count as changed.
func New(cfg Config) (*Hub, error) {
	if cfg.Path == "" {
		return nil, errors.New("live: Config.Path is required")
	}
	topics := make(map[string]Allow, len(cfg.Topics))
	for name, allow := range cfg.Topics {
		if !validName(name) {
			return nil, fmt.Errorf("live: topic name %q must match ^[a-z][a-z0-9-]{0,31}$", name)
		}
		if allow == nil {
			return nil, fmt.Errorf("live: topic %q has a nil Allow", name)
		}
		topics[name] = allow
	}
	// Copied so the app cannot declare topics after New, past the
	// validation above.
	cfg.Topics = topics
	cfg = cfg.withDefaults()
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, fmt.Errorf("live: boot id: %w", err)
	}
	return &Hub{
		cfg:           cfg,
		boot:          hex.EncodeToString(b[:]),
		topics:        map[string]*topicState{},
		subs:          map[*subscriber]struct{}{},
		viewers:       map[string]int{},
		warned:        map[string]bool{},
		scheduled:     map[pendingKey]bool{},
		maxPending:    maxPending,
		now:           time.Now,
		done:          make(chan struct{}),
		lifetime:      cfg.Lifetime,
		heartbeat:     cfg.Heartbeat,
		writeDeadline: cfg.WriteDeadline,
	}, nil
}

// Boot returns the ID that is new each time New runs, or "" for a nil
// hub.
func (h *Hub) Boot() string {
	if h == nil {
		return ""
	}
	return h.boot
}

// MaxStreams is how many streams the hub allows at once, 0 for a nil
// hub. rastrillo.Serve allows twice as many connections by default, or
// 4,096 when that is more, within the open file limit.
func (hub *Hub) MaxStreams() int {
	if hub == nil {
		return 0
	}
	return hub.cfg.MaxStreams
}

// Notify raises the named topics' versions and wakes every open
// stream. Call it after the write commits. It never blocks. An
// undeclared or malformed topic is logged and skipped: a typo in one
// call must not take down the request that made the write. On a nil
// hub it does nothing, so an app whose hub is optional can call it
// after every commit without a panic in the request that just wrote.
func (h *Hub) Notify(topics ...string) {
	if h == nil {
		return
	}
	valid := h.validTopics("Notify", topics)
	if len(valid) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.raiseLocked(valid)
}

// validTopics is topics without the malformed or undeclared ones,
// each logged and skipped, and with each repeat once. caller names the
// method in the log.
func (h *Hub) validTopics(caller string, topics []string) []string {
	valid := make([]string, 0, len(topics))
	seen := make(map[string]bool, len(topics))
	for _, t := range topics {
		name, _, ok := parseTopic(t)
		if !ok {
			slog.Warn("live: "+caller+" skipped a malformed topic", "topic", t)
			continue
		}
		if _, declared := h.cfg.Topics[name]; !declared {
			slog.Warn("live: "+caller+" skipped an undeclared topic", "topic", t)
			continue
		}
		if !seen[t] {
			seen[t] = true
			valid = append(valid, t)
		}
	}
	return valid
}

// raiseLocked is one change to valid topics, all at one sequence
// number, and a wake for every open stream. h.mu is held.
func (h *Hub) raiseLocked(valid []string) {
	h.seq++
	for _, t := range valid {
		st := h.topics[t]
		if st == nil {
			st = &topicState{}
			h.topics[t] = st
		}
		st.counter++
		st.changedAt = h.seq
	}
	for s := range h.subs {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// version is the version to render for a topic in a request that began
// at startSeq. A topic that changed after the request began reads one
// lower than its counter, so the page looks stale and fetches once
// more rather than missing a write that landed between the request's
// start and its queries. It reads without creating state: a viewer
// asking about keys nobody wrote must not grow the map.
func (h *Hub) version(topic string, startSeq uint64) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.topics[topic]
	if st == nil {
		return 0
	}
	if st.changedAt <= startSeq {
		return st.counter
	}
	return st.counter - 1
}

// currentSeq is the internal sequence a request's middleware records.
func (h *Hub) currentSeq() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq
}

func (h *Hub) register() *subscriber {
	s := &subscriber{wake: make(chan struct{}, 1)}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

func (h *Hub) unregister(s *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, s)
	if !s.counted {
		return
	}
	if h.viewers[s.viewer] <= 1 {
		delete(h.viewers, s.viewer)
	} else {
		h.viewers[s.viewer]--
	}
}

// parseTopic splits "name" or "name/key" and checks both parts against
// the wire format.
func parseTopic(s string) (name, key string, ok bool) {
	name, key, hasKey := strings.Cut(s, "/")
	if !validName(name) {
		return "", "", false
	}
	if hasKey && !validKey(key) {
		return "", "", false
	}
	return name, key, true
}

// parseToken splits "topic@version".
func parseToken(s string) (topic string, v uint64, ok bool) {
	i := strings.LastIndexByte(s, '@')
	if i < 0 {
		return "", 0, false
	}
	topic, num := s[:i], s[i+1:]
	if _, _, ok := parseTopic(topic); !ok {
		return "", 0, false
	}
	// Digits only: ParseUint alone would also take a leading "+".
	if num == "" || strings.Trim(num, "0123456789") != "" {
		return "", 0, false
	}
	v, err := strconv.ParseUint(num, 10, 64)
	if err != nil {
		return "", 0, false
	}
	return topic, v, true
}

// validName is ^[a-z][a-z0-9-]{0,31}$.
func validName(s string) bool {
	if len(s) == 0 || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// validKey is ^[A-Za-z0-9_-]{1,64}$.
func validKey(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
