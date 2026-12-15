package pqc

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// shapeKey builds an ML-DSA-87 public key, rho = 0..31, whose t1 coefficient
// j of polynomial p is f(p, j).
func shapeKey(f func(p, j int) int) []byte {
	pub := make([]byte, rhoSize+t1Polys*t1PolyBytes)
	for i := 0; i < rhoSize; i++ {
		pub[i] = byte(i)
	}
	for p := 0; p < t1Polys; p++ {
		b := pub[rhoSize+p*t1PolyBytes:]
		for i := 0; i < 256; i += 4 {
			c := [4]int{f(p, i), f(p, i+1), f(p, i+2), f(p, i+3)}
			o := i / 4 * 5
			b[o] = byte(c[0])
			b[o+1] = byte(c[0]>>8) | byte(c[1]<<2)
			b[o+2] = byte(c[1]>>6) | byte(c[2]<<4)
			b[o+3] = byte(c[2]>>4) | byte(c[3]<<6)
			b[o+4] = byte(c[3] >> 2)
		}
	}
	return pub
}

func b(v bool) int {
	if v {
		return 1
	}
	return 0
}

// The chain's forgeability table (core x/pqc/types key_structure_v2_test):
// every shape is refused except the three controls the chain accepts.
func TestKeyStructureChainTable(t *testing.T) {
	cases := []struct {
		name    string
		f       func(p, j int) int
		refused bool
	}{
		{"single coeff 1", func(p, j int) int { return b(j == 0) }, true},
		{"single coeff 31", func(p, j int) int { return 31 * b(j == 0) }, true},
		{"all 1023", func(p, j int) int { return 1023 }, true},
		{"0/1023 alternating", func(p, j int) int { return 1023 * b(j%2 == 1) }, true},
		{"all 1", func(p, j int) int { return 1 }, true},
		{"const 512", func(p, j int) int { return 512 }, true},
		{"const 511", func(p, j int) int { return 511 }, true},
		{"const 513", func(p, j int) int { return 513 }, true},
		{"511/512 mix", func(p, j int) int { return 511 + b((p+j)%3 == 0) }, true},
		{"512/513 mix", func(p, j int) int { return 512 + b(j%2 == 0) }, true},
		{"single coeff 32", func(p, j int) int { return 32 * b(j == 0) }, true},
		{"const 256 (control, accepted)", func(p, j int) int { return 256 }, false},
		{"512 with one zero (control, band refuses)", func(p, j int) int { return 512 * b(j != 17) }, true},
	}
	for _, c := range cases {
		if got := HasWeakKeyStructure(shapeKey(c.f)); got != c.refused {
			t.Errorf("%s: refused=%v, want %v", c.name, got, c.refused)
		}
	}
	for _, v := range []int{511, 512} {
		if !TrivialForgeryVerifies(shapeKey(func(int, int) int { return v })) {
			t.Errorf("const %d: the probe forgery should verify", v)
		}
	}
	if !HasWeakKeyStructure(make([]byte, 10)) {
		t.Error("a short key was accepted")
	}
}

// Band edges as in the chain's TestKeyStructureV2BandEdges.
func TestKeyStructureBandEdges(t *testing.T) {
	for _, c := range []struct {
		in, out, n int
		weak       bool
	}{
		{64, 512, 64, false}, {64, 512, 63, true},
		{447, 512, 64, false}, {448, 512, 255, true},
		{576, 512, 64, false}, {575, 512, 255, true},
		{959, 512, 64, false}, {960, 512, 255, true},
		{300, 0, 64, false}, {300, 1023, 63, true},
	} {
		pub := shapeKey(func(p, j int) int {
			if p != 3 {
				return 300
			}
			if j < c.n {
				return c.in
			}
			return c.out
		})
		// Only the counting rule here: the probe is checked elsewhere.
		got := HasWeakKeyStructure(pub)
		if got != c.weak && !(got && TrivialForgeryVerifies(pub)) {
			t.Errorf("%d x %d, rest %d: weak=%v, want %v", c.n, c.in, c.out, got, c.weak)
		}
	}
}

// The forgery bytes must equal the chain's TrivialForgeryMLDSA87 for the same
// key and message (hash taken from the chain's implementation).
func TestTrivialForgeryMatchesChain(t *testing.T) {
	sig := TrivialForgery(shapeKey(func(int, int) int { return 512 }), probeMessage)
	if len(sig) != 4627 {
		t.Fatalf("forgery is %d bytes, want 4627", len(sig))
	}
	h := sha256.Sum256(sig)
	if got := hex.EncodeToString(h[:]); got != chainForgeryHash {
		t.Fatalf("forgery hash %s, chain %s", got, chainForgeryHash)
	}
}

func TestGeneratedKeysPass(t *testing.T) {
	for i := 0; i < 50; i++ {
		pub, _, err := DilithiumKeygen()
		if err != nil {
			t.Fatal(err)
		}
		if HasWeakKeyStructure(pub) || TrivialForgeryVerifies(pub) {
			t.Fatal("generated key refused")
		}
	}
}
