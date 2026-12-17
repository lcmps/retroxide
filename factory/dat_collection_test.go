package factory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"testing"
	"time"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/rom"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	"github.com/lcmps/retroxide/domain/identity"
	"github.com/lcmps/retroxide/infrastructure/persistence"
)

// collectionROM records a ROM of uploader with one file per disc, each checked with the result
// given: a game name for a match, "" for a file not checked.
type checked struct {
	status datdomain.Status
	game   string
	flags  string
}

func collectionROM(t *testing.T, repositories *persistence.Repositories, id, uploader, platform string, discs ...checked) {
	t.Helper()
	ctx := context.Background()
	for number, disc := range discs {
		fileID := fmt.Sprintf("rf_%s_%d", id, number+1)
		model := fakeFile(fileID)
		if disc.status != "" {
			status := string(disc.status)
			model.DATStatus = &status
			if disc.game != "" {
				model.DATGame = &disc.game
			}
			if disc.flags != "" {
				model.DATFlags = &disc.flags
			}
		}
		if err := repositories.DB.WithContext(ctx).Create(&model).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := repositories.DB.WithContext(ctx).Create(&persistence.ROMModel{
		ID: id, ROMFileID: fmt.Sprintf("rf_%s_1", id), UploaderID: uploader, Title: id, Platform: platform, IdentifiedBy: "test",
	}).Error; err != nil {
		t.Fatal(err)
	}
	for number := range discs {
		if err := repositories.DB.WithContext(ctx).Create(&persistence.ROMDiscModel{ROMID: id, Number: number + 1, ROMFileID: fmt.Sprintf("rf_%s_%d", id, number+1)}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// fakeFile is a stored file's row, with hashes made from its ID.
func fakeFile(id string) persistence.ROMFileModel {
	digest := sha256.Sum256([]byte(id))
	hexDigest := hex.EncodeToString(digest[:])
	return persistence.ROMFileModel{ID: id, SHA256: hexDigest, SHA1: hexDigest[:40], MD5: hexDigest[:32], CRC32: hexDigest[:8], Size: 1, StoragePath: id, Format: "file"}
}

func games(names ...string) []datGame {
	result := make([]datGame, len(names))
	for index, name := range names {
		result[index] = datGame{name, []datdomain.Entry{{Name: name + ".bin", Size: 1, SHA1: fmt.Sprintf("%040x", index+1)}}}
	}
	return result
}

var (
	memberA = identity.Requester{UserID: "usr_a", Role: identity.RoleUser}
	memberB = identity.Requester{UserID: "usr_b", Role: identity.RoleUser}
)

func TestCompletenessVisibility(t *testing.T) {
	ctx := context.Background()
	_, repositories, _ := compressionFixture(t, nil)
	activateDAT(t, repositories, "psx", datdomain.TracksAll, games(
		"Alpha (USA)", "Beta (USA) (Disc 1)", "Beta (USA) (Disc 2)", "Gamma (Europe)", "Delta (USA) (Proto)", "Zeta (World) (Aftermarket)", "Eta (USA)",
	)...)
	verified := datdomain.StatusVerified
	collectionROM(t, repositories, "alpha", "usr_a", "psx", checked{verified, "Alpha (USA)", ""})
	collectionROM(t, repositories, "beta1", "usr_a", "psx", checked{verified, "Beta (USA) (Disc 1)", ""})
	collectionROM(t, repositories, "beta2", "usr_b", "psx", checked{verified, "Beta (USA) (Disc 2)", ""})
	collectionROM(t, repositories, "gamma", "usr_b", "psx", checked{verified, "Gamma (Europe)", ""})
	// A known bad dump, and a file that only partly matches, are not owned.
	collectionROM(t, repositories, "eta", "usr_a", "psx", checked{verified, "Eta (USA)", "bad"})
	collectionROM(t, repositories, "zeta", "usr_a", "psx", checked{datdomain.StatusMismatch, "Zeta (World) (Aftermarket)", "aftermarket"})
	// A match on another platform does not count.
	collectionROM(t, repositories, "other", "usr_a", "snes", checked{verified, "Gamma (Europe)", ""})

	collection := appdat.NewCollection(repositories, repositories)
	count := func(requester identity.Requester, query appdat.CompletenessQuery) (int, int) {
		t.Helper()
		results, err := collection.Completeness(ctx, requester, query)
		if err != nil || len(results) != 1 || results[0].Platform != "psx" || results[0].DAT.Source != "upload" {
			t.Fatalf("completeness = %+v, %v", results, err)
		}
		return results[0].Owned, results[0].Total
	}
	// Five titles by default: Delta is a prototype; Zeta is aftermarket, which counts.
	for _, check := range []struct {
		name         string
		requester    identity.Requester
		query        appdat.CompletenessQuery
		owned, total int
	}{
		{"member A", memberA, appdat.CompletenessQuery{}, 1, 5},
		{"member B", memberB, appdat.CompletenessQuery{}, 1, 5},
		{"admin, both members' discs", datAdmin, appdat.CompletenessQuery{}, 3, 5},
		{"Europe", datAdmin, appdat.CompletenessQuery{Region: "Europe"}, 1, 1},
		{"World", memberA, appdat.CompletenessQuery{Region: "World"}, 0, 1},
		{"with prototypes", datAdmin, appdat.CompletenessQuery{Include: []string{"prototype"}}, 3, 6},
	} {
		if owned, total := count(check.requester, check.query); owned != check.owned || total != check.total {
			t.Errorf("%s = %d/%d, want %d/%d", check.name, owned, total, check.owned, check.total)
		}
	}
	if _, err := collection.Completeness(ctx, datAdmin, appdat.CompletenessQuery{Include: []string{"nope"}}); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("unknown flag = %v", err)
	}
	if _, err := collection.Completeness(ctx, identity.Requester{UserID: "usr_admin", Role: identity.RoleClient}, appdat.CompletenessQuery{}); !fault.IsCode(err, fault.CodeForbidden) {
		t.Errorf("as a client = %v", err)
	}

	// Member A's missing list, two titles a page.
	page, err := collection.Missing(ctx, memberA, appdat.CompletenessQuery{Platform: "psx", Limit: 2})
	if err != nil || len(page.Items) != 2 || page.NextCursor == nil {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	beta := page.Items[0]
	if beta.Title != "Beta (USA)" || beta.Discs != 2 || !slices.Equal(beta.MissingDiscs, []int{2}) || len(beta.Games) != 1 || beta.Games[0].Name != "Beta (USA) (Disc 2)" {
		t.Errorf("beta = %+v", beta)
	}
	if page.Items[1].Title != "Eta (USA)" {
		t.Errorf("second = %+v", page.Items[1])
	}
	page, err = collection.Missing(ctx, memberA, appdat.CompletenessQuery{Platform: "psx", Limit: 2, Cursor: *page.NextCursor})
	if err != nil || len(page.Items) != 2 || page.Items[0].Title != "Gamma (Europe)" || page.Items[1].Title != "Zeta (World) (Aftermarket)" || page.NextCursor != nil {
		t.Fatalf("second page = %+v, %v", page, err)
	}
	if !slices.Equal(page.Items[1].Games[0].Flags, []string{"aftermarket"}) || !slices.Equal(page.Items[0].Games[0].Regions, []string{"Europe"}) {
		t.Errorf("flags and regions = %+v", page.Items)
	}
	page, err = collection.Missing(ctx, memberA, appdat.CompletenessQuery{Platform: "psx", Search: "ZET"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Title != "Zeta (World) (Aftermarket)" {
		t.Fatalf("search = %+v, %v", page, err)
	}
	if _, err := collection.Missing(ctx, memberA, appdat.CompletenessQuery{Platform: "snes"}); !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("platform without a DAT = %v", err)
	}

	// The export holds the whole list, whatever the limit and cursor say.
	var exported []string
	var dat appdat.DATSummary
	err = collection.ExportMissing(ctx, memberA, appdat.CompletenessQuery{Platform: " PSX ", Limit: 1, Cursor: "Z"},
		func(platform string, summary appdat.DATSummary) error {
			if platform != "psx" || len(exported) != 0 {
				t.Errorf("started(%q) after %v", platform, exported)
			}
			dat = summary
			return nil
		},
		func(title appdat.MissingTitle) error {
			exported = append(exported, title.Title)
			return nil
		})
	if want := []string{"Beta (USA)", "Eta (USA)", "Gamma (Europe)", "Zeta (World) (Aftermarket)"}; err != nil || !slices.Equal(exported, want) || dat.Source != "upload" {
		t.Errorf("export = %v, %+v, %v; want %v", exported, dat, err, want)
	}
	err = collection.ExportMissing(ctx, memberA, appdat.CompletenessQuery{Platform: "snes"},
		func(string, appdat.DATSummary) error {
			t.Error("an export without a DAT was started")
			return nil
		},
		func(appdat.MissingTitle) error { return nil })
	if !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("export without a DAT = %v", err)
	}
}

func TestVerificationInLibrary(t *testing.T) {
	ctx := context.Background()
	_, repositories, files := compressionFixture(t, nil)
	verified := datdomain.StatusVerified
	collectionROM(t, repositories, "good", "usr_a", "gb", checked{verified, "Good (USA)", ""})
	collectionROM(t, repositories, "flagged", "usr_a", "gb", checked{verified, "Hack (USA) (Hack)", "hack"})
	collectionROM(t, repositories, "pending", "usr_a", "gb", checked{})
	collectionROM(t, repositories, "unknown", "usr_a", "gb", checked{datdomain.StatusUnknown, "", ""})
	collectionROM(t, repositories, "nodat", "usr_a", "switch", checked{datdomain.StatusNoDAT, "", ""})
	collectionROM(t, repositories, "cso", "usr_a", "psp", checked{datdomain.StatusUnsupported, "", ""})
	// A title of two discs, the second a mismatch, is found among both.
	collectionROM(t, repositories, "discs", "usr_a", "psx", checked{verified, "Discs (USA) (Disc 1)", ""}, checked{datdomain.StatusMismatch, "Discs (USA) (Disc 2)", ""})

	list := rom.NewListROMService(repositories)
	for value, want := range map[string][]string{
		"verified": {"discs", "flagged", "good"}, "mismatch": {"discs"}, "unknown": {"unknown"}, "no_dat": {"nodat"},
		"unsupported": {"cso"}, "pending": {"pending"}, "flagged": {"flagged"},
	} {
		filter := value
		response, err := list.List(ctx, memberA, rom.ListRequest{Limit: 50, Verification: &filter, Sort: "title"})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, item := range response.Item {
			got = append(got, item.ROMID)
		}
		if !slices.Equal(got, want) || response.Total == nil || int(*response.Total) != len(want) {
			t.Errorf("%s = %v, want %v", value, got, want)
		}
	}
	bad := "bad"
	if _, err := list.List(ctx, memberA, rom.ListRequest{Limit: 50, Verification: &bad}); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("unknown filter = %v", err)
	}
	response, _ := list.List(ctx, memberA, rom.ListRequest{Limit: 50, Sort: "title"})
	if response.Item[0].ROMID != "cso" || response.Item[0].Verification != "unsupported" {
		t.Errorf("summary = %+v", response.Item[0])
	}

	// The title's details show the worst disc, and each disc's own check.
	service := rom.NewService(repositories, files, nil, nil).WithVerifications(repositories)
	detail, err := service.Get(ctx, memberA, "discs")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Verification == nil || detail.Verification.Status != "mismatch" || detail.Verification.Game != "Discs (USA) (Disc 2)" {
		t.Fatalf("verification = %+v", detail.Verification)
	}
	if len(detail.Discs) != 2 || detail.Discs[0].Verification == nil || detail.Discs[0].Verification.Status != "verified" {
		t.Fatalf("discs = %+v", detail.Discs)
	}
	if detail, _ := service.Get(ctx, memberA, "pending"); detail.Verification != nil {
		t.Errorf("unchecked = %+v", detail.Verification)
	}
}

func TestCompletenessSpeed(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	ctx := context.Background()
	_, repositories, _ := compressionFixture(t, nil)
	names := make([]string, 15000)
	for index := range names {
		names[index] = fmt.Sprintf("Game %05d (USA)", index)
	}
	activateDAT(t, repositories, "gba", datdomain.TracksAll, games(names...)...)
	var fileModels []persistence.ROMFileModel
	var romModels []persistence.ROMModel
	var discModels []persistence.ROMDiscModel
	status := string(datdomain.StatusVerified)
	for index := 0; index < 5000; index++ {
		id := fmt.Sprintf("speed%05d", index)
		game := names[index*3]
		file := fakeFile("rf_" + id)
		file.DATStatus, file.DATGame = &status, &game
		fileModels = append(fileModels, file)
		romModels = append(romModels, persistence.ROMModel{ID: id, ROMFileID: "rf_" + id, UploaderID: "usr_a", Title: id, Platform: "gba", IdentifiedBy: "test"})
		discModels = append(discModels, persistence.ROMDiscModel{ROMID: id, Number: 1, ROMFileID: "rf_" + id})
	}
	for _, rows := range []any{&fileModels, &romModels, &discModels} {
		if err := repositories.DB.WithContext(ctx).CreateInBatches(rows, 100).Error; err != nil {
			t.Fatal(err)
		}
	}
	collection := appdat.NewCollection(repositories, repositories)
	// The query plans this guards against took tens of seconds; the race detector's slowdown
	// gets a wider budget that still catches them.
	budget := 200 * time.Millisecond
	if raceDetector {
		budget = 15 * time.Second
	}
	for _, requester := range []identity.Requester{datAdmin, memberA} {
		started := time.Now()
		results, err := collection.Completeness(ctx, requester, appdat.CompletenessQuery{})
		elapsed := time.Since(started)
		if err != nil || len(results) != 1 || results[0].Owned != 5000 || results[0].Total != 15000 {
			t.Fatalf("completeness = %+v, %v", results, err)
		}
		if elapsed > budget {
			t.Errorf("completeness took %s, want under %s", elapsed, budget)
		}
		started = time.Now()
		if page, err := collection.Missing(ctx, requester, appdat.CompletenessQuery{Platform: "gba"}); err != nil || len(page.Items) != 50 {
			t.Fatalf("missing = %d, %v", len(page.Items), err)
		}
		if elapsed := time.Since(started); elapsed > budget {
			t.Errorf("missing list took %s, want under %s", elapsed, budget)
		}
	}

	// The export reads the 10000 missing titles a page at a time, each once and in order.
	exported, previous := 0, ""
	err := collection.ExportMissing(ctx, memberA, appdat.CompletenessQuery{Platform: "gba"},
		func(string, appdat.DATSummary) error { return nil },
		func(title appdat.MissingTitle) error {
			if title.Title <= previous {
				return fmt.Errorf("%q after %q", title.Title, previous)
			}
			exported, previous = exported+1, title.Title
			return nil
		})
	if err != nil || exported != 10000 {
		t.Fatalf("export = %d titles, %v", exported, err)
	}
}
