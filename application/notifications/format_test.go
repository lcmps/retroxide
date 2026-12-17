package notifications

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files")

var formatAt = time.Date(2026, 12, 16, 9, 30, 0, 0, time.UTC)

// sampleEvents are each notifiable event as the server records them, after a JSON round trip.
func sampleEvents() map[string]auditdomain.Event {
	rom := func(action string, details map[string]any) auditdomain.Event {
		return auditdomain.Event{At: formatAt, ActorKind: auditdomain.ActorSystem, Action: action, TargetType: auditdomain.TargetROM,
			TargetID: "rom_01", TargetName: "Chrono Trigger", Details: details}
	}
	return map[string]auditdomain.Event{
		"upload.identified": rom(auditdomain.ActionUploadIdentified, map[string]any{"platform": "snes", "filename": "Chrono Trigger (USA).sfc", "confidence": float64(100)}),
		"upload.duplicate": {At: formatAt, ActorKind: auditdomain.ActorUser, ActorID: "usr_1", ActorName: "player@example.com", Action: auditdomain.ActionUploadDuplicate,
			TargetType: auditdomain.TargetROMFile, TargetID: "rf_1", Details: map[string]any{"sha256_prefix": "ab12cd34"}},
		"job.failed":          rom(auditdomain.ActionJobFailed, map[string]any{"kind": "scrape", "attempts": float64(3), "reason": "scraper answered 503"}),
		"rom.scrape_no_match": rom(auditdomain.ActionROMScrapeNoMatch, map[string]any{"platform": "snes"}),
		"disc.compressed": rom(auditdomain.ActionDiscCompressed, map[string]any{"bytes_before": float64(734003200), "bytes_after": float64(314572800),
			"bytes_saved": float64(419430400)}),
		"disc.compression_failed": rom(auditdomain.ActionDiscCompressionFailed, map[string]any{"reason": "chdman exited with status 1"}),
		"storage.low_space": {At: formatAt, ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionStorageLowSpace, TargetType: auditdomain.TargetStorage,
			Details: map[string]any{"free_bytes": float64(5 << 30), "threshold_bytes": float64(10 << 30)}},
		"storage.volume_offline": {At: formatAt, ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionStorageVolumeOffline, TargetType: auditdomain.TargetStorage,
			TargetID: "vol_1", TargetName: "NAS", Details: map[string]any{"name": "NAS", "reason": "no_marker"}},
		"storage.volume_online": {At: formatAt, ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionStorageVolumeOnline, TargetType: auditdomain.TargetStorage,
			TargetID: "vol_1", TargetName: "NAS", Details: map[string]any{"name": "NAS"}},
		"storage.drain_finished": {At: formatAt, ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionStorageDrainFinished, TargetType: auditdomain.TargetStorage,
			TargetID: "vol_1", TargetName: "NAS", Details: map[string]any{"name": "NAS", "files": float64(12), "bytes": float64(3 << 30)}},
		"rom.bad_dump":      rom(auditdomain.ActionROMBadDump, map[string]any{"status": "verified", "dat_game": "Chrono Trigger (USA) [b]", "flags": []any{"bad"}, "platform": "snes"}),
		"auth.login_failed": {At: formatAt, ActorKind: auditdomain.ActorAnonymous, Action: auditdomain.ActionLoginFailed, Details: map[string]any{"identifier": "admin"}},
	}
}

func TestEveryNotifiableEventHasASample(t *testing.T) {
	samples := sampleEvents()
	for _, action := range notificationsdomain.Notifiable() {
		if _, ok := samples[action]; !ok {
			t.Errorf("no sample of %s", action)
		}
		if msg := describe(samples[action], ""); msg.Title == action || msg.Text == "" {
			t.Errorf("%s is not put into words: %+v", action, msg)
		}
	}
}

// Each format's request for each event matches its golden file.
func TestFormatsMatchGoldenFiles(t *testing.T) {
	formatter := Formatter{PublicURL: "https://roms.example.com"}
	secrets := notificationsdomain.Secrets{URL: "https://hooks.example.com/in", Token: "tok_123", SigningSecret: "sign-me"}
	for action, event := range sampleEvents() {
		for _, format := range notificationsdomain.Formats() {
			request, err := formatter.Build(context.Background(), notificationsdomain.Endpoint{Format: format}, secrets,
				notificationsdomain.Delivery{ID: 42, Event: event}, formatAt)
			if err != nil {
				t.Fatalf("%s %s: %v", format, action, err)
			}
			checkGolden(t, filepath.Join("testdata", string(format), action+".txt"), dump(t, request))
		}
	}
}

