package notifications

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// Priority is how urgent a message is.
type Priority int

const (
	PriorityLow Priority = iota
	PriorityDefault
	PriorityHigh
)

// field is a labelled value shown beside a message, where the format has room for them.
type field struct {
	Name, Value string
}

// message is an event put into words. Messages are in English: they are written on the server,
// with no reader's language to choose.
type message struct {
	Title    string
	Text     string
	Tags     []string
	Priority Priority
	Link     string
	Fields   []field
}

// offlineReasons says why a storage volume is offline, by its health reason.
var offlineReasons = map[string]string{
	"missing":      "its folder is missing",
	"no_marker":    "it is not mounted",
	"wrong_marker": "its folder holds another storage",
	"read_only":    "it cannot be written to",
	"error":        "it cannot be read",
	"unresponsive": "it stopped answering",
}

// storageName is the name of the storage volume an event is about.
func storageName(event auditdomain.Event) string {
	if event.TargetName != "" {
		return event.TargetName
	}
	if name, ok := event.Details["name"].(string); ok && name != "" {
		return name
	}
	return "storage"
}

// describe puts event into words. publicURL, when set, is where links point.
func describe(event auditdomain.Event, publicURL string) message {
	details := event.Details
	name := event.TargetName
	if name == "" {
		name = "a file"
	}
	msg := message{Priority: PriorityDefault}
	switch event.Action {
	case auditdomain.ActionUploadIdentified:
		msg.Title, msg.Tags = "Upload identified", []string{"video_game"}
		msg.Text = name + " was added to the library"
		if platform := romdomain.PlatformName(text(details, "platform")); platform != "" {
			msg.Text += " (" + platform + ")"
			msg.Fields = append(msg.Fields, field{"Platform", platform})
		}
		msg.Text += "."
		if filename := text(details, "filename"); filename != "" {
			msg.Fields = append(msg.Fields, field{"File", filename})
		}
		if confidence, ok := number(details, "confidence"); ok {
			msg.Fields = append(msg.Fields, field{"Confidence", strconv.FormatInt(confidence, 10) + "%"})
		}
	case auditdomain.ActionUploadDuplicate:
		msg.Title, msg.Tags = "Duplicate upload", []string{"recycle"}
		msg.Text = "An upload was already in the library, so it was not added again."
		if event.ActorName != "" {
			msg.Text = event.ActorName + " uploaded a file already in the library, so it was not added again."
		}
	case auditdomain.ActionJobFailed:
		msg.Title, msg.Tags, msg.Priority = "Job failed", []string{"x"}, PriorityHigh
		msg.Text = "Could not " + jobVerb(text(details, "kind")) + " " + name + " after retrying."
		if reason := text(details, "reason"); reason != "" {
			msg.Text = strings.TrimSuffix(msg.Text, ".") + ": " + reason
		}
		if attempts, ok := number(details, "attempts"); ok {
			msg.Fields = append(msg.Fields, field{"Attempts", strconv.FormatInt(attempts, 10)})
		}
	case auditdomain.ActionROMScrapeNoMatch:
		msg.Title, msg.Tags, msg.Priority = "No metadata found", []string{"mag"}, PriorityLow
		msg.Text = "No metadata was found for " + name + "."
	case auditdomain.ActionDiscCompressed:
		msg.Title, msg.Tags = "Disc compressed", []string{"package"}
		msg.Text = name + " was compressed to CHD."
		if saved, ok := number(details, "bytes_saved"); ok && saved > 0 {
			msg.Text = name + " was compressed to CHD, saving " + humanBytes(saved) + "."
			msg.Fields = append(msg.Fields, field{"Saved", humanBytes(saved)})
		}
		if before, ok := number(details, "bytes_before"); ok {
			msg.Fields = append(msg.Fields, field{"Before", humanBytes(before)})
		}
		if after, ok := number(details, "bytes_after"); ok {
			msg.Fields = append(msg.Fields, field{"After", humanBytes(after)})
		}
	case auditdomain.ActionDiscCompressionFailed:
		msg.Title, msg.Tags, msg.Priority = "Compression failed", []string{"x"}, PriorityHigh
		msg.Text = name + " could not be compressed; it was kept as it was."
		if reason := text(details, "reason"); reason != "" {
			msg.Text = name + " could not be compressed: " + reason
		}
	case auditdomain.ActionStorageLowSpace:
		msg.Title, msg.Tags, msg.Priority = "Low disk space", []string{"warning"}, PriorityHigh
		free, _ := number(details, "free_bytes")
		threshold, _ := number(details, "threshold_bytes")
		msg.Text = "Only " + humanBytes(free) + " is left for new files in storage (the warning is below " + humanBytes(threshold) + ")."
	case auditdomain.ActionStorageVolumeOffline:
		msg.Title, msg.Tags, msg.Priority = "Storage offline", []string{"warning"}, PriorityHigh
		msg.Text = "The storage " + strconv.Quote(storageName(event)) + " is offline"
		if why := offlineReasons[text(details, "reason")]; why != "" {
			msg.Text += " (" + why + ")"
		}
		msg.Text += ". Its files cannot be downloaded, and new files go elsewhere, until it is back."
	case auditdomain.ActionStorageVolumeOnline:
		msg.Title, msg.Tags = "Storage back online", []string{"white_check_mark"}
		msg.Text = "The storage " + strconv.Quote(storageName(event)) + " is back online."
	case auditdomain.ActionStorageDrainFinished:
		msg.Title, msg.Tags = "Storage drained", []string{"package"}
		msg.Text = "Every file was moved off the storage " + strconv.Quote(storageName(event)) + "; it can now be removed."
		if files, ok := number(details, "files"); ok {
			msg.Fields = append(msg.Fields, field{"Files moved", strconv.FormatInt(files, 10)})
		}
		if bytes, ok := number(details, "bytes"); ok {
			msg.Fields = append(msg.Fields, field{"Size", humanBytes(bytes)})
		}
	case auditdomain.ActionROMBadDump:
		msg.Title, msg.Tags, msg.Priority = "Bad dump", []string{"warning"}, PriorityHigh
		game := text(details, "dat_game")
		if text(details, "status") == "mismatch" {
			msg.Text = name + " does not match its DAT"
			if game != "" {
				msg.Text += ": some of its files differ from " + strconv.Quote(game)
			}
			msg.Text += "."
		} else {
			msg.Text = name + " is a known bad dump"
			if game != "" {
				msg.Text += " of " + strconv.Quote(game)
			}
			msg.Text += "."
		}
		if game != "" {
			msg.Fields = append(msg.Fields, field{"DAT game", game})
		}
	case auditdomain.ActionLoginFailed:
		msg.Title, msg.Tags = "Failed sign-in", []string{"lock"}
		msg.Text = "A sign-in failed."
		if identifier := text(details, "identifier"); identifier != "" {
			msg.Text = "A sign-in as " + identifier + " failed."
		}
	case TestAction:
		msg.Title, msg.Tags = "Test notification", []string{"bell"}
		msg.Text = "This is a test from Retroxide. If you can read it, the webhook works."
	default:
		msg.Title, msg.Text = event.Action, event.Action
		if event.TargetName != "" {
			msg.Text += ": " + event.TargetName
		}
	}
	msg.Link = link(event, publicURL)
	return msg
}

