// Package live tells open pages that something they show has changed, so they read it again
// instead of asking every few seconds. A notice names only a topic, never the data: a page
// reads what changed through the API, with the access it already has.
package live

import (
	"slices"
	"strings"
	"sync"
)

// The topics a page can watch. Jobs, storage and DATs are the administrators' pages.
const (
	// TopicJobs changes when background work is queued, starts, finishes, is retried or fails,
	// and as a disc's compression moves along.
	TopicJobs = "jobs"
	// TopicStorage changes as a volume drains.
	TopicStorage = "storage"
	// TopicDATs changes when a DAT starts or finishes importing.
	TopicDATs = "dats"
	// TopicROMs changes when background work on ROMs finishes: one is added from an upload, gets
	// its metadata, is checked or is compressed.
	TopicROMs = "roms"
)

const (
	romPrefix    = "rom:"
	filePrefix   = "file:"
	uploadPrefix = "upload:"
)

// ROM is the topic of one ROM: its metadata and its files.
func ROM(romID string) string { return romPrefix + romID }

// File is the topic of one ROM file: its compression, its CHD correction and its checks.
func File(romFileID string) string { return filePrefix + romFileID }

// Upload is the topic of one upload being processed.
func Upload(uploadID string) string { return uploadPrefix + uploadID }

// maxIDBytes bounds an id named in a topic; ids are far shorter.
const maxIDBytes = 128

// ParseTopic reports whether topic is one a page can watch, and whether only administrators may.
func ParseTopic(topic string) (adminOnly, ok bool) {
	switch topic {
	case TopicJobs, TopicStorage, TopicDATs:
		return true, true
	case TopicROMs:
		return false, true
	}
	for _, prefix := range []string{romPrefix, filePrefix, uploadPrefix} {
		if id, found := strings.CutPrefix(topic, prefix); found {
			return false, id != "" && len(id) <= maxIDBytes && !strings.ContainsAny(id, ",\r\n")
		}
	}
	return false, false
}

// Publisher is told what changed. A nil *Hub is a Publisher that tells no one.
type Publisher interface {
	Publish(topics ...string)
}

// Hub hands each change to the subscriptions watching its topic.
type Hub struct {
	mu     sync.Mutex
	subs   map[*Subscription]struct{}
	closed bool
}

func NewHub() *Hub {
	return &Hub{subs: map[*Subscription]struct{}{}}
}

// Subscription collects the changes to its topics until they are taken.
type Subscription struct {
	topics  map[string]bool
	signal  chan struct{}
	done    chan struct{}
	mu      sync.Mutex
	pending map[string]struct{}
}

// Subscribe watches topics until Unsubscribe or Close. On a closed hub the subscription is
// done from the start.
func (hub *Hub) Subscribe(topics []string) *Subscription {
	sub := &Subscription{topics: map[string]bool{}, signal: make(chan struct{}, 1), done: make(chan struct{}), pending: map[string]struct{}{}}
	for _, topic := range topics {
		sub.topics[topic] = true
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if hub.closed {
		close(sub.done)
		return sub
	}
	hub.subs[sub] = struct{}{}
	return sub
}

// Unsubscribe stops sub; calling it again does nothing.
func (hub *Hub) Unsubscribe(sub *Subscription) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if _, ok := hub.subs[sub]; ok {
		delete(hub.subs, sub)
		close(sub.done)
	}
}

// Close ends every subscription, so open streams finish and the server can stop.
func (hub *Hub) Close() {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.closed = true
	for sub := range hub.subs {
		delete(hub.subs, sub)
		close(sub.done)
	}
}

// Publish tells the subscriptions watching any of topics. It never blocks: changes not yet
// taken gather, so a subscription hears of a topic once however often it changed.
func (hub *Hub) Publish(topics ...string) {
	if hub == nil || len(topics) == 0 {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for sub := range hub.subs {
		sub.add(topics)
	}
}

func (sub *Subscription) add(topics []string) {
	sub.mu.Lock()
	added := false
	for _, topic := range topics {
		if sub.topics[topic] {
			sub.pending[topic] = struct{}{}
			added = true
		}
	}
	sub.mu.Unlock()
	if added {
		select {
		case sub.signal <- struct{}{}:
		default:
		}
	}
}

// Changed is ready when a watched topic changed since the last Take.
func (sub *Subscription) Changed() <-chan struct{} { return sub.signal }

// Done is closed when the subscription ends.
func (sub *Subscription) Done() <-chan struct{} { return sub.done }

// Take returns the topics that changed since the last Take, sorted.
func (sub *Subscription) Take() []string {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	topics := make([]string, 0, len(sub.pending))
	for topic := range sub.pending {
		topics = append(topics, topic)
	}
	clear(sub.pending)
	slices.Sort(topics)
	return topics
}
