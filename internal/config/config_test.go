package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/erialsan/mcmod-downloader/internal/domain"
)

func TestResolveDir(t *testing.T) {
	override, err := ResolveDir(" /tmp/custom-mcmod/ ")
	if err != nil {
		t.Fatalf("ResolveDir override: %v", err)
	}
	wantOverride := filepath.FromSlash("/tmp/custom-mcmod")
	if override != wantOverride {
		t.Fatalf("got %q, want %q", override, wantOverride)
	}

	def, err := ResolveDir("")
	if err != nil {
		t.Fatalf("ResolveDir default: %v", err)
	}
	if filepath.Base(def) != appDirName {
		t.Fatalf("got base %q, want %q", filepath.Base(def), appDirName)
	}
}

func TestBlacklistMatch(t *testing.T) {
	bl := DefaultBlacklist()
	bl.ExcludeRegex = []string{`(?i)-debug\d+\.jar$`}

	if err := bl.Validate(); err != nil {
		t.Fatalf("Validate valid blacklist: %v", err)
	}

	tests := []struct {
		name     string
		filename string
		excluded bool
		prefix   string
	}{
		{
			name:     "suffix match case insensitive",
			filename: "Sodium-Fabric-0.5.8-SOURCES.JAR",
			excluded: true,
			prefix:   "suffix:",
		},
		{
			name:     "suffix dev match",
			filename: "mod-1.0.0-dev.jar",
			excluded: true,
			prefix:   "suffix:",
		},
		{
			name:     "suffix predowngrade match",
			filename: "mod-1.0.0-predowngrade.jar",
			excluded: true,
			prefix:   "suffix:",
		},
		{
			name:     "keyword predowngrade match",
			filename: "predowngrade.jar",
			excluded: true,
			prefix:   "keyword:",
		},
		{
			name:     "token match api",
			filename: "architectury-api-9.2.14-fabric.jar",
			excluded: true,
			prefix:   "keyword:",
		},
		{
			name:     "token boundary does not block rapid with api",
			filename: "rapid.jar",
			excluded: false,
		},
		{
			name:     "token boundary does not block latest with test",
			filename: "latest-1.20.1.jar",
			excluded: false,
		},
		{
			name:     "token match with underscore and plus separators",
			filename: "mymod_1.20.1+DEOBF.jar",
			excluded: true,
			prefix:   "keyword:",
		},
		{
			name:     "token match with dot and space separators",
			filename: "mymod 1.0.unmapped.jar",
			excluded: true,
			prefix:   "keyword:",
		},
		{
			name:     "regex match",
			filename: "mymod-1.0-Debug42.jar",
			excluded: true,
			prefix:   "regex:",
		},
		{
			name:     "normal mod jar allowed",
			filename: "sodium-fabric-0.5.8+mc1.20.4.jar",
			excluded: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := bl.Match(tc.filename)
			if got != tc.excluded {
				t.Fatalf("Match(%q) = (%v, %q), want excluded=%v", tc.filename, got, reason, tc.excluded)
			}
			if tc.excluded && !strings.HasPrefix(reason, tc.prefix) {
				t.Fatalf("Match(%q) reason = %q, want prefix %q", tc.filename, reason, tc.prefix)
			}
		})
	}
}

func TestBlacklistMultiTokenKeyword(t *testing.T) {
	bl := &Blacklist{
		Version:         1,
		ExcludeKeywords: []string{"dev-shadow"},
	}
	if ok, _ := bl.Match("mod-1.0-dev-shadow.jar"); !ok {
		t.Fatal("expected dev-shadow to match mod-1.0-dev-shadow.jar")
	}
	if ok, _ := bl.Match("mod-1.0-devshadow.jar"); ok {
		t.Fatal("expected dev-shadow not to match mod-1.0-devshadow.jar")
	}
}

func TestBlacklistInvalidRegex(t *testing.T) {
	bl := DefaultBlacklist()
	bl.ExcludeRegex = []string{"[unclosed"}
	if err := bl.Validate(); err == nil {
		t.Fatal("expected error for invalid regex, got nil")
	}
}

