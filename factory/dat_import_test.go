package factory

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	"github.com/lcmps/retroxide/domain/identity"
	infradat "github.com/lcmps/retroxide/infrastructure/dat"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/scraper"
)

var datAdmin = identity.Requester{UserID: "usr_admin", Role: identity.RoleAdmin}

func clrmameproDAT(system, game string, content []byte) string {
	sha, crc := sum(content)
	return fmt.Sprintf("clrmamepro (\n\tname \"%s\"\n\tversion \"1\"\n)\n\ngame (\n\tname \"%s\"\n\trom ( name \"%s.nes\" size %d crc %s sha1 %s )\n)\n",
		system, game, game, len(content), crc, sha)
}

type datFixture struct {
	repositories *persistence.Repositories
	verifier     *appdat.Verifier
	importer     *appdat.Importer
	admin        *appdat.Admin
	events       *recordedEvents
	requests     *atomic.Int32
	cartridge    string
}

// newDATFixture serves libretro's NES DAT from a test server, and stores one NES ROM it lists.
func newDATFixture(t *testing.T, download bool) datFixture {
	t.Helper()
	_, repositories, files := compressionFixture(t, nil)
	content := bytes.Repeat([]byte("a cartridge"), 100)
	requests := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/no-intro/Nintendo - Nintendo Entertainment System.dat" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(clrmameproDAT("Nintendo - Nintendo Entertainment System", "Libretro Game (USA)", content)))
	}))
	t.Cleanup(server.Close)
	directory := t.TempDir()
	client := scraper.NewClient(server.Client(), scraper.Endpoints{LibretroDatabase: server.URL}).CacheDatabasesIn(filepath.Join(directory, "libretro"), time.Hour)
	datFiles := infradat.NewFiles(filepath.Join(directory, "dat-uploads"))
	events := &recordedEvents{}
	verifier := appdat.NewVerifier(repositories, files, nil).WithAudit(events)
	var remote appdat.Remote
	if download {
		remote = infradat.NewLibretro(client)
	}
	importer := appdat.NewImporter(repositories, datFiles, remote, verifier, nil).WithAudit(events)
	verifier.OnMissingDAT(importer.Missing)
	file := storeFile(t, repositories, files, content)
	addROM(t, repositories, file, "nes", "")
	return datFixture{
		repositories: repositories, verifier: verifier, importer: importer, events: events, requests: requests, cartridge: file.ID,
		admin: appdat.NewAdmin(repositories, datFiles, importer).WithAudit(events),
	}
}

func (fixture datFixture) status(t *testing.T) (datdomain.Status, string) {
	t.Helper()
	file, err := fixture.repositories.VerifiableFile(context.Background(), fixture.cartridge)
	if err != nil {
		t.Fatal(err)
	}
	return file.Status, file.Game
}

func (fixture datFixture) active(t *testing.T) *appdat.File {
	t.Helper()
	active, err := fixture.repositories.ActiveDAT(context.Background(), "nes")
	if err != nil {
		t.Fatal(err)
	}
	return active
}

