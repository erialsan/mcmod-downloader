package matcher

import (
	"testing"
	"time"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/domain"
)

func TestMatchMultiLoaderNoForgeNeoForgeConfusion(t *testing.T) {
	bl := config.DefaultBlacklist()
	releases := []domain.Release{
		{
			TagName: "v1.0.0",
			Assets: []domain.Asset{
				{ID: 1, Name: "coolmod-fabric-1.21.1-1.0.0.jar"},
				{ID: 2, Name: "coolmod-forge-1.21.1-1.0.0.jar"},
				{ID: 3, Name: "coolmod-neoforge-1.21.1-1.0.0.jar"},
				{ID: 4, Name: "coolmod-neoforge-1.21.1-1.0.0-sources.jar"},
			},
		},
	}

	forgeInst := domain.Instance{Loader: domain.LoaderForge, MCVersion: "1.21.1"}
	res := Match(releases, forgeInst, bl, false, "")
	if res.Asset == nil || res.Asset.Name != "coolmod-forge-1.21.1-1.0.0.jar" {
		t.Fatalf("forge pick = %+v, want coolmod-forge-1.21.1-1.0.0.jar", res.Asset)
	}
	if !res.Confident {
		t.Fatalf("expected Confident=true for forge, got false (reason=%q)", res.Reason)
	}

	neoInst := domain.Instance{Loader: domain.LoaderNeoForge, MCVersion: "1.21.1"}
	resNeo := Match(releases, neoInst, bl, false, "")
	if resNeo.Asset == nil || resNeo.Asset.Name != "coolmod-neoforge-1.21.1-1.0.0.jar" {
		t.Fatalf("neoforge pick = %+v, want coolmod-neoforge-1.21.1-1.0.0.jar", resNeo.Asset)
	}
	if !resNeo.Confident {
		t.Fatalf("expected Confident=true for neoforge, got false")
	}

	quiltInst := domain.Instance{Loader: domain.LoaderQuilt, MCVersion: "1.21.1"}
	resQuilt := Match(releases, quiltInst, bl, false, "")
	if resQuilt.Asset == nil || resQuilt.Asset.Name != "coolmod-fabric-1.21.1-1.0.0.jar" {
		t.Fatalf("quilt pick = %+v, want fabric compat jar", resQuilt.Asset)
	}
	if !resQuilt.Confident {
		t.Fatalf("expected Confident=true for quilt+fabric, got false")
	}
}

func TestMatchMultiMCVersionPrefersMatchingOlderRelease(t *testing.T) {
	bl := config.DefaultBlacklist()
	now := time.Now()
	releases := []domain.Release{
		{
			TagName:     "v2.0.0-mc1.21.4",
			PublishedAt: now,
			Assets: []domain.Asset{
				{ID: 1, Name: "mod-fabric-2.0.0+mc1.21.4.jar"},
			},
		},
		{
			TagName:     "v1.9.0-mc1.21.1",
			PublishedAt: now.Add(-24 * time.Hour),
			Assets: []domain.Asset{
				{ID: 2, Name: "mod-fabric-1.9.0+mc1.21.1.jar"},
			},
		},
	}

	inst := domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.1"}
	res := Match(releases, inst, bl, false, "")
	if res.Release == nil || res.Release.TagName != "v1.9.0-mc1.21.1" {
		t.Fatalf("release = %+v, want v1.9.0-mc1.21.1", res.Release)
	}
	if res.Asset == nil || res.Asset.Name != "mod-fabric-1.9.0+mc1.21.1.jar" {
		t.Fatalf("asset = %+v", res.Asset)
	}
	if !res.Confident {
		t.Fatalf("expected Confident=true")
	}

	// Verify release tag hint when filename lacks MC version.
	tagOnlyReleases := []domain.Release{
		{
			TagName:     "v2.0.0-mc1.21.4",
			PublishedAt: now,
			Assets:      []domain.Asset{{ID: 1, Name: "mod-fabric-2.0.0.jar"}},
		},
		{
			TagName:     "v1.9.0-mc1.21.1",
			PublishedAt: now.Add(-time.Hour),
			Assets:      []domain.Asset{{ID: 2, Name: "mod-fabric-1.9.0.jar"}},
		},
	}
	tagRes := Match(tagOnlyReleases, inst, bl, false, "")
	if tagRes.Release == nil || tagRes.Release.TagName != "v1.9.0-mc1.21.1" {
		t.Fatalf("tag-only release = %+v, want v1.9.0-mc1.21.1", tagRes.Release)
	}
}

