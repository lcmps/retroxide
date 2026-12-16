// Package metrics exposes the server's activity and state in the Prometheus text format, for
// people who monitor their server. It has no dependencies: a handful of counters and gauges do
// not need a client library.
package metrics

import (
	"context"
	"crypto/subtle"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Counter only goes up.
type Counter struct{ value atomic.Uint64 }

func (counter *Counter) Add(delta uint64) { counter.value.Add(delta) }
func (counter *Counter) Inc()             { counter.value.Add(1) }
func (counter *Counter) Load() uint64     { return counter.value.Load() }

// Counts are the gauges read from the database when metrics are requested.
type Counts struct {
	ROMs, ROMFiles, ROMBytes, Users    int64
	UploadSessions, UploadSessionBytes int64
	DeadLetters                        int64
	// CompressionsQueued counts discs waiting to be compressed; CompressionsFailed those whose
	// last compression failed.
	CompressionsQueued, CompressionsFailed int64
	// JobsQueued counts queued jobs by kind.
	JobsQueued map[string]int64
	// WebhooksPending counts deliveries waiting to be sent; WebhooksFailed those given up on.
	WebhooksPending, WebhooksFailed int64
	// DATFiles counts active DATs by source; ROMFilesByDATStatus counts files by their last check
	// against a DAT, "pending" for those not checked yet.
	DATFiles, ROMFilesByDATStatus map[string]int64
}

// Registry holds the counters the server updates as it works, and reads the rest on request.
type Registry struct {
	started time.Time

	UploadsAccepted, UploadsDuplicate, UploadedBytes Counter
	Downloads, DownloadedBytes                       Counter
	ScrapesMatched, ScrapesUnmatched, ScrapesFailed  Counter
	// responses counts HTTP responses by status class: 1xx at 0 through 5xx at 4.
	responses [5]Counter

	// webhookAttempts counts webhook delivery attempts by format and result.
	webhookMu       sync.Mutex
	webhookAttempts map[[2]string]uint64

	counts    func(context.Context) (Counts, error)
	freeSpace func() (int64, bool)
	volumes   func() []StorageVolume

	// The database gauges are a handful of aggregate queries over the whole library; a scrape
	// every few seconds would run them that often, so the last answer is kept for countsTTL.
	countsMu sync.Mutex
	cached   Counts
	cachedAt time.Time
	now      func() time.Time
}

// countsTTL is how long the database gauges are served from the last scrape's answer.
const countsTTL = 30 * time.Second

// NewRegistry returns a registry reading database gauges with counts and free disk space with
// freeSpace (which reports false when it cannot be measured).
func NewRegistry(counts func(context.Context) (Counts, error), freeSpace func() (int64, bool)) *Registry {
	return &Registry{started: time.Now(), counts: counts, freeSpace: freeSpace, now: time.Now}
}

// StorageVolume is one storage volume's state for monitoring. Measured says whether its disk
// space could be read; Counted whether its files have been measured.
type StorageVolume struct {
	ID                string
	Online            bool
	Measured, Counted bool
	Total, Free       int64
	ROM, Image, Other int64
}

// WithStorage reports each storage volume's state, read on request with volumes.
func (registry *Registry) WithStorage(volumes func() []StorageVolume) *Registry {
	registry.volumes = volumes
	return registry
}

func (registry *Registry) storageSamples() (bytes, online []sample) {
	for _, volume := range registry.volumes() {
		label := `volume="` + escapeLabel(volume.ID) + `"`
		online = append(online, sample{labels: label, value: map[bool]float64{true: 1, false: 0}[volume.Online]})
		if volume.Measured {
			bytes = append(bytes,
				sample{labels: label + `,kind="total"`, value: float64(volume.Total)},
				sample{labels: label + `,kind="free"`, value: float64(volume.Free)},
				sample{labels: label + `,kind="other"`, value: float64(volume.Other)},
			)
		}
		if volume.Counted {
			bytes = append(bytes,
				sample{labels: label + `,kind="rom"`, value: float64(volume.ROM)},
				sample{labels: label + `,kind="image"`, value: float64(volume.Image)},
			)
		}
	}
	return bytes, online
}

// readCounts returns the database gauges, from the cache when it is fresh. A failure is not
// cached, so the next scrape asks the database again.
func (registry *Registry) readCounts(ctx context.Context) (Counts, error) {
	registry.countsMu.Lock()
	defer registry.countsMu.Unlock()
	now := registry.now()
	if !registry.cachedAt.IsZero() && now.Sub(registry.cachedAt) < countsTTL {
		return registry.cached, nil
	}
	counts, err := registry.counts(ctx)
	if err != nil {
		return Counts{}, err
	}
	registry.cached, registry.cachedAt = counts, now
	return counts, nil
}

// CountWebhookDelivery records one attempt to send a webhook delivery of format, and its result:
// delivered, retried or failed.
func (registry *Registry) CountWebhookDelivery(format, result string) {
	registry.webhookMu.Lock()
	defer registry.webhookMu.Unlock()
	if registry.webhookAttempts == nil {
		registry.webhookAttempts = map[[2]string]uint64{}
	}
	registry.webhookAttempts[[2]string{format, result}]++
}

func (registry *Registry) webhookSamples() []sample {
	registry.webhookMu.Lock()
	defer registry.webhookMu.Unlock()
	keys := make([][2]string, 0, len(registry.webhookAttempts))
	for key := range registry.webhookAttempts {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	samples := make([]sample, 0, len(keys))
	for _, key := range keys {
		samples = append(samples, sample{labels: `format="` + escapeLabel(key[0]) + `",result="` + escapeLabel(key[1]) + `"`, value: float64(registry.webhookAttempts[key])})
	}
	return samples
}

// CountResponse records an HTTP response's status.
func (registry *Registry) CountResponse(status int) {
	if class := status/100 - 1; class >= 0 && class < len(registry.responses) {
		registry.responses[class].Inc()
	}
}

// Handler serves the metrics to requests bearing token. Without a token it serves nothing, so
// metrics are only exposed when the administrator chose to.
func (registry *Registry) Handler(token string) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		bearer, found := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
		if token == "" || !found || subtle.ConstantTimeCompare([]byte(bearer), []byte(token)) != 1 {
			writer.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		writer.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-store")
		if err := registry.Write(request.Context(), writer); err != nil {
			// Headers are sent; the scraper sees a truncated response and marks the scrape failed.
			return
		}
	})
}

