package cli

import (
	"errors"
	"strings"
	"testing"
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
