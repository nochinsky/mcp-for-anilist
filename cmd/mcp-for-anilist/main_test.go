package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToken(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())    // macOS
	t.Setenv("AppData", t.TempDir()) // Windows
	t.Setenv("ANILIST_TOKEN", "")
	if _, err := token(); err == nil || !strings.Contains(err.Error(), "no AniList token") {
		t.Errorf("no token: %v", err)
	}
	os.MkdirAll(filepath.Dir(tokenFile()), 0o700)
	os.WriteFile(tokenFile(), []byte("Bearer abc.def\r\nignored\n"), 0o600)
	if got, err := token(); got != "abc.def" || err != nil {
		t.Errorf("file: %q %v", got, err)
	}
	t.Setenv("ANILIST_TOKEN", " env-token ")
	if got, _ := token(); got != "env-token" {
		t.Errorf("the environment comes first: %q", got)
	}
}

func TestShellQuote(t *testing.T) {
	for path, want := range map[string]string{
		"/Users/kim/Library/Application Support/mcp-for-anilist/token": "'/Users/kim/Library/Application Support/mcp-for-anilist/token'",
		"/home/o'brien/token": `'/home/o'\''brien/token'`,
	} {
		if got := shellQuote(path); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestExpiry(t *testing.T) {
	// header.payload.signature, the payload {"aud":"1","exp":1798761600}
	if got := expiry("eyJhbGciOiJSUzI1NiJ9.eyJhdWQiOiIxIiwiZXhwIjoxNzk4NzYxNjAwfQ.c2ln"); got.Unix() != 1798761600 {
		t.Errorf("got %v", got)
	}
	for _, bad := range []string{"", "opaque-token", "a.b.c", "a.e30.c"} {
		if got := expiry(bad); !got.IsZero() {
			t.Errorf("%q: %v", bad, got)
		}
	}
}
