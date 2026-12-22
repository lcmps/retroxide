package live

import (
	"slices"
	"testing"
)

func TestHubTellsOnlyWatchersOfATopicAndGathersChanges(t *testing.T) {
	hub := NewHub()
	jobs := hub.Subscribe([]string{TopicJobs, File("f1")})
	storage := hub.Subscribe([]string{TopicStorage})

	hub.Publish(TopicJobs, File("f1"))
	hub.Publish(TopicJobs)
	hub.Publish(File("f2"))

	select {
	case <-jobs.Changed():
	default:
		t.Fatal("the jobs watcher was not told")
	}
	if got := jobs.Take(); !slices.Equal(got, []string{File("f1"), TopicJobs}) {
		t.Fatalf("taken = %v", got)
	}
	select {
	case <-storage.Changed():
		t.Fatal("the storage watcher was told of a change it does not watch")
	default:
	}
	if got := jobs.Take(); len(got) != 0 {
		t.Fatalf("taken twice = %v", got)
	}
}

func TestHubCloseEndsSubscriptions(t *testing.T) {
	hub := NewHub()
	sub := hub.Subscribe([]string{TopicJobs})
	hub.Unsubscribe(sub)
	hub.Unsubscribe(sub)
	<-sub.Done()

	other := hub.Subscribe([]string{TopicJobs})
	hub.Close()
	<-other.Done()
	<-hub.Subscribe([]string{TopicJobs}).Done()
	hub.Publish(TopicJobs)

	var none *Hub
	none.Publish(TopicJobs)
}

func TestParseTopic(t *testing.T) {
	for topic, want := range map[string][2]bool{
		TopicJobs: {true, true}, TopicStorage: {true, true}, TopicDATs: {true, true},
		TopicROMs: {false, true}, ROM("rom_1"): {false, true}, File("rf_1"): {false, true}, Upload("upl_1"): {false, true},
		"file:": {false, false}, "file:a,b": {false, false}, "game:1": {false, false}, "": {false, false},
	} {
		adminOnly, ok := ParseTopic(topic)
		if adminOnly != want[0] || ok != want[1] {
			t.Errorf("ParseTopic(%q) = %v, %v; want %v, %v", topic, adminOnly, ok, want[0], want[1])
		}
	}
}
