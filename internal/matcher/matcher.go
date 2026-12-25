package matcher

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/domain"
)

type AssetCandidate struct {
	Asset         domain.Asset
	Score         int
	Excluded      bool
	ExcludeReason string
	Reasons       []string
}

type MatchResult struct {
	Release     *domain.Release
	Asset       *domain.Asset
	Candidates  []AssetCandidate
	Confident   bool
	Reason      string
	AllFiltered bool
}

type evaluatedRelease struct {
	release    domain.Release
	candidates []AssetCandidate
	bestIdx    int // index in candidates of best non-excluded, or -1
	bestScore  int
	runnerUp   int
	hasRunner  bool
	conflict   bool
}

// Match selects the best eligible release and .jar asset for the target instance.
func Match(releases []domain.Release, inst domain.Instance, bl *config.Blacklist, allowPrerelease bool, savedPattern string) MatchResult {
	var eligible []domain.Release
	for _, r := range releases {
		if r.Draft || (!allowPrerelease && r.Prerelease) {
			continue
		}
		eligible = append(eligible, r)
	}
	if len(eligible) == 0 {
		return MatchResult{Reason: "該当するリリースがありません"}
	}

	sort.SliceStable(eligible, func(i, j int) bool {
		ti, tj := eligible[i].PublishedAt, eligible[j].PublishedAt
		if ti.Equal(tj) {
			return false
		}
		if ti.IsZero() {
			return false
		}
		if tj.IsZero() {
			return true
		}
		return ti.After(tj)
	})

	var best *evaluatedRelease
	var firstConflicting *evaluatedRelease
	var firstAllFiltered *evaluatedRelease

	// Prefer the newest release without an explicit loader/MC-version conflict;
	// asset scores rank candidates within a release, not older releases over newer ones.
	for _, rel := range eligible {
		ev := evaluateRelease(rel, inst, bl, savedPattern)
		if len(ev.candidates) == 0 {
			continue
		}
		if ev.bestIdx < 0 {
			if firstAllFiltered == nil {
				evCopy := ev
				firstAllFiltered = &evCopy
			}
			continue
		}
		if !ev.conflict {
			evCopy := ev
			best = &evCopy
			break
		}
		if firstConflicting == nil {
			evCopy := ev
			firstConflicting = &evCopy
		}
	}

	if best == nil {
		best = firstConflicting
	}

	if best == nil {
		if firstAllFiltered != nil {
			rel := firstAllFiltered.release
			return MatchResult{
				Release:     &rel,
				Candidates:  firstAllFiltered.candidates,
				Confident:   false,
				AllFiltered: true,
				Reason:      "最新リリースの全JARアセットがブラックリストで除外されました",
			}
		}
		return MatchResult{Reason: "JARアセットが見つかりません"}
	}

	rel := best.release
	winner := best.candidates[best.bestIdx]
	asset := winner.Asset

	confident := !best.conflict && (!best.hasRunner || winner.Score-best.runnerUp >= 10)

	sorted := slices.Clone(best.candidates)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Excluded != sorted[j].Excluded {
			return !sorted[i].Excluded
		}
		return sorted[i].Score > sorted[j].Score
	})

	reason := strings.Join(winner.Reasons, ", ")
	if reason == "" {
		if confident {
			reason = "唯一のJARアセット"
		} else {
			reason = "スコア差が小さく手動確認が必要です"
		}
	}

	return MatchResult{
		Release:    &rel,
		Asset:      &asset,
		Candidates: sorted,
		Confident:  confident,
		Reason:     reason,
	}
}

func evaluateRelease(rel domain.Release, inst domain.Instance, bl *config.Blacklist, savedPattern string) evaluatedRelease {
	ev := evaluatedRelease{
		release: rel,
		bestIdx: -1,
	}

	instMajorMinor := majorMinor(inst.MCVersion)
	modVer := releaseModVersion(rel.TagName)
	relMCVersions := extractMCVersions(rel.TagName+" "+rel.Name, modVer)

	type scoredMeta struct {
		idx      int
		score    int
		conflict bool
	}
	var valid []scoredMeta

	for _, asset := range rel.Assets {
		if !strings.HasSuffix(strings.ToLower(asset.Name), ".jar") {
			continue
		}

		cand := AssetCandidate{Asset: asset}
		if excluded, reason := bl.Match(asset.Name); excluded {
			cand.Excluded = true
			cand.ExcludeReason = reason
			ev.candidates = append(ev.candidates, cand)
			continue
		}

		score, reasons, conflict := scoreAsset(asset.Name, inst, instMajorMinor, relMCVersions, modVer, savedPattern)
		cand.Score = score
		cand.Reasons = reasons
		idx := len(ev.candidates)
		ev.candidates = append(ev.candidates, cand)
		valid = append(valid, scoredMeta{idx: idx, score: score, conflict: conflict})
	}

	if len(valid) == 0 {
		return ev
	}

	sort.SliceStable(valid, func(i, j int) bool {
		if valid[i].score != valid[j].score {
			return valid[i].score > valid[j].score
		}
		return !valid[i].conflict && valid[j].conflict
	})

	ev.bestIdx = valid[0].idx
	ev.bestScore = valid[0].score
	ev.conflict = valid[0].conflict
	if len(valid) > 1 {
		ev.hasRunner = true
		ev.runnerUp = valid[1].score
	}
	return ev
}

