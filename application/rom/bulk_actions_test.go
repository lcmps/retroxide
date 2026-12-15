package rom

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// failingDeleteRepository fails to delete one ROM.
type failingDeleteRepository struct {
	*romTestRepository
	fail string
}

func (repository failingDeleteRepository) HardDeleteROM(ctx context.Context, romID string, deletePath func(string) error) error {
	if romID == repository.fail {
		return errors.New("database is locked")
	}
	return repository.romTestRepository.HardDeleteROM(ctx, romID, deletePath)
}

func TestBulkDeleteContinuesPastFailures(t *testing.T) {
	_, repository := discTestService()
	service := NewService(failingDeleteRepository{repository, "b"}, &romTestStorage{files: map[string][]byte{}}, romTestAudit{}, nil)
	recorded := &recordedEvents{}
	service.WithAudit(recorded)
	bulk := NewBulkService(service, nil)

	result, err := bulk.Delete(context.Background(), romOwner, Selection{ROMIDs: []string{"a", "b", "other", "free"}})
	if err != nil {
		t.Fatal(err)
	}
	// "other" belongs to someone else, so to this user it does not exist.
	want := []SkippedDTO{{ID: "b", Code: SkipFailed}, {ID: "other", Code: SkipNotFound}}
	if result.Done != 2 || !slices.Equal(result.Skipped, want) {
		t.Errorf("result = %+v", result)
	}
	for id, kept := range map[string]bool{"a": false, "b": true, "other": true, "free": false} {
		if _, found := repository.roms[id]; found != kept {
			t.Errorf("%s kept = %v, want %v", id, found, kept)
		}
	}
	if got := recorded.actions(); got != "rom.deleted,rom.deleted" {
		t.Errorf("recorded %s", got)
	}
}

