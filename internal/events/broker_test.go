package events_test

import (
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/domain"
	"github.com/cosharelab/cosharelab/internal/events"
)

func event(id string) domain.Event {
	return domain.Event{ID: id, Type: domain.EventJobQueued, At: time.Now()}
}

func TestPublishReachesEverySubscriber(t *testing.T) {
	broker := events.New(4)
	first, cancelFirst := broker.Subscribe()
	defer cancelFirst()
	second, cancelSecond := broker.Subscribe()
	defer cancelSecond()
	if broker.Subscribers() != 2 {
		t.Fatalf("subscribers = %d", broker.Subscribers())
	}

	broker.Publish(event("evt_1"))

	for name, channel := range map[string]<-chan domain.Event{"first": first, "second": second} {
		select {
		case received := <-channel:
			if received.ID != "evt_1" {
				t.Fatalf("%s received %q", name, received.ID)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s did not receive the event", name)
		}
	}
}

func TestSlowSubscriberDoesNotBlockPublisher(t *testing.T) {
	broker := events.New(1)
	_, cancel := broker.Subscribe()
	defer cancel()

	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			broker.Publish(event("evt"))
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publish blocked on a full subscriber")
	}
}

func TestCancelClosesChannelAndAllowsRepublish(t *testing.T) {
	broker := events.New(2)
	channel, cancel := broker.Subscribe()
	cancel()
	if _, ok := <-channel; ok {
		t.Fatal("channel should be closed")
	}
	if broker.Subscribers() != 0 {
		t.Fatalf("subscribers = %d", broker.Subscribers())
	}

	other, cancelOther := broker.Subscribe()
	defer cancelOther()
	broker.Publish(event("evt_2"))
	select {
	case received := <-other:
		if received.ID != "evt_2" {
			t.Fatalf("received %q", received.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("publish after cancel failed")
	}
}
