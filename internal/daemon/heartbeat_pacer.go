package daemon

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/qorechain/qorechain-lightnode/internal/chaintx"
)

const (
	// minHeartbeatIntervalBlocks is the fewest blocks the node waits between
	// two heartbeats whatever interval_blocks says. A config set to 1 used to
	// submit one on every check.
	minHeartbeatIntervalBlocks = 100
	// minHeartbeatCheck is the shortest pause between two checks.
	minHeartbeatCheck = 10 * time.Second
	// maxHeartbeatBackoff caps the pause after failed submissions, for a
	// failure that lasts (no funds, an endpoint that stays down).
	maxHeartbeatBackoff = 10 * time.Minute
	// heartbeatPoll is the pause between two checks right before the due
	// height.
	heartbeatPoll = time.Second
	// heartbeatBlockPace is the shortest block time the wait before the due
	// height allows for, not an estimate of the real one, which differs per
	// network and changes. Waiting this little per missing block lands before
	// the due height, and the next, shorter wait closes the rest.
	heartbeatBlockPace = 800 * time.Millisecond
	// maxHeartbeatIntervalBlocks is the largest chain interval believed: an
	// endpoint naming an absurd one would otherwise silence the node.
	maxHeartbeatIntervalBlocks = 100000
	// intervalRefresh is how often the chain's interval is read again.
	intervalRefresh = 5 * time.Minute
	// maxEarlyRetries is how often a heartbeat the simulation calls too early
	// is retried at once before the node goes back to the check interval.
	maxEarlyRetries = 10
	// maxAheadOfSynced is how far above the verified height a reported height
	// is still believed. Headers are synced every 5s, one block behind.
	maxAheadOfSynced = 30
)

// heartbeatPacer decides when a heartbeat is due. It trusts the chain's
// record of the last heartbeat only as far as it can check it: an unreadable
// record is refused rather than read as height 0, the node also remembers the
// height of its own last heartbeat, and failed submissions back off.
type heartbeatPacer struct {
	intervalBlocks int64
	check          time.Duration

	lastSubmitted int64     // height of the last heartbeat this process saw included
	previous      int64     // lastSubmitted under the registration before this one
	keepPrevious  bool      // the chain counts the interval from previous
	failures      int       // consecutive failed submissions
	early         int       // consecutive "too early" refusals retried at once
	intervalAt    time.Time // when the chain's interval was last read; zero: read it now
	notBefore     time.Time // no submission before this time (backoff)
}

func newHeartbeatPacer(intervalBlocks int64, check time.Duration) *heartbeatPacer {
	if intervalBlocks < minHeartbeatIntervalBlocks {
		intervalBlocks = minHeartbeatIntervalBlocks
	}
	if check < minHeartbeatCheck {
		check = minHeartbeatCheck
	}
	return &heartbeatPacer{intervalBlocks: intervalBlocks, check: check}
}

// due reports whether a heartbeat should be submitted at height h, given the
// chain's last_heartbeat field. An error means the record cannot be trusted.
func (p *heartbeatPacer) due(h int64, lastHeartbeat string, now time.Time) (bool, error) {
	last, err := strconv.ParseInt(lastHeartbeat, 10, 64)
	if err != nil || last < 0 {
		return false, fmt.Errorf("unreadable last_heartbeat %q", lastHeartbeat)
	}
	if last > h {
		return false, fmt.Errorf("last_heartbeat %d is above the synced height %d", last, h)
	}
	if p.lastSubmitted > last {
		last = p.lastSubmitted
	}
	if h-last < p.intervalBlocks {
		return false, nil
	}
	if now.Before(p.notBefore) {
		return false, nil
	}
	return true, nil
}

// nextCheck is how long to wait before looking again. Far from the due height
// it is the configured check interval; closer, the wait shrinks with the
// blocks left, so the heartbeat goes out as the due height is reached instead
// of up to a check interval after it. Lateness lowers the node's uptime and
// cannot be made up: the chain refuses a heartbeat sent early.
func (p *heartbeatPacer) nextCheck(h int64, lastHeartbeat string) time.Duration {
	last, err := strconv.ParseInt(lastHeartbeat, 10, 64)
	if err != nil || last < 0 || last > h {
		return p.check
	}
	if p.lastSubmitted > last {
		last = p.lastSubmitted
	}
	left := last + p.intervalBlocks - h
	if left <= 0 || left >= int64(p.check/heartbeatBlockPace) {
		return p.check
	}
	if wait := time.Duration(left) * heartbeatBlockPace; wait > heartbeatPoll {
		return wait
	}
	return heartbeatPoll
}

