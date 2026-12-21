package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const appDirName = "mcmod-downloader"

// ResolveDir returns the application config directory, honoring override when non-empty.
func ResolveDir(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return filepath.Clean(trimmed), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(base, appDirName), nil
}