func TestBulkCompressSkipsWhatCannotCompress(t *testing.T) {
	service, repository := discTestService()
	for _, id := range []string{"file-a", "file-a2", "file-b", "file-f"} {
		file := repository.romFiles[id]
		file.Format = romdomain.FormatTracks
		repository.romFiles[id] = file
	}
	waiting := repository.romFiles["file-f"]
	waiting.CompressRequested = true
	repository.romFiles["file-f"] = waiting
	discs := &fakeDiscs{canCompress: true, cannot: map[string]bool{"file-j": true, "file-a2": true}}
	woken := 0
	service.WithDiscs(discs, func() { woken++ })
	recorded := &recordedEvents{}
	service.WithAudit(recorded)

	result, err := NewBulkService(service, nil).Compress(context.Background(), romOwner, Selection{ROMIDs: []string{"a", "b", "japan", "free"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []SkippedDTO{{ID: "japan", Code: SkipNotCompressible}, {ID: "free", Code: SkipAlreadyRequested}}
	if result.Done != 2 || !slices.Equal(result.Skipped, want) {
		t.Errorf("result = %+v", result)
	}
	// Of "a", only the disc that can compress is asked for.
	if !slices.Equal(discs.requested, []string{"file-a", "file-b"}) || woken != 1 {
		t.Errorf("requested %v, woken %d times", discs.requested, woken)
	}
	if got := recorded.actions(); got != "rom.compress_requested,rom.compress_requested" {
		t.Errorf("recorded %s", got)
	}
}

type fakeLibraries struct {
	owner string
	items map[string]bool
}

func (libraries *fakeLibraries) Accessible(_ context.Context, requester identity.Requester, libraryID string) error {
	if libraryID != "games" || !requester.CanAccess(libraries.owner) {
		return fault.NotFound()
	}
	return nil
}

func (libraries *fakeLibraries) AddItem(_ context.Context, requester identity.Requester, _, romID string) error {
	if romID == "missing" {
		return fault.NotFound()
	}
	libraries.items[romID] = true
	return nil
}

func (libraries *fakeLibraries) RemoveItem(_ context.Context, _ identity.Requester, _, romID string) error {
	if !libraries.items[romID] {
		return fault.NotFound()
	}
	delete(libraries.items, romID)
	return nil
}

func TestBulkLibraryActions(t *testing.T) {
	libraries := &fakeLibraries{owner: "owner", items: map[string]bool{"a": true}}
	bulk := NewBulkService(nil, nil).WithLibraries(libraries)
	ctx := context.Background()
	added, err := bulk.AddToLibrary(ctx, romOwner, "games", Selection{ROMIDs: []string{"a", "b", "missing"}})
	if err != nil || added.Done != 2 || !slices.Equal(added.Skipped, []SkippedDTO{{ID: "missing", Code: SkipNotFound}}) {
		t.Errorf("added %+v, %v", added, err)
	}
	removed, err := bulk.RemoveFromLibrary(ctx, romOwner, "games", Selection{ROMIDs: []string{"a", "c"}})
	if err != nil || removed.Done != 1 || !slices.Equal(removed.Skipped, []SkippedDTO{{ID: "c", Code: SkipNotInLibrary}}) {
		t.Errorf("removed %+v, %v", removed, err)
	}
	// Someone else's library is refused as a whole, before any ROM is looked at.
	stranger := identity.Requester{UserID: "stranger", Role: identity.RoleUser}
	if _, err := bulk.AddToLibrary(ctx, stranger, "games", Selection{ROMIDs: []string{"b"}}); !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("stranger's add: %v", err)
	}
}

func TestBulkActionStopsWhenTheRequestEnds(t *testing.T) {
	service, repository := discTestService()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := NewBulkService(service, nil).Delete(ctx, romOwner, Selection{ROMIDs: []string{"a", "b"}})
	if !errors.Is(err, context.Canceled) || result.Done != 0 || len(repository.roms) != 6 {
		t.Errorf("result %+v, %v, %d ROMs left", result, err, len(repository.roms))
	}
}

type fakeRescrapes struct{ queued []string }

func (rescrapes *fakeRescrapes) EnqueueRescrape(_ context.Context, romID, romFileID string) (bool, error) {
	if slices.Contains(rescrapes.queued, romID+"/"+romFileID) {
		return false, nil
	}
	rescrapes.queued = append(rescrapes.queued, romID+"/"+romFileID)
	return true, nil
}

func TestBulkRescrapeQueuesEachROMOnce(t *testing.T) {
	_, repository := discTestService()
	service := NewService(repository, &romTestStorage{files: map[string][]byte{}}, romTestAudit{}, &fakeScraper{})
	recorded := &recordedEvents{}
	service.WithAudit(recorded)
	rescrapes, woken := &fakeRescrapes{queued: []string{"b/file-b"}}, 0
	bulk := NewBulkService(service, nil).WithRescrapes(rescrapes, func() { woken++ })

	result, err := bulk.Rescrape(context.Background(), romOwner, Selection{ROMIDs: []string{"a", "b", "other"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []SkippedDTO{{ID: "b", Code: SkipAlreadyRequested}, {ID: "other", Code: SkipNotFound}}
	if result.Done != 1 || !slices.Equal(result.Skipped, want) || !slices.Equal(rescrapes.queued, []string{"b/file-b", "a/file-a"}) || woken != 1 {
		t.Errorf("result %+v, queued %v, woken %d", result, rescrapes.queued, woken)
	}
	if got := recorded.actions(); got != "rom.rescrape_requested" {
		t.Errorf("recorded %s", got)
	}
	// Nothing queued, nothing to wake.
	if _, err := bulk.Rescrape(context.Background(), romOwner, Selection{ROMIDs: []string{"b"}}); err != nil || woken != 1 {
		t.Errorf("second request: %v, woken %d", err, woken)
	}
	withoutScraper := NewBulkService(NewService(repository, nil, romTestAudit{}, nil), nil).WithRescrapes(rescrapes, nil)
	if _, err := withoutScraper.Rescrape(context.Background(), romOwner, Selection{ROMIDs: []string{"a"}}); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("without a scraper: %v", err)
	}
}
