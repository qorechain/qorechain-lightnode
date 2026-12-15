package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

// Test vector for every verifier (publish-manifest.py, docs). The seed is
// bytes 0x01..0x20 and is public: it signs nothing real.
const (
	vectorSeedB64 = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA="
	vectorFile    = "testdata/manifest-vector-testnet.json"
	vectorSigFile = "testdata/manifest-vector-testnet.json.sig"
	vectorPubFile = "testdata/manifest-vector.pub"
)

func vectorKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	seed, err := base64.StdEncoding.DecodeString(vectorSeedB64)
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatal("bad vector seed")
	}
	for i, b := range seed {
		if b != byte(i+1) {
			t.Fatal("vector seed is not 0x01..0x20")
		}
	}
	return ed25519.NewKeyFromSeed(seed)
}

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestManifestVector(t *testing.T) {
	key := vectorKey(t)
	body := readFile(t, vectorFile)
	sig, err := manifestSign(key, "testnet", body)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSpace(string(readFile(t, vectorSigFile))); sig != want {
		t.Fatalf("signature %s, vector %s", sig, want)
	}
	pub := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	if want := strings.TrimSpace(string(readFile(t, vectorPubFile))); pub != want {
		t.Fatalf("public key %s, vector %s", pub, want)
	}
	if err := manifestVerify(pub, "testnet", body, readFile(t, vectorSigFile)); err != nil {
		t.Fatal(err)
	}
	// The signed message is the context, the network and the exact bytes.
	msg := manifestMessage("testnet", body)
	if !bytes.HasPrefix(msg, []byte("qorechain-chain-manifest-v1\ntestnet\n")) || !bytes.HasSuffix(msg, body) {
		t.Fatal("message layout")
	}
}

func TestManifestVerifyFailsClosed(t *testing.T) {
	key := vectorKey(t)
	pub := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	body := readFile(t, vectorFile)
	sig := readFile(t, vectorSigFile)
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
	otherPub := base64.StdEncoding.EncodeToString(other.Public().(ed25519.PublicKey))
	mainnetBody := bytes.Replace(bytes.Replace(body, []byte(`"testnet"`), []byte(`"mainnet"`), 1), []byte("qorechain-diana"), []byte("qorechain-vladi"), 1)
	mainnetSig, _ := manifestSign(key, "mainnet", mainnetBody)

	cases := map[string]error{
		"one byte changed":        manifestVerify(pub, "testnet", append(append([]byte{}, body[:len(body)-1]...), ' '), sig),
		"reformatted json":        manifestVerify(pub, "testnet", bytes.ReplaceAll(body, []byte("\n  "), []byte("\n    ")), sig),
		"other network":           manifestVerify(pub, "mainnet", body, sig),
		"other key":               manifestVerify(otherPub, "testnet", body, sig),
		"empty sig":               manifestVerify(pub, "testnet", body, nil),
		"garbage sig":             manifestVerify(pub, "testnet", body, []byte("not base64!")),
		"short sig":               manifestVerify(pub, "testnet", body, []byte(base64.StdEncoding.EncodeToString([]byte("short")))),
		"bad pubkey":              manifestVerify("AAAA", "testnet", body, sig),
		"empty manifest":          manifestVerify(pub, "testnet", nil, sig),
		"unknown network":         manifestVerify(pub, "devnet", body, sig),
		"mainnet sig on testnet":  manifestVerify(pub, "testnet", mainnetBody, []byte(mainnetSig)),
		"testnet json as mainnet": manifestVerify(pub, "mainnet", body, []byte(mainnetSig)),
	}
	for name, err := range cases {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := manifestVerify(pub, "mainnet", mainnetBody, []byte(mainnetSig)); err != nil {
		t.Errorf("valid mainnet manifest refused: %v", err)
	}
}

func TestManifestSignRefusesWrongContent(t *testing.T) {
	key := vectorKey(t)
	body := readFile(t, vectorFile)
	for name, c := range map[string]struct {
		net  string
		body []byte
	}{
		"network field differs": {"mainnet", body},
		"chain id differs":      {"testnet", bytes.Replace(body, []byte("qorechain-diana"), []byte("qorechain-vladi"), 1)},
		"not json":              {"testnet", []byte("hello")},
		"empty":                 {"testnet", nil},
		"unknown network":       {"devnet", body},
	} {
		if _, err := manifestSign(key, c.net, c.body); err == nil {
			t.Errorf("%s: signed", name)
		}
	}
}