func TestMatchPrereleaseToggle(t *testing.T) {
	bl := config.DefaultBlacklist()
	now := time.Now()
	releases := []domain.Release{
		{
			TagName:     "v2.0.0-beta.1",
			Prerelease:  true,
			PublishedAt: now,
			Assets:      []domain.Asset{{ID: 1, Name: "mod-fabric-2.0.0-beta.1+mc1.21.1.jar"}},
		},
		{
			TagName:     "v1.0.0",
			PublishedAt: now.Add(-time.Hour),
			Assets:      []domain.Asset{{ID: 2, Name: "mod-fabric-1.0.0+mc1.21.1.jar"}},
		},
	}
	inst := domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.1"}

	stable := Match(releases, inst, bl, false, "")
	if stable.Release == nil || stable.Release.TagName != "v1.0.0" {
		t.Fatalf("allowPrerelease=false picked %+v, want v1.0.0", stable.Release)
	}

	pre := Match(releases, inst, bl, true, "")
	if pre.Release == nil || pre.Release.TagName != "v2.0.0-beta.1" {
		t.Fatalf("allowPrerelease=true picked %+v, want v2.0.0-beta.1", pre.Release)
	}
}

func TestMatchBlacklistFailsafe(t *testing.T) {
	bl := config.DefaultBlacklist() // contains "api" keyword
	releases := []domain.Release{
		{
			TagName: "0.100.0+1.21.1",
			Assets: []domain.Asset{
				{ID: 1, Name: "fabric-api-0.100.jar"},
				{ID: 2, Name: "fabric-api-0.100-sources.jar"},
			},
		},
	}
	inst := domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.1"}
	res := Match(releases, inst, bl, false, "")
	if !res.AllFiltered {
		t.Fatalf("expected AllFiltered=true, got false")
	}
	if res.Confident {
		t.Fatalf("expected Confident=false")
	}
	if res.Release == nil || res.Release.TagName != "0.100.0+1.21.1" {
		t.Fatalf("expected release preserved in failsafe, got %+v", res.Release)
	}
	if len(res.Candidates) != 2 {
		t.Fatalf("expected 2 excluded candidates, got %d", len(res.Candidates))
	}
	for _, c := range res.Candidates {
		if !c.Excluded {
			t.Fatalf("expected candidate %s to be marked Excluded", c.Asset.Name)
		}
	}
}

func TestMatchSavedPatternAndAmbiguityTie(t *testing.T) {
	bl := config.DefaultBlacklist()
	releases := []domain.Release{
		{
			TagName: "v1.0.0",
			Assets: []domain.Asset{
				{ID: 1, Name: "mod-full-1.21.1-fabric.jar"},
				{ID: 2, Name: "mod-lite-1.21.1-fabric.jar"},
			},
		},
	}
	inst := domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.1"}

	tied := Match(releases, inst, bl, false, "")
	if tied.Confident {
		t.Fatalf("expected Confident=false on tied assets")
	}

	overridden := Match(releases, inst, bl, false, "mod-lite-*.jar")
	if overridden.Asset == nil || overridden.Asset.Name != "mod-lite-1.21.1-fabric.jar" {
		t.Fatalf("saved pattern pick = %+v, want mod-lite-1.21.1-fabric.jar", overridden.Asset)
	}
	if !overridden.Confident {
		t.Fatalf("expected Confident=true with saved pattern override")
	}
}

