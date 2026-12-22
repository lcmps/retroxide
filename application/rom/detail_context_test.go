package rom

import (
	"context"
	"testing"

	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// namedContext names user-1 and puts every ROM on one shelf of whoever asks.
type namedContext struct{ askedFor string }

func (namedContext) UserDisplayName(_ context.Context, userID string) (string, error) {
	if userID == "user-1" {
		return "alex", nil
	}
	return "", nil
}

func (names *namedContext) ShelvesWithROM(_ context.Context, userID, _ string) ([]ROMShelfDTO, error) {
	names.askedFor = userID
	return []ROMShelfDTO{{ID: "shelf-" + userID, Name: "Favourites"}}, nil
}

func TestDetailNamesTheUploaderOnlyToOthers(t *testing.T) {
	repository, storage := scrapeFixture(t, romdomain.ROMIdentity{Title: "smw", Platform: "snes", IdentifiedBy: "hasheous", Languages: []string{"English"}})
	names := &namedContext{}
	service := NewService(repository, storage, romTestAudit{}, nil).WithDetailContext(names)

	own, err := service.Get(context.Background(), owner, "rom-1")
	if err != nil {
		t.Fatal(err)
	}
	if own.Uploader != nil || len(own.Shelves) != 1 || own.Shelves[0].ID != "shelf-user-1" || own.IdentifiedBy != "hasheous" || own.Languages[0] != "English" {
		t.Fatalf("owner's view = %+v", own)
	}

	admin := identity.Requester{UserID: "admin-1", Role: identity.RoleAdmin}
	other, err := service.Get(context.Background(), admin, "rom-1")
	if err != nil {
		t.Fatal(err)
	}
	if other.Uploader == nil || other.Uploader.Name != "alex" || names.askedFor != "admin-1" {
		t.Fatalf("admin's view = %+v, shelves asked for %s", other.Uploader, names.askedFor)
	}
}