// refusedEarly handles a heartbeat the simulation called too early, which
// costs nothing, and returns the wait before the next try; false means err is
// something else. Where the interval also runs across a deregistration, the
// first heartbeat of a new registration is refused this way: the pacer then
// counts from the node's previous heartbeat again. Otherwise the endpoint that
// simulates is usually a block behind, which a few quick tries get past.
func (p *heartbeatPacer) refusedEarly(err error) (time.Duration, bool) {
	if !strings.Contains(err.Error(), "simulation refused") || !chaintx.TooEarly(err) {
		return 0, false
	}
	p.intervalAt = time.Time{} // the chain's interval may have changed
	if p.previous > p.lastSubmitted {
		p.lastSubmitted, p.keepPrevious = p.previous, true
	}
	if p.early >= maxEarlyRetries {
		return p.check, true
	}
	p.early++
	return heartbeatPoll, true
}

// intervalStale reports whether the chain's interval should be read again.
func (p *heartbeatPacer) intervalStale(now time.Time) bool {
	return p.intervalAt.IsZero() || now.Sub(p.intervalAt) >= intervalRefresh
}

// intervalRead records that the chain answered with its interval.
func (p *heartbeatPacer) intervalRead(now time.Time) { p.intervalAt = now }

// setInterval paces by the chain's heartbeat_interval and reports whether that
// is a change. Governance can change it at any time; interval_blocks in the
// config only serves until the chain has been asked. A value that cannot be
// right is ignored.
func (p *heartbeatPacer) setInterval(blocks string) bool {
	v, err := strconv.ParseInt(blocks, 10, 64)
	if err != nil || v < minHeartbeatIntervalBlocks || v > maxHeartbeatIntervalBlocks || v == p.intervalBlocks {
		return false
	}
	p.intervalBlocks = v
	return true
}

// nearSynced is the height to pace by: the one the endpoints report, when it
// is at or a little above the verified one, otherwise the verified one.
func nearSynced(synced, reported int64) int64 {
	if reported > synced && reported-synced <= maxAheadOfSynced {
		return reported
	}
	return synced
}

// registeredAt tells the pacer when the node's current registration was made,
// as the chain reports it at synced height h. A registration newer than the
// node's own last heartbeat starts with none: the next one is due at once
// instead of an interval after a heartbeat of the previous registration. A
// height that cannot be read, or lies above h, changes nothing.
func (p *heartbeatPacer) registeredAt(height string, h int64) {
	at, err := strconv.ParseInt(height, 10, 64)
	if err != nil || at > h {
		return
	}
	if at > p.lastSubmitted && p.lastSubmitted > 0 && !p.keepPrevious {
		p.previous, p.lastSubmitted = p.lastSubmitted, 0
	}
}

// awaitHeight polls until the light client has a height, so the first
// heartbeat check does not wait a whole check interval after start. It
// reports false when ctx ends first.
func awaitHeight(ctx context.Context, height func() int64, poll time.Duration) bool {
	for height() == 0 {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(poll):
		}
	}
	return true
}

// submitted records a heartbeat included at height h.
func (p *heartbeatPacer) submitted(h int64) {
	if h > p.lastSubmitted {
		p.lastSubmitted = h
	}
	p.previous, p.keepPrevious = 0, false
	p.failures = 0
	p.early = 0
	p.notBefore = time.Time{}
}

// failed records a failed submission and returns how long the node waits
// before the next attempt, doubled per failure and capped. One that may have
// cost a fee starts at the check interval. One that never reached a block, such
// as an endpoint that did not answer, starts at minHeartbeatCheck: the chain
// allows only 100 blocks past the due height before it marks the node inactive.
func (p *heartbeatPacer) failed(now time.Time, err error) time.Duration {
	p.failures++
	wait := minHeartbeatCheck
	if s := err.Error(); strings.Contains(s, "failed in the block") || strings.Contains(s, "not in a block") {
		wait = p.check
	}
	for i := 1; i < p.failures && wait < maxHeartbeatBackoff; i++ {
		wait *= 2
	}
	if wait > maxHeartbeatBackoff {
		wait = maxHeartbeatBackoff
	}
	p.notBefore = now.Add(wait)
	return wait
}
