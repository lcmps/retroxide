package factory

import (
	"slices"
	"testing"

	"github.com/lcmps/retroxide/application/jobs"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
	"github.com/lcmps/retroxide/infrastructure/config"
)

// Every metadata fetch, whether for a new upload or asked for again, runs in the scrape pool, so
// it never delays identifying uploads.
func TestScrapePoolTakesEveryMetadataFetch(t *testing.T) {
	pools := newJobPools(config.Config{WorkerCount: 1, ScrapeWorkerCount: 1}, nil, &Services{}, jobs.NewNotifier(), jobs.NewNotifier(), jobs.NewNotifier())
	identify, scrape := pools[0].Kinds, pools[1].Kinds
	for _, kind := range []string{jobsdomain.KindScrapeROM, jobsdomain.KindRescrapeROM} {
		if !slices.Contains(scrape.Kinds, kind) || scrape.Exclude {
			t.Errorf("the scrape pool does not take %s: %+v", kind, scrape)
		}
		if !slices.Contains(identify.Kinds, kind) || !identify.Exclude {
			t.Errorf("the identify pool takes %s: %+v", kind, identify)
		}
	}
	if metadata, _ := jobsdomain.QueueFilter(jobsdomain.KindScrape); !slices.Equal(scrape.Kinds, metadata.Kinds) {
		t.Errorf("scrape pool kinds %v differ from the jobs page's metadata kinds", scrape.Kinds)
	}
}

// Checking stored files reads whole discs, so it has a worker of its own: a library's worth of
// checks must not hold up new uploads, which get their cover only once identified.
func TestChecksOfStoredFilesDoNotDelayUploads(t *testing.T) {
	pools := newJobPools(config.Config{WorkerCount: 1, ScrapeWorkerCount: 1}, nil, &Services{}, jobs.NewNotifier(), jobs.NewNotifier(), jobs.NewNotifier())
	for _, kind := range []string{jobsdomain.KindVerifyROM, jobsdomain.KindRepairCHD} {
		takers := []string{}
		for _, pool := range pools {
			if slices.Contains(pool.Kinds.Kinds, kind) != pool.Kinds.Exclude {
				takers = append(takers, pool.Name)
			}
		}
		if !slices.Equal(takers, []string{"check"}) {
			t.Errorf("pools taking %s = %v", kind, takers)
		}
	}
}