func scoreAsset(assetName string, inst domain.Instance, instMajorMinor string, relMCVersions []string, modVer, savedPattern string) (int, []string, bool) {
	score := 0
	var reasons []string
	conflict := false

	if savedPattern != "" {
		if ok, err := filepath.Match(strings.ToLower(savedPattern), strings.ToLower(assetName)); err == nil && ok {
			score += 100
			reasons = append(reasons, fmt.Sprintf("pattern:%s(+100)", savedPattern))
		}
	}

	// Loader matching via filename tokens (avoids matching "forge" inside "neoforge").
	loaders := detectFilenameLoaders(assetName)
	if isModLoader(inst.Loader) && len(loaders) > 0 {
		switch {
		case slices.Contains(loaders, inst.Loader):
			score += 40
			reasons = append(reasons, fmt.Sprintf("loader:%s(+40)", inst.Loader))
		case inst.Loader == domain.LoaderQuilt && slices.Contains(loaders, domain.LoaderFabric):
			score += 20
			reasons = append(reasons, "loader:fabric-on-quilt(+20)")
		default:
			score -= 60
			conflict = true
			reasons = append(reasons, fmt.Sprintf("loader-conflict:%s(-60)", loaders[0]))
		}
	}

	if inst.MCVersion == "" {
		return score, reasons, conflict
	}

	fileMC := extractMCVersions(assetName, modVer)
	if len(fileMC) > 0 {
		switch {
		case slices.Contains(fileMC, inst.MCVersion):
			score += 50
			reasons = append(reasons, fmt.Sprintf("mc:%s(+50)", inst.MCVersion))
		case instMajorMinor != "" && (slices.Contains(fileMC, instMajorMinor) || slices.Contains(fileMC, instMajorMinor+".x")):
			score += 20
			reasons = append(reasons, fmt.Sprintf("mc:%s(+20)", instMajorMinor))
		default:
			score -= 50
			conflict = true
			reasons = append(reasons, fmt.Sprintf("mc-conflict:%s(-50)", fileMC[0]))
		}
	} else if len(relMCVersions) > 0 {
		switch {
		case slices.Contains(relMCVersions, inst.MCVersion):
			score += 15
			reasons = append(reasons, fmt.Sprintf("release-mc:%s(+15)", inst.MCVersion))
		case instMajorMinor != "" && (slices.Contains(relMCVersions, instMajorMinor) || slices.Contains(relMCVersions, instMajorMinor+".x")):
			reasons = append(reasons, fmt.Sprintf("release-mc:%s(+0)", instMajorMinor))
		default:
			score -= 30
			conflict = true
			reasons = append(reasons, fmt.Sprintf("release-mc-conflict:%s(-30)", relMCVersions[0]))
		}
	}

	return score, reasons, conflict
}

func isModLoader(l domain.LoaderType) bool {
	switch l {
	case domain.LoaderFabric, domain.LoaderQuilt, domain.LoaderForge, domain.LoaderNeoForge:
		return true
	default:
		return false
	}
}

func detectFilenameLoaders(name string) []domain.LoaderType {
	stem := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	tokens := strings.FieldsFunc(strings.ToLower(stem), func(r rune) bool {
		return r == '-' || r == '_' || r == '+' || r == '.' || unicode.IsSpace(r)
	})

	var loaders []domain.LoaderType
	add := func(l domain.LoaderType) {
		if !slices.Contains(loaders, l) {
			loaders = append(loaders, l)
		}
	}
	for _, tok := range tokens {
		switch tok {
		case "fabric":
			add(domain.LoaderFabric)
		case "quilt":
			add(domain.LoaderQuilt)
		case "forge":
			add(domain.LoaderForge)
		case "neoforge":
			add(domain.LoaderNeoForge)
		}
	}
	return loaders
}

