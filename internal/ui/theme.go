package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

const envDefaultJPFont = "MCMOD_DEFAULT_JP_FONT"

// JPTheme wraps the default Fyne theme with a Japanese-capable font to prevent tofu glyphs.
type JPTheme struct {
	fyne.Theme
	fontRes  fyne.Resource
	fontPath string
}

// NewJPTheme resolves a Japanese font using override, MCMOD_DEFAULT_JP_FONT, OS discovery, or default fallback.
func NewJPTheme(fontPathOverride string) *JPTheme {
	return newJPTheme(fontPathOverride, os.Getenv(envDefaultJPFont), discoverOSJPFont)
}

func newJPTheme(fontPathOverride, envFontPath string, discover func() string) *JPTheme {
	base := theme.DefaultTheme()
	candidates := []string{
		strings.TrimSpace(fontPathOverride),
		strings.TrimSpace(envFontPath),
	}
	for _, p := range candidates {
		if res, clean := loadFontResource(p); res != nil {
			return &JPTheme{Theme: base, fontRes: res, fontPath: clean}
		}
	}
	if discover != nil {
		if p := strings.TrimSpace(discover()); p != "" {
			if res, clean := loadFontResource(p); res != nil {
				return &JPTheme{Theme: base, fontRes: res, fontPath: clean}
			}
		}
	}
	return &JPTheme{Theme: base}
}

func (t *JPTheme) Font(style fyne.TextStyle) fyne.Resource {
	if t.fontRes != nil {
		return t.fontRes
	}
	return t.Theme.Font(style)
}

// ResolvedFontPath returns the active Japanese font path, or empty when using the default theme font.
func (t *JPTheme) ResolvedFontPath() string {
	return t.fontPath
}

func loadFontResource(path string) (fyne.Resource, string) {
	if path == "" || !isSupportedFontExt(path) {
		return nil, ""
	}
	clean := filepath.Clean(path)
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return nil, ""
	}
	res, err := fyne.LoadResourceFromPath(clean)
	if err != nil {
		return nil, ""
	}
	return res, clean
}

func isSupportedFontExt(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".ttf" || ext == ".otf"
}

func discoverOSJPFont() string {
	switch runtime.GOOS {
	case "linux":
		if p := discoverLinuxFcList(); p != "" {
			return p
		}
		home, _ := os.UserHomeDir()
		dirs := []string{
			"/usr/share/fonts",
			"/usr/local/share/fonts",
		}
		if home != "" {
			dirs = append(dirs, filepath.Join(home, ".local", "share", "fonts"), filepath.Join(home, ".fonts"))
		}
		return findBestJPFontInDirs(dirs)
	case "windows":
		dirs := []string{`C:\Windows\Fonts`}
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			dirs = append(dirs, filepath.Join(localAppData, "Microsoft", "Windows", "Fonts"))
		}
		return findBestJPFontInDirs(dirs)
	case "darwin":
		dirs := []string{"/System/Library/Fonts", "/Library/Fonts"}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dirs = append(dirs, filepath.Join(home, "Library", "Fonts"))
		}
		return findBestJPFontInDirs(dirs)
	default:
		return ""
	}
}

func discoverLinuxFcList() string {
	if _, err := exec.LookPath("fc-list"); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "fc-list", ":lang=ja", "file").Output()
	if err != nil {
		return ""
	}

	var bestPath string
	bestRank := -1
	for _, line := range strings.Split(string(out), "\n") {
		raw, _, _ := strings.Cut(line, ":")
		p := strings.TrimSpace(raw)
		if p == "" || !isSupportedFontExt(p) {
			continue
		}
		rank := rankJPFont(p)
		if rank > bestRank {
			if _, clean := loadFontResource(p); clean != "" {
				bestRank = rank
				bestPath = clean
			}
		}
	}
	return bestPath
}

func findBestJPFontInDirs(dirs []string) string {
	var bestPath string
	bestRank := 0 // require a known JP font name match when scanning generic font directories
	for _, dir := range dirs {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !isSupportedFontExt(path) {
				return nil
			}
			rank := rankJPFont(path)
			if rank > bestRank {
				bestRank = rank
				bestPath = path
			}
			return nil
		})
	}
	return bestPath
}

func rankJPFont(path string) int {
	lower := strings.ToLower(filepath.Base(path))
	score := 0
	switch {
	case strings.Contains(lower, "migu"):
		score = 100
	case strings.Contains(lower, "ipag") || strings.Contains(lower, "ipaexg"):
		score = 90
	case strings.Contains(lower, "notosanscjkjp") || strings.Contains(lower, "notosansjp"):
		score = 85
	case strings.Contains(lower, "noto") && (strings.Contains(lower, "jp") || strings.Contains(lower, "cjk")):
		score = 80
	case strings.Contains(lower, "biz-ud") || strings.Contains(lower, "bizud"):
		score = 75
	case strings.Contains(lower, "hiragino") || strings.Contains(lower, "yu") || strings.Contains(lower, "meiryo") || strings.Contains(lower, "takao") || strings.Contains(lower, "vlgothic"):
		score = 60
	case strings.Contains(lower, "noto"):
		score = 40
	}
	if strings.Contains(lower, "regular") || strings.Contains(lower, "-r.") {
		score += 5
	}
	return score
}
