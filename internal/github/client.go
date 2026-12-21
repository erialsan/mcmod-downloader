package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/erialsan/mcmod-downloader/internal/domain"
)

const (
	defaultBaseURL = "https://api.github.com"
	userAgent      = "mcmod-downloader"
	apiVersion     = "2022-11-28"
)

var (
	ErrNotFound    = errors.New("github repository not found")
	ErrRateLimited = errors.New("github API rate limit exceeded")
)

type RateLimit struct {
	Limit     int
	Remaining int
	Reset     time.Time
	Known     bool
}

type Client struct {
	BaseURL    string
	HTTPClient *http.Client

	mu        sync.RWMutex
	token     string
	rateLimit RateLimit
}

func NewClient(token string) *Client {
	return &Client{
		BaseURL: defaultBaseURL,
		HTTPClient: &http.Client{
			Timeout: 60 * time.Second,
		},
		token: strings.TrimSpace(token),
	}
}

func (c *Client) SetToken(token string) {
	c.mu.Lock()
	c.token = strings.TrimSpace(token)
	c.mu.Unlock()
}

func (c *Client) effectiveToken() (token, source string) {
	c.mu.RLock()
	cfgToken := c.token
	c.mu.RUnlock()
	if cfgToken != "" {
		return cfgToken, "config"
	}
	if envToken := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); envToken != "" {
		return envToken, "env"
	}
	return "", "none"
}

func (c *Client) TokenSource() string {
	_, src := c.effectiveToken()
	return src
}

func (c *Client) RateLimit() RateLimit {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.rateLimit
}

func (c *Client) baseURL() string {
	if u := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/"); u != "" {
		return u
	}
	return defaultBaseURL
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

type ghRelease struct {
	ID          int64     `json:"id"`
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []ghAsset `json:"assets"`
}

type ghAsset struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
	ContentType        string `json:"content_type"`
}

func (c *Client) FetchReleases(ctx context.Context, owner, repo, etag string) (releases []domain.Release, newETag string, notModified bool, err error) {
	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases?per_page=30",
		c.baseURL(), url.PathEscape(owner), url.PathEscape(repo))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", userAgent)
	if token, _ := c.effectiveToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, "", false, fmt.Errorf("fetch releases for %s/%s: %w", owner, repo, err)
	}
	defer resp.Body.Close()

	rl := c.updateRateLimit(resp.Header)
	respETag := resp.Header.Get("ETag")

	if resp.StatusCode != http.StatusOK {
		switch resp.StatusCode {
		case http.StatusNotModified:
			if respETag == "" {
				respETag = etag
			}
			return nil, respETag, true, nil
		case http.StatusNotFound:
			return nil, "", false, fmt.Errorf("%w: %s/%s", ErrNotFound, owner, repo)
		case http.StatusForbidden, http.StatusTooManyRequests:
			if rl.Known && rl.Remaining == 0 {
				if !rl.Reset.IsZero() {
					return nil, "", false, fmt.Errorf("%w (resets at %s)", ErrRateLimited, rl.Reset.UTC().Format(time.RFC3339))
				}
				return nil, "", false, ErrRateLimited
			}
		}
		if msg := readAPIErrorMessage(resp.Body); msg != "" {
			return nil, "", false, fmt.Errorf("github API %d for %s/%s: %s", resp.StatusCode, owner, repo, msg)
		}
		return nil, "", false, fmt.Errorf("github API %d for %s/%s", resp.StatusCode, owner, repo)
	}

	var raw []ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, "", false, fmt.Errorf("decode releases for %s/%s: %w", owner, repo, err)
	}

	out := make([]domain.Release, len(raw))
	for i, r := range raw {
		assets := make([]domain.Asset, len(r.Assets))
		for j, a := range r.Assets {
			assets[j] = domain.Asset{
				ID:          a.ID,
				Name:        a.Name,
				Size:        a.Size,
				DownloadURL: a.BrowserDownloadURL,
				ContentType: a.ContentType,
			}
		}
		out[i] = domain.Release{
			ID:          r.ID,
			TagName:     r.TagName,
			Name:        r.Name,
			Body:        r.Body,
			HTMLURL:     r.HTMLURL,
			Draft:       r.Draft,
			Prerelease:  r.Prerelease,
			PublishedAt: r.PublishedAt,
			Assets:      assets,
		}
	}

	return out, respETag, false, nil
}

func (c *Client) updateRateLimit(h http.Header) RateLimit {
	var rl RateLimit
	if v, err := strconv.Atoi(h.Get("X-RateLimit-Limit")); err == nil {
		rl.Limit = v
	}
	if v, err := strconv.Atoi(h.Get("X-RateLimit-Remaining")); err == nil {
		rl.Remaining = v
		rl.Known = true
	}
	if v, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		rl.Reset = time.Unix(v, 0)
	}
	if rl.Known {
		c.mu.Lock()
		c.rateLimit = rl
		c.mu.Unlock()
	}
	return rl
}

func readAPIErrorMessage(r io.Reader) string {
	var body struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 8192)).Decode(&body); err != nil {
		return ""
	}
	return strings.TrimSpace(body.Message)
}

func (c *Client) DownloadAsset(ctx context.Context, downloadURL string, w io.Writer, onProgress func(downloaded, total int64)) error {
	if strings.TrimSpace(downloadURL) == "" {
		return errors.New("empty download URL")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return fmt.Errorf("create download request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/octet-stream")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("download asset: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	buf := make([]byte, 32*1024)
	var downloaded int64
	reported := false

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			written, writeErr := w.Write(buf[:n])
			downloaded += int64(written)
			if writeErr != nil {
				return fmt.Errorf("write asset: %w", writeErr)
			}
			if written != n {
				return io.ErrShortWrite
			}
			if onProgress != nil {
				onProgress(downloaded, total)
				reported = true
			}
		}
		if readErr == io.EOF {
			if onProgress != nil && !reported {
				onProgress(downloaded, total)
			}
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("read asset body: %w", readErr)
		}
	}
}
