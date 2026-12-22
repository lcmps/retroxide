package dat

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// discFiles serves discs whose serial is their ID; the rest of the repository is not used.
type discFiles struct{ Repository }

func (discFiles) VerifiableFile(_ context.Context, id string) (*VerifiableFile, error) {
	return &VerifiableFile{ID: id, Platform: "psx", Format: string(romdomain.FormatCHD), StoragePath: "roms/" + id, Tracks: []Track{{Number: 1}}}, nil
}

// slowSerials reads a disc's serial slowly and counts how many reads run at once.
type slowSerials struct {
	mu            sync.Mutex
	running, most int
}

func (serials *slowSerials) DiscSerial(context.Context, string) (romdomain.DiscSerial, error) {
	serials.mu.Lock()
	serials.running++
	serials.most = max(serials.most, serials.running)
	serials.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	serials.mu.Lock()
	serials.running--
	serials.mu.Unlock()
	return romdomain.DiscSerial{}, nil
}

func TestReadAheadReadsSeveralFilesAtOnceAndDeliversThemInOrder(t *testing.T) {
	serials := &slowSerials{}
	verifier := NewVerifier(discFiles{}, nil, nil).WithSerials(serials)
	ids := make([]string, 12)
	for index := range ids {
		ids[index] = "rf" + strconv.Itoa(index)
	}
	readings, stop := verifier.readAheadOf(context.Background(), ids)
	defer stop()
	for index, id := range ids {
		ahead := <-readings[index]
		if ahead == nil || !ahead.serialRead || ahead.storagePath != "roms/"+id {
			t.Fatalf("reading %d = %+v, want the serial of %s", index, ahead, id)
		}
	}
	if serials.most != verifyReaders {
		t.Fatalf("at most %d files were read at once, want %d", serials.most, verifyReaders)
	}
}

func TestReadAheadStopsWhenTheCheckEnds(t *testing.T) {
	verifier := NewVerifier(discFiles{}, nil, nil).WithSerials(&slowSerials{})
	ctx, cancel := context.WithCancel(context.Background())
	readings, stop := verifier.readAheadOf(ctx, []string{"a", "b", "c", "d", "e", "f", "g", "h"})
	<-readings[0]
	cancel()
	done := make(chan struct{})
	go func() { stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not return after the check ended")
	}
	for index := range readings {
		select {
		case <-readings[index]:
		default:
			if index > 0 {
				t.Fatalf("reading %d never arrived, so a check waiting for it would hang", index)
			}
		}
	}
}

// A check before a file's own may move its game to another platform, or compress the file; what
// was read before then must not be used.
func TestReadAheadIsUsedOnlyForTheFileAsItWasRead(t *testing.T) {
	file := &VerifiableFile{Platform: "nes", Format: string(romdomain.FormatFile), StoragePath: "roms/a"}
	ahead := &readAhead{platform: "nes", format: string(romdomain.FormatFile), storagePath: "roms/a"}
	if !ahead.fits(file) {
		t.Fatal("a reading of the file as it is was not used")
	}
	moved := *file
	moved.Platform = "fds"
	compressed := *file
	compressed.Format, compressed.StoragePath = string(romdomain.FormatCHD), "roms/a.chd"
	for name, changed := range map[string]*VerifiableFile{"moved": &moved, "compressed": &compressed} {
		if ahead.fits(changed) {
			t.Errorf("%s: a stale reading was used", name)
		}
	}
	if (*readAhead)(nil).fits(file) {
		t.Error("a missing reading was used")
	}
}
