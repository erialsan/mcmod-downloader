package jarmeta

import (
	"archive/zip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/erialsan/mcmod-downloader/internal/domain"
)

func buildTestJAR(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "test.jar")
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create jar: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
	return p
}

func TestInspectFabric(t *testing.T) {
	jar := buildTestJAR(t, map[string]string{
		"fabric.mod.json": `{
			"id": "sodium",
			"name": "Sodium",
			"version": "0.6.0",
			"depends": {
				"minecraft": [">=1.21 <1.21.2", "1.21.1"]
			}
		}`,
	})

	meta, err := Inspect(jar)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if !slices.Equal(meta.Loaders, []domain.LoaderType{domain.LoaderFabric}) {
		t.Fatalf("loaders = %v, want [fabric]", meta.Loaders)
	}
	if meta.ModID != "sodium" || meta.Name != "Sodium" || meta.Version != "0.6.0" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	if len(meta.MCVersionRanges) != 2 {
		t.Fatalf("mc ranges = %v, want 2 entries", meta.MCVersionRanges)
	}
	if !slices.Contains(meta.Files, "fabric.mod.json") {
		t.Fatalf("files = %v, missing fabric.mod.json", meta.Files)
	}
}

func TestInspectQuilt(t *testing.T) {
	jar := buildTestJAR(t, map[string]string{
		"quilt.mod.json": `{
			"quilt_loader": {
				"id": "qsl_example",
				"version": "1.2.3",
				"metadata": { "name": "Quilt Example" },
				"depends": [
					{ "id": "minecraft", "versions": "~1.21.1" }
				]
			}
		}`,
	})

	meta, err := Inspect(jar)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if !slices.Equal(meta.Loaders, []domain.LoaderType{domain.LoaderQuilt}) {
		t.Fatalf("loaders = %v, want [quilt]", meta.Loaders)
	}
	if meta.ModID != "qsl_example" || meta.Name != "Quilt Example" || meta.Version != "1.2.3" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	if !slices.Equal(meta.MCVersionRanges, []string{"~1.21.1"}) {
		t.Fatalf("mc ranges = %v", meta.MCVersionRanges)
	}
}

func TestInspectNeoForgeAndForgeManifestResolution(t *testing.T) {
	neoJar := buildTestJAR(t, map[string]string{
		"META-INF/neoforge.mods.toml": `
[[mods]]
modId = "example_neo"
version = "${file.jarVersion}"
displayName = "Example Neo"

[[dependencies.example_neo]]
modId = "minecraft"
versionRange = "[1.21,1.21.2)"
`,
		"META-INF/MANIFEST.MF": "Manifest-Version: 1.0\r\nImplementation-Version: 2.4.1\r\n",
	})

	meta, err := Inspect(neoJar)
	if err != nil {
		t.Fatalf("Inspect NeoForge failed: %v", err)
	}
	if !slices.Equal(meta.Loaders, []domain.LoaderType{domain.LoaderNeoForge}) {
		t.Fatalf("loaders = %v, want [neoforge]", meta.Loaders)
	}
	if meta.Version != "2.4.1" {
		t.Fatalf("version = %q, want 2.4.1", meta.Version)
	}
	if !slices.Equal(meta.MCVersionRanges, []string{"[1.21,1.21.2)"}) {
		t.Fatalf("mc ranges = %v", meta.MCVersionRanges)
	}

	forgeJar := buildTestJAR(t, map[string]string{
		"META-INF/mods.toml": `
[[mods]]
modId = "example_forge"
version = "${file.jarVersion}"
displayName = "Example Forge"

[[dependencies.example_forge]]
modId = "minecraft"
versionRange = "[1.20.1,1.21)"
`,
		"META-INF/MANIFEST.MF": "Manifest-Version: 1.0\nImplementation-Version: 3.0.0\n",
	})

	forgeMeta, err := Inspect(forgeJar)
	if err != nil {
		t.Fatalf("Inspect Forge failed: %v", err)
	}
	if !slices.Equal(forgeMeta.Loaders, []domain.LoaderType{domain.LoaderForge}) {
		t.Fatalf("loaders = %v, want [forge]", forgeMeta.Loaders)
	}
	if forgeMeta.Version != "3.0.0" {
		t.Fatalf("version = %q, want 3.0.0", forgeMeta.Version)
	}

	// mods.toml with neoforge dependency should be detected as NeoForge.
	neoLegacyToml := buildTestJAR(t, map[string]string{
		"META-INF/mods.toml": `
[[mods]]
modId = "neo_via_mods_toml"
version = "1.0.0"

[[dependencies.neo_via_mods_toml]]
modId = "neoforge"
versionRange = "[20.4,)"
`,
	})
	neoLegacyMeta, err := Inspect(neoLegacyToml)
	if err != nil {
		t.Fatalf("Inspect neo mods.toml failed: %v", err)
	}
	if !slices.Equal(neoLegacyMeta.Loaders, []domain.LoaderType{domain.LoaderNeoForge}) {
		t.Fatalf("loaders = %v, want [neoforge]", neoLegacyMeta.Loaders)
	}
}