func dump(t *testing.T, request *http.Request) string {
	t.Helper()
	var lines []string
	lines = append(lines, request.Method+" "+request.URL.String())
	var names []string
	for name := range request.Header {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		lines = append(lines, name+": "+request.Header.Get(name))
	}
	body, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(request.Header.Get("Content-Type"), "application/json") {
		var pretty any
		if err := json.Unmarshal(body, &pretty); err != nil {
			t.Fatalf("body is not JSON: %s", body)
		}
		body, _ = json.MarshalIndent(pretty, "", "  ")
	}
	return strings.Join(lines, "\n") + "\n\n" + string(body) + "\n"
}

func checkGolden(t *testing.T, path, got string) {
	t.Helper()
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (run with -update to write it)", path, err)
	}
	if string(want) != got {
		t.Errorf("%s differs:\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}

// The signature matches an HMAC computed here, apart from the code that sends it.
func TestGenericFormat(t *testing.T) {
	event := sampleEvents()["storage.low_space"]
	request, err := Formatter{}.Build(context.Background(), notificationsdomain.Endpoint{Format: notificationsdomain.FormatGeneric},
		notificationsdomain.Secrets{URL: "http://127.0.0.1:9/hook", SigningSecret: "s3cret"}, notificationsdomain.Delivery{ID: 7, Event: event}, formatAt)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(request.Body)
	timestamp := request.Header.Get("X-Retroxide-Timestamp")
	if timestamp != "1797413400" {
		t.Errorf("timestamp = %s", timestamp)
	}
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write([]byte(timestamp + "." + string(body)))
	if got, want := request.Header.Get("X-Retroxide-Signature"), "sha256="+hex.EncodeToString(mac.Sum(nil)); got != want {
		t.Errorf("signature = %s, want %s", got, want)
	}
	var decoded genericBody
	if err := json.Unmarshal(body, &decoded); err != nil || decoded.ID != "7" || decoded.Event != "storage.low_space" || decoded.Link != "" ||
		request.Header.Get("X-Retroxide-Event") != "storage.low_space" || request.Header.Get("X-Retroxide-Delivery") != "7" {
		t.Errorf("body = %+v, %v", decoded, err)
	}
	// Without a signing secret, nothing claims to be signed.
	unsigned, _ := Formatter{}.Build(context.Background(), notificationsdomain.Endpoint{Format: notificationsdomain.FormatGeneric},
		notificationsdomain.Secrets{URL: "http://127.0.0.1:9/hook"}, notificationsdomain.Delivery{ID: 7, Event: event}, formatAt)
	if unsigned.Header.Get("X-Retroxide-Signature") != "" {
		t.Error("an unsigned delivery carried a signature")
	}
}

func TestDiscordLimits(t *testing.T) {
	event := sampleEvents()["job.failed"]
	event.TargetName = strings.Repeat("é", 5000)
	request, err := Formatter{}.Build(context.Background(), notificationsdomain.Endpoint{Format: notificationsdomain.FormatDiscord},
		notificationsdomain.Secrets{URL: "https://discord.example/api/webhooks/1/x"}, notificationsdomain.Delivery{Event: event}, formatAt)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Embeds []struct {
			Description string `json:"description"`
		} `json:"embeds"`
	}
	raw, _ := io.ReadAll(request.Body)
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if length := len([]rune(body.Embeds[0].Description)); length != discordDescriptionLimit || !strings.HasSuffix(body.Embeds[0].Description, "…") {
		t.Errorf("description is %d characters", length)
	}
}

func TestNtfyEncodesNonASCIITitles(t *testing.T) {
	request, _ := ntfy(context.Background(), notificationsdomain.Secrets{URL: "https://ntfy.example/t"}, message{Title: "Pokémon"})
	if title := request.Header.Get("Title"); !strings.HasPrefix(title, "=?UTF-8?b?") && !strings.HasPrefix(title, "=?UTF-8?B?") {
		t.Errorf("title header = %q", title)
	}
	if request.Header.Get("Authorization") != "" {
		t.Error("sent a token it did not have")
	}
}

func TestHumanBytes(t *testing.T) {
	for size, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1 KB", 1536: "1.5 KB", 400 << 20: "400 MB", 5 << 30: "5 GB"} {
		if got := humanBytes(size); got != want {
			t.Errorf("%d: %q, want %q", size, got, want)
		}
	}
}

// A disc that did not shrink is not said to have saved anything.
func TestCompressionThatSavedNothing(t *testing.T) {
	event := sampleEvents()["disc.compressed"]
	event.Details = map[string]any{"bytes_before": float64(100), "bytes_after": float64(120), "bytes_saved": float64(0)}
	if msg := describe(event, ""); msg.Text != "Chrono Trigger was compressed to CHD." {
		t.Errorf("text = %q", msg.Text)
	}
}
