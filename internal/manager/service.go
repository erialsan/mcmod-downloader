package manager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/domain"
	"github.com/erialsan/mcmod-downloader/internal/github"
	"github.com/erialsan/mcmod-downloader/internal/installer"
	"github.com/erialsan/mcmod-downloader/internal/launcher"
	"github.com/erialsan/mcmod-downloader/internal/matcher"
)

const updateCheckConcurrency = 4

type Service struct {
	store  *config.Store
	GitHub *github.Client

	mu        sync.Mutex
	cfg       *config.Config
	blacklist *config.Blacklist
	state     *config.State
	etagCache *config.ETagCache
}

type ModView struct {
	Entry          domain.ModEntry
	FileExists     bool
	Disabled       bool
	ActualFileName string
}

type PreviewResult struct {
	Owner            string
	Repo             string
	Releases         []domain.Release
	Match            matcher.MatchResult
	SuggestedPattern string
}

type CommitRequest struct {
	ModID           string
	Owner           string
	Repo            string
	DisplayName     string
	AllowPrerelease bool
	Pinned          bool
	AssetPattern    string
	Release         domain.Release
	Staged          *installer.StagedInstall
}

type UpdateOutcome struct {
	Entry          domain.ModEntry
	Release        *domain.Release
	Updated        bool
	NeedsSelection bool
	Warnings       []string
	Staged         *installer.StagedInstall
}

type BatchUpdateReport struct {
	Updated          []string
	SkippedPinned    []string
	SkippedAmbiguous []string
	SkippedWarnings  map[string][]string
	Failed           map[string]error
}

// NewService loads persisted config, blacklist, state, and ETag cache and initializes the GitHub client.
func NewService(store *config.Store) (*Service, error) {
	if store == nil {
		return nil, errors.New("config store is nil")
	}
	cfg, err := store.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	bl, err := store.LoadBlacklist()
	if err != nil {
		return nil, fmt.Errorf("load blacklist: %w", err)
	}
	st, err := store.LoadState()
	if err != nil {
		return nil, fmt.Errorf("load state: %w", err)
	}
	etagCache, err := store.LoadETagCache()
	if err != nil {
		return nil, fmt.Errorf("load etag cache: %w", err)
	}

	return &Service{
		store:     store,
		GitHub:    github.NewClient(cfg.GitHubToken),
		cfg:       cfg,
		blacklist: bl,
		state:     st,
		etagCache: etagCache,
	}, nil
}

func (s *Service) Config() config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneConfig(*s.cfg)
}

func (s *Service) Blacklist() config.Blacklist {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneBlacklist(*s.blacklist)
}

func (s *Service) BlacklistPath() string {
	return s.store.BlacklistPath()
}

func (s *Service) RateLimit() github.RateLimit {
	return s.GitHub.RateLimit()
}

func (s *Service) TokenSource() string {
	return s.GitHub.TokenSource()
}

func (s *Service) UpdateConfig(cfg config.Config) error {
	next := cloneConfig(cfg)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.SaveConfig(&next); err != nil {
		return err
	}
	s.cfg = &next
	s.GitHub.SetToken(next.GitHubToken)
	return nil
}

func (s *Service) UpdateBlacklist(bl config.Blacklist) error {
	next := cloneBlacklist(bl)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.SaveBlacklist(&next); err != nil {
		return err
	}
	s.blacklist = &next
	return nil
}

func (s *Service) ResetBlacklist() (config.Blacklist, error) {
	def := config.DefaultBlacklist()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.SaveBlacklist(def); err != nil {
		return config.Blacklist{}, err
	}
	s.blacklist = def
	return cloneBlacklist(*def), nil
}

