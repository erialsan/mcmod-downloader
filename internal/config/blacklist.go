package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type Blacklist struct {
	Version         int      `json:"version"`
	ExcludeKeywords []string `json:"exclude_keywords"`
	ExcludeSuffixes []string `json:"exclude_suffixes"`
	ExcludeRegex    []string `json:"exclude_regex"`
}

func DefaultBlacklist() *Blacklist {
	return &Blacklist{
		Version: 1,
		ExcludeKeywords: []string{
			"sources",
			"source",
			"javadoc",
			"dev",
			"dev-shadow",
			"deobf",
			"unmapped",
			"api",
			"slim",
			"test",
			"predowngrade",
		},
		ExcludeSuffixes: []string{
			"-sources.jar",
			"-javadoc.jar",
			"-dev.jar",
			"-api.jar",
			"-predowngrade.jar",
		},
		ExcludeRegex: []string{},
	}
}

func (b *Blacklist) Validate() error {
	if b == nil {
		return errors.New("blacklist is nil")
	}
	for _, pattern := range b.ExcludeRegex {
		if pattern == "" {
			continue
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("invalid exclude_regex %q: %w", pattern, err)
		}
	}
	return nil
}

func (b *Blacklist) Match(filename string) (excluded bool, reason string) {
	if b == nil || filename == "" {
		return false, ""
	}

	base := filepath.Base(filename)
	lowerBase := strings.ToLower(base)

	for _, suffix := range b.ExcludeSuffixes {
		if suffix == "" {
			continue
		}
		if strings.HasSuffix(lowerBase, strings.ToLower(suffix)) {
			return true, "suffix:" + suffix
		}
	}

	stem := strings.TrimSuffix(base, filepath.Ext(base))
	tokens := splitTokens(strings.ToLower(stem))
	for _, kw := range b.ExcludeKeywords {
		kwTokens := splitTokens(strings.ToLower(kw))
		if len(kwTokens) > 0 && containsTokenSeq(tokens, kwTokens) {
			return true, "keyword:" + kw
		}
	}

	for _, pattern := range b.ExcludeRegex {
		if pattern == "" {
			continue
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			continue
		}
		if re.MatchString(base) {
			return true, "regex:" + pattern
		}
	}

	return false, ""
}

func splitTokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == '-' || r == '_' || r == '+' || r == '.' || unicode.IsSpace(r)
	})
}

func containsTokenSeq(tokens, seq []string) bool {
	if len(seq) == 0 || len(seq) > len(tokens) {
		return false
	}
	for i := 0; i <= len(tokens)-len(seq); i++ {
		if slices.Equal(tokens[i:i+len(seq)], seq) {
			return true
		}
	}
	return false
}
