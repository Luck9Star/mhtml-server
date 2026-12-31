package mhtmlbin

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Version is the pinned upstream mhtml version embedded at build time.
const Version = "0.8.0"

// Info describes the extracted, verified mhtml binary.
type Info struct {
	Path      string
	Version   string
	GZSHA256  string
	BinSHA256 string
}

// Extract verifies the embedded gzip archive against its pinned SHA-256,
// decompresses it into a private directory (0700) with 0500 permissions,
// verifies the on-disk binary SHA-256, and checks mhtml --version.
func Extract(cacheBaseDir string) (*Info, error) {
	if len(embeddedGZ) == 0 || expectedGZSHA256 == "" {
		return nil, fmt.Errorf("mhtml binary is not embedded for %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	// 1. Verify embedded .gz SHA-256 against pinned constant.
	gzSum := sha256.Sum256(embeddedGZ)
	gzHex := hex.EncodeToString(gzSum[:])
	if gzHex != expectedGZSHA256 {
		return nil, fmt.Errorf("embedded mhtml .gz SHA-256 mismatch: expected %s, got %s", expectedGZSHA256, gzHex)
	}

	// 2. Decompress in memory and compute binary SHA-256.
	gr, err := gzip.NewReader(bytes.NewReader(embeddedGZ))
	if err != nil {
		return nil, fmt.Errorf("open embedded mhtml gzip: %w", err)
	}
	binBytes, err := io.ReadAll(gr)
	closeErr := gr.Close()
	if err != nil {
		return nil, fmt.Errorf("decompress embedded mhtml: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close embedded mhtml gzip: %w", closeErr)
	}
	binSum := sha256.Sum256(binBytes)
	binHex := hex.EncodeToString(binSum[:])

	// 3. Prepare private cache directory (0700).
	baseDir := cacheBaseDir
	if baseDir == "" {
		if d, err := os.UserCacheDir(); err == nil && d != "" {
			baseDir = filepath.Join(d, "mhtml-server")
		} else {
			baseDir = filepath.Join(os.TempDir(), fmt.Sprintf("mhtml-server-%d", os.Getuid()))
		}
	}
	targetDir := filepath.Join(baseDir, "bin", Version+"-"+binHex[:12])
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return nil, fmt.Errorf("create mhtml cache dir: %w", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(targetDir, 0o700); err != nil {
			return nil, fmt.Errorf("chmod mhtml cache dir: %w", err)
		}
	}

	binName := "mhtml"
	if runtime.GOOS == "windows" {
		binName = "mhtml.exe"
	}
	targetPath := filepath.Join(targetDir, binName)

	// 4. Reuse cached binary only if its on-disk SHA-256 matches.
	if existingHex, err := fileSHA256(targetPath); err == nil && existingHex == binHex {
		if runtime.GOOS != "windows" {
			_ = os.Chmod(targetPath, 0o500)
		}
	} else {
		// Write atomically via temp file in same directory.
		tmpFile, err := os.CreateTemp(targetDir, "mhtml-*.tmp")
		if err != nil {
			return nil, fmt.Errorf("create temp mhtml binary: %w", err)
		}
		tmpPath := tmpFile.Name()
		cleanup := func() { _ = os.Remove(tmpPath) }

		if _, err := tmpFile.Write(binBytes); err != nil {
			_ = tmpFile.Close()
			cleanup()
			return nil, fmt.Errorf("write temp mhtml binary: %w", err)
		}
		if err := tmpFile.Close(); err != nil {
			cleanup()
			return nil, fmt.Errorf("close temp mhtml binary: %w", err)
		}
		if runtime.GOOS != "windows" {
			if err := os.Chmod(tmpPath, 0o500); err != nil {
				cleanup()
				return nil, fmt.Errorf("chmod temp mhtml binary: %w", err)
			}
		}
		// Verify written file before rename.
		writtenHex, err := fileSHA256(tmpPath)
		if err != nil || writtenHex != binHex {
			cleanup()
			return nil, fmt.Errorf("written mhtml binary SHA-256 verification failed: expected %s, got %s (err=%v)", binHex, writtenHex, err)
		}
		// On Windows, remove existing target before rename if present.
		if runtime.GOOS == "windows" {
			_ = os.Remove(targetPath)
		}
		if err := os.Rename(tmpPath, targetPath); err != nil {
			cleanup()
			return nil, fmt.Errorf("install mhtml binary: %w", err)
		}
	}

	// 5. Final on-disk SHA-256 verification before use.
	finalHex, err := fileSHA256(targetPath)
	if err != nil {
		return nil, fmt.Errorf("verify extracted mhtml binary: %w", err)
	}
	if finalHex != binHex {
		return nil, fmt.Errorf("extracted mhtml binary SHA-256 mismatch: expected %s, got %s", binHex, finalHex)
	}

	info := &Info{
		Path:      targetPath,
		Version:   Version,
		GZSHA256:  gzHex,
		BinSHA256: binHex,
	}

	if err := info.VerifyVersion(context.Background()); err != nil {
		return nil, err
	}

	return info, nil
}

// VerifyVersion executes "mhtml --version" and confirms it matches the pinned Version.
func (i *Info) VerifyVersion(ctx context.Context) error {
	if i == nil || i.Path == "" {
		return errors.New("mhtml binary info is nil")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, i.Path, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("run mhtml --version: %w (output: %s)", err, strings.TrimSpace(string(out)))
	}
	got := strings.TrimSpace(string(out))
	want := "mhtml " + i.Version
	if got != want {
		return fmt.Errorf("mhtml version mismatch: expected %q, got %q", want, got)
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
