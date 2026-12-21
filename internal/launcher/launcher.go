package launcher

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/domain"
)

type Provider interface {
	Name() string
	Discover() ([]domain.Instance, error)
}

type CustomProvider struct {
	Dirs []config.CustomDirConfig
}

func (p CustomProvider) Name() string {
	return "custom"
}

func (p CustomProvider) Discover() ([]domain.Instance, error) {
	instances := make([]domain.Instance, 0, len(p.Dirs))
	for _, d := range p.Dirs {
		modsDir := strings.TrimSpace(d.ModsDir)
		if modsDir == "" {
			continue
		}
		modsDir = filepath.Clean(modsDir)

		id := strings.TrimSpace(d.ID)
		if id == "" {
			id = "custom:" + modsDir
		}

		name := strings.TrimSpace(d.Name)
		if name == "" {
			if filepath.Base(modsDir) == "mods" {
				name = filepath.Base(filepath.Dir(modsDir))
			} else {
				name = filepath.Base(modsDir)
			}
		}

		loader := d.Loader
		if loader == "" {
			loader = domain.LoaderUnknown
		}

		instances = append(instances, domain.Instance{
			ID:        id,
			Name:      name,
			Source:    "custom",
			RootDir:   filepath.Dir(modsDir),
			ModsDir:   modsDir,
			MCVersion: strings.TrimSpace(d.MCVersion),
			Loader:    loader,
		})
	}
	return instances, nil
}

func DiscoverAll(cfg *config.Config) ([]domain.Instance, error) {
	prismDirs := DefaultPrismDirs()
	var customDirs []config.CustomDirConfig
	if cfg != nil {
		if dir := strings.TrimSpace(cfg.PrismDataDir); dir != "" {
			prismDirs = []string{dir}
		}
		customDirs = cfg.CustomDirs
	}

	providers := []Provider{
		PrismProvider{DataDirs: prismDirs},
		CustomProvider{Dirs: customDirs},
	}

	seen := make(map[string]struct{})
	var all []domain.Instance
	for _, provider := range providers {
		found, err := provider.Discover()
		if err != nil {
			return nil, err
		}
		for _, inst := range found {
			if _, dup := seen[inst.ID]; dup {
				continue
			}
			seen[inst.ID] = struct{}{}
			all = append(all, inst)
		}
	}

	sort.Slice(all, func(i, j int) bool {
		li, lj := strings.ToLower(all[i].Name), strings.ToLower(all[j].Name)
		if li != lj {
			return li < lj
		}
		if all[i].Name != all[j].Name {
			return all[i].Name < all[j].Name
		}
		return all[i].ID < all[j].ID
	})
	return all, nil
}
