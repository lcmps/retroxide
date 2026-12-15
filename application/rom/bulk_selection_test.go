package rom

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
)

type fakeSelections struct {
	ids    []string
	filter ROMFilter
	limit  int
}

func (selections *fakeSelections) ListROMIDs(_ context.Context, filter ROMFilter, limit int) ([]string, error) {
	selections.filter, selections.limit = filter, limit
	return selections.ids[:min(limit, len(selections.ids))], nil
}

func manyIDs(count int) []string {
	ids := make([]string, count)
	for index := range ids {
		ids[index] = fmt.Sprintf("rom-%05d", index)
	}
	return ids
}

var bulkUser = identity.Requester{UserID: "user-1", Role: identity.RoleUser}

func TestSelectionCap(t *testing.T) {
	service := NewBulkService(nil, &fakeSelections{ids: manyIDs(MaxBulkROMs + 1)})
	search := "game"
	for name, selection := range map[string]Selection{
		"ids":    {ROMIDs: manyIDs(MaxBulkROMs + 1)},
		"filter": {Filter: &SelectionFilter{Search: &search}},
	} {
		if _, err := service.Resolve(context.Background(), bulkUser, selection); !fault.IsCode(err, fault.CodeTooMany) {
			t.Errorf("%s: err = %v, want too_many", name, err)
		}
	}
	// Exactly the limit is fine, and so is going over it by ROMs the selection excludes.
	if ids, err := service.Resolve(context.Background(), bulkUser, Selection{ROMIDs: manyIDs(MaxBulkROMs)}); err != nil || len(ids) != MaxBulkROMs {
		t.Errorf("at the limit: %d, %v", len(ids), err)
	}
	if ids, err := service.Resolve(context.Background(), bulkUser, Selection{Filter: &SelectionFilter{}, Exclude: []string{"rom-00000"}}); err != nil || len(ids) != MaxBulkROMs {
		t.Errorf("over by an excluded ROM: %d, %v", len(ids), err)
	}
}

func TestSelectionScopesFiltersToTheRequester(t *testing.T) {
	selections := &fakeSelections{ids: []string{"a"}}
	service := NewBulkService(nil, selections)
	platform := "nes"
	if _, err := service.Resolve(context.Background(), bulkUser, Selection{Filter: &SelectionFilter{Platform: &platform}}); err != nil {
		t.Fatal(err)
	}
	if selections.filter.UploaderID == nil || *selections.filter.UploaderID != "user-1" || *selections.filter.Platform != "nes" {
		t.Errorf("user filter = %+v", selections.filter)
	}
	if _, err := service.Resolve(context.Background(), identity.Requester{UserID: "admin", Role: identity.RoleAdmin}, Selection{Filter: &SelectionFilter{}}); err != nil {
		t.Fatal(err)
	}
	if selections.filter.UploaderID != nil {
		t.Errorf("an administrator's filter is limited to %q", *selections.filter.UploaderID)
	}
}

func TestSelectionDropsDuplicatesAndExclusions(t *testing.T) {
	service := NewBulkService(nil, &fakeSelections{ids: []string{"a", "b", "c"}})
	ids, err := service.Resolve(context.Background(), bulkUser, Selection{ROMIDs: []string{"c", "a", "c", " ", "b"}, Exclude: []string{"b"}})
	if err != nil || !slices.Equal(ids, []string{"c", "a"}) {
		t.Errorf("ids = %v, %v", ids, err)
	}
	ids, err = service.Resolve(context.Background(), bulkUser, Selection{Filter: &SelectionFilter{}, Exclude: []string{"a"}})
	if err != nil || !slices.Equal(ids, []string{"b", "c"}) {
		t.Errorf("filtered ids = %v, %v", ids, err)
	}
	for name, selection := range map[string]Selection{
		"nothing":      {},
		"both":         {ROMIDs: []string{"a"}, Filter: &SelectionFilter{}},
		"all excluded": {ROMIDs: []string{"a"}, Exclude: []string{"a"}},
	} {
		if _, err := service.Resolve(context.Background(), bulkUser, selection); !fault.IsCode(err, fault.CodeValidation) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}
}

func TestClientTokensCannotSelect(t *testing.T) {
	service := NewBulkService(nil, &fakeSelections{ids: []string{"a"}})
	for _, requester := range []identity.Requester{{UserID: "client-1", Role: identity.RoleClient}, {}} {
		if _, err := service.Resolve(context.Background(), requester, Selection{ROMIDs: []string{"a"}}); !fault.IsCode(err, fault.CodeForbidden) {
			t.Errorf("%+v: err = %v, want forbidden", requester, err)
		}
	}
}