// Matches MC versions like 1.21, 1.21.1, 1.21.x, mc1.20.4, 26.1, 26.1.1, mc26.1.
var (
	mcVersionRe  = regexp.MustCompile(`(?i)(?:mc)?((?:1\.(?:[7-9]|[1-9]\d)|(?:2[6-9]|[3-9]\d)\.[1-9]\d?)(?:\.(?:\d+|x))?)`)
	tagVersionRe = regexp.MustCompile(`(?i)(mc|v)?(\d+\.\d+(?:\.(?:\d+|x))?)`)
)

// releaseModVersion extracts the release's own version from its tag so bare mod versions
// (e.g. "1.9.2" in "backhand-1.9.2.jar") are not misread as Minecraft versions.
func releaseModVersion(tag string) string {
	matches := tagVersionRe.FindAllStringSubmatchIndex(tag, -1)
	var vPrefixed, bare []string
	for _, m := range matches {
		fullStart, fullEnd := m[0], m[1]
		prefix := ""
		if m[2] >= 0 {
			prefix = strings.ToLower(tag[m[2]:m[3]])
		}
		if fullStart > 0 {
			prev := tag[fullStart-1]
			if isDigit(prev) || (prefix != "" && isAlpha(prev)) || (prev == '.' && fullStart >= 2 && isDigit(tag[fullStart-2])) {
				continue
			}
		}
		if fullEnd < len(tag) && (isDigit(tag[fullEnd]) || (tag[fullEnd] == '.' && fullEnd+1 < len(tag) && isDigit(tag[fullEnd+1]))) {
			continue
		}
		ver := strings.ToLower(tag[m[4]:m[5]])
		if prefix == "mc" || strings.HasSuffix(ver, ".x") {
			continue
		}
		if prefix == "v" {
			vPrefixed = append(vPrefixed, ver)
		} else {
			bare = append(bare, ver)
		}
	}
	if len(vPrefixed) == 1 {
		return vPrefixed[0]
	}
	if len(vPrefixed) == 0 && len(bare) == 1 {
		return bare[0]
	}
	return ""
}

func extractMCVersions(s, ignoreModVer string) []string {
	matches := mcVersionRe.FindAllStringSubmatchIndex(s, -1)
	var out []string
	for _, m := range matches {
		fullStart, fullEnd := m[0], m[1]
		verStart, verEnd := m[2], m[3]
		if fullStart > 0 {
			prev := s[fullStart-1]
			// Skip digits, chained dotted versions (0.1.21), and v-prefixed mod versions (v1.9.0).
			if isDigit(prev) || prev == 'v' || prev == 'V' || (prev == '.' && fullStart >= 2 && isDigit(s[fullStart-2])) {
				continue
			}
		}
		if fullEnd < len(s) && (isDigit(s[fullEnd]) || (s[fullEnd] == '.' && fullEnd+1 < len(s) && isDigit(s[fullEnd+1]))) {
			continue
		}
		v := strings.ToLower(s[verStart:verEnd])
		hasMCPrefix := verStart > fullStart
		if !hasMCPrefix && (strings.HasSuffix(v, ".0") || (ignoreModVer != "" && v == ignoreModVer)) {
			continue
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func majorMinor(v string) string {
	v = strings.TrimSpace(v)
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return ""
	}
	return parts[0] + "." + parts[1]
}

var (
	suggestVerRe      = regexp.MustCompile(`(?i)(?:\bmc|\bv)?\d+(?:\.\d+)+(?:[-._+]?(?:alpha|beta|rc|pre|snapshot|build)(?:\.?\d+)?)?`)
	collapseStarsRe   = regexp.MustCompile(`\*[-_+.*]+\*`)
	multiStarRe       = regexp.MustCompile(`\*{2,}`)
)

// SuggestPattern turns a concrete JAR filename into a reusable glob pattern by collapsing version segments.
func SuggestPattern(assetName string) string {
	base := filepath.Base(assetName)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)

	replaced := suggestVerRe.ReplaceAllString(stem, "*")
	for {
		next := collapseStarsRe.ReplaceAllString(replaced, "*")
		next = multiStarRe.ReplaceAllString(next, "*")
		if next == replaced {
			break
		}
		replaced = next
	}
	return replaced + ext
}