// link is the page an event is best followed up on, or empty without a public address.
func link(event auditdomain.Event, publicURL string) string {
	if publicURL == "" {
		return ""
	}
	switch {
	case event.Action == TestAction:
		return publicURL
	case event.TargetType == auditdomain.TargetROM && event.TargetID != "":
		return publicURL + "/rom/" + url.PathEscape(event.TargetID)
	case event.Action == auditdomain.ActionJobFailed:
		return publicURL + "/jobs"
	case event.Action == auditdomain.ActionLoginFailed:
		return publicURL + "/audit?action=auth.login_failed"
	}
	return ""
}

func jobVerb(kind string) string {
	switch kind {
	case "identify":
		return "identify"
	case "scrape":
		return "fetch metadata for"
	case "compress":
		return "compress"
	}
	return "process"
}

func text(details map[string]any, key string) string {
	value, ok := details[key]
	if !ok || value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

// number reads a whole number from details, whether it was stored as an integer or read back
// from JSON as a float.
func number(details map[string]any, key string) (int64, bool) {
	switch value := details[key].(type) {
	case int:
		return int64(value), true
	case int64:
		return value, true
	case uint64:
		return int64(value), true
	case uint8:
		return int64(value), true
	case float64:
		return int64(value), true
	case string:
		parsed, err := strconv.ParseInt(value, 10, 64)
		return parsed, err == nil
	}
	return 0, false
}

// humanBytes writes a size the way people read it, in binary units: 1.5 GB.
func humanBytes(size int64) string {
	const unit = 1024
	if size < unit {
		return strconv.FormatInt(size, 10) + " B"
	}
	value, suffix := float64(size), "B"
	for _, next := range []string{"KB", "MB", "GB", "TB"} {
		if value < unit {
			break
		}
		value, suffix = value/unit, next
	}
	formatted := strconv.FormatFloat(value, 'f', 1, 64)
	return strings.TrimSuffix(formatted, ".0") + " " + suffix
}