// Write writes every metric in the Prometheus text exposition format.
func (registry *Registry) Write(ctx context.Context, out io.Writer) error {
	writer := &metricWriter{out: out}
	counter := func(name, help string, value uint64) {
		writer.metric(name, "counter", help, sample{value: float64(value)})
	}
	gauge := func(name, help string, value int64) {
		writer.metric(name, "gauge", help, sample{value: float64(value)})
	}

	counter("retroxide_uploads_accepted_total", "Uploads accepted as new ROM files.", registry.UploadsAccepted.Load())
	counter("retroxide_uploads_duplicate_total", "Uploads refused because the library already had the ROM.", registry.UploadsDuplicate.Load())
	counter("retroxide_uploaded_bytes_total", "Bytes of ROM files accepted from uploads.", registry.UploadedBytes.Load())
	counter("retroxide_downloads_total", "ROM downloads served, in full or in part.", registry.Downloads.Load())
	counter("retroxide_downloaded_bytes_total", "Bytes of ROM files sent to downloads.", registry.DownloadedBytes.Load())
	writer.metric("retroxide_scrapes_total", "counter", "Metadata lookups by outcome.",
		sample{labels: `result="matched"`, value: float64(registry.ScrapesMatched.Load())},
		sample{labels: `result="unmatched"`, value: float64(registry.ScrapesUnmatched.Load())},
		sample{labels: `result="failed"`, value: float64(registry.ScrapesFailed.Load())},
	)
	responses := make([]sample, len(registry.responses))
	for class := range registry.responses {
		responses[class] = sample{labels: fmt.Sprintf(`class="%dxx"`, class+1), value: float64(registry.responses[class].Load())}
	}
	writer.metric("retroxide_http_responses_total", "counter", "HTTP responses by status class.", responses...)
	if webhooks := registry.webhookSamples(); len(webhooks) > 0 {
		writer.metric("retroxide_webhook_deliveries_total", "counter", "Webhook delivery attempts by format and result.", webhooks...)
	}

	if registry.counts != nil {
		counts, err := registry.readCounts(ctx)
		if err != nil {
			gauge("retroxide_database_up", "Whether the database answered the metrics queries.", 0)
		} else {
			gauge("retroxide_database_up", "Whether the database answered the metrics queries.", 1)
			gauge("retroxide_roms", "ROMs in the library.", counts.ROMs)
			gauge("retroxide_rom_files", "Distinct stored ROM files.", counts.ROMFiles)
			gauge("retroxide_rom_files_bytes", "Bytes of stored ROM files.", counts.ROMBytes)
			gauge("retroxide_users", "User accounts.", counts.Users)
			gauge("retroxide_upload_sessions", "Uploads in progress that are sent in parts.", counts.UploadSessions)
			gauge("retroxide_upload_sessions_reserved_bytes", "Disk space reserved for uploads in progress.", counts.UploadSessionBytes)
			gauge("retroxide_jobs_dead_lettered", "Background jobs that failed for good.", counts.DeadLetters)
			gauge("retroxide_compressions_queued", "Discs waiting to be compressed, or being compressed.", counts.CompressionsQueued)
			gauge("retroxide_compressions_failed", "Discs whose last compression failed.", counts.CompressionsFailed)
			gauge("retroxide_webhook_deliveries_pending", "Webhook deliveries waiting to be sent.", counts.WebhooksPending)
			gauge("retroxide_webhook_deliveries_failed", "Webhook deliveries given up on.", counts.WebhooksFailed)
			kinds := make([]string, 0, len(counts.JobsQueued))
			for kind := range counts.JobsQueued {
				kinds = append(kinds, kind)
			}
			sort.Strings(kinds)
			queued := make([]sample, 0, len(kinds))
			for _, kind := range kinds {
				queued = append(queued, sample{labels: `kind="` + escapeLabel(kind) + `"`, value: float64(counts.JobsQueued[kind])})
			}
			writer.metric("retroxide_jobs_queued", "gauge", "Background jobs waiting or running, by kind.", queued...)
			writer.metric("retroxide_dat_files", "gauge", "Active DATs of known good dumps, by source.",
				labelled("source", counts.DATFiles, "libretro", "upload")...)
			writer.metric("retroxide_rom_files_by_dat_status", "gauge", "ROM files by their last check against their platform's DAT.",
				labelled("status", counts.ROMFilesByDATStatus, "verified", "mismatch", "unknown", "no_dat", "unsupported", "pending")...)
		}
	}
	if registry.freeSpace != nil {
		if free, ok := registry.freeSpace(); ok {
			gauge("retroxide_storage_free_bytes", "Free disk space where ROMs are stored.", free)
		}
	}
	if registry.volumes != nil {
		bytes, online := registry.storageSamples()
		writer.metric("retroxide_storage_volume_online", "gauge", "Whether each storage volume can be reached.", online...)
		if len(bytes) > 0 {
			writer.metric("retroxide_storage_bytes", "gauge", "Storage volume space by kind: total, free, ROM files, images, and everything else.", bytes...)
		}
	}

	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	gauge("go_goroutines", "Goroutines that currently exist.", int64(runtime.NumGoroutine()))
	gauge("go_memstats_heap_alloc_bytes", "Bytes of allocated heap objects.", int64(memory.HeapAlloc))
	gauge("go_memstats_sys_bytes", "Bytes of memory obtained from the operating system.", int64(memory.Sys))
	writer.metric("process_start_time_seconds", "gauge", "When the server started, in Unix seconds.", sample{value: float64(registry.started.Unix())})
	writer.metric("retroxide_build_info", "gauge", "The Go version the server was built with.", sample{labels: `go_version="` + runtime.Version() + `"`, value: 1})
	return writer.err
}

