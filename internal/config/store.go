package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/erialsan/mcmod-downloader/internal/domain"
)

const (
	configFileName    = "config.json"
	blacklistFileName = "blacklist.json"
	stateFileName     = "state.json"
	etagCacheFileName = "etag_cache.json"
)

type CustomDirConfig struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	ModsDir   string            `json:"mods_dir"`
	MCVersion string            `json:"mc_version"`
	Loader    domain.LoaderType `json:"loader"`
}

type Config struct {
	PrismDataDir string            `json:"prism_data_dir,omitempty"`
	CustomDirs   []CustomDirConfig `json:"custom_dirs,omitempty"`
	GitHubToken  string            `json:"github_token,omitempty"`
	FontPath     string            `json:"font_path,omitempty"`
}

type State struct {
	ModsByInstance map[string][]domain.ModEntry `json:"mods_by_instance"`
}

type ETagEntry struct {
	ETag      string           `json:"etag"`
	Releases  []domain.Release `json:"releases"`
	UpdatedAt time.Time        `json:"updated_at"`
}

type ETagCache struct {
	Repos map[string]ETagEntry `json:"repos"`
}

type Store struct {
	dir string
}

func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

func (s *Store) Dir() string {
	return s.dir
}

func (s *Store) BlacklistPath() string {
	return filepath.Join(s.dir, blacklistFileName)
}

func (s *Store) LoadConfig() (*Config, error) {
	cfg := &Config{}
	if err := readJSON(filepath.Join(s.dir, configFileName), cfg); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return nil, err
	}
	return cfg, nil
}

func (s *Store) SaveConfig(cfg *Config) error {
	if cfg == nil {
		return errors.New("config is nil")
	}
	// Restrict permissions because config.json may store GitHubToken.
	return writeJSONAtomic(filepath.Join(s.dir, configFileName), cfg, 0o600)
}

func (s *Store) LoadBlacklist() (*Blacklist, error) {
	path := s.BlacklistPath()
	bl := &Blacklist{}
	if err := readJSON(path, bl); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			bl = DefaultBlacklist()
			if saveErr := s.SaveBlacklist(bl); saveErr != nil {
				return nil, saveErr
			}
			return bl, nil
		}
		return nil, err
	}
	if err := bl.Validate(); err != nil {
		return nil, fmt.Errorf("validate %s: %w", path, err)
	}
	return bl, nil
}

func (s *Store) SaveBlacklist(bl *Blacklist) error {
	if err := bl.Validate(); err != nil {
		return err
	}
	return writeJSONAtomic(s.BlacklistPath(), bl, 0o644)
}

func (s *Store) LoadState() (*State, error) {
	st := &State{}
	if err := readJSON(filepath.Join(s.dir, stateFileName), st); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.ModsByInstance = map[string][]domain.ModEntry{}
			return st, nil
		}
		return nil, err
	}
	if st.ModsByInstance == nil {
		st.ModsByInstance = map[string][]domain.ModEntry{}
	}
	return st, nil
}

func (s *Store) SaveState(st *State) error {
	if st == nil {
		return errors.New("state is nil")
	}
	out := *st
	if out.ModsByInstance == nil {
		out.ModsByInstance = map[string][]domain.ModEntry{}
	}
	return writeJSONAtomic(filepath.Join(s.dir, stateFileName), &out, 0o644)
}

func (s *Store) LoadETagCache() (*ETagCache, error) {
	cache := &ETagCache{}
	if err := readJSON(filepath.Join(s.dir, etagCacheFileName), cache); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cache.Repos = map[string]ETagEntry{}
			return cache, nil
		}
		return nil, err
	}
	if cache.Repos == nil {
		cache.Repos = map[string]ETagEntry{}
	}
	return cache, nil
}

func (s *Store) SaveETagCache(cache *ETagCache) error {
	if cache == nil {
		return errors.New("etag cache is nil")
	}
	out := *cache
	if out.Repos == nil {
		out.Repos = map[string]ETagEntry{}
	}
	return writeJSONAtomic(filepath.Join(s.dir, etagCacheFileName), &out, 0o644)
}

func readJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func writeJSONAtomic(path string, v any, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", path, err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file for %s: %w", path, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file for %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file for %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file for %s: %w", path, err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename %s to %s: %w", tmpPath, path, err)
	}
	cleanup = false
	return nil
}
