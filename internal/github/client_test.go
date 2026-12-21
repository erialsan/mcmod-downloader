package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseRepoURL(t *testing.T) {
	valid := []struct {
		in    string
		owner string
		repo  string
	}{
		{"CaffeineMC/sodium", "CaffeineMC", "sodium"},
		{"CaffeineMC/sodium.git", "CaffeineMC", "sodium"},
		{"https://github.com/CaffeineMC/sodium", "CaffeineMC", "sodium"},
		{"http://github.com/CaffeineMC/sodium/", "CaffeineMC", "sodium"},
		{"https://github.com/CaffeineMC/sodium.git", "CaffeineMC", "sodium"},
		{"github.com/CaffeineMC/sodium", "CaffeineMC", "sodium"},
		{"https://www.github.com/CaffeineMC/sodium/releases/tag/mc1.21-0.6.0", "CaffeineMC", "sodium"},
		{"https://github.com/owner-1/my.mod_v2/releases", "owner-1", "my.mod_v2"},
	}
	for _, tc := range valid {
		owner, repo, err := ParseRepoURL(tc.in)
		if err != nil {
			t.Errorf("ParseRepoURL(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if owner != tc.owner || repo != tc.repo {
			t.Errorf("ParseRepoURL(%q) = (%q, %q), want (%q, %q)", tc.in, owner, repo, tc.owner, tc.repo)
		}
	}

	invalid := []string{
		"",
		"   ",
		"onlyowner",
		"/owner/repo",
		"https://gitlab.com/owner/repo",
		"gitlab.com/owner/repo",
		"ftp://github.com/owner/repo",
		"https://github.com/onlyowner",
		"https://github.com/",
		"owner/repo/extra",
		"owner/.git",
		"owner/bad repo",
	}
	for _, in := range invalid {
		if owner, repo, err := ParseRepoURL(in); err == nil {
			t.Errorf("ParseRepoURL(%q) succeeded with (%q, %q), expected error", in, owner, repo)
		}
	}
}

func TestTokenSourceAndAuthHeader(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	c := NewClient("")
	if got := c.TokenSource(); got != "none" {
		t.Fatalf("TokenSource() = %q, want none", got)
	}

	t.Setenv("GITHUB_TOKEN", "env-secret")
	if got := c.TokenSource(); got != "env" {
		t.Fatalf("TokenSource() = %q, want env", got)
	}

	c.SetToken("cfg-secret")
	if got := c.TokenSource(); got != "config" {
		t.Fatalf("TokenSource() = %q, want config", got)
	}
}

func TestFetchReleasesSuccessAndETag304(t *testing.T) {
	resetUnix := int64(1735689600)
	var gotAuth, gotIfNoneMatch, gotVersion string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/octo/mod/releases" || r.URL.Query().Get("per_page") != "30" {
			t.Errorf("unexpected request URL: %s", r.URL.String())
		}
		gotAuth = r.Header.Get("Authorization")
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		gotVersion = r.Header.Get("X-GitHub-Api-Version")

		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "4999")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(resetUnix, 10))
		w.Header().Set("ETag", `"v1-etag"`)

		if gotIfNoneMatch == `"v1-etag"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[
			{
				"id": 101,
				"tag_name": "v1.2.3",
				"name": "Release 1.2.3",
				"body": "Changelog",
				"html_url": "https://github.com/octo/mod/releases/tag/v1.2.3",
				"draft": false,
				"prerelease": false,
				"published_at": "2025-01-01T00:00:00Z",
				"assets": [
					{
						"id": 202,
						"name": "mod-1.2.3.jar",
						"size": 12345,
						"browser_download_url": "https://example.invalid/mod-1.2.3.jar",
						"content_type": "application/java-archive"
					}
				]
			}
		]`)
	}))
	defer srv.Close()

	c := NewClient("test-pat")
	c.BaseURL = srv.URL

	releases, etag, notMod, err := c.FetchReleases(context.Background(), "octo", "mod", "")
	if err != nil {
		t.Fatalf("FetchReleases 200: %v", err)
	}
	if notMod || etag != `"v1-etag"` {
		t.Fatalf("got notMod=%v etag=%q, want false and %q", notMod, etag, `"v1-etag"`)
	}
	if gotAuth != "Bearer test-pat" {
		t.Errorf("Authorization = %q, want Bearer test-pat", gotAuth)
	}
	if gotVersion != apiVersion {
		t.Errorf("X-GitHub-Api-Version = %q, want %q", gotVersion, apiVersion)
	}
	if len(releases) != 1 || releases[0].TagName != "v1.2.3" || len(releases[0].Assets) != 1 ||
		releases[0].Assets[0].DownloadURL != "https://example.invalid/mod-1.2.3.jar" {
		t.Fatalf("unexpected releases: %+v", releases)
	}

	rl := c.RateLimit()
	if !rl.Known || rl.Limit != 5000 || rl.Remaining != 4999 || !rl.Reset.Equal(time.Unix(resetUnix, 0)) {
		t.Errorf("unexpected rate limit: %+v", rl)
	}

	// Second call with ETag -> 304 Not Modified
	releases, etag, notMod, err = c.FetchReleases(context.Background(), "octo", "mod", etag)
	if err != nil {
		t.Fatalf("FetchReleases 304: %v", err)
	}
	if !notMod || len(releases) != 0 || etag != `"v1-etag"` {
		t.Errorf("got releases=%v etag=%q notMod=%v, want empty, %q, true", releases, etag, notMod, `"v1-etag"`)
	}
}

