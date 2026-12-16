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
	pools := newJobPools(config.Config{WorkerCount: 1, ScrapeWorkerCount: 1}, nil, &Services{}, jobs.NewNotifier(), jobs.NewNotifier())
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