func (s *Service) AddCustomDir(dir config.CustomDirConfig) error {
	dir.ModsDir = strings.TrimSpace(dir.ModsDir)
	if dir.ModsDir == "" {
		return errors.New("mods directory is required")
	}
	dir.ModsDir = filepath.Clean(dir.ModsDir)
	dir.ID = strings.TrimSpace(dir.ID)
	dir.Name = strings.TrimSpace(dir.Name)
	dir.MCVersion = strings.TrimSpace(dir.MCVersion)
	if dir.Loader == "" {
		dir.Loader = domain.LoaderUnknown
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	next := cloneConfig(*s.cfg)
	if dir.ID == "" {
		dir.ID = generateUniqueCustomID(next.CustomDirs)
	}

	replaced := false
	for i := range next.CustomDirs {
		if next.CustomDirs[i].ID == dir.ID {
			next.CustomDirs[i] = dir
			replaced = true
			break
		}
	}
	if !replaced {
		next.CustomDirs = append(next.CustomDirs, dir)
	}

	if err := s.store.SaveConfig(&next); err != nil {
		return err
	}
	s.cfg = &next
	return nil
}

func (s *Service) RemoveCustomDir(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := cloneConfig(*s.cfg)
	next.CustomDirs = slices.DeleteFunc(next.CustomDirs, func(d config.CustomDirConfig) bool {
		return d.ID == id
	})

	if err := s.store.SaveConfig(&next); err != nil {
		return err
	}
	s.cfg = &next
	return nil
}

func (s *Service) DiscoverInstances() ([]domain.Instance, error) {
	cfg := s.Config()
	return launcher.DiscoverAll(&cfg)
}

func (s *Service) ModsForInstance(inst domain.Instance) []ModView {
	s.mu.Lock()
	entries := slices.Clone(s.state.ModsByInstance[inst.ID])
	s.mu.Unlock()

	views := make([]ModView, len(entries))
	for i, e := range entries {
		exists, disabled, actual := installer.DetectFileState(inst, e.InstalledFileName)
		views[i] = ModView{
			Entry:          e,
			FileExists:     exists,
			Disabled:       disabled,
			ActualFileName: actual,
		}
	}
	return views
}

// FetchReleases retrieves releases using ETag caching, persisting 200 responses and returning cached data on 304.
func (s *Service) FetchReleases(ctx context.Context, owner, repo string) ([]domain.Release, error) {
	key := strings.ToLower(owner + "/" + repo)

	s.mu.Lock()
	cached := s.etagCache.Repos[key]
	etag := cached.ETag
	cachedReleases := slices.Clone(cached.Releases)
	s.mu.Unlock()

	releases, newETag, notModified, err := s.GitHub.FetchReleases(ctx, owner, repo, etag)
	if err != nil {
		return nil, err
	}
	if notModified {
		return cachedReleases, nil
	}

	s.mu.Lock()
	s.etagCache.Repos[key] = config.ETagEntry{
		ETag:      newETag,
		Releases:  slices.Clone(releases),
		UpdatedAt: time.Now().UTC(),
	}
	saveErr := s.store.SaveETagCache(s.etagCache)
	s.mu.Unlock()
	if saveErr != nil {
		return nil, saveErr
	}
	return releases, nil
}

func (s *Service) PreviewRepository(ctx context.Context, inst domain.Instance, rawURL string, allowPrerelease bool, savedPattern string) (*PreviewResult, error) {
	owner, repo, err := github.ParseRepoURL(rawURL)
	if err != nil {
		return nil, err
	}
	releases, err := s.FetchReleases(ctx, owner, repo)
	if err != nil {
		return nil, err
	}

	bl := s.Blacklist()
	match := matcher.Match(releases, inst, &bl, allowPrerelease, savedPattern)

	suggested := ""
	if match.Asset != nil {
		suggested = matcher.SuggestPattern(match.Asset.Name)
	}
	return &PreviewResult{
		Owner:            owner,
		Repo:             repo,
		Releases:         releases,
		Match:            match,
		SuggestedPattern: suggested,
	}, nil
}

func (s *Service) PrepareInstall(ctx context.Context, inst domain.Instance, asset domain.Asset, onProgress func(int64, int64)) (*installer.StagedInstall, error) {
	return installer.Prepare(ctx, asset, inst, s.GitHub.DownloadAsset, onProgress)
}

func (s *Service) CommitInstall(inst domain.Instance, req CommitRequest) (domain.ModEntry, error) {
	if req.Staged == nil {
		return domain.ModEntry{}, errors.New("staged install is required")
	}
	defer req.Staged.Cleanup()
	if req.Staged.TempPath == "" {
		return domain.ModEntry{}, errors.New("staged install is required")
	}
	if inst.ID == "" {
		return domain.ModEntry{}, errors.New("instance ID is required")
	}

	s.mu.Lock()
	existing, hasExisting := s.findEntryLocked(inst.ID, req.ModID, req.Owner, req.Repo)
	s.mu.Unlock()

	owner := strings.TrimSpace(req.Owner)
	repo := strings.TrimSpace(req.Repo)
	if hasExisting {
		if owner == "" {
			owner = existing.RepoOwner
		}
		if repo == "" {
			repo = existing.RepoName
		}
	}
	if owner == "" || repo == "" {
		return domain.ModEntry{}, errors.New("repository owner and name are required")
	}

	oldFileName := ""
	if hasExisting {
		oldFileName = existing.InstalledFileName
	}

	installedFileName, err := installer.Commit(req.Staged, inst, oldFileName)
	if err != nil {
		return domain.ModEntry{}, err
	}

	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" && req.Staged.Metadata != nil && strings.TrimSpace(req.Staged.Metadata.Name) != "" {
		displayName = strings.TrimSpace(req.Staged.Metadata.Name)
	}
	if displayName == "" && hasExisting && existing.DisplayName != "" {
		displayName = existing.DisplayName
	}
	if displayName == "" {
		displayName = repo
	}

	status := domain.StatusUpToDate
	if req.Pinned {
		status = domain.StatusPinned
	}

	modID := req.ModID
	if modID == "" && hasExisting {
		modID = existing.ID
	}
	if modID == "" {
		modID = generateID("mod")
	}

	entry := domain.ModEntry{
		ID:                 modID,
		RepoOwner:          owner,
		RepoName:           repo,
		DisplayName:        displayName,
		AllowPrerelease:    req.AllowPrerelease,
		Pinned:             req.Pinned,
		AssetPattern:       strings.TrimSpace(req.AssetPattern),
		InstalledTag:       req.Release.TagName,
		InstalledAssetName: req.Staged.AssetName,
		InstalledFileName:  installedFileName,
		InstalledSHA256:    req.Staged.SHA256,
		InstalledAt:        time.Now().UTC(),
		LatestTag:          req.Release.TagName,
		LatestReleaseNotes: req.Release.Body,
		LatestReleaseURL:   req.Release.HTMLURL,
		Status:             status,
		LastError:          "",
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	list := slices.Clone(s.state.ModsByInstance[inst.ID])
	upserted := false
	for i := range list {
		if list[i].ID == entry.ID {
			list[i] = entry
			upserted = true
			break
		}
	}
	if !upserted {
		list = append(list, entry)
	}

	prev := s.state.ModsByInstance[inst.ID]
	s.state.ModsByInstance[inst.ID] = list
	if err := s.store.SaveState(s.state); err != nil {
		s.state.ModsByInstance[inst.ID] = prev
		return domain.ModEntry{}, err
	}
	return entry, nil
}

// CheckUpdates checks all tracked mods in an instance concurrently (up to 4 workers) and persists state once.
func (s *Service) CheckUpdates(ctx context.Context, inst domain.Instance) ([]ModView, error) {
	s.mu.Lock()
	entries := slices.Clone(s.state.ModsByInstance[inst.ID])
	bl := cloneBlacklist(*s.blacklist)
	s.mu.Unlock()

	if len(entries) == 0 {
		return nil, nil
	}

	type checkOutcome struct {
		id         string
		latestTag  string
		notes      string
		url        string
		status     domain.ModStatus
		lastError  string
		hasRelease bool
	}

	results := make([]checkOutcome, len(entries))
	sem := make(chan struct{}, updateCheckConcurrency)
	var wg sync.WaitGroup

	for i, entry := range entries {
		wg.Add(1)
		go func(idx int, e domain.ModEntry) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = checkOutcome{
					id:        e.ID,
					status:    domain.StatusError,
					lastError: ctx.Err().Error(),
				}
				return
			}

			out := checkOutcome{id: e.ID}
			releases, err := s.FetchReleases(ctx, e.RepoOwner, e.RepoName)
			if err != nil {
				out.status = domain.StatusError
				out.lastError = err.Error()
				results[idx] = out
				return
			}

			match := matcher.Match(releases, inst, &bl, e.AllowPrerelease, e.AssetPattern)
			if match.Release != nil {
				out.hasRelease = true
				out.latestTag = match.Release.TagName
				out.notes = match.Release.Body
				out.url = match.Release.HTMLURL
			}

			out.status = computeModStatus(inst, e, match)
			results[idx] = out
		}(i, entry)
	}
	wg.Wait()

	byID := make(map[string]checkOutcome, len(results))
	for _, r := range results {
		byID[r.id] = r
	}

	s.mu.Lock()
	list := slices.Clone(s.state.ModsByInstance[inst.ID])
	for i := range list {
		r, ok := byID[list[i].ID]
		if !ok {
			continue
		}
		if r.hasRelease {
			list[i].LatestTag = r.latestTag
			list[i].LatestReleaseNotes = r.notes
			list[i].LatestReleaseURL = r.url
		}
		list[i].Status = r.status
		list[i].LastError = r.lastError
	}
	prev := s.state.ModsByInstance[inst.ID]
	s.state.ModsByInstance[inst.ID] = list
	err := s.store.SaveState(s.state)
	if err != nil {
		s.state.ModsByInstance[inst.ID] = prev
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	return s.ModsForInstance(inst), nil
}

