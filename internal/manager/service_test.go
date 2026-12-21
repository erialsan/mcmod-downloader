package manager

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/domain"
)

type mockRelease struct {
	ID          int64       `json:"id"`
	TagName     string      `json:"tag_name"`
	Name        string      `json:"name"`
	Body        string      `json:"body"`
	HTMLURL     string      `json:"html_url"`
	Draft       bool        `json:"draft"`
	Prerelease  bool        `json:"prerelease"`
	PublishedAt time.Time   `json:"published_at"`
	Assets      []mockAsset `json:"assets"`
}

type mockAsset struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
	ContentType        string `json:"content_type"`
}

type mockGitHub struct {
	mu       sync.Mutex
	releases map[string][]mockRelease
	etags    map[string]string
	files    map[string][]byte
	hits     atomic.Int32
	hits304  atomic.Int32
	server   *httptest.Server
}

func newMockGitHub(t *testing.T) *mockGitHub {
	t.Helper()
	m := &mockGitHub{
		releases: map[string][]mockRelease{},
		etags:    map[string]string{},
		files:    map[string][]byte{},
	}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/download/") {
			key := strings.TrimPrefix(r.URL.Path, "/download/")
			m.mu.Lock()
			data, ok := m.files[key]
			m.mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/java-archive")
			_, _ = w.Write(data)
			return
		}

		// /repos/{owner}/{repo}/releases
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) == 4 && parts[0] == "repos" && parts[3] == "releases" {
			repoKey := strings.ToLower(parts[1] + "/" + parts[2])
			m.hits.Add(1)

			m.mu.Lock()
			rels, ok := m.releases[repoKey]
			etag := m.etags[repoKey]
			m.mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}

			w.Header().Set("X-RateLimit-Limit", "5000")
			w.Header().Set("X-RateLimit-Remaining", "4999")
			if etag != "" {
				w.Header().Set("ETag", etag)
				if r.Header.Get("If-None-Match") == etag {
					m.hits304.Add(1)
					w.WriteHeader(http.StatusNotModified)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rels)
			return
		}

		http.NotFound(w, r)
	}))
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockGitHub) setRepo(owner, repo, etag string, rels []mockRelease) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := strings.ToLower(owner + "/" + repo)
	m.releases[key] = rels
	m.etags[key] = etag
}

func (m *mockGitHub) putFile(path string, content []byte) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[path] = content
	return m.server.URL + "/download/" + path
}