func TestMatchPrefersLatestReleaseWhenNumberingChanges(t *testing.T) {
	bl := config.DefaultBlacklist()
	now := time.Now()
	inst := domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.1"}

	cases := []struct {
		name         string
		releases     []domain.Release
		savedPattern string
		wantTag      string
		wantAsset    string
	}{
		{
			name: "patch to minor numbering (1.21.1 -> 1.21)",
			releases: []domain.Release{
				{
					TagName:     "v2.0.0",
					PublishedAt: now,
					Assets:      []domain.Asset{{ID: 1, Name: "mod-fabric-2.0.0+1.21.jar"}},
				},
				{
					TagName:     "v1.0.0",
					PublishedAt: now.Add(-24 * time.Hour),
					Assets:      []domain.Asset{{ID: 2, Name: "mod-fabric-1.0.0+1.21.1.jar"}},
				},
			},
			wantTag:   "v2.0.0",
			wantAsset: "mod-fabric-2.0.0+1.21.jar",
		},
		{
			name: "mc version dropped from filename",
			releases: []domain.Release{
				{
					TagName:     "v2.0.0",
					PublishedAt: now,
					Assets:      []domain.Asset{{ID: 1, Name: "mod-fabric-2.0.0.jar"}},
				},
				{
					TagName:     "v1.0.0",
					PublishedAt: now.Add(-24 * time.Hour),
					Assets:      []domain.Asset{{ID: 2, Name: "mod-fabric-1.0.0+1.21.1.jar"}},
				},
			},
			wantTag:   "v2.0.0",
			wantAsset: "mod-fabric-2.0.0.jar",
		},
		{
			name: "mc version moved from filename to tag",
			releases: []domain.Release{
				{
					TagName:     "v2.0.0-mc1.21.1",
					PublishedAt: now,
					Assets:      []domain.Asset{{ID: 1, Name: "mod-fabric-2.0.0.jar"}},
				},
				{
					TagName:     "v1.0.0",
					PublishedAt: now.Add(-24 * time.Hour),
					Assets:      []domain.Asset{{ID: 2, Name: "mod-fabric-1.0.0+mc1.21.1.jar"}},
				},
			},
			wantTag:   "v2.0.0-mc1.21.1",
			wantAsset: "mod-fabric-2.0.0.jar",
		},
		{
			name: "filename convention changed despite savedPattern",
			releases: []domain.Release{
				{
					TagName:     "v2.0.0",
					PublishedAt: now,
					Assets:      []domain.Asset{{ID: 1, Name: "mod-2.0.0-fabric-1.21.1.jar"}},
				},
				{
					TagName:     "v1.0.0",
					PublishedAt: now.Add(-24 * time.Hour),
					Assets:      []domain.Asset{{ID: 2, Name: "mod-fabric-1.0.0+1.21.1.jar"}},
				},
			},
			savedPattern: "mod-fabric-*.jar",
			wantTag:      "v2.0.0",
			wantAsset:    "mod-2.0.0-fabric-1.21.1.jar",
		},
		{
			name: "unsorted releases still pick newest PublishedAt",
			releases: []domain.Release{
				{
					TagName:     "v1.0.0",
					PublishedAt: now.Add(-24 * time.Hour),
					Assets:      []domain.Asset{{ID: 2, Name: "mod-fabric-1.0.0+1.21.1.jar"}},
				},
				{
					TagName:     "v2.0.0",
					PublishedAt: now,
					Assets:      []domain.Asset{{ID: 1, Name: "mod-fabric-2.0.0.jar"}},
				},
			},
			wantTag:   "v2.0.0",
			wantAsset: "mod-fabric-2.0.0.jar",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Match(tc.releases, inst, bl, false, tc.savedPattern)
			if res.Release == nil || res.Release.TagName != tc.wantTag {
				t.Fatalf("release = %+v, want %s", res.Release, tc.wantTag)
			}
			if res.Asset == nil || res.Asset.Name != tc.wantAsset {
				t.Fatalf("asset = %+v, want %s", res.Asset, tc.wantAsset)
			}
			if !res.Confident {
				t.Fatalf("expected Confident=true, got false (reason=%q)", res.Reason)
			}
		})
	}
}

