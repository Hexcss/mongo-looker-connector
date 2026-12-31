package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublisherAccount(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("OPERATOR_ACCOUNT", "publisher@example.org")
	t.Setenv("PROJECT_ID", "example-reviews")
	t.Setenv("MLC_REGISTRY_AUTH", "gcloud")
	fake := filepath.Join(dir, "gcloud")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(fake, []byte("#!/bin/sh\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(`test "$*" = "auth print-access-token --account=publisher@example.org --project=example-reviews --quiet" || exit 1
echo fixture-token`)
	if _, err := openStore(t.Context(), "example-reviews-registry", ""); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"exit 1", "echo", "echo 'not a token'"} {
		write(bad)
		if _, err := openStore(t.Context(), "example-reviews-registry", ""); err == nil {
			t.Fatal("must not fall back to another identity")
		}
	}
	write("echo fixture-token")
	t.Setenv("OPERATOR_ACCOUNT", "")
	if _, err := openStore(t.Context(), "example-reviews-registry", ""); err == nil {
		t.Fatal("missing account accepted")
	}
	if _, err := openStore(t.Context(), "", filepath.Join(dir, "local")); err != nil {
		t.Fatal("local store should not require cloud credentials")
	}
	t.Setenv("MLC_REGISTRY_AUTH", "unknown")
	if _, err := openStore(t.Context(), "example-reviews-registry", ""); err == nil {
		t.Fatal("unknown selection fell back to default credentials")
	}
}
