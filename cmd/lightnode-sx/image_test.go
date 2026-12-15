package main

import (
	"os"
	"strings"
	"testing"
)

// The SX image carries the pure-Go node and nothing else: no bundled
// qorechaind and no native libraries (the native signer has covered every
// transaction since 3.1.8, and a bundled chain binary drags in its native PQC
// library and its dependencies).
func TestImageHasNoBundledChainBinary(t *testing.T) {
	for _, f := range []string{"../../Dockerfile.sx", "../../Dockerfile.ux"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"qorechaind-v", "QORECHAIND_", "/opt/qorechaind", "*.so", "AS signer", "/root/.qorechaind"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s still contains %q", f, bad)
			}
		}
		if !strings.Contains(s, "CGO_ENABLED=0") {
			t.Errorf("%s: the node must be built without cgo", f)
		}
	}
	c, err := os.ReadFile("../../docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(c), "/root/.qorechaind") || strings.Contains(string(c), "QORECHAIND_PASSPHRASE") {
		t.Error("docker-compose.yml still mounts or configures a qorechaind keyring")
	}
}
