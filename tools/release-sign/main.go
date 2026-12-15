// Command release-sign makes and uses the light node release key.
//
//	release-sign keygen <seed-file>          new key: 32-byte seed (base64) to <seed-file>, mode 600; prints the public key
//	release-sign sign <network> <version> <SHA256SUMS> > SHA256SUMS.sig
//	release-sign verify <network> <version> <SHA256SUMS> <SHA256SUMS.sig>
//
// Chain release manifests (<net>/latest.json), with their own key (see manifest.go):
//
//	release-sign manifest-keygen <seed-file>                       new manifest key; prints the public key
//	release-sign manifest-sign <network> <latest.json> > latest.json.sig
//	release-sign manifest-verify <network> <latest.json> <latest.json.sig> <public-key-base64>
//
// manifest-sign reads the seed from QORE_CHAIN_MANIFEST_SIGNING_KEY (base64).
//
// sign reads the seed from QORE_RELEASE_SIGNING_KEY (base64). It is not part of
// any release build.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	"github.com/qorechain/qorechain-lightnode/internal/update"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "release-sign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: keygen <seed-file> | sign <network> <version> <SHA256SUMS> | verify <network> <version> <SHA256SUMS> <sig> | " +
			"manifest-keygen <seed-file> | manifest-sign <network> <latest.json> | manifest-verify <network> <latest.json> <sig> <public-key-base64>")
	}
	switch args[0] {
	case "keygen", "manifest-keygen":
		if len(args) != 2 {
			return fmt.Errorf("%s <seed-file>", args[0])
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(args[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := f.WriteString(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n"); err != nil {
			return err
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return nil
	case "manifest-sign":
		if len(args) != 3 {
			return fmt.Errorf("manifest-sign <network> <latest.json>")
		}
		seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("QORE_CHAIN_MANIFEST_SIGNING_KEY")))
		if err != nil || len(seed) != ed25519.SeedSize {
			return fmt.Errorf("QORE_CHAIN_MANIFEST_SIGNING_KEY must hold the base64 32-byte seed")
		}
		body, err := os.ReadFile(args[2])
		if err != nil {
			return err
		}
		sig, err := manifestSign(ed25519.NewKeyFromSeed(seed), args[1], body)
		if err != nil {
			return err
		}
		fmt.Println(sig)
		return nil
	case "manifest-verify":
		if len(args) != 5 {
			return fmt.Errorf("manifest-verify <network> <latest.json> <latest.json.sig> <public-key-base64>")
		}
		body, err := os.ReadFile(args[2])
		if err != nil {
			return err
		}
		sig, err := os.ReadFile(args[3])
		if err != nil {
			return fmt.Errorf("no manifest signature: %w", err)
		}
		if err := manifestVerify(args[4], args[1], body, sig); err != nil {
			return err
		}
		fmt.Println("OK: manifest signed by the pinned key")
		return nil
	case "sign":
		if len(args) != 4 {
			return fmt.Errorf("sign <network> <version> <SHA256SUMS>")
		}
		seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("QORE_RELEASE_SIGNING_KEY")))
		if err != nil || len(seed) != ed25519.SeedSize {
			return fmt.Errorf("QORE_RELEASE_SIGNING_KEY must hold the base64 32-byte seed")
		}
		sums, err := os.ReadFile(args[3])
		if err != nil {
			return err
		}
		sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), update.SignedMessage(args[1], args[2], sums))
		fmt.Println(base64.StdEncoding.EncodeToString(sig))
		return nil
	case "verify":
		if len(args) != 5 {
			return fmt.Errorf("verify <network> <version> <SHA256SUMS> <sig>")
		}
		sums, err := os.ReadFile(args[3])
		if err != nil {
			return err
		}
		sig, err := os.ReadFile(args[4])
		if err != nil {
			return err
		}
		if err := update.Verify(args[1], args[2], sums, sig); err != nil {
			return err
		}
		fmt.Println("OK: signed by a trusted release key")
		return nil
	}
	return fmt.Errorf("unknown command %q", args[0])
}