func (s *Service) GetModReleases(ctx context.Context, inst domain.Instance, modID string) ([]domain.Release, matcher.MatchResult, error) {
	entry, err := s.getEntry(inst.ID, modID)
	if err != nil {
		return nil, matcher.MatchResult{}, err
	}
	releases, err := s.FetchReleases(ctx, entry.RepoOwner, entry.RepoName)
	if err != nil {
		return nil, matcher.MatchResult{}, err
	}
	bl := s.Blacklist()
	match := matcher.Match(releases, inst, &bl, entry.AllowPrerelease, entry.AssetPattern)
	return releases, match, nil
}

func (s *Service) UpdateMod(ctx context.Context, inst domain.Instance, modID string, forceWarnings bool, onProgress func(int64, int64)) (UpdateOutcome, error) {
	entry, err := s.getEntry(inst.ID, modID)
	if err != nil {
		return UpdateOutcome{}, err
	}

	releases, err := s.FetchReleases(ctx, entry.RepoOwner, entry.RepoName)
	if err != nil {
		return UpdateOutcome{}, err
	}

	bl := s.Blacklist()
	match := matcher.Match(releases, inst, &bl, entry.AllowPrerelease, entry.AssetPattern)
	if match.Release == nil || match.Asset == nil || !match.Confident || match.AllFiltered {
		updated, saveErr := s.mutateEntry(inst.ID, modID, func(e *domain.ModEntry) {
			applyLatestRelease(e, match.Release)
			e.Status = domain.StatusNeedsSelection
			e.LastError = ""
		})
		if saveErr != nil {
			return UpdateOutcome{}, saveErr
		}
		return UpdateOutcome{Entry: updated, Release: match.Release, NeedsSelection: true}, nil
	}

	exists, _, _ := installer.DetectFileState(inst, entry.InstalledFileName)
	if entry.InstalledTag == match.Release.TagName && exists {
		updated, saveErr := s.mutateEntry(inst.ID, modID, func(e *domain.ModEntry) {
			applyLatestRelease(e, match.Release)
			if e.Pinned {
				e.Status = domain.StatusPinned
			} else {
				e.Status = domain.StatusUpToDate
			}
			e.LastError = ""
		})
		if saveErr != nil {
			return UpdateOutcome{}, saveErr
		}
		return UpdateOutcome{Entry: updated, Release: match.Release, Updated: false}, nil
	}

	staged, err := s.PrepareInstall(ctx, inst, *match.Asset, onProgress)
	if err != nil {
		return UpdateOutcome{}, err
	}

	if len(staged.Warnings) > 0 && !forceWarnings {
		applyLatestRelease(&entry, match.Release)
		return UpdateOutcome{
			Entry:    entry,
			Release:  match.Release,
			Updated:  false,
			Warnings: slices.Clone(staged.Warnings),
			Staged:   staged,
		}, nil
	}

	warnings := slices.Clone(staged.Warnings)
	committed, err := s.CommitInstall(inst, CommitRequest{
		ModID:           entry.ID,
		Owner:           entry.RepoOwner,
		Repo:            entry.RepoName,
		DisplayName:     entry.DisplayName,
		AllowPrerelease: entry.AllowPrerelease,
		Pinned:          entry.Pinned,
		AssetPattern:    entry.AssetPattern,
		Release:         *match.Release,
		Staged:          staged,
	})
	if err != nil {
		return UpdateOutcome{}, err
	}
	return UpdateOutcome{
		Entry:    committed,
		Release:  match.Release,
		Updated:  true,
		Warnings: warnings,
	}, nil
}

