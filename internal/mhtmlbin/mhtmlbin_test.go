package mhtmlbin

import (
	"context"
	"os"
	"runtime"
	"testing"
)

func TestExtractAndVerify(t *testing.T) {
	info, err := Extract(t.TempDir())
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if info.Version != Version {
		t.Fatalf("expected version %q, got %q", Version, info.Version)
	}
	if len(info.BinSHA256) != 64 {
		t.Fatalf("expected 64-char sha256, got %q", info.BinSHA256)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(info.Path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o500 {
			t.Fatalf("expected 0500 perms, got %o", st.Mode().Perm())
		}
	}
	if err := info.VerifyVersion(context.Background()); err != nil {
		t.Fatalf("VerifyVersion failed: %v", err)
	}
}
