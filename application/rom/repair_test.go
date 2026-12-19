package rom

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

func TestRequestCHDRepair(t *testing.T) {
	ctx := context.Background()
	service, repository, _, _, _ := titleService(t)
	var queued []string
	var queueErr error
	service.WithCHDRepair(func(_ context.Context, romFileID string) error {
		queued = append(queued, romFileID)
		return queueErr
	})
	// Nothing is wrong with disc 2 yet, and a title of several discs needs one named.
	for disc, code := range map[int]fault.Code{2: fault.CodeValidation, 0: fault.CodeValidation, 9: fault.CodeNotFound} {
		if _, err := service.RequestCHDRepair(ctx, discOwner, "ff7", disc); !fault.IsCode(err, code) {
			t.Errorf("disc %d = %v, want %s", disc, err, code)
		}
	}
	_ = repository.SetCHDCheck(ctx, "d2", romdomain.CHDCheckMismatch)
	// One that could not be queued can be asked for again.
	queueErr = errors.New("queue down")
	if _, err := service.RequestCHDRepair(ctx, discOwner, "ff7", 2); err == nil || repository.romFiles["d2"].CHDCheck != romdomain.CHDCheckMismatch {
		t.Fatalf("not queued = %v, check %q", err, repository.romFiles["d2"].CHDCheck)
	}
	queued, queueErr = nil, nil
	// Asking twice queues one repair.
	for range 2 {
		detail, err := service.RequestCHDRepair(ctx, discOwner, "ff7", 2)
		if err != nil || detail.Discs[1].CHDCheck != string(romdomain.CHDCheckRepairing) {
			t.Fatalf("detail = %+v, %v", detail.Discs, err)
		}
	}
	if !slices.Equal(queued, []string{"d2"}) {
		t.Fatalf("queued = %v", queued)
	}
}
