package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/domain"
	"github.com/erialsan/mcmod-downloader/internal/manager"
)

func setupTestEnv(t *testing.T) (*App, domain.Instance, domain.ModEntry) {
	t.Helper()

	root := t.TempDir()
	prismDir := filepath.Join(root, "PrismLauncher")
	instDir := filepath.Join(prismDir, "instances", "Fabric121")
	modsDir := filepath.Join(instDir, "minecraft", "mods")
	if err := os.MkdirAll(modsDir, 0o755); err != nil {
		t.Fatalf("mkdir mods dir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(instDir, "instance.cfg"), []byte("name=Fabric 1.21.1\n"), 0o644); err != nil {
		t.Fatalf("write instance.cfg: %v", err)
	}
	mmcPack := `{
  "components": [
    {"uid": "net.minecraft", "version": "1.21.1"},
    {"uid": "net.fabricmc.fabric-loader", "version": "0.16.5"}
  ]
}`
	if err := os.WriteFile(filepath.Join(instDir, "mmc-pack.json"), []byte(mmcPack), 0o644); err != nil {
		t.Fatalf("write mmc-pack.json: %v", err)
	}

	jarName := "sodium-fabric-0.6.0+mc1.21.1.jar"
	if err := os.WriteFile(filepath.Join(modsDir, jarName), []byte("fake-jar"), 0o644); err != nil {
		t.Fatalf("write mod jar: %v", err)
	}

	cfgDir := filepath.Join(root, "config")
	store := config.NewStore(cfgDir)
	if err := store.SaveConfig(&config.Config{PrismDataDir: prismDir}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	instID := "prism:Fabric121"
	mod := domain.ModEntry{
		ID:                 "mod-1",
		RepoOwner:          "CaffeineMC",
		RepoName:           "sodium",
		DisplayName:        "Sodium",
		InstalledTag:       "mc1.21.1-0.6.0",
		InstalledAssetName: jarName,
		InstalledFileName:  jarName,
		InstalledSHA256:    "abc123",
		LatestTag:          "mc1.21.1-0.6.1",
		LatestReleaseNotes: "## 変更点\n- パフォーマンス改善",
		LatestReleaseURL:   "https://github.com/CaffeineMC/sodium/releases/tag/mc1.21.1-0.6.1",
		Status:             domain.StatusUpdateAvailable,
	}
	if err := store.SaveState(&config.State{
		ModsByInstance: map[string][]domain.ModEntry{
			instID: {mod},
		},
	}); err != nil {
		t.Fatalf("save state: %v", err)
	}

	svc, err := manager.NewService(store)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-RateLimit-Limit", "60")
		w.Header().Set("X-RateLimit-Remaining", "59")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"id":           1,
				"tag_name":     "mc1.21.1-0.6.1",
				"name":         "Sodium 0.6.1",
				"body":         "## 変更点\n- バグ修正",
				"html_url":     "https://github.com/CaffeineMC/sodium/releases/tag/mc1.21.1-0.6.1",
				"draft":        false,
				"prerelease":   false,
				"published_at": time.Now().UTC().Format(time.RFC3339),
				"assets": []map[string]any{
					{
						"id":                   10,
						"name":                 "sodium-fabric-0.6.1+mc1.21.1.jar",
						"size":                 1024,
						"browser_download_url": "https://example.invalid/sodium.jar",
					},
				},
			},
		})
	}))
	t.Cleanup(srv.Close)
	svc.GitHub.BaseURL = srv.URL

	fyneApp := test.NewApp()
	t.Cleanup(fyneApp.Quit)

	uiApp := NewApp(fyneApp, svc)
	t.Cleanup(uiApp.Close)

	inst, ok := uiApp.selectedInstance()
	if !ok {
		t.Fatalf("expected Prism instance to be discovered and selected")
	}
	return uiApp, inst, mod
}

