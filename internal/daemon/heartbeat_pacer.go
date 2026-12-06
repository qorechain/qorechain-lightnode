package daemon

import (
	"fmt"
	"strconv"
	"time"
)

const (
	// minHeartbeatIntervalBlocks is the fewest blocks the node waits between
	// two heartbeats whatever interval_blocks says. A config set to 1 used to
	// submit one on every check.
	minHeartbeatIntervalBlocks = 100
	// minHeartbeatCheck is the shortest pause between two checks.
	minHeartbeatCheck = 10 * time.Second
	// maxHeartbeatBackoff caps the pause after failed submissions. It stays
	// well inside the chain's grace window so a transient failure does not
	// cost the node its active status.
	maxHeartbeatBackoff = 10 * time.Minute
)

// heartbeatPacer decides when a heartbeat is due. It trusts the chain's
// record of the last heartbeat only as far as it can check it: an unreadable
// record is refused rather than read as height 0, the node also remembers the
// height of its own last heartbeat, and failed submissions back off.
type heartbeatPacer struct {
	intervalBlocks int64
	check          time.Duration

	lastSubmitted int64     // height of the last heartbeat this process saw included
	failures      int       // consecutive failed submissions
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

// submitted records a heartbeat included at height h.
func (p *heartbeatPacer) submitted(h int64) {
	if h > p.lastSubmitted {
		p.lastSubmitted = h
	}
	p.failures = 0
	p.notBefore = time.Time{}
}

// failed records a failed submission and returns how long the node waits
// before the next attempt: the check interval, doubled per failure, capped.
func (p *heartbeatPacer) failed(now time.Time) time.Duration {
	p.failures++
	wait := p.check
	for i := 1; i < p.failures && wait < maxHeartbeatBackoff; i++ {
		wait *= 2
	}
	if wait > maxHeartbeatBackoff {
		wait = maxHeartbeatBackoff
	}
	p.notBefore = now.Add(wait)
	return wait
}
