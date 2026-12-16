package persistence

import (
	"context"
	"fmt"
	"testing"
	"time"

	romdomain "github.com/lcmps/retroxide/domain/rom"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

func TestStorageVolumes(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exerciseStorageVolumes(t, ctx, repositories, "sv")
}

// storageTestKey returns a distinct storage key per n.
func storageTestKey(n int) string {
	address := fmt.Sprintf("ab%062d", n)
	return address[:2] + "/" + address
}

func exerciseStorageVolumes(t *testing.T, ctx context.Context, repositories *Repositories, prefix string) {
	t.Helper()
	volumes, err := repositories.ListVolumes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var main *storagedomain.Volume
	for index := range volumes {
		if volumes[index].ID == storagedomain.MainVolumeID {
			main = &volumes[index]
		}
	}
	if main == nil || main.State != storagedomain.StateActive || main.Path != "" || main.Name != "Main" {
		t.Fatalf("the migration should create the main volume; volumes = %+v", volumes)
	}

	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	disk := storagedomain.Volume{ID: prefix + "-disk", Name: "Disk", Path: "/mnt/disk", Position: 1, State: storagedomain.StateActive, Reserve: 5 << 30, CreatedAt: at, UpdatedAt: at}
	share := storagedomain.Volume{ID: prefix + "-share", Name: "NAS", Path: "/mnt/nas", Position: 2, State: storagedomain.StateDraining, Reserve: 0, CreatedAt: at, UpdatedAt: at}
	if err := repositories.SaveVolumes(ctx, share, disk); err != nil {
		t.Fatal(err)
	}
	volumes, err = repositories.ListVolumes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	positions := map[string]int{}
	for index, volume := range volumes {
		positions[volume.ID] = index
	}
	if positions[disk.ID] > positions[share.ID] {
		t.Fatalf("volumes should list in position order: %+v", volumes)
	}
	got := volumes[positions[share.ID]]
	if got.Name != "NAS" || got.Path != "/mnt/nas" || got.State != storagedomain.StateDraining || !got.CreatedAt.Equal(at) {
		t.Fatalf("share = %+v", got)
	}

	// Placement rows: none for the main volume.
	first, second, third := storageTestKey(1), storageTestKey(2), storageTestKey(3)
	for _, key := range []string{first, second, third} {
		_ = repositories.DeleteObject(ctx, key)
	}
	if err := repositories.PlaceObject(ctx, first, disk.ID, 100); err != nil {
		t.Fatal(err)
	}
	if err := repositories.PlaceObject(ctx, second, disk.ID, 50); err != nil {
		t.Fatal(err)
	}
	if err := repositories.PlaceObject(ctx, third, storagedomain.MainVolumeID, 10); err != nil {
		t.Fatal(err)
	}
	if found, err := repositories.FindObjectVolume(ctx, third); err != nil || found != nil {
		t.Fatalf("a main-volume file should have no row: %+v, %v", found, err)
	}
	if found, err := repositories.FindObjectVolume(ctx, first); err != nil || found == nil || found.VolumeID != disk.ID || found.PendingDelete {
		t.Fatalf("FindObjectVolume(first) = %+v, %v", found, err)
	}
	if files, bytes, err := repositories.CountObjectsOnVolume(ctx, disk.ID); err != nil || files != 2 || bytes != 150 {
		t.Fatalf("CountObjectsOnVolume = %d, %d, %v; want 2, 150", files, bytes, err)
	}
	objects, err := repositories.ObjectsOnVolume(ctx, disk.ID, "", 1)
	if err != nil || len(objects) != 1 || objects[0].Key != first || objects[0].Size != 100 {
		t.Fatalf("ObjectsOnVolume page 1 = %+v, %v", objects, err)
	}
	if objects, err = repositories.ObjectsOnVolume(ctx, disk.ID, first, 10); err != nil || len(objects) != 1 || objects[0].Key != second {
		t.Fatalf("ObjectsOnVolume page 2 = %+v, %v", objects, err)
	}

	// Moving to another volume rewrites the row; moving to main removes it.
	if err := repositories.PlaceObject(ctx, first, share.ID, 100); err != nil {
		t.Fatal(err)
	}
	if found, _ := repositories.FindObjectVolume(ctx, first); found == nil || found.VolumeID != share.ID {
		t.Fatalf("after moving, first is on %+v", found)
	}
	if err := repositories.PlaceObject(ctx, first, storagedomain.MainVolumeID, 100); err != nil {
		t.Fatal(err)
	}
	if found, _ := repositories.FindObjectVolume(ctx, first); found != nil {
		t.Fatalf("after moving to main, first still has a row: %+v", found)
	}

	// Deletions queued for an offline volume.
	if err := repositories.MarkPendingDelete(ctx, second, disk.ID); err != nil {
		t.Fatal(err)
	}
	if found, _ := repositories.FindObjectVolume(ctx, second); found == nil || !found.PendingDelete {
		t.Fatalf("second should wait to be deleted: %+v", found)
	}
	if pending, err := repositories.PendingDeletes(ctx, disk.ID, 10); err != nil || len(pending) != 1 || pending[0] != second {
		t.Fatalf("PendingDeletes = %v, %v", pending, err)
	}
	if objects, _ := repositories.ObjectsOnVolume(ctx, disk.ID, "", 10); len(objects) != 0 {
		t.Fatalf("a file waiting to be deleted must not be moved: %+v", objects)
	}
	if err := repositories.DeleteObject(ctx, second); err != nil {
		t.Fatal(err)
	}
	if files, _, _ := repositories.CountObjectsOnVolume(ctx, disk.ID); files != 0 {
		t.Fatalf("files left on disk = %d", files)
	}

	// Samples.
	for _, sample := range []storagedomain.Sample{
		{Day: "2026-09-01", VolumeID: disk.ID, Total: 1000, Free: 900},
		{Day: "2026-12-15", VolumeID: disk.ID, Total: 1000, Free: 500, ROM: 300, Image: 20, Other: 180},
		{Day: "2026-12-15", VolumeID: disk.ID, Total: 1000, Free: 400, ROM: 400, Image: 20, Other: 180},
	} {
		if err := repositories.SaveSample(ctx, sample); err != nil {
			t.Fatal(err)
		}
	}
	samples, err := repositories.Samples(ctx, "2026-10-01")
	if err != nil {
		t.Fatal(err)
	}
	var mine []storagedomain.Sample
	for _, sample := range samples {
		if sample.VolumeID == disk.ID {
			mine = append(mine, sample)
		}
	}
	if len(mine) != 1 || mine[0].Free != 400 || mine[0].ROM != 400 || mine[0].Other != 180 {
		t.Fatalf("samples since October = %+v; the day's latest sample should win", mine)
	}
	if pruned, err := repositories.PruneSamples(ctx, "2026-10-01"); err != nil || pruned < 1 {
		t.Fatalf("PruneSamples = %d, %v", pruned, err)
	}
	if samples, _ := repositories.Samples(ctx, "2000-01-01"); len(samples) == 0 || samples[0].Day < "2026-10-01" {
		t.Fatalf("old samples were not pruned: %+v", samples)
	}
}

func TestClassifyStorageKeysAndPlatformUsage(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	file := validROMFile("rf-classify", "a game")
	file.StoragePath = storageTestKey(10)
	if _, err := repositories.UpsertROMFile(ctx, file); err != nil {
		t.Fatal(err)
	}
	other := validROMFile("rf-classify-2", "another game, longer")
	other.StoragePath = storageTestKey(11)
	if _, err := repositories.UpsertROMFile(ctx, other); err != nil {
		t.Fatal(err)
	}
	cover := storageTestKey(12)
	for _, rom := range []romdomain.ROM{
		{ID: "rom-a", ROMFileID: file.ID, UploaderID: "user-1", Identity: romdomain.ROMIdentity{CoverArtPath: &cover, Title: "A", Platform: "snes", IdentifiedBy: "test"}},
		{ID: "rom-b", ROMFileID: file.ID, UploaderID: "user-2", Identity: romdomain.ROMIdentity{Title: "A", Platform: "snes", IdentifiedBy: "test"}},
		{ID: "rom-c", ROMFileID: other.ID, UploaderID: "user-1", Identity: romdomain.ROMIdentity{Title: "C", Platform: "gb", IdentifiedBy: "test"}},
	} {
		if err := repositories.SaveROM(ctx, rom); err != nil {
			t.Fatal(err)
		}
	}
	// A disc kept as separate tracks counts its manifest and its stored tracks.
	disc := validROMFile("rf-classify-disc", "cue")
	disc.StoragePath = storageTestKey(14)
	if _, err := repositories.UpsertROMFile(ctx, disc); err != nil {
		t.Fatal(err)
	}
	track := storageTestKey(15)
	if err := repositories.SaveDisc(ctx, disc.ID, romdomain.FormatTracks, nil, []romdomain.DiscTrack{
		{Number: 1, Mode: "MODE2/2352", SectorBytes: 2352, Size: 1000, Hash: disc.Hash, Filename: "Track 1.bin", StoragePath: &track},
	}); err != nil {
		t.Fatal(err)
	}
	if err := repositories.SaveROM(ctx, romdomain.ROM{ID: "rom-d", ROMFileID: disc.ID, UploaderID: "user-1", Identity: romdomain.ROMIdentity{Title: "D", Platform: "psx", IdentifiedBy: "test"}}); err != nil {
		t.Fatal(err)
	}
	stray := storageTestKey(13)
	kinds, err := repositories.ClassifyStorageKeys(ctx, []string{file.StoragePath, cover, stray, track})
	if err != nil {
		t.Fatal(err)
	}
	if kinds[file.StoragePath] != storagedomain.KindROM || kinds[cover] != storagedomain.KindImage || kinds[stray] != storagedomain.KindOther ||
		kinds[track] != storagedomain.KindROM {
		t.Fatalf("kinds = %v", kinds)
	}
	usage, err := repositories.StorageByPlatform(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(usage) != 3 || usage[0].Platform != "psx" || usage[0].Bytes != int64(disc.Size)+1000 ||
		usage[1].Platform != "gb" || usage[1].Bytes != int64(other.Size) || usage[1].Files != 1 ||
		usage[2].Platform != "snes" || usage[2].Bytes != int64(file.Size) || usage[2].Files != 1 {
		t.Fatalf("usage = %+v; a file two ROMs share counts once", usage)
	}
}