func TestMainWindowAndModDisplay(t *testing.T) {
	uiApp, inst, _ := setupTestEnv(t)

	if len(uiApp.instances) != 1 {
		t.Fatalf("instances = %d, want 1", len(uiApp.instances))
	}
	if inst.Name != "Fabric 1.21.1" || inst.Loader != domain.LoaderFabric || inst.MCVersion != "1.21.1" {
		t.Fatalf("unexpected discovered instance: %+v", inst)
	}
	if len(uiApp.rightPane.views) != 1 {
		t.Fatalf("mod views = %d, want 1", len(uiApp.rightPane.views))
	}
	if got := uiApp.rightPane.views[0].Entry.DisplayName; got != "Sodium" {
		t.Fatalf("mod display name = %q, want Sodium", got)
	}
	if uiApp.Window().Content() == nil {
		t.Fatalf("window content is nil")
	}
}

func TestDialogsOpenWithoutPanic(t *testing.T) {
	uiApp, inst, mod := setupTestEnv(t)

	uiApp.showSettingsDialog()
	if overlays := uiApp.Window().Canvas().Overlays(); len(overlays.List()) == 0 {
		t.Fatalf("expected settings dialog overlay")
	}
	for _, o := range uiApp.Window().Canvas().Overlays().List() {
		o.Hide()
	}

	uiApp.showAddModDialog(inst)
	if overlays := uiApp.Window().Canvas().Overlays(); len(overlays.List()) == 0 {
		t.Fatalf("expected add mod dialog overlay")
	}
	for _, o := range uiApp.Window().Canvas().Overlays().List() {
		o.Hide()
	}

	uiApp.showAddCustomDirDialog()
	if overlays := uiApp.Window().Canvas().Overlays(); len(overlays.List()) == 0 {
		t.Fatalf("expected add custom dir dialog overlay")
	}
	for _, o := range uiApp.Window().Canvas().Overlays().List() {
		o.Hide()
	}

	uiApp.rightPane.showModDetailDialog(inst, uiApp.rightPane.views[0])
	if overlays := uiApp.Window().Canvas().Overlays(); len(overlays.List()) == 0 {
		t.Fatalf("expected mod detail dialog overlay")
	}
	for _, o := range uiApp.Window().Canvas().Overlays().List() {
		o.Hide()
	}

	uiApp.showReleaseDialog(inst, mod)
	if overlays := uiApp.Window().Canvas().Overlays(); len(overlays.List()) == 0 {
		t.Fatalf("expected release notes dialog overlay")
	}

	// Give the local httptest fetch goroutine a moment to settle via fyne.Do before cleanup.
	time.Sleep(100 * time.Millisecond)
	for _, o := range uiApp.Window().Canvas().Overlays().List() {
		o.Hide()
	}
}

func TestJPThemeResolutionAndFallback(t *testing.T) {
	fontPath := os.Getenv(envDefaultJPFont)
	if fontPath == "" {
		fontPath = filepath.Join(t.TempDir(), "test-jp.ttf")
		if err := os.WriteFile(fontPath, []byte("dummy-ttf-content"), 0o644); err != nil {
			t.Fatalf("write temp font: %v", err)
		}
	}

	t.Setenv(envDefaultJPFont, fontPath)
	loaded := NewJPTheme("")
	if loaded.ResolvedFontPath() != filepath.Clean(fontPath) {
		t.Fatalf("ResolvedFontPath() = %q, want %q", loaded.ResolvedFontPath(), filepath.Clean(fontPath))
	}
	for _, style := range []fyne.TextStyle{{}, {Bold: true}, {Italic: true}, {Monospace: true}} {
		if res := loaded.Font(style); res == nil || res.Name() != filepath.Base(fontPath) {
			t.Fatalf("Font(%+v) = %v, want %s", style, res, filepath.Base(fontPath))
		}
	}

	// Invalid override + invalid env + empty OS discovery must gracefully fall back to default theme.
	fallback := newJPTheme("/nonexistent/override.ttf", "/nonexistent/env.ttf", func() string { return "" })
	if fallback.ResolvedFontPath() != "" {
		t.Fatalf("fallback ResolvedFontPath() = %q, want empty", fallback.ResolvedFontPath())
	}
	wantDefault := theme.DefaultTheme().Font(fyne.TextStyle{})
	if got := fallback.Font(fyne.TextStyle{}); got != wantDefault {
		t.Fatalf("fallback Font() = %v, want default theme font %v", got, wantDefault)
	}
}
