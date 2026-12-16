package daemon

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/qorechain/qorechain-lightnode/internal/chaintx"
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
	w1 := p.failed(now, errors.New("failed in the block: code 5"))
	if due, _ := p.due(5000, "0", now.Add(w1/2)); due {
		t.Fatal("retried inside the backoff")
	}
	if due, _ := p.due(5000, "0", now.Add(w1)); !due {
		t.Fatal("not retried after the backoff")
	}
	w2 := p.failed(now, errors.New("failed in the block: code 5"))
	if w2 <= w1 {
		t.Fatalf("backoff did not grow: %s then %s", w1, w2)
	}
	for i := 0; i < 20; i++ {
		w2 = p.failed(now, errors.New("failed in the block: code 5"))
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

// Uptime is heartbeats sent over heartbeats expected, and the chain refuses a
// heartbeat before the interval has passed, so time lost
// to a late heartbeat cannot be made up. On a simulated chain the node must send within a few
// blocks of the due height, never before it, without polling all the time.
func TestHeartbeatsKeepToTheDueHeight(t *testing.T) {
	for _, blockTime := range []time.Duration{1100 * time.Millisecond, 1500 * time.Millisecond, 2500 * time.Millisecond, 3 * time.Second, 4800 * time.Millisecond, 6 * time.Second} {
		p := newHeartbeatPacer(1000, time.Minute)
		genesis := time.Unix(1_700_000_000, 0)
		now := genesis.Add(5000 * blockTime)
		tip := func() int64 { return int64(now.Sub(genesis) / blockTime) }
		last, beats, checks := int64(4600), 0, 0
		for beats < 5 {
			checks++
			h := tip()
			rec := strconv.FormatInt(last, 10)
			due, err := p.due(h, rec, now)
			if err != nil {
				t.Fatal(err)
			}
			if !due {
				now = now.Add(p.nextCheck(h, rec))
				continue
			}
			if h-last < 1000 {
				t.Fatalf("block time %s: sent %d blocks after the last one, the chain refuses it", blockTime, h-last)
			}
			if late := h - last - 1000; late > 1 {
				t.Errorf("block time %s: sent %d blocks after the due height", blockTime, late)
			}
			last = h + 1 // in the next block, which Submit waits for
			now = now.Add(blockTime)
			p.submitted(last)
			beats++
		}
		// The plain 60s check alone needs 1000 blocks' worth of minutes.
		if max := 5 * (int(1000*blockTime/time.Minute) + 25); checks > max {
			t.Errorf("block time %s: %d checks for 5 heartbeats, want at most %d", blockTime, checks, max)
		}
	}
}

func TestNextCheckStaysWithinItsBounds(t *testing.T) {
	p := newHeartbeatPacer(1000, time.Minute)
	for _, c := range []struct {
		h    int64
		last string
		want time.Duration
	}{
		{1000, "900", time.Minute},   // far from due: the configured check
		{1899, "900", heartbeatPoll}, // one block left
		{1950, "900", time.Minute},   // due already but held back: no fast polling
		{1000, "junk", time.Minute},  // unreadable record
		{1000, "2000", time.Minute},  // above the synced height
	} {
		if got := p.nextCheck(c.h, c.last); got != c.want {
			t.Errorf("h=%d last=%s: next check in %s, want %s", c.h, c.last, got, c.want)
		}
	}
}

// A heartbeat the simulation calls too early costs nothing. The endpoint that
// simulates can be a block behind the one that gave the height, so it is
// retried at once a few times, then at the check interval: never with the
// growing backoff of a real failure, which would make the node later still.
func TestTooEarlyIsRetriedWithoutBackoff(t *testing.T) {
	p := newHeartbeatPacer(1000, time.Minute)
	sim := errors.New(`simulation refused, not broadcast: HTTP 400: {"code":9,"message":"heartbeat submitted too early"}`)
	for i := 0; i < maxEarlyRetries; i++ {
		if wait, ok := p.refusedEarly(sim); !ok || wait != heartbeatPoll {
			t.Fatalf("try %d: wait %s, early %v", i+1, wait, ok)
		}
	}
	for i := 0; i < 20; i++ {
		if wait, ok := p.refusedEarly(sim); !ok || wait != time.Minute {
			t.Fatalf("after the quick tries: wait %s, early %v, want the check interval", wait, ok)
		}
	}
	p.submitted(5000)
	if wait, _ := p.refusedEarly(sim); wait != heartbeatPoll {
		t.Fatal("a success did not clear the count")
	}
	for _, e := range []string{
		"failed in the block: code 9: heartbeat submitted too early", // cost a fee
		"simulation refused, not broadcast: insufficient funds",
	} {
		if _, ok := p.refusedEarly(errors.New(e)); ok {
			t.Errorf("not treated as a failure: %s", e)
		}
	}
}

// Where the chain keeps the minimum interval across a deregistration, the
// first heartbeat of a new registration is refused until the interval since
// the previous one has passed. The node knows when that was: it goes back to
// pacing by it and sends on time.
func TestANewRegistrationRefusedAsEarlyWaitsForTheOldInterval(t *testing.T) {
	p := newHeartbeatPacer(1000, time.Minute)
	now := time.Unix(1_700_000_000, 0)
	p.submitted(5000)
	p.registeredAt("5200", 5201)
	if due, _ := p.due(5201, "0", now); !due {
		t.Fatal("not tried at once")
	}
	p.refusedEarly(errors.New("simulation refused, not broadcast: heartbeat submitted too early"))
	p.registeredAt("5200", 5202) // the next check reads the same record
	if due, _ := p.due(5999, "0", now); due {
		t.Fatal("tried again before the interval since the previous heartbeat")
	}
	if due, _ := p.due(6000, "0", now); !due {
		t.Fatal("not due once the interval since the previous heartbeat has passed")
	}
}

// A chain that reports the last heartbeat of an earlier registration says when
// the next one is due: the node waits for that height and sends nothing early,
// whether or not it sent that heartbeat itself (a restart forgets it).
func TestACarriedHeartbeatIsPacedFromItsHeight(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	for _, sentHere := range []bool{false, true} {
		p := newHeartbeatPacer(1000, time.Minute)
		if sentHere {
			p.submitted(5000)
		}
		for _, h := range []int64{5201, 5999} {
			p.registeredAt("5200", h)
			if due, err := p.due(h, "5000", now); due || err != nil {
				t.Fatalf("sentHere=%v height %d: due=%v err=%v, want to wait", sentHere, h, due, err)
			}
		}
		if due, _ := p.due(6000, "5000", now); !due {
			t.Fatalf("sentHere=%v: not due at 6000", sentHere)
		}
	}
}

// The tip is used only close above the verified height: an endpoint naming a
// far one must not make a heartbeat look due.
func TestTheTipIsBelievedOnlyNearTheSyncedHeight(t *testing.T) {
	for _, c := range []struct{ synced, reported, want int64 }{
		{1000, 1003, 1003}, {1000, 1000 + maxAheadOfSynced, 1000 + maxAheadOfSynced},
		{1000, 1001 + maxAheadOfSynced, 1000}, {1000, 990, 1000}, {1000, 0, 1000}, {1000, -5, 1000},
	} {
		if got := nearSynced(c.synced, c.reported); got != c.want {
			t.Errorf("synced %d, reported %d: %d, want %d", c.synced, c.reported, got, c.want)
		}
	}
}

// The codespace and code decide when the chain gives them; the words are the
// fallback.
func TestTooEarlyIsReadFromTheChainCode(t *testing.T) {
	refused := func(codespace string, code uint32, msg string) error {
		return fmt.Errorf("simulation refused, not broadcast: %w", chaintx.NewRefusal(codespace, code, msg))
	}
	p := newHeartbeatPacer(1000, time.Minute)
	if _, ok := p.refusedEarly(refused("lightnode", 9, "reworded")); !ok {
		t.Error("lightnode code 9 not recognised")
	}
	if _, ok := p.refusedEarly(refused("sdk", 9, "unknown address")); ok {
		t.Error("code 9 of another module taken for too early")
	}
	if _, ok := p.refusedEarly(refused("lightnode", 4, "node not registered, not too early")); ok {
		t.Error("the words won over another lightnode code")
	}
}

// The chain marks a node inactive 100 blocks after its heartbeat was due:
// about four minutes at 2.5s a block. Passing failures that cost nothing must
// leave room for several tries inside that.
func TestFreeFailuresAreRetriedInsideTheGracePeriod(t *testing.T) {
	const grace = 100 * 2500 * time.Millisecond
	p := newHeartbeatPacer(1000, time.Minute)
	now := time.Unix(1_700_000_000, 0)
	free := errors.New("reading the account: context deadline exceeded")
	var total time.Duration
	tries := 0
	for total < grace {
		total += p.failed(now, free)
		tries++
	}
	if tries < 5 {
		t.Errorf("%d tries inside the grace period, want at least 5", tries)
	}
	// A transaction that reached the chain may have cost its fee: the first
	// pause stays the check interval.
	for _, e := range []string{
		"failed in the block: code 5: insufficient funds",
		"broadcast AB but not in a block after 1m0s",
	} {
		q := newHeartbeatPacer(1000, time.Minute)
		if w := q.failed(now, errors.New(e)); w != time.Minute {
			t.Errorf("%s: first pause %s, want the check interval", e, w)
		}
	}
}

// Governance can change the interval while nodes run. The node follows the
// chain's value, not the one written in config.toml when it was set up.
func TestThePacerFollowsTheChainsInterval(t *testing.T) {
	p := newHeartbeatPacer(1000, time.Minute)
	now := time.Unix(1_700_000_000, 0)
	if !p.setInterval("2000") || p.intervalBlocks != 2000 {
		t.Fatalf("interval %d after the chain said 2000", p.intervalBlocks)
	}
	if due, _ := p.due(6500, "5000", now); due {
		t.Fatal("due after 1500 blocks with a chain interval of 2000")
	}
	if due, _ := p.due(7000, "5000", now); !due {
		t.Fatal("not due after 2000 blocks")
	}
	if p.setInterval("2000") {
		t.Error("an unchanged interval reported as a change")
	}
	for _, bad := range []string{"", "junk", "0", "-1", "99", "1000000000"} {
		if p.setInterval(bad) || p.intervalBlocks != 2000 {
			t.Errorf("interval %q was believed (now %d)", bad, p.intervalBlocks)
		}
	}
	if !p.setInterval("1000") || p.intervalBlocks != 1000 {
		t.Error("a lower interval was not followed")
	}
}

// The interval is read at start, every few minutes, and at once when the chain
// calls a heartbeat too early; an endpoint that does not answer keeps the last
// value and is asked again at the next check.
func TestWhenTheIntervalIsRead(t *testing.T) {
	p := newHeartbeatPacer(1000, time.Minute)
	now := time.Unix(1_700_000_000, 0)
	if !p.intervalStale(now) {
		t.Fatal("not read at start")
	}
	p.intervalRead(now)
	if p.intervalStale(now.Add(time.Minute)) {
		t.Fatal("read again a minute later")
	}
	if !p.intervalStale(now.Add(intervalRefresh)) {
		t.Fatal("not read again after the refresh time")
	}
	p.intervalRead(now)
	p.refusedEarly(errors.New("simulation refused, not broadcast: heartbeat submitted too early"))
	if !p.intervalStale(now) {
		t.Fatal("not read again after a too-early refusal")
	}
}