func TestInspectMultiLoaderAndCorruptZIP(t *testing.T) {
	multiJar := buildTestJAR(t, map[string]string{
		"fabric.mod.json": `{"id":"multi","name":"Multi","version":"1.0","depends":{"minecraft":"1.21.x"}}`,
		"META-INF/neoforge.mods.toml": `
[[mods]]
modId = "multi"
version = "1.0"
[[dependencies.multi]]
modId = "minecraft"
versionRange = "[1.21,)"
`,
	})

	meta, err := Inspect(multiJar)
	if err != nil {
		t.Fatalf("Inspect multi failed: %v", err)
	}
	if !slices.Contains(meta.Loaders, domain.LoaderFabric) || !slices.Contains(meta.Loaders, domain.LoaderNeoForge) {
		t.Fatalf("expected both fabric and neoforge loaders, got %v", meta.Loaders)
	}

	corruptPath := filepath.Join(t.TempDir(), "corrupt.jar")
	if err := os.WriteFile(corruptPath, []byte("not a zip"), 0o644); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	if _, err := Inspect(corruptPath); err == nil {
		t.Fatal("expected error for corrupt zip, got nil")
	}
}

func TestCheckCompatibility(t *testing.T) {
	cases := []struct {
		name     string
		meta     *domain.JARMetadata
		inst     domain.Instance
		wantWarn bool
	}{
		{
			name:     "no metadata warns",
			meta:     &domain.JARMetadata{},
			inst:     domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.1"},
			wantWarn: true,
		},
		{
			name: "matching fabric and maven range",
			meta: &domain.JARMetadata{
				Loaders:         []domain.LoaderType{domain.LoaderFabric},
				MCVersionRanges: []string{"[1.21,1.21.2)"},
			},
			inst:     domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.1"},
			wantWarn: false,
		},
		{
			name: "quilt accepts fabric jar",
			meta: &domain.JARMetadata{
				Loaders:         []domain.LoaderType{domain.LoaderFabric},
				MCVersionRanges: []string{"1.21.x"},
			},
			inst:     domain.Instance{Loader: domain.LoaderQuilt, MCVersion: "1.21.4"},
			wantWarn: false,
		},
		{
			name: "loader mismatch warns",
			meta: &domain.JARMetadata{
				Loaders:         []domain.LoaderType{domain.LoaderForge},
				MCVersionRanges: []string{"[1.21,)"},
			},
			inst:     domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.1"},
			wantWarn: true,
		},
		{
			name: "mc version range mismatch warns",
			meta: &domain.JARMetadata{
				Loaders:         []domain.LoaderType{domain.LoaderNeoForge},
				MCVersionRanges: []string{"[1.20,1.21)"},
			},
			inst:     domain.Instance{Loader: domain.LoaderNeoForge, MCVersion: "1.21.1"},
			wantWarn: true,
		},
		{
			name: "comparator and tilde and caret ranges",
			meta: &domain.JARMetadata{
				Loaders:         []domain.LoaderType{domain.LoaderFabric},
				MCVersionRanges: []string{">=1.21 <1.22"},
			},
			inst:     domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.4"},
			wantWarn: false,
		},
		{
			name: "caret range match",
			meta: &domain.JARMetadata{
				Loaders:         []domain.LoaderType{domain.LoaderFabric},
				MCVersionRanges: []string{"^1.21"},
			},
			inst:     domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.5"},
			wantWarn: false,
		},
		{
			name: "unparseable expression does not false positive",
			meta: &domain.JARMetadata{
				Loaders:         []domain.LoaderType{domain.LoaderFabric},
				MCVersionRanges: []string{"custom-snapshot-expr"},
			},
			inst:     domain.Instance{Loader: domain.LoaderFabric, MCVersion: "1.21.1"},
			wantWarn: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			warns := CheckCompatibility(tc.meta, tc.inst)
			if tc.wantWarn && len(warns) == 0 {
				t.Fatalf("expected warning, got none")
			}
			if !tc.wantWarn && len(warns) > 0 {
				t.Fatalf("expected no warnings, got %v", warns)
			}
		})
	}
}