func TestStoreSaveLoadAndDefaultBlacklist(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested-config")
	store := NewStore(dir)

	bl, err := store.LoadBlacklist()
	if err != nil {
		t.Fatalf("LoadBlacklist first run: %v", err)
	}
	if bl.Version != 1 || len(bl.ExcludeKeywords) == 0 || len(bl.ExcludeSuffixes) == 0 {
		t.Fatalf("unexpected default blacklist: %+v", bl)
	}
	if _, err := os.Stat(store.BlacklistPath()); err != nil {
		t.Fatalf("expected blacklist.json to exist at %s: %v", store.BlacklistPath(), err)
	}

	badBL := DefaultBlacklist()
	badBL.ExcludeRegex = []string{"(broken"}
	if err := store.SaveBlacklist(badBL); err == nil {
		t.Fatal("expected SaveBlacklist to reject invalid regex")
	}

	wantCfg := &Config{
		PrismDataDir: "/home/user/.local/share/PrismLauncher",
		CustomDirs: []CustomDirConfig{
			{
				ID:        "custom-1",
				Name:      "Test Server",
				ModsDir:   "/srv/mc/mods",
				MCVersion: "1.20.4",
				Loader:    domain.LoaderFabric,
			},
		},
		GitHubToken: "ghp_secret",
		FontPath:    "/usr/share/fonts/migu.ttf",
	}
	if err := store.SaveConfig(wantCfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	gotCfg, err := store.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if gotCfg.PrismDataDir != wantCfg.PrismDataDir || gotCfg.GitHubToken != wantCfg.GitHubToken || len(gotCfg.CustomDirs) != 1 || gotCfg.CustomDirs[0].Loader != domain.LoaderFabric {
		t.Fatalf("LoadConfig mismatch: got %+v, want %+v", gotCfg, wantCfg)
	}
	info, err := os.Stat(filepath.Join(dir, configFileName))
	if err != nil {
		t.Fatalf("stat config.json: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("config.json perm = %o, want 0600", perm)
		}
	}

	emptyState, err := store.LoadState()
	if err != nil {
		t.Fatalf("LoadState empty: %v", err)
	}
	if emptyState.ModsByInstance == nil {
		t.Fatal("expected non-nil ModsByInstance map")
	}

	now := time.Now().UTC().Truncate(time.Second)
	wantState := &State{
		ModsByInstance: map[string][]domain.ModEntry{
			"inst-1": {
				{
					ID:           "mod-1",
					RepoOwner:    "CaffeineMC",
					RepoName:     "sodium",
					InstalledTag: "mc1.20.4-0.5.8",
					InstalledAt:  now,
					Status:       domain.StatusUpToDate,
				},
			},
		},
	}
	if err := store.SaveState(wantState); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	gotState, err := store.LoadState()
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	mods := gotState.ModsByInstance["inst-1"]
	if len(mods) != 1 || mods[0].RepoName != "sodium" || !mods[0].InstalledAt.Equal(now) {
		t.Fatalf("LoadState mismatch: got %+v", gotState)
	}

	emptyCache, err := store.LoadETagCache()
	if err != nil {
		t.Fatalf("LoadETagCache empty: %v", err)
	}
	if emptyCache.Repos == nil {
		t.Fatal("expected non-nil Repos map")
	}

	wantCache := &ETagCache{
		Repos: map[string]ETagEntry{
			"CaffeineMC/sodium": {
				ETag:      `W/"abc123"`,
				UpdatedAt: now,
				Releases: []domain.Release{
					{
						ID:          42,
						TagName:     "mc1.20.4-0.5.8",
						PublishedAt: now,
						Assets: []domain.Asset{
							{ID: 7, Name: "sodium-fabric.jar", Size: 1024, DownloadURL: "https://example.com/sodium.jar"},
						},
					},
				},
			},
		},
	}
	if err := store.SaveETagCache(wantCache); err != nil {
		t.Fatalf("SaveETagCache: %v", err)
	}
	gotCache, err := store.LoadETagCache()
	if err != nil {
		t.Fatalf("LoadETagCache: %v", err)
	}
	entry, ok := gotCache.Repos["CaffeineMC/sodium"]
	if !ok || entry.ETag != `W/"abc123"` || len(entry.Releases) != 1 || len(entry.Releases[0].Assets) != 1 {
		t.Fatalf("LoadETagCache mismatch: got %+v", gotCache)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("leftover temp file found: %s", e.Name())
		}
	}
}