type sample struct {
	labels string
	value  float64
}

type metricWriter struct {
	out io.Writer
	err error
}

func (writer *metricWriter) metric(name, kind, help string, samples ...sample) {
	if writer.err != nil {
		return
	}
	var text strings.Builder
	fmt.Fprintf(&text, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
	for _, sample := range samples {
		if sample.labels != "" {
			fmt.Fprintf(&text, "%s{%s} %s\n", name, sample.labels, formatValue(sample.value))
		} else {
			fmt.Fprintf(&text, "%s %s\n", name, formatValue(sample.value))
		}
	}
	_, writer.err = io.WriteString(writer.out, text.String())
}

// formatValue writes whole numbers in full (byte counts would otherwise read 1.2e+08).
func formatValue(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func escapeLabel(value string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(value)
}

// labelled gives one sample per key, those given first, in order and even when zero, then any
// other keys counts holds, sorted.
func labelled(label string, counts map[string]int64, keys ...string) []sample {
	seen := map[string]bool{}
	for _, key := range keys {
		seen[key] = true
	}
	var others []string
	for key := range counts {
		if !seen[key] {
			others = append(others, key)
		}
	}
	sort.Strings(others)
	samples := make([]sample, 0, len(keys)+len(others))
	for _, key := range append(keys, others...) {
		samples = append(samples, sample{labels: label + `="` + escapeLabel(key) + `"`, value: float64(counts[key])})
	}
	return samples
}
