package cli

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qorechain/qorechain-lightnode/internal/chaintx"
)

// A refusal at simulation spent nothing; a failure in a block was charged.
func TestKeyErrorHintFeeWording(t *testing.T) {
	sim := keyErrorHint(errors.New(`simulation refused, not broadcast: HTTP 500: {"code":231,"message":"PQC proof of possession does not verify"}`)).Error()
	if !strings.Contains(sim, "no fee was spent") {
		t.Errorf("simulation refusal: %s", sim)
	}
	blk := keyErrorHint(errors.New("failed in the block: code 231: PQC proof of possession does not verify")).Error()
	if strings.Contains(blk, "no fee") || !strings.Contains(blk, "fee was charged") {
		t.Errorf("block failure: %s", blk)
	}
	chk := keyErrorHint(errors.New("rejected by the chain: code 231: PQC proof of possession does not verify")).Error()
	if strings.Contains(chk, "fee was charged") || !strings.Contains(chk, "no fee was spent") {
		t.Errorf("mempool refusal: %s", chk)
	}
	for _, s := range []string{
		"simulation refused, not broadcast: code 232: PQC key was used by this account before",
		"failed in the block: code 230: PQC public key gives no post-quantum protection",
	} {
		got := keyErrorHint(errors.New(s)).Error()
		if strings.HasPrefix(s, "failed in the block") != strings.Contains(got, "fee was charged") {
			t.Errorf("%q: %s", s, got)
		}
	}
}

// pqc code 417 (pqc-key-unique-index, v3.3.0): the key belongs to another
// account. Refused in CheckTx and simulation, so no fee.
func TestKeyErrorHintKeyInUse(t *testing.T) {
	for _, s := range []string{
		"simulation refused, not broadcast: HTTP 500: {\"code\":417,\"message\":\"post-quantum public key already registered for another account\"}",
		"rejected by the chain: code 417: post-quantum public key already registered for another account",
	} {
		got := keyErrorHint(errors.New(s)).Error()
		if !strings.Contains(got, "already used by another account") || !strings.Contains(got, "keys create") || !strings.Contains(got, "no fee was spent") {
			t.Errorf("%q: %s", s, got)
		}
	}
}

// The refusal is recognised by the module's code even if its words change or
// are cut off, and not by the same number from another module.
func TestKeyErrorHintReadsTheChainCode(t *testing.T) {
	for code, want := range map[uint32]string{
		230: "refuses this post-quantum key", 231: "could not check that this node holds the key",
		232: "used this key before", 417: "already used by another account",
	} {
		err := fmt.Errorf("simulation refused, not broadcast: %w", chaintx.NewRefusal("pqc", code, "reworded"))
		if got := keyErrorHint(err).Error(); !strings.Contains(got, want) {
			t.Errorf("pqc %d: %s", code, got)
		}
		err = fmt.Errorf("simulation refused, not broadcast: %w", chaintx.NewRefusal("bank", code, "reworded"))
		if got := keyErrorHint(err).Error(); got != err.Error() {
			t.Errorf("bank %d explained as a key refusal: %s", code, got)
		}
	}
}
