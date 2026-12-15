package pqc

import (
	"golang.org/x/crypto/sha3"

	"github.com/cloudflare/circl/sign/mldsa/mldsa87"
)

// Key structure check: version 2 of the rule the chain applies to every new
// post-quantum key (switch pqc-key-structure-v2, from v3.3.0). A key that
// fails it is not one an honest key generation produces, and the chain
// refuses it. Checking it here means the node never generates, registers or
// rotates to such a key. ML-DSA-87 only: the node's keys are ML-DSA-87.
//
// t1 holds 8 polynomials of 256 coefficients, 10 bits each (FIPS 204
// SimpleBitPack, 4 per 5 bytes). Per polynomial:
//
//   - version 1: at least 64 coefficients in [64, 959];
//   - version 2: at least 64 coefficients in [64, 447] or [576, 959];
//
// and the ML-DSA-87 trivial forgery (c~ = H(mu || w1Encode(0)), z = 0, h = 0)
// must not verify for the probe message. For an honest key the chance of a
// refusal is below 2^-206.

const (
	keyStructureMinCoeffs = 64
	t1Lo                  = 64
	t1Hi                  = 1023 - 64
	bandLoA, bandHiA      = 64, 447
	bandLoB, bandHiB      = 576, 959
	rhoSize               = 32
	t1PolyBytes           = 256 * 10 / 8
	t1Polys               = 8

	cTildeSize  = 64
	zPolyBytes  = 256 * 20 / 8
	zPolys      = 7
	hintSize    = 75 + t1Polys
	w1PolyBytes = 256 * 4 / 8
)

// probeMessage is the chain's trivial forgery probe (pure ML-DSA, empty context).
var probeMessage = []byte("qorechain pqc key structure probe v2")

// HasWeakKeyStructure reports whether pub, an ML-DSA-87 public key, fails the
// chain's key structure rule (version 2, which includes version 1). A key of
// another size returns true: it is not a key this node can use.
func HasWeakKeyStructure(pub []byte) bool {
	if len(pub) != rhoSize+t1Polys*t1PolyBytes {
		return true
	}
	t1 := pub[rhoSize:]
	for p := 0; p < t1Polys; p++ {
		b := t1[p*t1PolyBytes : (p+1)*t1PolyBytes]
		mid, band := 0, 0
		for i := 0; i < t1PolyBytes; i += 5 {
			c := [4]int{
				int(b[i]) | int(b[i+1]&0x03)<<8,
				int(b[i+1]>>2) | int(b[i+2]&0x0f)<<6,
				int(b[i+2]>>4) | int(b[i+3]&0x3f)<<4,
				int(b[i+3]>>6) | int(b[i+4])<<2,
			}
			for _, v := range c {
				if v >= t1Lo && v <= t1Hi {
					mid++
				}
				if (v >= bandLoA && v <= bandHiA) || (v >= bandLoB && v <= bandHiB) {
					band++
				}
			}
		}
		if mid < keyStructureMinCoeffs || band < keyStructureMinCoeffs {
			return true
		}
	}
	return TrivialForgeryVerifies(pub)
}

// TrivialForgery builds the signature that verifies for msg whenever
// c * t1 * 2^13 has HighBits 0 for every challenge. Byte-identical to the
// chain's TrivialForgeryMLDSA87.
func TrivialForgery(pub, msg []byte) []byte {
	tr := shake256(64, pub)
	mu := shake256(64, tr, []byte{0, 0}, msg)
	cTilde := shake256(cTildeSize, mu, make([]byte, t1Polys*w1PolyBytes))
	sig := make([]byte, cTildeSize+zPolys*zPolyBytes+hintSize)
	copy(sig, cTilde)
	z := sig[cTildeSize : cTildeSize+zPolys*zPolyBytes]
	for i := 0; i < len(z); i += 5 {
		z[i+2] = 0x08
		z[i+4] = 0x80
	}
	return sig
}

// TrivialForgeryVerifies reports whether the trivial forgery verifies against
// pub for the probe message: such a key is forgeable by anyone.
func TrivialForgeryVerifies(pub []byte) bool {
	var pk mldsa87.PublicKey
	if len(pub) != mldsa87.PublicKeySize || pk.UnmarshalBinary(pub) != nil {
		return false
	}
	return mldsa87.Verify(&pk, probeMessage, nil, TrivialForgery(pub, probeMessage))
}

func shake256(n int, parts ...[]byte) []byte {
	h := sha3.NewShake256()
	for _, p := range parts {
		_, _ = h.Write(p)
	}
	out := make([]byte, n)
	_, _ = h.Read(out)
	return out
}

// WeakKeyMessage explains a refusal by the key structure rule.
const WeakKeyMessage = "this post-quantum key is not the shape an honest key generation produces (a polynomial has fewer than 64 of 256 coefficients in the expected range, or the key verifies a trivial forgery), and the chain refuses it. " +
	"Create a new node key with `keys create` (or derive one from the account's words with `keys add-operator --recover`)"
