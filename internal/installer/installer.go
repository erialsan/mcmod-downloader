package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/erialsan/mcmod-downloader/internal/domain"
	"github.com/erialsan/mcmod-downloader/internal/jarmeta"
)

type DownloadFunc func(ctx context.Context, url string, w io.Writer, onProgress func(downloaded, total int64)) error

type StagedInstall struct {
	TempPath  string
	AssetName string
	SHA256    string
	Metadata  *domain.JARMetadata
	Warnings  []string
}

func (s *StagedInstall) Cleanup() {
	if s == nil || s.TempPath == "" {
		return
	}
	_ = os.Remove(s.TempPath)
	s.TempPath = ""
}

// Prepare downloads an asset to a temp file, computes its SHA-256, and validates JAR metadata.
func Prepare(ctx context.Context, asset domain.Asset, inst domain.Instance, dl DownloadFunc, onProgress func(int64, int64)) (*StagedInstall, error) {
	if dl == nil {
		return nil, errors.New("download function is nil")
	}
	safeName, err := sanitizeFileName(asset.Name)
	if err != nil {
		return nil, fmt.Errorf("invalid asset name: %w", err)
	}

	tmp, err := os.CreateTemp("", "mcmod-stage-*.jar")
	if err != nil {
		return nil, fmt.Errorf("create staging file: %w", err)
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	if err := dl(ctx, asset.DownloadURL, io.MultiWriter(tmp, hasher), onProgress); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("download %s: %w", safeName, err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close staging file: %w", err)
	}

	meta, err := jarmeta.Inspect(tmpPath)
	if err != nil {
		return nil, fmt.Errorf("inspect %s: %w", safeName, err)
	}
	warnings := jarmeta.CheckCompatibility(meta, inst)

	keep = true
	return &StagedInstall{
		TempPath:  tmpPath,
		AssetName: safeName,
		SHA256:    hex.EncodeToString(hasher.Sum(nil)),
		Metadata:  meta,
		Warnings:  warnings,
	}, nil
}

// Commit atomically installs a staged JAR into inst.ModsDir, preserving disabled state and replacing oldFileName.
func Commit(staged *StagedInstall, inst domain.Instance, oldFileName string) (string, error) {
	if staged == nil || staged.TempPath == "" {
		return "", errors.New("staged install is empty")
	}
	if inst.ModsDir == "" {
		return "", errors.New("instance mods directory is empty")
	}
	safeAsset, err := sanitizeFileName(staged.AssetName)
	if err != nil {
		return "", fmt.Errorf("invalid staged asset name: %w", err)
	}

	var oldBase string
	preserveDisabled := false
	if oldFileName != "" {
		safeOld, err := sanitizeFileName(oldFileName)
		if err != nil {
			return "", fmt.Errorf("invalid old file name: %w", err)
		}
		oldBase = strings.TrimSuffix(safeOld, ".disabled")
		if fileExists(filepath.Join(inst.ModsDir, oldBase+".disabled")) {
			preserveDisabled = true
		}
	}

	if err := os.MkdirAll(inst.ModsDir, 0o755); err != nil {
		return "", fmt.Errorf("create mods directory: %w", err)
	}

	targetName := safeAsset
	if preserveDisabled && !strings.HasSuffix(targetName, ".disabled") {
		targetName += ".disabled"
	}
	targetPath := filepath.Join(inst.ModsDir, targetName)

	tmpDst, err := os.CreateTemp(inst.ModsDir, ".mcmod-install-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create target temp file: %w", err)
	}
	tmpDstPath := tmpDst.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpDstPath)
		}
	}()

	src, err := os.Open(staged.TempPath)
	if err != nil {
		_ = tmpDst.Close()
		return "", fmt.Errorf("open staged file: %w", err)
	}
	_, copyErr := io.Copy(tmpDst, src)
	_ = src.Close()
	if copyErr != nil {
		_ = tmpDst.Close()
		return "", fmt.Errorf("copy staged file: %w", copyErr)
	}
	if err := tmpDst.Sync(); err != nil {
		_ = tmpDst.Close()
		return "", fmt.Errorf("sync target file: %w", err)
	}
	if err := tmpDst.Close(); err != nil {
		return "", fmt.Errorf("close target file: %w", err)
	}
	_ = os.Chmod(tmpDstPath, 0o644)

	if err := os.Rename(tmpDstPath, targetPath); err != nil {
		return "", fmt.Errorf("rename into mods dir: %w", err)
	}
	committed = true

	if oldBase != "" {
		for _, candidate := range []string{oldBase, oldBase + ".disabled"} {
			if candidate == targetName {
				continue
			}
			if err := os.Remove(filepath.Join(inst.ModsDir, candidate)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return targetName, fmt.Errorf("remove old file %s: %w", candidate, err)
			}
		}
	}

	staged.Cleanup()
	return targetName, nil
}

// Uninstall removes both enabled and .disabled variants of installedFileName inside inst.ModsDir.
func Uninstall(inst domain.Instance, installedFileName string) error {
	if inst.ModsDir == "" || installedFileName == "" {
		return nil
	}
	safeName, err := sanitizeFileName(installedFileName)
	if err != nil {
		return fmt.Errorf("invalid installed file name: %w", err)
	}
	base := strings.TrimSuffix(safeName, ".disabled")
	for _, name := range []string{base, base + ".disabled"} {
		if err := os.Remove(filepath.Join(inst.ModsDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// DetectFileState checks whether the installed mod exists on disk and whether it is disabled.
func DetectFileState(inst domain.Instance, installedFileName string) (exists bool, disabled bool, actualName string) {
	if inst.ModsDir == "" || installedFileName == "" {
		return false, false, ""
	}
	safeName, err := sanitizeFileName(installedFileName)
	if err != nil {
		return false, false, ""
	}

	base := strings.TrimSuffix(safeName, ".disabled")
	disabledName := base + ".disabled"

	first, firstDisabled := base, false
	second, secondDisabled := disabledName, true
	if strings.HasSuffix(safeName, ".disabled") {
		first, firstDisabled = disabledName, true
		second, secondDisabled = base, false
	}

	if fileExists(filepath.Join(inst.ModsDir, first)) {
		return true, firstDisabled, first
	}
	if fileExists(filepath.Join(inst.ModsDir, second)) {
		return true, secondDisabled, second
	}
	return false, false, ""
}

func sanitizeFileName(name string) (string, error) {
	if name == "" {
		return "", errors.New("filename is empty")
	}
	if strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("filename %q contains path separator", name)
	}
	base := filepath.Base(name)
	if base == "." || base == ".." || base != name {
		return "", fmt.Errorf("invalid filename %q", name)
	}
	return base, nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
