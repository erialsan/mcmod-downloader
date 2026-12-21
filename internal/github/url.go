package github

import (
	"fmt"
	"net/url"
	"strings"
)

func ParseRepoURL(raw string) (owner, repo string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", fmt.Errorf("empty repository reference")
	}

	var rawPath string
	lower := strings.ToLower(s)
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil {
			return "", "", fmt.Errorf("invalid repository URL %q: %w", raw, err)
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return "", "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
		}
		host := strings.ToLower(u.Host)
		if host != "github.com" && host != "www.github.com" {
			return "", "", fmt.Errorf("unsupported host %q (expected github.com)", u.Host)
		}
		rawPath = u.Path
	case strings.HasPrefix(lower, "github.com/") || strings.HasPrefix(lower, "www.github.com/"):
		u, err := url.Parse("https://" + s)
		if err != nil {
			return "", "", fmt.Errorf("invalid repository URL %q: %w", raw, err)
		}
		rawPath = u.Path
	default:
		if strings.HasPrefix(s, "/") {
			return "", "", fmt.Errorf("invalid repository reference %q", raw)
		}
		first, _, _ := strings.Cut(s, "/")
		if strings.ContainsAny(first, ".:") {
			return "", "", fmt.Errorf("unsupported host or format in %q", raw)
		}
		rawPath = s
	}

	trimmed := strings.Trim(rawPath, "/")
	if trimmed == "" {
		return "", "", fmt.Errorf("missing owner/repo in %q", raw)
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) < 2 {
		return "", "", fmt.Errorf("expected owner/repo in %q", raw)
	}
	if len(parts) > 2 && parts[2] != "releases" {
		return "", "", fmt.Errorf("unexpected repository path in %q", raw)
	}

	owner = parts[0]
	repo = strings.TrimSuffix(parts[1], ".git")
	if !validSegment(owner, false) || !validSegment(repo, true) {
		return "", "", fmt.Errorf("invalid owner or repo in %q", raw)
	}
	return owner, repo, nil
}

func validSegment(s string, allowDot bool) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isAlphaNum(c) || c == '-' || c == '_' || (allowDot && c == '.') {
			continue
		}
		return false
	}
	return true
}

func isAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
