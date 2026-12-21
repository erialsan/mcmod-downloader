package launcher

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/erialsan/mcmod-downloader/internal/domain"
)

func DefaultPrismDirs() []string {
	home, _ := os.UserHomeDir()
	return defaultPrismDirs(runtime.GOOS, home, os.Getenv("XDG_DATA_HOME"), os.Getenv("APPDATA"))
}

func defaultPrismDirs(goos, home, xdgDataHome, appData string) []string {
	switch goos {
	case "linux":
		var dirs []string
		if xdg := strings.TrimSpace(xdgDataHome); xdg != "" {
			dirs = append(dirs, filepath.Join(xdg, "PrismLauncher"))
		} else if home != "" {
			dirs = append(dirs, filepath.Join(home, ".local", "share", "PrismLauncher"))
		}
		if home != "" {
			dirs = append(dirs, filepath.Join(home, ".var", "app", "org.prismlauncher.PrismLauncher", "data", "PrismLauncher"))
		}
		return dirs
	case "windows":
		if appData = strings.TrimSpace(appData); appData != "" {
			return []string{filepath.Join(appData, "PrismLauncher")}
		}
		return nil
	case "darwin":
		if home != "" {
			return []string{filepath.Join(home, "Library", "Application Support", "PrismLauncher")}
		}
		return nil
	default:
		return nil
	}
}

type PrismProvider struct {
	DataDirs []string
}

func (p PrismProvider) Name() string {
	return "prism"
}

func (p PrismProvider) Discover() ([]domain.Instance, error) {
	seenRoots := make(map[string]struct{}, len(p.DataDirs))
	usedIDs := make(map[string]int)
	var instances []domain.Instance

	for _, root := range p.DataDirs {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		cleanRoot := filepath.Clean(root)
		if _, dup := seenRoots[cleanRoot]; dup {
			continue
		}
		seenRoots[cleanRoot] = struct{}{}

		instancesDir := filepath.Join(cleanRoot, "instances")
		entries, err := os.ReadDir(instancesDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read prism instances dir %s: %w", instancesDir, err)
		}

		for _, entry := range entries {
			instDir := filepath.Join(instancesDir, entry.Name())
			info, err := os.Stat(instDir)
			if err != nil || !info.IsDir() {
				continue
			}

			inst, ok, err := parsePrismInstance(instDir)
			if err != nil || !ok {
				// Skip unreadable or corrupt instance folders so other instances remain discoverable.
				continue
			}

			baseID := "prism:" + filepath.Base(instDir)
			inst.ID = disambiguateID(baseID, usedIDs)
			instances = append(instances, inst)
		}
	}

	return instances, nil
}

func disambiguateID(base string, used map[string]int) string {
	if _, exists := used[base]; !exists {
		used[base] = 1
		return base
	}
	for n := used[base] + 1; ; n++ {
		candidate := fmt.Sprintf("%s#%d", base, n)
		if _, exists := used[candidate]; !exists {
			used[base] = n
			used[candidate] = 1
			return candidate
		}
	}
}

func parsePrismInstance(instDir string) (domain.Instance, bool, error) {
	cfgPath := filepath.Join(instDir, "instance.cfg")
	packPath := filepath.Join(instDir, "mmc-pack.json")

	cfgName, hasCfg, err := parseInstanceCfg(cfgPath)
	if err != nil {
		return domain.Instance{}, false, err
	}

	mcVer, loader, loaderVer, hasPack, err := parseMMCPack(packPath)
	if err != nil {
		return domain.Instance{}, false, err
	}

	if !hasCfg && !hasPack {
		return domain.Instance{}, false, nil
	}

	name := cfgName
	if name == "" {
		name = filepath.Base(instDir)
	}

	return domain.Instance{
		Name:          name,
		Source:        "prism",
		RootDir:       instDir,
		ModsDir:       resolveModsDir(instDir),
		MCVersion:     mcVer,
		Loader:        loader,
		LoaderVersion: loaderVer,
	}, true, nil
}

func parseInstanceCfg(path string) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	var section string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if section != "" && !strings.EqualFold(section, "General") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(k) == "name" {
			return strings.TrimSpace(v), true, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", false, fmt.Errorf("read %s: %w", path, err)
	}
	return "", true, nil
}

type mmcPack struct {
	Components []struct {
		UID      string `json:"uid"`
		Version  string `json:"version"`
		Disabled bool   `json:"disabled"`
	} `json:"components"`
}

func parseMMCPack(path string) (mcVersion string, loader domain.LoaderType, loaderVersion string, exists bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", domain.LoaderUnknown, "", false, nil
		}
		return "", domain.LoaderUnknown, "", false, fmt.Errorf("read %s: %w", path, err)
	}

	var pack mmcPack
	if err := json.Unmarshal(data, &pack); err != nil {
		return "", domain.LoaderUnknown, "", false, fmt.Errorf("parse %s: %w", path, err)
	}

	for _, c := range pack.Components {
		if c.Disabled {
			continue
		}
		switch c.UID {
		case "net.minecraft":
			mcVersion = c.Version
		case "net.fabricmc.fabric-loader":
			loader = domain.LoaderFabric
			loaderVersion = c.Version
		case "org.quiltmc.quilt-loader":
			loader = domain.LoaderQuilt
			loaderVersion = c.Version
		case "net.minecraftforge":
			loader = domain.LoaderForge
			loaderVersion = c.Version
		case "net.neoforged":
			loader = domain.LoaderNeoForge
			loaderVersion = c.Version
		}
	}

	if loader == "" {
		if mcVersion != "" {
			loader = domain.LoaderVanilla
		} else {
			loader = domain.LoaderUnknown
		}
	}

	return mcVersion, loader, loaderVersion, true, nil
}

func resolveModsDir(instDir string) string {
	mcDir := filepath.Join(instDir, "minecraft")
	if isDir(mcDir) {
		return filepath.Join(mcDir, "mods")
	}
	dotMCDir := filepath.Join(instDir, ".minecraft")
	if isDir(dotMCDir) {
		return filepath.Join(dotMCDir, "mods")
	}
	return filepath.Join(mcDir, "mods")
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
