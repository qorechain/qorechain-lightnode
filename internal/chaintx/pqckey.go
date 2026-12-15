package chaintx

import (
	"errors"
	"fmt"

	qpqc "github.com/qorechain/qorechain-pqc/go"
)

// Derivations of an account's post-quantum key from its words.
const (
	// DerivationCanonical ("adapter"), the SDK and wallet-adapter default and
	// what every new key is: seed = SHAKE-256("qorechain:pqc:v1|" + address +
	// "|" + canonical words, 32).
	DerivationCanonical = "adapter"
	// DerivationRawSpelling is the same over the words exactly as typed (case,
	// spacing, Unicode form untouched), which some wallets used before they put
	// the words in canonical form. The classical address is the same either
	// way. Such a key is only ever rotated away from.
	DerivationRawSpelling = "raw-spelling"
	// DerivationLegacy ("bridge"), the dashboard's older form:
	// seed = SHAKE-256(words, 32), not bound to the address.
	DerivationLegacy = "bridge"
)

// PQCKey is a Dilithium-5 (ML-DSA-87) keypair and how it was derived.
type PQCKey struct {
	Derivation string
	Pub, Priv  []byte
}

// Canonical reports whether the key is the one a new key should be.
func (k PQCKey) Canonical() bool { return k.Derivation == DerivationCanonical }

// PQCKeysFromMnemonic derives the post-quantum keys the ecosystem derives from
// an account's words, so a node can sign with, or rotate away from, the key a
// wallet already registered on the account. Byte-identical to qorechaind
// `tx pqc recover-key` and to the SDK (shared vectors in the tests).
//
// typed is the phrase as the operator entered it. The canonical key comes
// first; the raw-spelling and as-typed legacy keys are only added when the
// typed phrase is not already canonical.
func PQCKeysFromMnemonic(address, typed string) ([]PQCKey, error) {
	canonical, err := CanonicalMnemonic(typed)
	if err != nil {
		return nil, err
	}
	typed = AsTyped(typed)
	seeds := []struct{ name, input string }{
		{DerivationCanonical, "qorechain:pqc:v1|" + address + "|" + canonical},
	}
	if typed != canonical {
		seeds = append(seeds, struct{ name, input string }{DerivationRawSpelling, "qorechain:pqc:v1|" + address + "|" + typed})
	}
	seeds = append(seeds, struct{ name, input string }{DerivationLegacy, canonical})
	if typed != canonical {
		seeds = append(seeds, struct{ name, input string }{DerivationLegacy, typed})
	}
	out := make([]PQCKey, 0, len(seeds))
	for _, s := range seeds {
		pub, priv, err := qpqc.MLDSA87.KeygenFromSeed(qpqc.Shake256([]byte(s.input), 32))
		if err != nil {
			return nil, err
		}
		out = append(out, PQCKey{Derivation: s.name, Pub: pub, Priv: priv})
	}
	return out, nil
}

// RotationSignBytes are the bytes both the old and the new key sign for a
// MsgRotatePQCKey. The chain re-derives exactly these.
func RotationSignBytes(chainID string, algorithmID uint32, account string, oldPub, newPub []byte) []byte {
	return []byte(fmt.Sprintf("qorechain-pqc-rotate-v1|%s|%d|%s|%x|%x", chainID, algorithmID, account, oldPub, newPub))
}

// MsgRotatePQCKeyTo builds the rotation from old (the registered key) to
// newKey, signed by both. It must be sent by the account, hybrid-signed with
// the OLD key, which is still the registered one until the rotation lands.
func MsgRotatePQCKeyTo(chainID, sender string, old, newKey PQCKey) (Any, error) {
	if string(old.Pub) == string(newKey.Pub) {
		return Any{}, errors.New("the old and the new key are the same: nothing to rotate")
	}
	sb := RotationSignBytes(chainID, algorithmDilithium5, sender, old.Pub, newKey.Pub)
	oldSig, err := qpqc.MLDSA87.Sign(old.Priv, sb)
	if err != nil {
		return Any{}, fmt.Errorf("signing the rotation with the old key: %w", err)
	}
	newSig, err := qpqc.MLDSA87.Sign(newKey.Priv, sb)
	if err != nil {
		return Any{}, fmt.Errorf("signing the rotation with the new key: %w", err)
	}
	var b []byte
	b = putString(b, 1, sender)
	b = putBytes(b, 2, old.Pub)
	b = putBytes(b, 3, newKey.Pub)
	b = putBytes(b, 4, oldSig)
	b = putBytes(b, 5, newSig)
	return Any{TypeURL: TypeRotatePQCKey, Value: b}, nil
}