func (s *Service) UpdateAll(ctx context.Context, inst domain.Instance, onProgress func(modName string, done, total int)) (*BatchUpdateReport, error) {
	s.mu.Lock()
	entries := slices.Clone(s.state.ModsByInstance[inst.ID])
	s.mu.Unlock()

	report := &BatchUpdateReport{
		SkippedWarnings: map[string][]string{},
		Failed:          map[string]error{},
	}

	total := len(entries)
	for i, entry := range entries {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		label := modLabel(entry)
		if onProgress != nil {
			onProgress(label, i, total)
		}
		if entry.Pinned {
			report.SkippedPinned = append(report.SkippedPinned, label)
			continue
		}

		outcome, err := s.UpdateMod(ctx, inst, entry.ID, false, nil)
		if err != nil {
			report.Failed[label] = err
			continue
		}
		if outcome.Staged != nil {
			outcome.Staged.Cleanup()
		}
		switch {
		case outcome.NeedsSelection:
			report.SkippedAmbiguous = append(report.SkippedAmbiguous, label)
		case len(outcome.Warnings) > 0 && !outcome.Updated:
			report.SkippedWarnings[label] = outcome.Warnings
		case outcome.Updated:
			report.Updated = append(report.Updated, label)
		}
	}

	if onProgress != nil {
		onProgress("", total, total)
	}
	return report, nil
}

