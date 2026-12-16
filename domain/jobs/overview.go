package jobs

import "time"

// State is where a piece of background work stands.
type State string

const (
	StateQueued  State = "queued"
	StateRunning State = "running"
	StateFailed  State = "failed"
)

// States lists every state, in the order the jobs page shows them.
var States = []State{StateQueued, StateRunning, StateFailed}

// Kind groups background work the way administrators see it.
type Kind string

const (
	// KindIdentify turns uploads into ROMs.
	KindIdentify Kind = "identify"
	// KindScrape fetches metadata and artwork.
	KindScrape Kind = "scrape"
	// KindCompress compresses discs to CHD. It is not a queue job: discs are flagged instead.
	KindCompress Kind = "compress"
	// KindOther is any queue job of a kind this version does not name.
	KindOther Kind = "other"
)

// Kinds lists every kind, in the order the jobs page shows them.
var Kinds = []Kind{KindIdentify, KindScrape, KindCompress, KindOther}

// KindRescrapeROM fetches metadata again for a ROM, rather than for the ROM an upload created.
const KindRescrapeROM = "rescrape_rom"

// queueKinds are the queue job kinds each named kind covers.
var queueKinds = map[Kind][]string{
	// Checking a file against its DAT is quick, and follows identifying it.
	KindIdentify: {KindIdentifyROM, KindVerifyROM},
	KindScrape:   {KindScrapeROM, KindRescrapeROM},
}

// QueueFilter selects the queue jobs of kind. ok is false for compression, which is not queued.
func QueueFilter(kind Kind) (filter KindFilter, ok bool) {
	switch kind {
	case KindIdentify, KindScrape:
		return KindFilter{Kinds: queueKinds[kind]}, true
	case KindOther:
		var known []string
		for _, kinds := range queueKinds {
			known = append(known, kinds...)
		}
		return KindFilter{Kinds: known, Exclude: true}, true
	}
	return KindFilter{}, false
}

// KindOf is the kind a queue job of queueKind belongs to.
func KindOf(queueKind string) Kind {
	for kind, kinds := range queueKinds {
		for _, candidate := range kinds {
			if candidate == queueKind {
				return kind
			}
		}
	}
	return KindOther
}

// Cancellable reports whether a queue job of queueKind may be removed before it runs. Identifying
// is part of an upload: removing it would leave the upload processing forever.
func Cancellable(queueKind string) bool {
	return KindOf(queueKind) == KindScrape
}

// Item is one piece of background work, with what it is about.
type Item struct {
	// ID says where the work lives: q:<id> a queue job, dl:<id> a failed queue job, and
	// cmp:<rom file id> a disc compression.
	ID    string
	Kind  Kind
	State State
	// QueueKind is the queue job's own kind; empty for a compression.
	QueueKind    string
	ROMID        string
	ROMTitle     string
	Platform     string
	Filename     string
	UploaderID   string
	UploaderName string
	Attempt      uint8
	Reason       string
	// Percent is how far along a running compression is.
	Percent    *int
	EnqueuedAt *time.Time
	FailedAt   *time.Time
}

// Page is a page of items, with the cursor of the next page, if any.
type Page struct {
	Items      []Item
	NextCursor *string
}

// Summary counts the work in each state, by kind.
type Summary map[State]map[Kind]int

// NewSummary is a summary with every state and kind at zero.
func NewSummary() Summary {
	summary := Summary{}
	for _, state := range States {
		summary[state] = map[Kind]int{}
		for _, kind := range Kinds {
			summary[state][kind] = 0
		}
	}
	return summary
}

// QueueJob is a queued job's kind and whether a worker holds it.
type QueueJob struct {
	ID      string
	Kind    string
	Running bool
}

// CancelOutcome says what cancelling a piece of work did.
type CancelOutcome string

const (
	// CancelCancelled: the work was waiting its turn and will not run.
	CancelCancelled CancelOutcome = "cancelled"
	// CancelStopping: the work was running and is stopping. A disc keeps its tracks.
	CancelStopping CancelOutcome = "cancelling"
	// CancelCompleted: too late, the work already finished.
	CancelCompleted CancelOutcome = "completed"
)
