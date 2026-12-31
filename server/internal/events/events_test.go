package events

import (
	"fmt"
	"testing"
	"time"
)

func TestRingKeepsLast120(t *testing.T) {
	h := New()
	for i := 0; i < 130; i++ {
		h.Log(Entry{Message: fmt.Sprint(i)})
	}
	got := h.Entries()
	if len(got) != 120 || got[0].Message != "10" || got[119].Message != "129" {
		t.Fatalf("len %d first %q last %q", len(got), got[0].Message, got[len(got)-1].Message)
	}
}

func TestSubscribersGetMessagesUntilCancelled(t *testing.T) {
	h := New()
	ch, cancel := h.Subscribe()
	h.Log(Entry{Message: "a", Timestamp: time.Unix(1, 0)})
	h.Stage("health", "checking", "info")
	h.State()
	if m := <-ch; m.Type != "log" || m.Entry.Message != "a" {
		t.Fatalf("%+v", m)
	}
	if m := <-ch; m.Type != "stage" || m.Stage != "health" || m.Message != "checking" || m.Level != "info" {
		t.Fatalf("%+v", m)
	}
	if m := <-ch; m.Type != "state" {
		t.Fatalf("%+v", m)
	}
	cancel()
	h.State() // must not block or panic after cancel
	if _, ok := <-ch; ok {
		t.Fatal("channel still open after cancel")
	}
}

// A subscriber that stops reading is dropped (channel closed), never blocking the publisher
// and never silently missing a message while still subscribed.
func TestSlowSubscriberIsDropped(t *testing.T) {
	h := New()
	slow, cancel := h.Subscribe()
	defer cancel() // must be safe after the hub already closed the channel
	fast, cancelFast := h.Subscribe()
	defer cancelFast()
	for i := 0; i < 1000; i++ { // nobody reads slow: publishing must still return
		h.State()
		<-fast
	}
	n := 0
	for range slow { // drains the buffer, then ends because the channel was closed
		n++
	}
	if n != 256 {
		t.Fatalf("buffered %d", n)
	}
	h.Log(Entry{Message: "after"})
	if m := <-fast; m.Entry.Message != "after" {
		t.Fatalf("%+v", m)
	}
}
