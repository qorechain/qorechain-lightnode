package daemon

import (
	"context"
	"testing"
	"time"
)

func TestHeartbeatRefusesAnUnreadableLastHeartbeat(t *testing.T) {
	p := newHeartbeatPacer(1000, time.Minute)
	now := time.Unix(1_700_000_000, 0)
	for _, bad := range []string{"", "abc", "-5", "1e9", "99999999999999999999"} {
		if due, err := p.due(5000, bad, now); due || err == nil {
			t.Errorf("last_heartbeat %q: due=%v err=%v, want refused", bad, due, err)
		}
	}
	if due, err := p.due(5000, "9000", now); due || err == nil {
		t.Errorf("a last_heartbeat above the synced height must be refused, got due=%v err=%v", due, err)
	}
	if due, err := p.due(5000, "3000", now); !due || err != nil {
		t.Errorf("a readable, old enough record: due=%v err=%v, want due", due, err)
	}
}

func TestHeartbeatIntervalHasAFloor(t *testing.T) {
	p := newHeartbeatPacer(1, time.Millisecond)
	if p.intervalBlocks < minHeartbeatIntervalBlocks || p.check < minHeartbeatCheck {
		t.Fatalf("interval %d blocks, check %s: below the floor", p.intervalBlocks, p.check)
	}
	now := time.Unix(1_700_000_000, 0)
	if due, _ := p.due(1010, "1000", now); due {
		t.Fatal("a heartbeat 10 blocks after the last one was due")
	}
}

// An endpoint that keeps reporting an old last_heartbeat must not make the
// node submit on every check: the node's own record of what it submitted
// paces it.
func TestHeartbeatRemembersItsOwnLastSubmission(t *testing.T) {
	p := newHeartbeatPacer(1000, time.Minute)
	now := time.Unix(1_700_000_000, 0)
	if due, _ := p.due(5000, "0", now); !due {
		t.Fatal("first heartbeat not due")
	}
	p.submitted(5000)
	if due, _ := p.due(5001, "0", now); due {
		t.Fatal("submitted again one block later because the record still said 0")
	}
	if due, _ := p.due(6000, "0", now); !due {
		t.Fatal("not due a full interval after its own last heartbeat")
	}
}

func TestHeartbeatBacksOffAfterFailures(t *testing.T) {
	p := newHeartbeatPacer(1000, time.Minute)
	now := time.Unix(1_700_000_000, 0)
	w1 := p.failed(now)
	if due, _ := p.due(5000, "0", now.Add(w1/2)); due {
		t.Fatal("retried inside the backoff")
	}
	if due, _ := p.due(5000, "0", now.Add(w1)); !due {
		t.Fatal("not retried after the backoff")
	}
	w2 := p.failed(now)
	if w2 <= w1 {
		t.Fatalf("backoff did not grow: %s then %s", w1, w2)
	}
	for i := 0; i < 20; i++ {
		w2 = p.failed(now)
	}
	if w2 > maxHeartbeatBackoff {
		t.Fatalf("backoff %s above the cap", w2)
	}
	p.submitted(6000)
	if !p.notBefore.IsZero() || p.failures != 0 {
		t.Fatal("a success did not clear the backoff")
	}
}

// A node deregistered and registered again under a running daemon has no
// heartbeat on its new record: it must not wait out the interval counted from
// its last heartbeat under the old one, since it earns nothing until it beats.
func TestANewRegistrationIsDueAtOnce(t *testing.T) {
	p := newHeartbeatPacer(1000, time.Minute)
	now := time.Unix(1_700_000_000, 0)
	p.submitted(5000)
	p.registeredAt("4000", 5100) // the registration that heartbeat belongs to
	if due, _ := p.due(5100, "0", now); due {
		t.Fatal("due again under the same registration")
	}
	p.registeredAt("9999", 5100) // above the synced height: not believed
	p.registeredAt("junk", 5100)
	if due, _ := p.due(5100, "0", now); due {
		t.Fatal("an unreadable or future registration height reset the pacing")
	}
	p.registeredAt("5200", 5201)
	if due, err := p.due(5201, "0", now); !due || err != nil {
		t.Fatalf("new registration: due=%v err=%v, want due at once", due, err)
	}
}

// At start the height is 0 until the first header is synced. The first check
// runs as soon as it is known, not a whole check interval later.
func TestTheFirstCheckRunsAsSoonAsTheNodeIsSynced(t *testing.T) {
	calls := 0
	height := func() int64 {
		if calls++; calls < 4 {
			return 0
		}
		return 77
	}
	if !awaitHeight(context.Background(), height, time.Millisecond) || calls != 4 {
		t.Fatalf("stopped after %d reads, want 4", calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if awaitHeight(ctx, func() int64 { return 0 }, time.Millisecond) {
		t.Fatal("reported synced after the context ended")
	}
}