func TestDATSources(t *testing.T) {
	ctx := context.Background()
	fixture := newDATFixture(t, true)

	// The first file of a platform without a DAT asks for libretro's, once.
	if err := fixture.verifier.Verify(ctx, fixture.cartridge); err != nil {
		t.Fatal(err)
	}
	if status, _ := fixture.status(t); status != datdomain.StatusNoDAT {
		t.Fatalf("before the import = %s", status)
	}
	fixture.importer.RunOnce(ctx)
	if status, game := fixture.status(t); status != datdomain.StatusVerified || game != "Libretro Game (USA)" {
		t.Fatalf("after the import = %s %q", status, game)
	}
	libretro := fixture.active(t)
	if libretro == nil || libretro.Source != datdomain.SourceLibretro || libretro.Name != "Nintendo - Nintendo Entertainment System" || libretro.Games != 1 {
		t.Fatalf("active = %+v", libretro)
	}
	if fixture.requests.Load() != 1 || fixture.events.count(auditdomain.ActionDATImported) != 1 {
		t.Fatalf("requests %d, imports %d", fixture.requests.Load(), fixture.events.count(auditdomain.ActionDATImported))
	}
	// A weekly refresh uses the fresh copy; a forced one asks libretro, and an unchanged DAT is
	// not imported again.
	if err := fixture.importer.RefreshAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	fixture.importer.RunOnce(ctx)
	if err := fixture.admin.Refresh(ctx, datAdmin); err != nil {
		t.Fatal(err)
	}
	fixture.importer.RunOnce(ctx)
	if fixture.requests.Load() != 2 || fixture.events.count(auditdomain.ActionDATImported) != 1 || fixture.active(t).ID != libretro.ID {
		t.Fatalf("after refreshing: requests %d, imports %d", fixture.requests.Load(), fixture.events.count(auditdomain.ActionDATImported))
	}

	// An upload replaces libretro's DAT, its platform told from its name.
	content := bytes.Repeat([]byte("a cartridge"), 100)
	uploaded, err := fixture.admin.Upload(ctx, datAdmin, strings.NewReader(clrmameproDAT("Nintendo - Nintendo Entertainment System (Headered) (Parent-Clone)", "Uploaded Game (USA)", content)), "")
	if err != nil || uploaded.Platform != "nes" || uploaded.State != "pending" {
		t.Fatalf("upload = %+v, %v", uploaded, err)
	}
	fixture.importer.RunOnce(ctx)
	if status, game := fixture.status(t); status != datdomain.StatusVerified || game != "Uploaded Game (USA)" {
		t.Fatalf("after the upload = %s %q", status, game)
	}
	if active := fixture.active(t); active.Source != datdomain.SourceUpload || active.Kind != datdomain.KindOther || active.CreatedBy != "usr_admin" {
		t.Fatalf("active = %+v", active)
	}
	// Refreshing leaves a platform with an upload alone.
	_ = fixture.admin.Refresh(ctx, datAdmin)
	fixture.importer.RunOnce(ctx)
	if fixture.requests.Load() != 2 {
		t.Fatalf("refreshing asked libretro for an uploaded platform: %d", fixture.requests.Load())
	}
	if err := fixture.admin.Delete(ctx, datAdmin, libretro.ID); !fault.IsCode(err, fault.CodeNotFound) {
		t.Fatalf("deleting a replaced DAT = %v", err)
	}

	// Deleting the upload brings libretro's back.
	if err := fixture.admin.Delete(ctx, datAdmin, uploaded.ID); err != nil {
		t.Fatal(err)
	}
	fixture.importer.RunOnce(ctx)
	back := fixture.active(t)
	if back == nil || back.Source != datdomain.SourceLibretro {
		t.Fatalf("after deleting the upload = %+v", back)
	}
	if status, game := fixture.status(t); status != datdomain.StatusVerified || game != "Libretro Game (USA)" {
		t.Fatalf("after deleting the upload = %s %q", status, game)
	}
	if err := fixture.admin.Delete(ctx, datAdmin, back.ID); !fault.IsCode(err, fault.CodeConflict) {
		t.Fatalf("deleting libretro's DAT = %v", err)
	}
	if fixture.events.count(auditdomain.ActionDATDeleted) != 1 {
		t.Fatalf("deletes recorded = %d", fixture.events.count(auditdomain.ActionDATDeleted))
	}
	var left int64
	fixture.repositories.DB.Model(&persistence.DATGameModel{}).Count(&left)
	if left != 1 {
		t.Fatalf("games left after the replaced DATs are deleted = %d", left)
	}

	listing, err := fixture.admin.List(ctx, datAdmin)
	if err != nil || len(listing.Items) != 1 || !listing.Download || len(listing.Missing) != 0 {
		t.Fatalf("listing = %+v, %v", listing, err)
	}
	if _, err := fixture.admin.List(ctx, identity.Requester{UserID: "usr_member", Role: identity.RoleUser}); !fault.IsCode(err, fault.CodeForbidden) {
		t.Fatalf("listing as a member = %v", err)
	}
}

