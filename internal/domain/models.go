package domain

import "time"

type LoaderType string

const (
	LoaderVanilla  LoaderType = "vanilla"
	LoaderFabric   LoaderType = "fabric"
	LoaderQuilt    LoaderType = "quilt"
	LoaderForge    LoaderType = "forge"
	LoaderNeoForge LoaderType = "neoforge"
	LoaderUnknown  LoaderType = "unknown"
)

type Instance struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Source        string     `json:"source"` // "prism" | "custom"
	RootDir       string     `json:"root_dir"`
	ModsDir       string     `json:"mods_dir"`
	MCVersion     string     `json:"mc_version"`
	Loader        LoaderType `json:"loader"`
	LoaderVersion string     `json:"loader_version,omitempty"`
}

type ModStatus string

const (
	StatusUpToDate        ModStatus = "up_to_date"
	StatusUpdateAvailable ModStatus = "update_available"
	StatusPinned          ModStatus = "pinned"
	StatusNotInstalled    ModStatus = "not_installed"
	StatusNeedsSelection  ModStatus = "needs_selection"
	StatusError           ModStatus = "error"
)

type ModEntry struct {
	ID                 string    `json:"id"`
	RepoOwner          string    `json:"repo_owner"`
	RepoName           string    `json:"repo_name"`
	DisplayName        string    `json:"display_name,omitempty"`
	AllowPrerelease    bool      `json:"allow_prerelease,omitempty"`
	Pinned             bool      `json:"pinned,omitempty"`
	AssetPattern       string    `json:"asset_pattern,omitempty"`
	InstalledTag       string    `json:"installed_tag,omitempty"`
	InstalledAssetName string    `json:"installed_asset_name,omitempty"`
	InstalledFileName  string    `json:"installed_file_name,omitempty"`
	InstalledSHA256    string    `json:"installed_sha256,omitempty"`
	InstalledAt        time.Time `json:"installed_at,omitempty"`
	LatestTag          string    `json:"latest_tag,omitempty"`
	LatestReleaseNotes string    `json:"latest_release_notes,omitempty"`
	LatestReleaseURL   string    `json:"latest_release_url,omitempty"`
	Status             ModStatus `json:"status,omitempty"`
	LastError          string    `json:"last_error,omitempty"`
}

type Release struct {
	ID          int64     `json:"id"`
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name,omitempty"`
	Body        string    `json:"body,omitempty"`
	HTMLURL     string    `json:"html_url,omitempty"`
	Draft       bool      `json:"draft,omitempty"`
	Prerelease  bool      `json:"prerelease,omitempty"`
	PublishedAt time.Time `json:"published_at,omitempty"`
	Assets      []Asset   `json:"assets,omitempty"`
}

type Asset struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"download_url"`
	ContentType string `json:"content_type,omitempty"`
}

type JARMetadata struct {
	Loaders         []LoaderType `json:"loaders,omitempty"`
	ModID           string       `json:"mod_id,omitempty"`
	Name            string       `json:"name,omitempty"`
	Version         string       `json:"version,omitempty"`
	MCVersionRanges []string     `json:"mc_version_ranges,omitempty"`
	Files           []string     `json:"files,omitempty"`
}
