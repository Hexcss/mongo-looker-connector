package main

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaintenanceUsesPrivateFiles(t *testing.T) {
	dir := t.TempDir()
	put := func(name, value string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(name, path)
	}
	t.Setenv("MLC_CONTROL_MONGO_DATABASE", "mlc_gateway")
	put("MLC_CONTROL_MONGO_URI_FILE", "not-a-valid-uri-with-confidential-material")
	put("MLC_CONTROL_MONGO_KEY_FILE", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	put("MLC_OWNER_EMAIL_FILE", "confidential@example.test")
	t.Setenv("MLC_OWNER_PASSWORD_FILE", "")
	t.Setenv("MLC_NEXT_KEY_FILE", "")
	previous := os.Args
	t.Cleanup(func() { os.Args = previous })
	failure := func(want string, args ...string) {
		t.Helper()
		os.Args = append([]string{"gateway"}, args...)
		err := run(context.Background())
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "confidential") || strings.Contains(err.Error(), dir) {
			t.Fatalf("expected a redacted %q failure", want)
		}
	}
	failure("unknown gateway command", "recover-owner", "confidential")
	failure("MLC_OWNER_PASSWORD_FILE", "recover-owner")
	failure("MLC_OWNER_PASSWORD_FILE", "sanitize-restore")
	failure("MLC_NEXT_KEY_FILE", "rotate-key")
	put("MLC_NEXT_KEY_FILE", "confidential")
	failure("invalid key", "rotate-key")
	put("MLC_NEXT_KEY_FILE", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32))))
	put("MLC_OWNER_PASSWORD_FILE", "confidential-temporary-value")
	for _, command := range []string{"check-catalog", "recover-owner", "sanitize-restore", "rotate-key"} {
		failure(command+" failed", command)
	}
}

func TestReportingCommandRequiresSplitProxy(t *testing.T) {
	previous := os.Args
	t.Cleanup(func() { os.Args = previous })
	os.Args = []string{"gateway", "serve-reporting"}
	t.Setenv("PORT", "invalid")
	for _, tc := range []struct{ mode, upstream, standalone string }{
		{"", "https://gateway.run.app", ""},
		{"admin", "https://gateway.run.app", ""},
		{"reporting", "", ""},
		{"reporting", "https://gateway.run.app", "http://localhost"},
	} {
		t.Setenv("MLC_HOSTED_MODE", tc.mode)
		t.Setenv("MLC_HOSTED_GATEWAY", tc.upstream)
		t.Setenv("MLC_STANDALONE_UPSTREAM", tc.standalone)
		if err := run(context.Background()); err == nil || !strings.Contains(err.Error(), "reporting-only") {
			t.Fatalf("unsafe proxy startup: %v", err)
		}
	}
}

func TestStandaloneReportingCommandRejectsIncompatibleConfiguration(t *testing.T) {
	previous := os.Args
	t.Cleanup(func() { os.Args = previous })
	os.Args = []string{"gateway", "serve-standalone-reporting"}
	t.Setenv("PORT", "invalid")
	for _, tc := range []struct{ mode, upstream, standalone string }{
		{"", "", "http://gateway:8080"},
		{"admin", "", "http://gateway:8080"},
		{"reporting", "", ""},
		{"reporting", "https://gateway.run.app", "http://gateway:8080"},
	} {
		t.Setenv("MLC_HOSTED_MODE", tc.mode)
		t.Setenv("MLC_HOSTED_GATEWAY", tc.upstream)
		t.Setenv("MLC_STANDALONE_UPSTREAM", tc.standalone)
		if err := run(context.Background()); err == nil || !strings.Contains(err.Error(), "reporting-only") {
			t.Fatalf("unsafe standalone proxy startup: %v", err)
		}
	}
}