func TestMatchYearBasedMCVersionAndAllConflictingFallback(t *testing.T) {
	bl := config.DefaultBlacklist()
	now := time.Now()
	releases := []domain.Release{
		{
			TagName:     "mc26.1-2.0.0",
			PublishedAt: now,
			Assets:      []domain.Asset{{ID: 1, Name: "mod-fabric-2.0.0+mc26.1.jar"}},
		},
		{
			TagName:     "mc1.21.11-1.9.0",
			PublishedAt: now.Add(-24 * time.Hour),
			Assets:      []domain.Asset{{ID: 2, Name: "mod-fabric-1.9.0+mc1.21.11.jar"}},
		},
	}

	res26 := Match(releases, domain.Instance{Loader: domain.LoaderFabric, MCVersion: "26.1"}, bl, false, "")
	if res26.Release == nil || res26.Release.TagName != "mc26.1-2.0.0" || !res26.Confident {
		t.Fatalf("MC 26.1 pick = (%+v, confident=%v), want mc26.1-2.0.0 confident", res26.Release, res26.Confident)
	}

	res121 := Match(releases, domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.11"}, bl, false, "")
	if res121.Release == nil || res121.Release.TagName != "mc1.21.11-1.9.0" || !res121.Confident {
		t.Fatalf("MC 1.21.11 pick = (%+v, confident=%v), want mc1.21.11-1.9.0 confident", res121.Release, res121.Confident)
	}

	// When every release conflicts, fall back to the latest release with Confident=false.
	resFallback := Match(releases, domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.20.4"}, bl, false, "")
	if resFallback.Release == nil || resFallback.Release.TagName != "mc26.1-2.0.0" || resFallback.Confident {
		t.Fatalf("all-conflicting fallback = (%+v, confident=%v), want mc26.1-2.0.0 unconfident", resFallback.Release, resFallback.Confident)
	}
}

func TestMatchModVersionNotMistakenForMCVersion(t *testing.T) {
	bl := config.DefaultBlacklist()
	now := time.Now()
	inst := domain.Instance{Loader: domain.LoaderForge, MCVersion: "1.7.10"}

	// e.g. GTNH Backhand: mod version 1.9.2 on MC 1.7.10 must not trigger mc-conflict:1.9.2.
	releases := []domain.Release{
		{
			TagName:     "1.9.2",
			Name:        "1.9.2",
			PublishedAt: now,
			Assets: []domain.Asset{
				{ID: 1, Name: "backhand-1.9.2.jar"},
				{ID: 2, Name: "backhand-1.9.2-api.jar"},
				{ID: 3, Name: "backhand-1.9.2-dev.jar"},
				{ID: 4, Name: "backhand-1.9.2-sources.jar"},
			},
		},
		{
			TagName:     "1.7.10",
			Name:        "1.7.10",
			PublishedAt: now.Add(-48 * time.Hour),
			Assets: []domain.Asset{
				{ID: 5, Name: "backhand-1.7.10.jar"},
			},
		},
	}

	res := Match(releases, inst, bl, false, "")
	if res.Release == nil || res.Release.TagName != "1.9.2" {
		t.Fatalf("release = %+v, want 1.9.2", res.Release)
	}
	if res.Asset == nil || res.Asset.Name != "backhand-1.9.2.jar" {
		t.Fatalf("asset = %+v, want backhand-1.9.2.jar", res.Asset)
	}
	if !res.Confident {
		t.Fatalf("expected Confident=true, got false (reason=%q)", res.Reason)
	}

	// Explicit mc prefix still matches MC version while ignoring the release's mod version.
	mcPrefixed := []domain.Release{
		{
			TagName:     "1.12.2",
			PublishedAt: now,
			Assets:      []domain.Asset{{ID: 1, Name: "falsepatternlib-mc1.7.10-1.12.2.jar"}},
		},
	}
	res17 := Match(mcPrefixed, inst, bl, false, "")
	if !res17.Confident || res17.Asset == nil || res17.Asset.Name != "falsepatternlib-mc1.7.10-1.12.2.jar" {
		t.Fatalf("mc1.7.10 pick on 1.7.10 = (%+v, confident=%v, reason=%q)", res17.Asset, res17.Confident, res17.Reason)
	}
	res112 := Match(mcPrefixed, domain.Instance{Loader: domain.LoaderForge, MCVersion: "1.12.2"}, bl, false, "")
	if res112.Confident {
		t.Fatalf("expected Confident=false for mc1.7.10 jar on MC 1.12.2, got true (reason=%q)", res112.Reason)
	}
}

func TestSuggestPattern(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"sodium-fabric-0.6.0+mc1.21.1.jar", "sodium-fabric-*.jar"},
		{"lithium-mc1.21.1-0.13.1-fabric.jar", "lithium-*-fabric.jar"},
		{"fabric-api-0.100.4+1.21.jar", "fabric-api-*.jar"},
		{"modmenu-11.0.2.jar", "modmenu-*.jar"},
		{"mod-v2.1.0-alpha.3-forge.jar", "mod-*-forge.jar"},
	}

	for _, tc := range cases {
		if got := SuggestPattern(tc.in); got != tc.want {
			t.Errorf("SuggestPattern(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
