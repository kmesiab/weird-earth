package events

import (
	"testing"
)

func TestBusDropsReasoningFromLiveChannel(t *testing.T) {
	bus := NewBus(10)

	// Subscribe BEFORE publishing so the live subscriber channel is exercised.
	past, ch, cancel := bus.Subscribe()
	defer cancel()

	// Channel and history are empty right after subscribe.
	if len(past) != 0 {
		t.Fatalf("unexpected starting events: %+v", past)
	}
	if len(ch) != 0 {
		t.Fatalf("subscribed channel should be empty; got %d items", len(ch))
	}

	// Publish a mix of kinds including one "reasoning" event.
	bus.Publish("thought", map[string]any{"delta": "public note"})
	bus.Publish("reasoning", map[string]any{"delta": "SECRET_PRIVATE_REASONING chain of thought"})
	bus.Publish("frame", map[string]any{"image": "abc"})

	// Drain the live channel — nonblocking, reject nothing.
	reasoningSeen := false
	for {
		select {
		case ev := <-ch:
			if ev.Kind == "reasoning" {
				reasoningSeen = true
			}
		default:
			goto done
		}
	}
done:
	if reasoningSeen {
		t.Fatal("reasoning appeared on live subscriber channel")
	}

	// Subscribe again — a fresh snapshot must also exclude reasoning from history.
	past2, _, cancel2 := bus.Subscribe()
	defer cancel2()
	for _, ev := range past2 {
		if ev.Kind == "reasoning" {
			t.Fatalf("reasoning leaked into history snapshot: %#v", ev)
		}
	}
	// Only "frame" survives (thought delta skipped by isFull, reasoning dropped entirely).
	if len(past2) != 1 || past2[0].Kind != KindFrame {
		t.Fatalf("expected only frame in history; got %+v", past2)
	}
}

func TestBusDirectPublishOfKindReasoningIsSilentlyIgnored(t *testing.T) {
	bus := NewBus(5)

	// Intentionally publish via the literal string formerly behind KindReasoning.
	bus.Publish("reasoning", map[string]any{"delta": "should never reach anyone"})

	// Subscribe after the drop — must see nothing in history or channel.
	past, ch, cancel := bus.Subscribe()
	defer cancel()

	if len(past) != 0 {
		t.Fatalf("history should be empty; got %+v", past)
	}
	if len(ch) != 0 {
		t.Fatalf("channel should be empty; got %d items", len(ch))
	}
}