func makeJAR(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func makeFabricJAR(t *testing.T, id, name, ver, mcRange string) []byte {
	t.Helper()
	return makeJAR(t, map[string]string{
		"fabric.mod.json": fmt.Sprintf(
			`{"id":%q,"name":%q,"version":%q,"depends":{"minecraft":%q}}`,
			id, name, ver, mcRange,
		),
	})
}

func makeForgeJAR(t *testing.T, id, name, ver, mcRange string) []byte {
	t.Helper()
	return makeJAR(t, map[string]string{
		"META-INF/mods.toml": fmt.Sprintf(
			"[[mods]]\nmodId = %q\ndisplayName = %q\nversion = %q\n\n[[dependencies.%s]]\nmodId = \"minecraft\"\nversionRange = %q\n",
			id, name, ver, id, mcRange,
		),
	})
}

func setupPrismAndService(t *testing.T, mock *mockGitHub) (*Service, domain.Instance) {
	t.Helper()
	root := t.TempDir()
	prismDir := filepath.Join(root, "prism")
	instDir := filepath.Join(prismDir, "instances", "fabric-1.21.1")
	modsDir := filepath.Join(instDir, "minecraft", "mods")
	if err := os.MkdirAll(modsDir, 0o755); err != nil {
		t.Fatalf("mkdir mods: %v", err)
	}
	if err := os.WriteFile(filepath.Join(instDir, "instance.cfg"), []byte("name=Fabric 1.21.1\n"), 0o644); err != nil {
		t.Fatalf("write instance.cfg: %v", err)
	}
	packJSON := `{"components":[{"uid":"net.minecraft","version":"1.21.1"},{"uid":"net.fabricmc.fabric-loader","version":"0.16.0"}]}`
	if err := os.WriteFile(filepath.Join(instDir, "mmc-pack.json"), []byte(packJSON), 0o644); err != nil {
		t.Fatalf("write mmc-pack.json: %v", err)
	}

	store := config.NewStore(filepath.Join(root, "cfg"))
	svc, err := NewService(store)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	svc.GitHub.BaseURL = mock.server.URL

	if err := svc.UpdateConfig(config.Config{PrismDataDir: prismDir}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}

	instances, err := svc.DiscoverInstances()
	if err != nil || len(instances) != 1 {
		t.Fatalf("DiscoverInstances = (%d, %v), want 1", len(instances), err)
	}
	return svc, instances[0]
}

func TestPreviewPrepareCommitAndDisabledDetection(t *testing.T) {
	mock := newMockGitHub(t)
	svc, inst := setupPrismAndService(t, mock)

	jarBytes := makeFabricJAR(t, "sodium", "Sodium", "0.6.0", "1.21.x")
	dlURL := mock.putFile("sodium-0.6.0.jar", jarBytes)
	mock.setRepo("CaffeineMC", "sodium", `"etag-1"`, []mockRelease{
		{
			ID:          1,
			TagName:     "mc1.21.1-0.6.0",
			Name:        "Sodium 0.6.0",
			Body:        "Initial 1.21.1 release",
			HTMLURL:     "https://github.com/CaffeineMC/sodium/releases/tag/mc1.21.1-0.6.0",
			PublishedAt: time.Now(),
			Assets: []mockAsset{
				{ID: 10, Name: "sodium-fabric-0.6.0+mc1.21.1.jar", BrowserDownloadURL: dlURL},
				{ID: 11, Name: "sodium-neoforge-0.6.0+mc1.21.1.jar", BrowserDownloadURL: dlURL},
			},
		},
	})

	ctx := context.Background()
	preview, err := svc.PreviewRepository(ctx, inst, "https://github.com/CaffeineMC/sodium", false, "")
	if err != nil {
		t.Fatalf("PreviewRepository: %v", err)
	}
	if preview.Match.Asset == nil || preview.Match.Asset.Name != "sodium-fabric-0.6.0+mc1.21.1.jar" {
		t.Fatalf("unexpected match asset: %+v", preview.Match.Asset)
	}
	if preview.SuggestedPattern != "sodium-fabric-*.jar" {
		t.Fatalf("SuggestedPattern = %q, want sodium-fabric-*.jar", preview.SuggestedPattern)
	}

	staged, err := svc.PrepareInstall(ctx, inst, *preview.Match.Asset, nil)
	if err != nil {
		t.Fatalf("PrepareInstall: %v", err)
	}
	if len(staged.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", staged.Warnings)
	}

	entry, err := svc.CommitInstall(inst, CommitRequest{
		Owner:        preview.Owner,
		Repo:         preview.Repo,
		AssetPattern: preview.SuggestedPattern,
		Release:      *preview.Match.Release,
		Staged:       staged,
	})
	if err != nil {
		t.Fatalf("CommitInstall: %v", err)
	}
	if entry.Status != domain.StatusUpToDate || entry.DisplayName != "Sodium" {
		t.Fatalf("unexpected entry: %+v", entry)
	}

	views := svc.ModsForInstance(inst)
	if len(views) != 1 || !views[0].FileExists || views[0].Disabled {
		t.Fatalf("unexpected ModsForInstance: %+v", views)
	}

	// Simulate Prism disabling the JAR on disk.
	oldPath := filepath.Join(inst.ModsDir, entry.InstalledFileName)
	if err := os.Rename(oldPath, oldPath+".disabled"); err != nil {
		t.Fatalf("rename to disabled: %v", err)
	}
	views = svc.ModsForInstance(inst)
	if !views[0].FileExists || !views[0].Disabled || views[0].ActualFileName != entry.InstalledFileName+".disabled" {
		t.Fatalf("disabled detection failed: %+v", views[0])
	}
}

func TestCheckUpdatesETag304AndStatuses(t *testing.T) {
	mock := newMockGitHub(t)
	svc, inst := setupPrismAndService(t, mock)
	ctx := context.Background()

	jarV1 := makeFabricJAR(t, "mod", "Mod", "1.0.0", "1.21.x")
	urlV1 := mock.putFile("mod-v1.jar", jarV1)

	// Install 3 mods: updatable, pinned, ambiguous.
	installMod := func(owner, repo, assetName, tag string, pinned bool) domain.ModEntry {
		mock.setRepo(owner, repo, `"etag-v1"`, []mockRelease{{
			TagName:     tag,
			PublishedAt: time.Now(),
			Assets:      []mockAsset{{ID: 1, Name: assetName, BrowserDownloadURL: urlV1}},
		}})
		prev, err := svc.PreviewRepository(ctx, inst, owner+"/"+repo, false, "")
		if err != nil {
			t.Fatalf("preview %s/%s: %v", owner, repo, err)
		}
		staged, err := svc.PrepareInstall(ctx, inst, *prev.Match.Asset, nil)
		if err != nil {
			t.Fatalf("prepare %s/%s: %v", owner, repo, err)
		}
		entry, err := svc.CommitInstall(inst, CommitRequest{
			Owner:   owner,
			Repo:    repo,
			Pinned:  pinned,
			Release: *prev.Match.Release,
			Staged:  staged,
		})
		if err != nil {
			t.Fatalf("commit %s/%s: %v", owner, repo, err)
		}
		return entry
	}

	eUpdate := installMod("org", "updatable", "updatable-fabric-1.0.0+mc1.21.1.jar", "v1.0.0", false)
	ePinned := installMod("org", "pinned", "pinned-fabric-1.0.0+mc1.21.1.jar", "v1.0.0", true)
	eAmbig := installMod("org", "ambig", "ambig-fabric-1.0.0+mc1.21.1.jar", "v1.0.0", false)

	// Bump updatable & pinned to v2.0.0 (new ETag), make ambig tied, keep ETag on second check.
	mock.setRepo("org", "updatable", `"etag-v2"`, []mockRelease{{
		TagName:     "v2.0.0",
		Body:        "Changelog v2",
		PublishedAt: time.Now(),
		Assets:      []mockAsset{{ID: 2, Name: "updatable-fabric-2.0.0+mc1.21.1.jar", BrowserDownloadURL: urlV1}},
	}})
	mock.setRepo("org", "pinned", `"etag-v2"`, []mockRelease{{
		TagName:     "v2.0.0",
		PublishedAt: time.Now(),
		Assets:      []mockAsset{{ID: 2, Name: "pinned-fabric-2.0.0+mc1.21.1.jar", BrowserDownloadURL: urlV1}},
	}})
	mock.setRepo("org", "ambig", `"etag-v2"`, []mockRelease{{
		TagName:     "v2.0.0",
		PublishedAt: time.Now(),
		Assets: []mockAsset{
			{ID: 2, Name: "ambig-full-fabric-2.0.0+mc1.21.1.jar", BrowserDownloadURL: urlV1},
			{ID: 3, Name: "ambig-lite-fabric-2.0.0+mc1.21.1.jar", BrowserDownloadURL: urlV1},
		},
	}})

	views, err := svc.CheckUpdates(ctx, inst)
	if err != nil {
		t.Fatalf("CheckUpdates #1: %v", err)
	}
	statusByID := map[string]domain.ModStatus{}
	for _, v := range views {
		statusByID[v.Entry.ID] = v.Entry.Status
	}
	if statusByID[eUpdate.ID] != domain.StatusUpdateAvailable {
		t.Fatalf("updatable status = %s, want update_available", statusByID[eUpdate.ID])
	}
	if statusByID[ePinned.ID] != domain.StatusPinned {
		t.Fatalf("pinned status = %s, want pinned", statusByID[ePinned.ID])
	}
	if statusByID[eAmbig.ID] != domain.StatusNeedsSelection {
		t.Fatalf("ambig status = %s, want needs_selection", statusByID[eAmbig.ID])
	}

	// Second check should hit 304 for all 3 repos.
	before304 := mock.hits304.Load()
	if _, err := svc.CheckUpdates(ctx, inst); err != nil {
		t.Fatalf("CheckUpdates #2: %v", err)
	}
	if got := mock.hits304.Load() - before304; got != 3 {
		t.Fatalf("expected 3 HTTP 304 cache hits, got %d", got)
	}
	if rl := svc.RateLimit(); !rl.Known || rl.Remaining != 4999 {
		t.Fatalf("unexpected rate limit: %+v", rl)
	}

	// Verify GetModReleases works for manual selection / release notes viewer.
	rels, match, err := svc.GetModReleases(ctx, inst, eUpdate.ID)
	if err != nil || len(rels) != 1 || match.Release == nil || match.Release.Body != "Changelog v2" {
		t.Fatalf("GetModReleases failed: rels=%d match=%+v err=%v", len(rels), match, err)
	}
}

func TestUpdateAllPreservesDisabledAndSkipsPinnedAndWarnings(t *testing.T) {
	mock := newMockGitHub(t)
	svc, inst := setupPrismAndService(t, mock)
	ctx := context.Background()

	goodV1 := makeFabricJAR(t, "good", "GoodMod", "1.0.0", "1.21.x")
	goodV2 := makeFabricJAR(t, "good", "GoodMod", "2.0.0", "1.21.x")
	warnV2 := makeForgeJAR(t, "badjar", "WarnMod", "2.0.0", "[1.20,1.21)")

	urlGoodV1 := mock.putFile("good-1.jar", goodV1)
	urlGoodV2 := mock.putFile("good-2.jar", goodV2)
	urlWarnV2 := mock.putFile("warn-2.jar", warnV2)

	install := func(owner, repo, display, assetName, url string, pinned bool) domain.ModEntry {
		mock.setRepo(owner, repo, `"e1"`, []mockRelease{{
			TagName:     "v1.0.0",
			PublishedAt: time.Now(),
			Assets:      []mockAsset{{ID: 1, Name: assetName, BrowserDownloadURL: url}},
		}})
		prev, err := svc.PreviewRepository(ctx, inst, owner+"/"+repo, false, "")
		if err != nil {
			t.Fatalf("preview: %v", err)
		}
		staged, err := svc.PrepareInstall(ctx, inst, *prev.Match.Asset, nil)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		e, err := svc.CommitInstall(inst, CommitRequest{
			Owner:       owner,
			Repo:        repo,
			DisplayName: display,
			Pinned:      pinned,
			Release:     *prev.Match.Release,
			Staged:      staged,
		})
		if err != nil {
			t.Fatalf("commit: %v", err)
		}
		return e
	}

	eGood := install("org", "good", "GoodMod", "good-fabric-1.0.0+mc1.21.1.jar", urlGoodV1, false)
	install("org", "pinned", "PinnedMod", "pinned-fabric-1.0.0+mc1.21.1.jar", urlGoodV1, true)
	install("org", "warn", "WarnMod", "warn-fabric-1.0.0+mc1.21.1.jar", urlGoodV1, false)

	// Disable GoodMod on disk before updating to verify .disabled preservation.
	oldGoodPath := filepath.Join(inst.ModsDir, eGood.InstalledFileName)
	if err := os.Rename(oldGoodPath, oldGoodPath+".disabled"); err != nil {
		t.Fatalf("disable good mod: %v", err)
	}

	mock.setRepo("org", "good", `"e2"`, []mockRelease{{
		TagName:     "v2.0.0",
		PublishedAt: time.Now(),
		Assets:      []mockAsset{{ID: 2, Name: "good-fabric-2.0.0+mc1.21.1.jar", BrowserDownloadURL: urlGoodV2}},
	}})
	mock.setRepo("org", "pinned", `"e2"`, []mockRelease{{
		TagName:     "v2.0.0",
		PublishedAt: time.Now(),
		Assets:      []mockAsset{{ID: 2, Name: "pinned-fabric-2.0.0+mc1.21.1.jar", BrowserDownloadURL: urlGoodV2}},
	}})
	// Filename claims fabric 1.21.1, but JAR metadata inside is Forge 1.20 -> triggers compatibility warnings!
	mock.setRepo("org", "warn", `"e2"`, []mockRelease{{
		TagName:     "v2.0.0",
		PublishedAt: time.Now(),
		Assets:      []mockAsset{{ID: 2, Name: "warn-fabric-2.0.0+mc1.21.1.jar", BrowserDownloadURL: urlWarnV2}},
	}})

	report, err := svc.UpdateAll(ctx, inst, nil)
	if err != nil {
		t.Fatalf("UpdateAll: %v", err)
	}
	if !slices.Equal(report.Updated, []string{"GoodMod"}) {
		t.Fatalf("Updated = %v, want [GoodMod]", report.Updated)
	}
	if !slices.Equal(report.SkippedPinned, []string{"PinnedMod"}) {
		t.Fatalf("SkippedPinned = %v, want [PinnedMod]", report.SkippedPinned)
	}
	if len(report.SkippedWarnings["WarnMod"]) == 0 {
		t.Fatalf("expected WarnMod in SkippedWarnings, got %+v", report.SkippedWarnings)
	}
	if len(report.Failed) != 0 {
		t.Fatalf("unexpected failures: %+v", report.Failed)
	}

	// Verify old GoodMod .disabled was replaced by new .disabled file.
	if _, err := os.Stat(oldGoodPath + ".disabled"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected old disabled good mod removed, stat err=%v", err)
	}
	newDisabledPath := filepath.Join(inst.ModsDir, "good-fabric-2.0.0+mc1.21.1.jar.disabled")
	if _, err := os.Stat(newDisabledPath); err != nil {
		t.Fatalf("expected new disabled good mod at %s: %v", newDisabledPath, err)
	}
}

func TestUpdateModWarningConfirmCommitWithoutRedownload(t *testing.T) {
	mock := newMockGitHub(t)
	svc, inst := setupPrismAndService(t, mock)
	ctx := context.Background()

	v1URL := mock.putFile("warnmod-1.jar", makeFabricJAR(t, "warnmod", "WarnMod", "1.0.0", "1.21.x"))
	v2URL := mock.putFile("warnmod-2.jar", makeForgeJAR(t, "warnmod", "WarnMod", "2.0.0", "[1.20,1.21)"))

	mock.setRepo("org", "warnmod", `"e1"`, []mockRelease{{
		TagName:     "v1.0.0",
		PublishedAt: time.Now(),
		Assets:      []mockAsset{{ID: 1, Name: "warnmod-fabric-1.0.0+mc1.21.1.jar", BrowserDownloadURL: v1URL}},
	}})
	prev, err := svc.PreviewRepository(ctx, inst, "org/warnmod", false, "")
	if err != nil {
		t.Fatalf("PreviewRepository: %v", err)
	}
	stagedV1, err := svc.PrepareInstall(ctx, inst, *prev.Match.Asset, nil)
	if err != nil {
		t.Fatalf("PrepareInstall v1: %v", err)
	}
	installed, err := svc.CommitInstall(inst, CommitRequest{
		Owner:   "org",
		Repo:    "warnmod",
		Release: *prev.Match.Release,
		Staged:  stagedV1,
	})
	if err != nil {
		t.Fatalf("CommitInstall v1: %v", err)
	}

	mock.setRepo("org", "warnmod", `"e2"`, []mockRelease{{
		TagName:     "v2.0.0",
		Body:        "v2 release notes",
		HTMLURL:     "https://github.com/org/warnmod/releases/tag/v2.0.0",
		PublishedAt: time.Now(),
		Assets:      []mockAsset{{ID: 2, Name: "warnmod-fabric-2.0.0+mc1.21.1.jar", BrowserDownloadURL: v2URL}},
	}})

	outcome, err := svc.UpdateMod(ctx, inst, installed.ID, false, nil)
	if err != nil {
		t.Fatalf("UpdateMod: %v", err)
	}
	if outcome.Updated || len(outcome.Warnings) == 0 || outcome.Staged == nil {
		t.Fatalf("expected staged warnings outcome, got %+v", outcome)
	}
	if outcome.Release == nil || outcome.Release.TagName != "v2.0.0" || outcome.Release.Body != "v2 release notes" {
		t.Fatalf("expected matched release in outcome, got %+v", outcome.Release)
	}

	hitsBeforeCommit := mock.hits.Load()
	committed, err := svc.CommitInstall(inst, CommitRequest{
		ModID:           outcome.Entry.ID,
		Owner:           outcome.Entry.RepoOwner,
		Repo:            outcome.Entry.RepoName,
		DisplayName:     outcome.Entry.DisplayName,
		AllowPrerelease: outcome.Entry.AllowPrerelease,
		Pinned:          outcome.Entry.Pinned,
		AssetPattern:    outcome.Entry.AssetPattern,
		Release:         *outcome.Release,
		Staged:          outcome.Staged,
	})
	if err != nil {
		t.Fatalf("CommitInstall after warning confirmation: %v", err)
	}
	if mock.hits.Load() != hitsBeforeCommit {
		t.Fatalf("expected no extra GitHub requests during confirm commit")
	}
	if committed.InstalledTag != "v2.0.0" || committed.LatestTag != "v2.0.0" || committed.LatestReleaseNotes != "v2 release notes" {
		t.Fatalf("unexpected committed entry: %+v", committed)
	}
}

func TestTogglesUninstallCustomDirsAndBlacklist(t *testing.T) {
	mock := newMockGitHub(t)
	svc, inst := setupPrismAndService(t, mock)
	ctx := context.Background()

	jar := makeFabricJAR(t, "lithium", "Lithium", "0.13.0", "1.21.x")
	dlURL := mock.putFile("lithium.jar", jar)
	mock.setRepo("CaffeineMC", "lithium", `"e1"`, []mockRelease{{
		TagName:     "mc1.21.1-0.13.0",
		PublishedAt: time.Now(),
		Assets:      []mockAsset{{ID: 1, Name: "lithium-fabric-0.13.0+mc1.21.1.jar", BrowserDownloadURL: dlURL}},
	}})

	prev, err := svc.PreviewRepository(ctx, inst, "CaffeineMC/lithium", false, "")
	if err != nil {
		t.Fatalf("PreviewRepository: %v", err)
	}
	staged, err := svc.PrepareInstall(ctx, inst, *prev.Match.Asset, nil)
	if err != nil {
		t.Fatalf("PrepareInstall: %v", err)
	}
	entry, err := svc.CommitInstall(inst, CommitRequest{
		Owner:   prev.Owner,
		Repo:    prev.Repo,
		Release: *prev.Match.Release,
		Staged:  staged,
	})
	if err != nil {
		t.Fatalf("CommitInstall: %v", err)
	}

	// TogglePin
	pinned, err := svc.TogglePin(inst.ID, entry.ID)
	if err != nil || !pinned.Pinned || pinned.Status != domain.StatusPinned {
		t.Fatalf("TogglePin on failed: %+v, %v", pinned, err)
	}
	unpinned, err := svc.TogglePin(inst.ID, entry.ID)
	if err != nil || unpinned.Pinned || unpinned.Status != domain.StatusUpToDate {
		t.Fatalf("TogglePin off failed: %+v, %v", unpinned, err)
	}

	// TogglePrerelease & UpdateAssetPattern
	pre, err := svc.TogglePrerelease(inst.ID, entry.ID)
	if err != nil || !pre.AllowPrerelease {
		t.Fatalf("TogglePrerelease failed: %+v, %v", pre, err)
	}
	pat, err := svc.UpdateAssetPattern(inst.ID, entry.ID, "lithium-fabric-*.jar")
	if err != nil || pat.AssetPattern != "lithium-fabric-*.jar" {
		t.Fatalf("UpdateAssetPattern failed: %+v, %v", pat, err)
	}

	// UninstallMod
	if err := svc.UninstallMod(inst, entry.ID); err != nil {
		t.Fatalf("UninstallMod: %v", err)
	}
	if len(svc.ModsForInstance(inst)) != 0 {
		t.Fatalf("expected 0 mods after UninstallMod")
	}

	// AddCustomDir & RemoveCustomDir
	customModsDir := filepath.Join(t.TempDir(), "custom-mods")
	if err := svc.AddCustomDir(config.CustomDirConfig{
		Name:      "Custom Server",
		ModsDir:   customModsDir,
		MCVersion: "1.21.1",
		Loader:    domain.LoaderNeoForge,
	}); err != nil {
		t.Fatalf("AddCustomDir: %v", err)
	}
	cfg := svc.Config()
	if len(cfg.CustomDirs) != 1 || cfg.CustomDirs[0].ID == "" {
		t.Fatalf("unexpected CustomDirs: %+v", cfg.CustomDirs)
	}
	instances, err := svc.DiscoverInstances()
	if err != nil || len(instances) != 2 {
		t.Fatalf("expected 2 instances after AddCustomDir, got %d (err=%v)", len(instances), err)
	}
	if err := svc.RemoveCustomDir(cfg.CustomDirs[0].ID); err != nil {
		t.Fatalf("RemoveCustomDir: %v", err)
	}
	if len(svc.Config().CustomDirs) != 0 {
		t.Fatalf("expected 0 custom dirs after remove")
	}

	// UpdateBlacklist & ResetBlacklist
	customBL := config.Blacklist{
		Version:         1,
		ExcludeKeywords: []string{"customkw"},
	}
	if err := svc.UpdateBlacklist(customBL); err != nil {
		t.Fatalf("UpdateBlacklist: %v", err)
	}
	if !slices.Equal(svc.Blacklist().ExcludeKeywords, []string{"customkw"}) {
		t.Fatalf("Blacklist not updated: %+v", svc.Blacklist())
	}
	resetBL, err := svc.ResetBlacklist()
	if err != nil {
		t.Fatalf("ResetBlacklist: %v", err)
	}
	if !slices.Contains(resetBL.ExcludeKeywords, "sources") || svc.BlacklistPath() == "" {
		t.Fatalf("ResetBlacklist unexpected result: %+v", resetBL)
	}
}
