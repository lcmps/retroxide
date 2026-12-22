// Package audit describes recorded actions: who did what, to what, from where, and when.
package audit

import (
	"encoding/json"
	"time"
	"unicode/utf8"
)

// ActorKind says what kind of party performed an action.
type ActorKind string

const (
	ActorUser      ActorKind = "user"
	ActorClient    ActorKind = "client"
	ActorSystem    ActorKind = "system"
	ActorAnonymous ActorKind = "anonymous"
)

// Actions, grouped by the prefix before the dot; a filter on "rom." matches every ROM action.
const (
	ActionLogin          = "auth.login"
	ActionLoginFailed    = "auth.login_failed"
	ActionLogout         = "auth.logout"
	ActionSessionsEnded  = "auth.sessions_ended"
	ActionAccountUpdated = "account.updated"

	ActionUserCreated       = "user.created"
	ActionUserUpdated       = "user.updated"
	ActionUserRoleChanged   = "user.role_changed"
	ActionUserPasswordReset = "user.password_reset"
	ActionUserDeleted       = "user.deleted"
	ActionUserSessionsEnded = "user.sessions_ended"

	ActionSettingsUpdated = "settings.updated"

	ActionClientCreated = "client.created"
	ActionClientRevoked = "client.revoked"

	ActionUploadAccepted  = "upload.accepted"
	ActionUploadDuplicate = "upload.duplicate"

	ActionROMUpdated           = "rom.updated"
	ActionROMDeleted           = "rom.deleted"
	ActionROMCoverUploaded     = "rom.cover_uploaded"
	ActionROMCoverChosen       = "rom.cover_chosen"
	ActionROMMerged            = "rom.merged"
	ActionROMDiscSplit         = "rom.disc_split"
	ActionROMDiscsReordered    = "rom.discs_reordered"
	ActionROMDiscRemoved       = "rom.disc_removed"
	ActionROMCompressRequested = "rom.compress_requested"
	ActionROMRescrapeRequested = "rom.rescrape_requested"
	ActionROMRepairRequested   = "rom.repair_requested"

	ActionShareCreated  = "share.created"
	ActionShareRedeemed = "share.redeemed"

	ActionBIOSUploaded = "bios.uploaded"
	ActionBIOSUpdated  = "bios.updated"
	ActionBIOSDeleted  = "bios.deleted"

	ActionJobRetried   = "job.retried"
	ActionJobCancelled = "job.cancelled"
	ActionJobCleared   = "job.cleared"
	// ActionJobFailed is a background job that failed for good, recorded by the system.
	ActionJobFailed = "job.failed"

	// Recorded by the system as background work finishes.
	ActionUploadIdentified      = "upload.identified"
	ActionROMScrapeNoMatch      = "rom.scrape_no_match"
	ActionDiscCompressed        = "disc.compressed"
	ActionDiscCompressionFailed = "disc.compression_failed"
	ActionStorageLowSpace       = "storage.low_space"
	// A storage volume went offline (such as a share no longer mounted) or came back.
	ActionStorageVolumeOffline = "storage.volume_offline"
	ActionStorageVolumeOnline  = "storage.volume_online"
	// A drain moved every file off a volume.
	ActionStorageDrainFinished = "storage.drain_finished"

	// Done by administrators to storage volumes.
	ActionStorageVolumeAdded   = "storage.volume_added"
	ActionStorageVolumeUpdated = "storage.volume_updated"
	ActionStorageVolumeRemoved = "storage.volume_removed"
	ActionStorageDrainStarted  = "storage.drain_started"
	ActionStorageDrainStopped  = "storage.drain_stopped"
	// ActionStorageDuplicatesMerged is discs stored twice merged onto one copy each.
	ActionStorageDuplicatesMerged = "storage.duplicates_merged"

	// ActionDATImported, ActionDATImportFailed and ActionDATDeleted record DATs of known good
	// dumps coming and going. ActionROMBadDump records a ROM file found to be a bad dump, or not
	// to match the game it partly matches.
	ActionDATImported     = "dat.imported"
	ActionDATImportFailed = "dat.import_failed"
	ActionDATDeleted      = "dat.deleted"
	ActionROMBadDump      = "rom.bad_dump"
	// ActionROMPlatformsMoved records ROMs moved from a platform name a metadata source stored
	// onto the platform it names, such as "Xbox 360" onto xbox360.
	ActionROMPlatformsMoved = "rom.platforms_moved"

	ActionWebhookCreated = "webhook.created"
	ActionWebhookUpdated = "webhook.updated"
	ActionWebhookDeleted = "webhook.deleted"
	ActionWebhookTested  = "webhook.tested"
)

// Target types name what an action was done to.
const (
	TargetUser     = "user"
	TargetROM      = "rom"
	TargetROMFile  = "rom_file"
	TargetClient   = "client"
	TargetBIOS     = "bios"
	TargetSettings = "settings"
	TargetJob      = "job"
	TargetUpload   = "upload"
	TargetStorage  = "storage"
	TargetWebhook  = "webhook"
	TargetDAT      = "dat"
)

const (
	// MaxTextLength caps names and other free text kept with an event, in characters.
	MaxTextLength = 255
	// MaxDetailsBytes caps an event's details once encoded as JSON.
	MaxDetailsBytes = 4096
)

// Event is one recorded action.
type Event struct {
	ID         uint64
	At         time.Time
	ActorKind  ActorKind
	ActorID    string
	ActorName  string
	Action     string
	TargetType string
	TargetID   string
	TargetName string
	IP         string
	RequestID  string
	Details    map[string]any
}

// Normalized returns the event with its free text cut to MaxTextLength characters and its
// details replaced by {"truncated": true} when they encode to more than MaxDetailsBytes, or
// cannot be encoded at all.
func (event Event) Normalized() Event {
	event.ActorName = Truncate(event.ActorName)
	event.TargetName = Truncate(event.TargetName)
	event.ActorID = Truncate(event.ActorID)
	event.TargetID = Truncate(event.TargetID)
	if event.Details != nil {
		encoded, err := json.Marshal(event.Details)
		if err != nil || len(encoded) > MaxDetailsBytes {
			event.Details = map[string]any{"truncated": true}
		}
	}
	return event
}

// Truncate cuts value to MaxTextLength characters without splitting a character.
func Truncate(value string) string {
	if utf8.RuneCountInString(value) <= MaxTextLength {
		return value
	}
	runes := []rune(value)
	return string(runes[:MaxTextLength])
}

// Filter selects events. Action is an exact action, or a group prefix ending in "." (such as
// "rom."). Empty fields and nil times do not filter.
type Filter struct {
	ActorID    string
	Action     string
	TargetType string
	TargetID   string
	From       *time.Time
	To         *time.Time
}

// Page is one page of events, newest first.
type Page struct {
	Items      []Event
	NextCursor *string
}
