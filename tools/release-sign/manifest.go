package main

// Chain release manifests (<net>/latest.json on download.qore.host).
//
// They are signed with their OWN Ed25519 key, never the light node release
// key: that one tells every light node which binary to install, and is kept to
// that one job.
//
// Signed message: "qorechain-chain-manifest-v1\n" + network + "\n" + the
// exact bytes of latest.json as published. The signature is one line of
// standard base64 in <net>/latest.json.sig. A verifier checks the bytes it
// downloaded, never re-serialised JSON, and refuses the manifest when the
// signature is missing, malformed or does not verify.

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ManifestContext is prepended to every signed manifest, so a manifest
// signature is never valid as anything else.
const ManifestContext = "qorechain-chain-manifest-v1"

// manifestChainIDs maps each release channel to the chain it serves.
var manifestChainIDs = map[string]string{
	"mainnet": "qorechain-vladi",
	"testnet": "qorechain-diana",
}

func manifestMessage(network string, body []byte) []byte {
	var b bytes.Buffer
	b.WriteString(ManifestContext + "\n" + network + "\n")
	b.Write(body)
	return b.Bytes()
}

// checkManifest refuses a manifest that is not JSON for this network: its
// "network" and "chainId" must name the channel it is published on.
func checkManifest(network string, body []byte) error {
	chainID, ok := manifestChainIDs[network]
	if !ok {
		return fmt.Errorf("network must be mainnet or testnet, not %q", network)
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return errors.New("the manifest is empty")
	}
	var m struct {
		Network string `json:"network"`
		ChainID string `json:"chainId"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return fmt.Errorf("the manifest is not JSON: %w", err)
	}
	if m.Network != network {
		return fmt.Errorf("the manifest says network %q, not %q", m.Network, network)
	}
	if m.ChainID != chainID {
		return fmt.Errorf("the manifest says chainId %q, not %q", m.ChainID, chainID)
	}
	return nil
}

// manifestSign returns the base64 signature of a manifest for network.
func manifestSign(key ed25519.PrivateKey, network string, body []byte) (string, error) {
	if err := checkManifest(network, body); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(key, manifestMessage(network, body))), nil
}

// manifestVerify checks sig (the .sig file's contents) over body against the
// pinned public key pubB64. Anything short of a valid signature is an error.
func manifestVerify(pubB64, network string, body, sig []byte) error {
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubB64))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("the pinned public key is not a base64 Ed25519 key")
	}
	if err := checkManifest(network, body); err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return errors.New("the manifest signature is missing or malformed")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), manifestMessage(network, body), raw) {
		return errors.New("the manifest signature does not verify against the pinned key")
	}
	return nil
}
