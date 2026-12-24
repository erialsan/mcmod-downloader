package launcher

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/domain"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestPrismProviderDiscoverLoadersAndLayouts(t *testing.T) {
	root := t.TempDir()
	insts := filepath.Join(root, "instances")

	// Fabric instance using "minecraft" dir
	fabricDir := filepath.Join(insts, "fabric-121")
	writeFile(t, filepath.Join(fabricDir, "instance.cfg"), "[General]\nname=Fabric 1.21.1\n")
	writeFile(t, filepath.Join(fabricDir, "mmc-pack.json"), `{
		"components": [
			{"uid": "net.minecraft", "version": "1.21.1"},
			{"uid": "net.fabricmc.fabric-loader", "version": "0.16.5"}
		]
	}`)
	if err := os.MkdirAll(filepath.Join(fabricDir, "minecraft"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Quilt instance using ".minecraft" dir
	quiltDir := filepath.Join(insts, "quilt-pack")
	writeFile(t, filepath.Join(quiltDir, "instance.cfg"), "name=Quilt Pack\n")
	writeFile(t, filepath.Join(quiltDir, "mmc-pack.json"), `{
		"components": [
			{"uid": "net.minecraft", "version": "1.20.4"},
			{"uid": "org.quiltmc.quilt-loader", "version": "0.26.0"}
		]
	}`)
	if err := os.MkdirAll(filepath.Join(quiltDir, ".minecraft"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Forge instance with disabled Fabric loader ignored
	forgeDir := filepath.Join(insts, "forge-pack")
	writeFile(t, filepath.Join(forgeDir, "instance.cfg"), "name=Forge Pack\n")
	writeFile(t, filepath.Join(forgeDir, "mmc-pack.json"), `{
		"components": [
			{"uid": "net.minecraft", "version": "1.20.1"},
			{"uid": "net.minecraftforge", "version": "47.3.0"},
			{"uid": "net.fabricmc.fabric-loader", "version": "0.15.0", "disabled": true}
		]
	}`)

	// NeoForge instance missing instance.cfg (fallback to dir basename)
	neoDir := filepath.Join(insts, "neoforge-dir")
	writeFile(t, filepath.Join(neoDir, "mmc-pack.json"), `{
		"components": [
			{"uid": "net.minecraft", "version": "1.21.1"},
			{"uid": "net.neoforged", "version": "21.1.72"}
		]
	}`)

	// Vanilla instance (MC present, disabled loader ignored)
	vanillaDir := filepath.Join(insts, "vanilla-121")
	writeFile(t, filepath.Join(vanillaDir, "instance.cfg"), "name=Vanilla\n")
	writeFile(t, filepath.Join(vanillaDir, "mmc-pack.json"), `{
		"components": [
			{"uid": "net.minecraft", "version": "1.21"},
			{"uid": "net.neoforged", "version": "21.0.0", "disabled": true}
		]
	}`)

	// Non-instance folder (missing both instance.cfg and mmc-pack.json) must be skipped
	if err := os.MkdirAll(filepath.Join(insts, "_MMC_TEMP"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Corrupt instance folder (malformed mmc-pack.json) must be skipped without aborting scan
	corruptDir := filepath.Join(insts, "corrupt-pack")
	writeFile(t, filepath.Join(corruptDir, "instance.cfg"), "name=Corrupt\n")
	writeFile(t, filepath.Join(corruptDir, "mmc-pack.json"), `{not valid json`)

	got, err := (PrismProvider{DataDirs: []string{root, filepath.Join(root, "does-not-exist")}}).Discover()
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}

	byID := make(map[string]domain.Instance, len(got))
	for _, inst := range got {
		byID[inst.ID] = inst
	}

	if len(byID) != 5 {
		t.Fatalf("got %d instances, want 5: %+v", len(byID), got)
	}

	cases := []struct {
		id        string
		name      string
		mc        string
		loader    domain.LoaderType
		loaderVer string
		modsDir   string
	}{
		{
			id:        "prism:fabric-121",
			name:      "Fabric 1.21.1",
			mc:        "1.21.1",
			loader:    domain.LoaderFabric,
			loaderVer: "0.16.5",
			modsDir:   filepath.Join(fabricDir, "minecraft", "mods"),
		},
		{
			id:        "prism:quilt-pack",
			name:      "Quilt Pack",
			mc:        "1.20.4",
			loader:    domain.LoaderQuilt,
			loaderVer: "0.26.0",
			modsDir:   filepath.Join(quiltDir, ".minecraft", "mods"),
		},
		{
			id:        "prism:forge-pack",
			name:      "Forge Pack",
			mc:        "1.20.1",
			loader:    domain.LoaderForge,
			loaderVer: "47.3.0",
			modsDir:   filepath.Join(forgeDir, "minecraft", "mods"),
		},
		{
			id:        "prism:neoforge-dir",
			name:      "neoforge-dir",
			mc:        "1.21.1",
			loader:    domain.LoaderNeoForge,
			loaderVer: "21.1.72",
			modsDir:   filepath.Join(neoDir, "minecraft", "mods"),
		},
		{
			id:        "prism:vanilla-121",
			name:      "Vanilla",
			mc:        "1.21",
			loader:    domain.LoaderVanilla,
			loaderVer: "",
			modsDir:   filepath.Join(vanillaDir, "minecraft", "mods"),
		},
	}

	for _, tc := range cases {
		inst, ok := byID[tc.id]
		if !ok {
			t.Errorf("missing instance %q", tc.id)
			continue
		}
		if inst.Source != "prism" || inst.Name != tc.name || inst.MCVersion != tc.mc ||
			inst.Loader != tc.loader || inst.LoaderVersion != tc.loaderVer || inst.ModsDir != tc.modsDir {
			t.Errorf("instance %q mismatch:\n got: %+v\nwant: name=%q mc=%q loader=%q loaderVer=%q modsDir=%q",
				tc.id, inst, tc.name, tc.mc, tc.loader, tc.loaderVer, tc.modsDir)
		}
	}
}

func TestPrismProviderDisambiguatesDuplicateFolderNames(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()

	writeFile(t, filepath.Join(root1, "instances", "shared", "instance.cfg"), "name=First\n")
	writeFile(t, filepath.Join(root2, "instances", "shared", "instance.cfg"), "name=Second\n")

	got, err := (PrismProvider{DataDirs: []string{root1, root2}}).Discover()
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d instances, want 2", len(got))
	}
	if got[0].ID == got[1].ID {
		t.Fatalf("expected distinct IDs, both were %q", got[0].ID)
	}
	if got[0].ID != "prism:shared" || got[1].ID != "prism:shared#2" {
		t.Errorf("got IDs %q, %q; want prism:shared, prism:shared#2", got[0].ID, got[1].ID)
	}
}

func TestCustomProviderAndDiscoverAll(t *testing.T) {
	prismRoot := t.TempDir()
	writeFile(t, filepath.Join(prismRoot, "instances", "zeta", "instance.cfg"), "name=Zeta\n")
	writeFile(t, filepath.Join(prismRoot, "instances", "zeta", "mmc-pack.json"), `{"components":[{"uid":"net.minecraft","version":"1.21.1"}]}`)

	customMods := filepath.Join(t.TempDir(), "my-server", "mods")
	cfg := &config.Config{
		PrismDataDir: prismRoot,
		CustomDirs: []config.CustomDirConfig{
			{
				ID:        "custom:alpha",
				Name:      "Alpha Custom",
				ModsDir:   customMods,
				MCVersion: "1.21.1",
				Loader:    domain.LoaderFabric,
			},
			// Duplicate ID with Prism instance must be deduplicated
			{
				ID:      "prism:zeta",
				Name:    "Duplicate Zeta",
				ModsDir: customMods,
			},
		},
	}

	got, err := DiscoverAll(cfg)
	if err != nil {
		t.Fatalf("DiscoverAll: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d instances, want 2: %+v", len(got), got)
	}

	// Sorted by Name: Alpha Custom before Zeta
	if got[0].ID != "custom:alpha" || got[0].Source != "custom" || got[0].ModsDir != customMods || got[0].Loader != domain.LoaderFabric {
		t.Errorf("unexpected first instance: %+v", got[0])
	}
	if got[1].ID != "prism:zeta" || got[1].Source != "prism" || got[1].Name != "Zeta" {
		t.Errorf("unexpected second instance: %+v", got[1])
	}
}

func TestDefaultPrismDirs(t *testing.T) {
	linuxXDG := defaultPrismDirs("linux", "/home/alice", "/xdg/data", "")
	if len(linuxXDG) != 2 || linuxXDG[0] != filepath.FromSlash("/xdg/data/PrismLauncher") ||
		linuxXDG[1] != filepath.FromSlash("/home/alice/.var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher") {
		t.Errorf("linux XDG dirs = %v", linuxXDG)
	}

	linuxDefault := defaultPrismDirs("linux", "/home/alice", "", "")
	if len(linuxDefault) != 2 || linuxDefault[0] != filepath.FromSlash("/home/alice/.local/share/PrismLauncher") {
		t.Errorf("linux default dirs = %v", linuxDefault)
	}

	darwin := defaultPrismDirs("darwin", "/Users/alice", "", "")
	if len(darwin) != 1 || darwin[0] != filepath.FromSlash("/Users/alice/Library/Application Support/PrismLauncher") {
		t.Errorf("darwin dirs = %v", darwin)
	}

	windows := defaultPrismDirs("windows", "", "", `C:\Users\alice\AppData\Roaming`)
	if len(windows) != 1 || windows[0] != filepath.Join(`C:\Users\alice\AppData\Roaming`, "PrismLauncher") {
		t.Errorf("windows dirs = %v", windows)
	}
}
