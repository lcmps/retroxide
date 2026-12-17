package factory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lcmps/retroxide/application/fault"
	appstorage "github.com/lcmps/retroxide/application/storage"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

// devicePool is the real pool, except that which folders share a disk is decided by the test:
// every temporary folder is on one disk, which would refuse them all.
type devicePool struct {
	*storage.Pool
	same func(first, second string) bool
}

func (pool devicePool) SameDevice(first, second string) bool { return pool.same(first, second) }

type capturedEvents struct {
	mu     sync.Mutex
	events []auditdomain.Event
}

func (captured *capturedEvents) Record(_ context.Context, event auditdomain.Event) {
	captured.mu.Lock()
	defer captured.mu.Unlock()
	captured.events = append(captured.events, event)
}

func (captured *capturedEvents) actions() []string {
	captured.mu.Lock()
	defer captured.mu.Unlock()
	var actions []string
	for _, event := range captured.events {
		actions = append(actions, event.Action)
	}
	return actions
}

type storageAdminFixture struct {
	admin    *appstorage.Admin
	usage    *appstorage.Usage
	pool     *storage.Pool
	drainer  *storage.Drainer
	events   *capturedEvents
	device   *devicePool
	base     string
	mainRoot string
	dbDir    string
}

func newStorageAdminFixture(t *testing.T) storageAdminFixture {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	dbDir, mainRoot := filepath.Join(base, "data"), filepath.Join(base, "storage")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	database, err := persistence.OpenDatabase(ctx, "sqlite", filepath.Join(dbDir, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)
	pool := storage.NewPool(mainRoot, repositories, nil)
	if err := pool.Load(ctx); err != nil {
		t.Fatal(err)
	}
	drainer := storage.NewDrainer(pool, nil)
	device := &devicePool{Pool: pool, same: func(string, string) bool { return false }}
	events := &capturedEvents{}
	usage := appstorage.NewUsage(pool, repositories, drainer, nil)
	admin := appstorage.NewAdmin(repositories, device, usage, drainer).Protecting(dbDir).WithAudit(events)
	return storageAdminFixture{admin: admin, usage: usage, pool: pool, drainer: drainer, events: events, device: device, base: base, mainRoot: mainRoot, dbDir: dbDir}
}

var storageAdmin = identity.Requester{UserID: "usr-admin", Role: identity.RoleAdmin}

func (fixture storageAdminFixture) folder(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(fixture.base, name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAddVolumeValidation(t *testing.T) {
	fixture := newStorageAdminFixture(t)
	ctx := context.Background()
	empty := fixture.folder(t, "disk")
	busy := fixture.folder(t, "home")
	if err := os.WriteFile(filepath.Join(busy, "notes.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	foreign := fixture.folder(t, "foreign")
	if err := storage.WriteMarker(foreign, "vol_elsewhere"); err != nil {
		t.Fatal(err)
	}
	fresh := fixture.folder(t, "fresh")
	if err := os.Mkdir(filepath.Join(fresh, "lost+found"), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		input appstorage.VolumeInput
		want  string
	}{
		{"no path", appstorage.VolumeInput{Name: new("Disk")}, "name and path are required"},
		{"blank name", appstorage.VolumeInput{Name: new("  "), Path: new(empty)}, "name must be"},
		{"relative", appstorage.VolumeInput{Name: new("Disk"), Path: new("mnt/disk")}, "absolute"},
		{"filesystem root", appstorage.VolumeInput{Name: new("Disk"), Path: new(string(filepath.Separator))}, "root of the filesystem"},
		{"inside the main storage", appstorage.VolumeInput{Name: new("Disk"), Path: new(filepath.Join(fixture.mainRoot, "more"))}, `the storage "Main"`},
		{"containing the main storage", appstorage.VolumeInput{Name: new("Disk"), Path: new(fixture.base)}, `the storage "Main"`},
		{"the database folder", appstorage.VolumeInput{Name: new("Disk"), Path: new(fixture.dbDir)}, "database"},
		{"missing", appstorage.VolumeInput{Name: new("Disk"), Path: new(filepath.Join(fixture.base, "unmounted"))}, "mount the disk or share first"},
		{"not empty", appstorage.VolumeInput{Name: new("Disk"), Path: new(busy)}, "must be empty"},
		{"another server's", appstorage.VolumeInput{Name: new("Disk"), Path: new(foreign)}, "another Retroxide server"},
		{"negative reserve", appstorage.VolumeInput{Name: new("Disk"), Path: new(empty), Reserve: new(int64(-1))}, "reserve_bytes"},
		{"huge reserve", appstorage.VolumeInput{Name: new("Disk"), Path: new(empty), Reserve: new(storagedomain.MaxReserve + 1)}, "reserve_bytes"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := fixture.admin.AddVolume(ctx, storageAdmin, test.input)
			if !fault.IsCode(err, fault.CodeValidation) || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("AddVolume() error = %v, want a validation error about %q", err, test.want)
			}
		})
	}
	t.Run("same disk", func(t *testing.T) {
		fixture.device.same = func(string, string) bool { return true }
		defer func() { fixture.device.same = func(string, string) bool { return false } }()
		if _, err := fixture.admin.AddVolume(ctx, storageAdmin, appstorage.VolumeInput{Name: new("Disk"), Path: new(empty)}); !fault.IsCode(err, fault.CodeValidation) || !strings.Contains(err.Error(), "same disk") {
			t.Fatalf("AddVolume() error = %v", err)
		}
	})
	t.Run("members cannot", func(t *testing.T) {
		member := identity.Requester{UserID: "usr-1", Role: identity.RoleUser}
		if _, err := fixture.admin.AddVolume(ctx, member, appstorage.VolumeInput{Name: new("Disk"), Path: new(empty)}); !fault.IsCode(err, fault.CodeForbidden) {
			t.Fatalf("AddVolume() by a member error = %v", err)
		}
		if _, err := fixture.admin.Snapshot(ctx, member); !fault.IsCode(err, fault.CodeForbidden) {
			t.Fatalf("Snapshot() by a member error = %v", err)
		}
	})
	if _, err := os.Stat(filepath.Join(empty, storage.MarkerName)); !os.IsNotExist(err) {
		t.Fatal("a refused folder was marked")
	}
	if len(fixture.events.actions()) != 0 {
		t.Fatalf("refused additions were recorded: %v", fixture.events.actions())
	}

	// A freshly formatted disk counts as empty.
	snapshot, err := fixture.admin.AddVolume(ctx, storageAdmin, appstorage.VolumeInput{Name: new("  New disk "), Path: new(fresh + string(filepath.Separator))})
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Volumes) != 2 || snapshot.Volumes[1].Name != "New disk" || snapshot.Volumes[1].Path != fresh ||
		snapshot.Volumes[1].Reserve != storagedomain.DefaultReserve || !snapshot.Volumes[1].Online || snapshot.Volumes[1].Position != 1 {
		t.Fatalf("volumes = %+v", snapshot.Volumes)
	}
	if marker, err := storage.ReadMarker(fresh); err != nil || marker != snapshot.Volumes[1].ID {
		t.Fatalf("marker = %q, %v", marker, err)
	}
	if _, err := fixture.admin.AddVolume(ctx, storageAdmin, appstorage.VolumeInput{Name: new("Again"), Path: new(fresh)}); !fault.IsCode(err, fault.CodeValidation) {
		t.Fatalf("adding a volume twice: error = %v", err)
	}
	if actions := fixture.events.actions(); len(actions) != 1 || actions[0] != auditdomain.ActionStorageVolumeAdded {
		t.Fatalf("recorded %v", actions)
	}
}

func TestVolumeLifecycle(t *testing.T) {
	fixture := newStorageAdminFixture(t)
	ctx := context.Background()
	diskPath := fixture.folder(t, "disk")
	snapshot, err := fixture.admin.AddVolume(ctx, storageAdmin, appstorage.VolumeInput{Name: new("Disk"), Path: new(diskPath), Reserve: new(int64(0))})
	if err != nil {
		t.Fatal(err)
	}
	diskID := snapshot.Volumes[1].ID

	// Put the disk first: new files go there.
	if snapshot, err = fixture.admin.UpdateVolume(ctx, storageAdmin, diskID, appstorage.VolumeInput{Position: new(0), Name: new("Big disk")}); err != nil {
		t.Fatal(err)
	}
	if snapshot.Volumes[0].ID != diskID || snapshot.Volumes[0].Name != "Big disk" || snapshot.Volumes[1].ID != storagedomain.MainVolumeID {
		t.Fatalf("order = %+v", snapshot.Volumes)
	}
	content := []byte("rom on the disk")
	sum := sha256.Sum256(content)
	key, err := fixture.pool.Write(ctx, hex.EncodeToString(sum[:]), content)
	if err != nil {
		t.Fatal(err)
	}
	if volume, _ := fixture.pool.Locate(ctx, key); volume != diskID {
		t.Fatalf("written to %s, want the disk first in order", volume)
	}
	if err := fixture.usage.MeasureAll(ctx); err != nil {
		t.Fatal(err)
	}
	if snapshot, err = fixture.admin.Snapshot(ctx, storageAdmin); err != nil || snapshot.Volumes[0].Files != 1 || snapshot.Volumes[0].Other < 0 {
		t.Fatalf("snapshot = %+v, %v", snapshot.Volumes, err)
	}

	if _, err := fixture.admin.UpdateVolume(ctx, storageAdmin, diskID, appstorage.VolumeInput{Path: new("/elsewhere")}); !fault.IsCode(err, fault.CodeValidation) {
		t.Fatalf("changing the path: error = %v", err)
	}
	if _, err := fixture.admin.UpdateVolume(ctx, storageAdmin, "vol_nope", appstorage.VolumeInput{Name: new("x")}); !fault.IsCode(err, fault.CodeNotFound) {
		t.Fatalf("unknown volume: error = %v", err)
	}
	if _, err := fixture.admin.RemoveVolume(ctx, storageAdmin, diskID); !fault.IsCode(err, fault.CodeConflict) {
		t.Fatalf("removing a volume with files: error = %v", err)
	}
	if _, err := fixture.admin.RemoveVolume(ctx, storageAdmin, storagedomain.MainVolumeID); !fault.IsCode(err, fault.CodeConflict) {
		t.Fatalf("removing the main volume: error = %v", err)
	}

	// Drain the disk onto the main volume.
	if snapshot, err = fixture.admin.DrainVolume(ctx, storageAdmin, diskID); err != nil || snapshot.Volumes[0].State != "draining" {
		t.Fatalf("DrainVolume() = %+v, %v", snapshot.Volumes, err)
	}
	if _, err := fixture.admin.DrainVolume(ctx, storageAdmin, storagedomain.MainVolumeID); !fault.IsCode(err, fault.CodeConflict) {
		t.Fatalf("draining the last volume taking files: error = %v", err)
	}
	fixture.drainer.Round(ctx)
	if volume, _ := fixture.pool.Locate(ctx, key); volume != storagedomain.MainVolumeID {
		progress, _ := fixture.drainer.Progress(diskID)
		t.Fatalf("after draining, the file is on %s (progress %+v)", volume, progress)
	}
	if content, err := fixture.pool.Read(ctx, key); err != nil || string(content) != "rom on the disk" {
		t.Fatalf("Read() = %q, %v", content, err)
	}
	if snapshot, err = fixture.admin.Snapshot(ctx, storageAdmin); err != nil || snapshot.Volumes[0].Drain == nil || !snapshot.Volumes[0].Drain.Done {
		t.Fatalf("drain = %+v, %v", snapshot.Volumes[0].Drain, err)
	}

	// Remove it; its folder keeps its marker and can come back as the same volume.
	if snapshot, err = fixture.admin.RemoveVolume(ctx, storageAdmin, diskID); err != nil || len(snapshot.Volumes) != 1 || snapshot.Volumes[0].Position != 0 {
		t.Fatalf("RemoveVolume() = %+v, %v", snapshot.Volumes, err)
	}
	if marker, _ := storage.ReadMarker(diskPath); marker != diskID {
		t.Fatalf("marker after removal = %q", marker)
	}
	snapshot, err = fixture.admin.AddVolume(ctx, storageAdmin, appstorage.VolumeInput{Name: new("Disk again"), Path: new(diskPath)})
	if err != nil || len(snapshot.Volumes) != 2 || snapshot.Volumes[1].ID != diskID || snapshot.Volumes[1].State != "active" {
		t.Fatalf("re-adding = %+v, %v", snapshot.Volumes, err)
	}
	// Drain, then change our mind.
	if _, err := fixture.admin.DrainVolume(ctx, storageAdmin, diskID); err != nil {
		t.Fatal(err)
	}
	if snapshot, err = fixture.admin.UndrainVolume(ctx, storageAdmin, diskID); err != nil || snapshot.Volumes[1].State != "active" {
		t.Fatalf("UndrainVolume() = %+v, %v", snapshot.Volumes, err)
	}

	want := []string{
		auditdomain.ActionStorageVolumeAdded, auditdomain.ActionStorageVolumeUpdated, auditdomain.ActionStorageDrainStarted,
		auditdomain.ActionStorageVolumeRemoved, auditdomain.ActionStorageVolumeAdded, auditdomain.ActionStorageDrainStarted,
		auditdomain.ActionStorageDrainStopped,
	}
	if got := fixture.events.actions(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("recorded %v, want %v", got, want)
	}
	for _, event := range fixture.events.events {
		if event.TargetType != auditdomain.TargetStorage || event.TargetID == "" || event.Details["name"] == nil {
			t.Fatalf("event = %+v", event)
		}
	}
}
