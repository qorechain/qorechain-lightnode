package chaintx

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	qpqc "github.com/qorechain/qorechain-pqc/go"
)

// Shared vector, identical in every SDK language (qorechain-sdk
// release/v3.3.0, authenticator raw_spelling_test).
const (
	rawVectorCanonical = "test test test test test test test test test test test junk"
	rawVectorAddress   = "qor17w0adeg64ky0daxwd2ugyuneellmjgnxhkv37z"
	rawVectorPhrase    = "  TEST test  test\ttest test test test test test test test Junk "
	rawVectorRawHash   = "aabacea995b776b40bf515c3680669c93d6a3517f964baf3681227de63aa70af"
	rawVectorCanonHash = "496d22a541ab5e694f7d44b3b4bff765efdad1df463b11ffedab29aa453284cd"
)

func hashHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestRawSpellingSharedVector(t *testing.T) {
	// Every spelling is the same operator account. (The vector's address is
	// the SDK's unified, coin-type-60 account; the post-quantum derivation is
	// bound to whichever address it is given, so the hashes below hold.)
	want, err := OperatorKeyFromMnemonic(rawVectorCanonical)
	if err != nil {
		t.Fatal(err)
	}
	for _, phrase := range []string{rawVectorPhrase, rawVectorPhrase + "\n", rawVectorPhrase + "\r\n"} {
		k, err := OperatorKeyFromMnemonic(phrase)
		if err != nil {
			t.Fatalf("%q: %v", phrase, err)
		}
		if k.Address() != want.Address() {
			t.Fatalf("%q: address %s, want %s", phrase, k.Address(), want.Address())
		}
	}
	keys, err := PQCKeysFromMnemonic(rawVectorAddress, rawVectorPhrase+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if keys[0].Derivation != DerivationCanonical || hashHex(keys[0].Pub) != rawVectorCanonHash {
		t.Errorf("canonical key: %s %s", keys[0].Derivation, hashHex(keys[0].Pub))
	}
	if keys[1].Derivation != DerivationRawSpelling || hashHex(keys[1].Pub) != rawVectorRawHash {
		t.Errorf("raw-spelling key: %s %s", keys[1].Derivation, hashHex(keys[1].Pub))
	}
	// A canonical phrase gives no raw-spelling key: it would be the same one.
	canon, err := PQCKeysFromMnemonic(rawVectorAddress, rawVectorCanonical)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range canon {
		if k.Derivation == DerivationRawSpelling {
			t.Error("raw-spelling key derived from a canonical phrase")
		}
	}
	if hashHex(canon[0].Pub) != rawVectorCanonHash {
		t.Error("canonical phrase gives another canonical key")
	}
}

func TestCanonicalMnemonicRefusesTypos(t *testing.T) {
	for _, bad := range []string{
		"test test test test test test test test test test test test", // checksum
		"not a phrase",
		"",
	} {
		if _, err := CanonicalMnemonic(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestRotationToCanonical(t *testing.T) {
	keys, err := PQCKeysFromMnemonic(rawVectorAddress, rawVectorPhrase)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := MsgRotatePQCKeyTo("qorechain-diana", rawVectorAddress, keys[1], keys[0])
	if err != nil {
		t.Fatal(err)
	}
	if msg.TypeURL != TypeRotatePQCKey {
		t.Fatal(msg.TypeURL)
	}
	sb := RotationSignBytes("qorechain-diana", 1, rawVectorAddress, keys[1].Pub, keys[0].Pub)
	want := "qorechain-pqc-rotate-v1|qorechain-diana|1|" + rawVectorAddress + "|" + hex.EncodeToString(keys[1].Pub) + "|" + hex.EncodeToString(keys[0].Pub)
	if string(sb) != want {
		t.Fatal("rotation sign bytes differ from the chain's")
	}
	// Fields 4 and 5 are the old and the new signature over sb.
	f := decodeFields(t, msg.Value)
	if f[1] != rawVectorAddress || hashHex([]byte(f[2])) != rawVectorRawHash || hashHex([]byte(f[3])) != rawVectorCanonHash {
		t.Fatal("rotation fields")
	}
	if !qpqc.MLDSA87.Verify(keys[1].Pub, sb, []byte(f[4])) || !qpqc.MLDSA87.Verify(keys[0].Pub, sb, []byte(f[5])) {
		t.Fatal("rotation signatures do not verify")
	}
	if _, err := MsgRotatePQCKeyTo("qorechain-diana", rawVectorAddress, keys[0], keys[0]); err == nil {
		t.Fatal("rotation to the same key accepted")
	}
}

// decodeFields reads length-delimited fields 1..5 of a flat message.
func decodeFields(t *testing.T, b []byte) map[int]string {
	t.Helper()
	out := map[int]string{}
	for len(b) > 0 {
		tag, n := uvarint(b)
		b = b[n:]
		l, n := uvarint(b)
		b = b[n:]
		out[int(tag>>3)] = string(b[:l])
		b = b[l:]
	}
	return out
}

func uvarint(b []byte) (uint64, int) {
	var x uint64
	for i, c := range b {
		x |= uint64(c&0x7f) << (7 * i)
		if c < 0x80 {
			return x, i + 1
		}
	}
	return 0, 0
}

// Every key the node derives for a new registration or a rotation is bound
// to the account: the same words never give two accounts the same key.
func TestDerivedKeysAreBoundToTheAccount(t *testing.T) {
	a, err := PQCKeysFromMnemonic("qor1zqrl0sfczlu69jesn322c6elpy2tdw739xxmsw", rawVectorPhrase)
	if err != nil {
		t.Fatal(err)
	}
	b, err := PQCKeysFromMnemonic("qor1rpmztwm84k56e0v4juee8snfqsv0z97glc2n7k", rawVectorPhrase)
	if err != nil {
		t.Fatal(err)
	}
	for i := range a {
		if a[i].Derivation == DerivationLegacy {
			continue // never registered or rotated to; only recognised when already on the account
		}
		if hashHex(a[i].Pub) == hashHex(b[i].Pub) {
			t.Errorf("%s key is the same for two accounts", a[i].Derivation)
		}
	}
}