func (s *Service) TogglePin(instanceID, modID string) (domain.ModEntry, error) {
	return s.mutateEntry(instanceID, modID, func(e *domain.ModEntry) {
		e.Pinned = !e.Pinned
		if e.Pinned {
			e.Status = domain.StatusPinned
			return
		}
		switch {
		case e.InstalledTag == "":
			e.Status = domain.StatusNotInstalled
		case e.LatestTag != "" && e.LatestTag != e.InstalledTag:
			e.Status = domain.StatusUpdateAvailable
		default:
			e.Status = domain.StatusUpToDate
		}
	})
}

func (s *Service) TogglePrerelease(instanceID, modID string) (domain.ModEntry, error) {
	return s.mutateEntry(instanceID, modID, func(e *domain.ModEntry) {
		e.AllowPrerelease = !e.AllowPrerelease
	})
}

func (s *Service) UpdateAssetPattern(instanceID, modID, pattern string) (domain.ModEntry, error) {
	trimmed := strings.TrimSpace(pattern)
	return s.mutateEntry(instanceID, modID, func(e *domain.ModEntry) {
		e.AssetPattern = trimmed
	})
}

func (s *Service) UninstallMod(inst domain.Instance, modID string) error {
	entry, err := s.getEntry(inst.ID, modID)
	if err != nil {
		return err
	}
	if err := installer.Uninstall(inst, entry.InstalledFileName); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.state.ModsByInstance[inst.ID]
	next := slices.DeleteFunc(slices.Clone(prev), func(e domain.ModEntry) bool {
		return e.ID == modID
	})
	s.state.ModsByInstance[inst.ID] = next
	if err := s.store.SaveState(s.state); err != nil {
		s.state.ModsByInstance[inst.ID] = prev
		return err
	}
	return nil
}

