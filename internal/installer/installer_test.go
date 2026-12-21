package installer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/erialsan/mcmod-downloader/internal/domain"
)

func makeValidFabricJARBytes(t *testing.T, id, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("fabric.mod.json")
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}
	_, err = w.Write([]byte(`{"id":"` + id + `","name":"` + id + `","version":"` + version + `","depends":{"minecraft":"1.21.x"}}`))
	if err != nil {
		t.Fatalf("write zip entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestPrepareCommitReplaceAndVerifySHA256(t *testing.T) {
	modsDir := filepath.Join(t.TempDir(), "mods")
	if err := os.MkdirAll(modsDir, 0o755); err != nil {
		t.Fatalf("mkdir mods: %v", err)
	}
	oldName := "sodium-fabric-0.5.0.jar"
	oldPath := filepath.Join(modsDir, oldName)
	if err := os.WriteFile(oldPath, []byte("old-jar"), 0o644); err != nil {
		t.Fatalf("write old jar: %v", err)
	}

	jarBytes := makeValidFabricJARBytes(t, "sodium", "0.6.0")
	wantSum := sha256.Sum256(jarBytes)
	wantHash := hex.EncodeToString(wantSum[:])

	inst := domain.Instance{
		ModsDir:   modsDir,
		Loader:    domain.LoaderFabric,
		MCVersion: "1.21.1",
	}
	asset := domain.Asset{
		Name:        "sodium-fabric-0.6.0.jar",
		DownloadURL: "https://example.invalid/sodium.jar",
	}

	var progressCalled bool
	dl := func(_ context.Context, _ string, w io.Writer, onProgress func(int64, int64)) error {
		n, err := w.Write(jarBytes)
		if onProgress != nil {
			onProgress(int64(n), int64(len(jarBytes)))
		}
		return err
	}

	staged, err := Prepare(context.Background(), asset, inst, dl, func(d, total int64) {
		if d == total && total > 0 {
			progressCalled = true
		}
	})
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}
	if !progressCalled {
		t.Fatalf("expected progress callback to be invoked")
	}
	if staged.SHA256 != wantHash {
		t.Fatalf("sha256 = %s, want %s", staged.SHA256, wantHash)
	}
	if len(staged.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", staged.Warnings)
	}

	installedName, err := Commit(staged, inst, oldName)
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if installedName != asset.Name {
		t.Fatalf("installedName = %q, want %q", installedName, asset.Name)
	}
	if _, err := os.Stat(oldPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected old jar removed, stat err = %v", err)
	}
	gotBytes, err := os.ReadFile(filepath.Join(modsDir, installedName))
	if err != nil {
		t.Fatalf("read installed jar: %v", err)
	}
	if !bytes.Equal(gotBytes, jarBytes) {
		t.Fatalf("installed jar bytes mismatch")
	}
}

func TestCommitPreservesDisabledState(t *testing.T) {
	modsDir := filepath.Join(t.TempDir(), "mods")
	if err := os.MkdirAll(modsDir, 0o755); err != nil {
		t.Fatalf("mkdir mods: %v", err)
	}
	oldDisabled := filepath.Join(modsDir, "mod-1.0.jar.disabled")
	if err := os.WriteFile(oldDisabled, []byte("old"), 0o644); err != nil {
		t.Fatalf("write old disabled jar: %v", err)
	}

	jarBytes := makeValidFabricJARBytes(t, "mod", "2.0")
	inst := domain.Instance{ModsDir: modsDir, Loader: domain.LoaderFabric, MCVersion: "1.21.1"}
	dl := func(_ context.Context, _ string, w io.Writer, _ func(int64, int64)) error {
		_, err := w.Write(jarBytes)
		return err
	}

	staged, err := Prepare(context.Background(), domain.Asset{Name: "mod-2.0.jar"}, inst, dl, nil)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}
	installedName, err := Commit(staged, inst, "mod-1.0.jar")
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if installedName != "mod-2.0.jar.disabled" {
		t.Fatalf("installedName = %q, want mod-2.0.jar.disabled", installedName)
	}
	if _, err := os.Stat(oldDisabled); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected old disabled file removed, err=%v", err)
	}
	exists, disabled, actual := DetectFileState(inst, "mod-2.0.jar")
	if !exists || !disabled || actual != "mod-2.0.jar.disabled" {
		t.Fatalf("DetectFileState = (%v, %v, %q), want (true, true, mod-2.0.jar.disabled)", exists, disabled, actual)
	}
}

func TestFailedDownloadLeavesOldJARUntouchedAndUninstall(t *testing.T) {
	modsDir := filepath.Join(t.TempDir(), "mods")
	if err := os.MkdirAll(modsDir, 0o755); err != nil {
		t.Fatalf("mkdir mods: %v", err)
	}
	oldPath := filepath.Join(modsDir, "existing.jar")
	if err := os.WriteFile(oldPath, []byte("keep-me"), 0o644); err != nil {
		t.Fatalf("write existing jar: %v", err)
	}

	inst := domain.Instance{ModsDir: modsDir, Loader: domain.LoaderFabric, MCVersion: "1.21.1"}
	failDL := func(_ context.Context, _ string, _ io.Writer, _ func(int64, int64)) error {
		return errors.New("network failure")
	}

	if _, err := Prepare(context.Background(), domain.Asset{Name: "new.jar"}, inst, failDL, nil); err == nil {
		t.Fatal("expected Prepare error on download failure")
	}
	if _, err := Prepare(context.Background(), domain.Asset{Name: "../evil.jar"}, inst, failDL, nil); err == nil {
		t.Fatal("expected Prepare error on path traversal name")
	}

	// Old JAR must remain untouched.
	data, err := os.ReadFile(oldPath)
	if err != nil || string(data) != "keep-me" {
		t.Fatalf("existing jar modified or missing: data=%q err=%v", string(data), err)
	}

	// DetectFileState + Uninstall.
	exists, disabled, actual := DetectFileState(inst, "existing.jar")
	if !exists || disabled || actual != "existing.jar" {
		t.Fatalf("DetectFileState = (%v, %v, %q)", exists, disabled, actual)
	}
	if err := Uninstall(inst, "existing.jar"); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	exists, _, _ = DetectFileState(inst, "existing.jar")
	if exists {
		t.Fatalf("expected existing.jar removed after Uninstall")
	}
	// Repeating Uninstall should succeed (ignores ErrNotExist).
	if err := Uninstall(inst, "existing.jar"); err != nil {
		t.Fatalf("second Uninstall should ignore ErrNotExist, got %v", err)
	}
}