func TestDATDownloadOff(t *testing.T) {
	ctx := context.Background()
	fixture := newDATFixture(t, false)
	if err := fixture.verifier.Verify(ctx, fixture.cartridge); err != nil {
		t.Fatal(err)
	}
	_ = fixture.importer.RefreshAll(ctx, true)
	fixture.importer.RunOnce(ctx)
	if fixture.requests.Load() != 0 {
		t.Fatalf("requests = %d, want none", fixture.requests.Load())
	}
	if status, _ := fixture.status(t); status != datdomain.StatusNoDAT {
		t.Fatalf("status = %s", status)
	}
	listing, err := fixture.admin.List(ctx, datAdmin)
	if err != nil || listing.Download || len(listing.Missing) != 1 || listing.Missing[0].Platform != "nes" || listing.Missing[0].Libretro {
		t.Fatalf("listing = %+v, %v", listing, err)
	}
}

func zipped(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func TestUploadLimits(t *testing.T) {
	ctx := context.Background()
	fixture := newDATFixture(t, true)
	_ = fixture.verifier.Verify(ctx, fixture.cartridge)
	fixture.importer.RunOnce(ctx)
	before := fixture.active(t)
	if before == nil {
		t.Fatal("no libretro DAT")
	}
	content := []byte(clrmameproDAT("Nintendo - Nintendo Entertainment System", "Uploaded Game (USA)", []byte("x")))

	maxUpload, maxUnpacked := infradat.MaxUpload, infradat.MaxUnpacked
	t.Cleanup(func() { infradat.MaxUpload, infradat.MaxUnpacked = maxUpload, maxUnpacked })
	infradat.MaxUpload, infradat.MaxUnpacked = 64<<10, 256<<10

	upload := func(body []byte, platform string) (appdat.FileDTO, error) {
		return fixture.admin.Upload(ctx, datAdmin, bytes.NewReader(body), platform)
	}
	if _, err := upload(bytes.Repeat([]byte(" "), 65<<10), "nes"); !fault.IsCode(err, fault.CodeUploadTooLarge) {
		t.Errorf("too large = %v", err)
	}
	if _, err := upload([]byte("<!DOCTYPE html><html><body>Not found</body></html>"), "nes"); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("HTML = %v", err)
	}
	if _, err := upload(zipped(t, "nes.dat", make([]byte, 1<<20)), "nes"); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("zip of zeros = %v", err)
	}
	if _, err := upload([]byte(strings.Replace(string(content), "Nintendo - Nintendo Entertainment System", "Some Computer", 1)), ""); !fault.IsCode(err, fault.CodePlatformRequired) {
		t.Errorf("unknown system = %v", err)
	}
	if _, err := upload(content, "nope"); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("unknown platform = %v", err)
	}
	if _, err := fixture.admin.Upload(ctx, identity.Requester{UserID: "usr_member", Role: identity.RoleUser}, bytes.NewReader(content), "nes"); !fault.IsCode(err, fault.CodeForbidden) {
		t.Errorf("as a member = %v", err)
	}

	// Trailing filler is found while the upload is checked.
	if _, err := upload(zipped(t, "nes.dat", append(append([]byte{}, content...), bytes.Repeat([]byte(" "), 1<<20)...)), ""); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("zip bomb after one game = %v", err)
	}
	// A zip bomb that starts as a whole DAT is found out by the import, which fails and leaves
	// the active DAT in place.
	bomb := append(append([]byte{}, content...), []byte("game ( name \"Second (USA)\" rom ( name \"Second (USA).nes\" size 1 crc 00000000 ) )\n")...)
	bomb = append(bomb, bytes.Repeat([]byte(" "), 1<<20)...)
	bombed, err := upload(zipped(t, "nes.dat", bomb), "")
	if err != nil {
		t.Fatalf("zip bomb upload = %v", err)
	}
	fixture.importer.RunOnce(ctx)
	failed, err := fixture.repositories.FindDATFile(ctx, bombed.ID)
	if err != nil || failed == nil || failed.State != datdomain.StateFailed || !strings.Contains(failed.Error, "too large") {
		t.Fatalf("zip bomb = %+v, %v", failed, err)
	}
	if active := fixture.active(t); active == nil || active.ID != before.ID {
		t.Fatalf("active after a failed import = %+v", active)
	}
	if fixture.events.count(auditdomain.ActionDATImportFailed) != 1 {
		t.Fatalf("failures recorded = %d", fixture.events.count(auditdomain.ActionDATImportFailed))
	}
}