func TestFetchReleasesErrors(t *testing.T) {
	t.Run("403 rate limited", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-RateLimit-Limit", "60")
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1735689600")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
		}))
		defer srv.Close()

		c := NewClient("")
		c.BaseURL = srv.URL

		_, _, _, err := c.FetchReleases(context.Background(), "octo", "mod", "")
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("expected ErrRateLimited, got: %v", err)
		}
		if rl := c.RateLimit(); !rl.Known || rl.Remaining != 0 || rl.Limit != 60 {
			t.Errorf("unexpected rate limit after 403: %+v", rl)
		}
	})

	t.Run("403 non-rate-limit without remaining header", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-RateLimit-Limit", "60")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"message":"Resource not accessible by integration"}`)
		}))
		defer srv.Close()

		c := NewClient("")
		c.BaseURL = srv.URL

		_, _, _, err := c.FetchReleases(context.Background(), "octo", "mod", "")
		if err == nil {
			t.Fatalf("expected error, got nil")
		}
		if errors.Is(err, ErrRateLimited) {
			t.Fatalf("did not expect ErrRateLimited without X-RateLimit-Remaining, got: %v", err)
		}
		if !strings.Contains(err.Error(), "Resource not accessible") {
			t.Errorf("expected API message in error, got: %v", err)
		}
		if rl := c.RateLimit(); rl.Known {
			t.Errorf("expected rate limit Known=false without remaining header, got: %+v", rl)
		}
	})

	t.Run("404 not found", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
		}))
		defer srv.Close()

		c := NewClient("")
		c.BaseURL = srv.URL

		_, _, _, err := c.FetchReleases(context.Background(), "octo", "missing", "")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got: %v", err)
		}
	})
}

func TestDownloadAsset(t *testing.T) {
	payload := bytes.Repeat([]byte("abcdefgh"), 10*1024) // 80KB (> 32KB chunk)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.jar":
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		case "/fail.jar":
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()

	c := NewClient("")

	var buf bytes.Buffer
	var progressCalls int
	var lastDownloaded, lastTotal int64
	err := c.DownloadAsset(context.Background(), srv.URL+"/ok.jar", &buf, func(downloaded, total int64) {
		progressCalls++
		lastDownloaded = downloaded
		lastTotal = total
	})
	if err != nil {
		t.Fatalf("DownloadAsset ok: %v", err)
	}
	if !bytes.Equal(buf.Bytes(), payload) {
		t.Fatalf("downloaded %d bytes, want %d matching payload", buf.Len(), len(payload))
	}
	if progressCalls < 2 || lastDownloaded != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Errorf("unexpected progress: calls=%d downloaded=%d total=%d", progressCalls, lastDownloaded, lastTotal)
	}

	err = c.DownloadAsset(context.Background(), srv.URL+"/fail.jar", &bytes.Buffer{}, nil)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("expected 502 error, got: %v", err)
	}
}
