package pubsub_test

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"example.com/examples/interview/pubsub"
)

func TestPubSubDeliversToEverySubscriber(t *testing.T) {
	b := pubsub.New[string](4)
	a, unsubA := b.Subscribe()
	c, unsubC := b.Subscribe()
	defer unsubA()
	defer unsubC()
	if n := b.Publish("hello"); n != 2 {
		t.Fatalf("Publish reached %d subscribers, want 2", n)
	}
	if got := <-a; got != "hello" {
		t.Fatalf("a got %q", got)
	}
	if got := <-c; got != "hello" {
		t.Fatalf("c got %q", got)
	}
}

func TestPubSubSlowSubscriberDoesNotBlockOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := pubsub.New[int](2)
		slow, unsubSlow := b.Subscribe() // never reads
		defer unsubSlow()
		fast, unsubFast := b.Subscribe()
		defer unsubFast()

		var got []int
		var wg sync.WaitGroup
		wg.Go(func() {
			for v := range fast {
				got = append(got, v)
			}
		})
		start := time.Now()
		for i := range 100 {
			b.Publish(i)
			time.Sleep(time.Millisecond) // give the fast reader time
		}
		if time.Since(start) != 100*time.Millisecond {
			t.Fatal("Publish must never wait for a subscriber")
		}
		unsubFast()
		wg.Wait()
		if len(got) != 100 {
			t.Fatalf("the fast subscriber got %d of 100", len(got))
		}
		if len(slow) != 2 {
			t.Fatalf("the slow subscriber holds %d, want its buffer of 2 (the rest dropped)", len(slow))
		}
	})
}

func TestPubSubUnsubscribeClosesTheChannel(t *testing.T) {
	b := pubsub.New[int](1)
	ch, unsub := b.Subscribe()
	unsub()
	unsub() // twice is fine
	if _, ok := <-ch; ok {
		t.Fatal("the channel should be closed")
	}
	if n := b.Publish(1); n != 0 {
		t.Fatalf("Publish after unsubscribe reached %d", n)
	}
}

func TestPubSubCloseClosesEveryone(t *testing.T) {
	b := pubsub.New[int](1)
	a, _ := b.Subscribe()
	c, unsubC := b.Subscribe()
	b.Close()
	b.Close()
	unsubC() // after Close: harmless
	for _, ch := range []<-chan int{a, c} {
		if _, ok := <-ch; ok {
			t.Fatal("Close should close every channel")
		}
	}
	late, _ := b.Subscribe()
	if _, ok := <-late; ok {
		t.Fatal("subscribing after Close gives a closed channel")
	}
	if b.Publish(1) != 0 {
		t.Fatal("Publish after Close reaches nobody")
	}
}

func TestPubSubConcurrentPublishAndUnsubscribe(t *testing.T) {
	// Run with -race. A broker that closes a channel while another goroutine
	// sends on it panics here.
	b := pubsub.New[int](8)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 500 {
				b.Publish(i)
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			for range 100 {
				ch, unsub := b.Subscribe()
				select {
				case <-ch:
				default:
				}
				unsub()
			}
		})
	}
	wg.Wait()
	b.Close()
}
