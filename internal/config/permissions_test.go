package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveWritesTheConfigOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "home", "config.toml")
	if err := Save(path, DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("new config.toml mode %o, want 600", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(filepath.Dir(path)); fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("config dir mode %o is open to other users", fi.Mode().Perm())
	}

	// A file an earlier release left world-readable is tightened on save.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("existing config.toml mode %o after save, want 600", fi.Mode().Perm())
	}
}

func TestLoadTightensAnOpenConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("chain_id = \"qorechain-vladi\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("config.toml mode %o after start, want 600", fi.Mode().Perm())
	}
}