func (s *Service) getEntry(instanceID, modID string) (domain.ModEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.state.ModsByInstance[instanceID] {
		if e.ID == modID {
			return e, nil
		}
	}
	return domain.ModEntry{}, fmt.Errorf("mod %q not found in instance %q", modID, instanceID)
}

func (s *Service) mutateEntry(instanceID, modID string, fn func(*domain.ModEntry)) (domain.ModEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prev := s.state.ModsByInstance[instanceID]
	next := slices.Clone(prev)
	idx := -1
	for i := range next {
		if next[i].ID == modID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return domain.ModEntry{}, fmt.Errorf("mod %q not found in instance %q", modID, instanceID)
	}

	fn(&next[idx])
	s.state.ModsByInstance[instanceID] = next
	if err := s.store.SaveState(s.state); err != nil {
		s.state.ModsByInstance[instanceID] = prev
		return domain.ModEntry{}, err
	}
	return next[idx], nil
}

func (s *Service) findEntryLocked(instanceID, modID, owner, repo string) (domain.ModEntry, bool) {
	entries := s.state.ModsByInstance[instanceID]
	if modID != "" {
		for _, e := range entries {
			if e.ID == modID {
				return e, true
			}
		}
	}
	if owner != "" && repo != "" {
		for _, e := range entries {
			if strings.EqualFold(e.RepoOwner, owner) && strings.EqualFold(e.RepoName, repo) {
				return e, true
			}
		}
	}
	return domain.ModEntry{}, false
}

func computeModStatus(inst domain.Instance, entry domain.ModEntry, match matcher.MatchResult) domain.ModStatus {
	if entry.Pinned {
		return domain.StatusPinned
	}
	if match.Release == nil || match.Asset == nil || !match.Confident || match.AllFiltered {
		return domain.StatusNeedsSelection
	}
	exists, _, _ := installer.DetectFileState(inst, entry.InstalledFileName)
	if entry.InstalledTag == "" || !exists {
		return domain.StatusNotInstalled
	}
	if entry.InstalledTag != match.Release.TagName {
		return domain.StatusUpdateAvailable
	}
	return domain.StatusUpToDate
}

func modLabel(e domain.ModEntry) string {
	if strings.TrimSpace(e.DisplayName) != "" {
		return e.DisplayName
	}
	return e.RepoOwner + "/" + e.RepoName
}

func cloneConfig(c config.Config) config.Config {
	c.CustomDirs = slices.Clone(c.CustomDirs)
	return c
}

func cloneBlacklist(b config.Blacklist) config.Blacklist {
	b.ExcludeKeywords = slices.Clone(b.ExcludeKeywords)
	b.ExcludeSuffixes = slices.Clone(b.ExcludeSuffixes)
	b.ExcludeRegex = slices.Clone(b.ExcludeRegex)
	return b
}

func generateUniqueCustomID(existing []config.CustomDirConfig) string {
	used := make(map[string]struct{}, len(existing))
	for _, d := range existing {
		used[d.ID] = struct{}{}
	}
	for {
		id := generateID("custom")
		if _, dup := used[id]; !dup {
			return id
		}
	}
}

func applyLatestRelease(e *domain.ModEntry, rel *domain.Release) {
	if rel == nil {
		return
	}
	e.LatestTag = rel.TagName
	e.LatestReleaseNotes = rel.Body
	e.LatestReleaseURL = rel.HTMLURL
}

func generateID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}
