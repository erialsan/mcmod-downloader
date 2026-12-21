package jarmeta

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/erialsan/mcmod-downloader/internal/domain"
)

// Inspect opens a .jar archive, verifies it is a valid ZIP, and extracts mod metadata.
func Inspect(jarPath string) (*domain.JARMetadata, error) {
	zr, err := zip.OpenReader(jarPath)
	if err != nil {
		return nil, fmt.Errorf("invalid jar archive: %w", err)
	}
	defer zr.Close()

	entries := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		entries[path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))] = f
	}

	implVersion := ""
	if mf, ok := entries["META-INF/MANIFEST.MF"]; ok {
		if data, err := readZipFile(mf); err == nil {
			implVersion = parseManifestImplVersion(data)
		}
	}

	meta := &domain.JARMetadata{}
	addLoader := func(l domain.LoaderType) {
		if !slices.Contains(meta.Loaders, l) {
			meta.Loaders = append(meta.Loaders, l)
		}
	}
	addRange := func(r string) {
		r = strings.TrimSpace(r)
		if r != "" && !slices.Contains(meta.MCVersionRanges, r) {
			meta.MCVersionRanges = append(meta.MCVersionRanges, r)
		}
	}
	fillPrimary := func(id, name, version string) {
		if meta.ModID == "" && id != "" {
			meta.ModID = id
		}
		if meta.Name == "" && name != "" {
			meta.Name = name
		}
		if meta.Version == "" && version != "" {
			meta.Version = version
		}
	}

	readDescriptor := func(name string) []byte {
		f, ok := entries[name]
		if !ok {
			return nil
		}
		meta.Files = append(meta.Files, name)
		data, err := readZipFile(f)
		if err != nil {
			return nil
		}
		return data
	}

	if data := readDescriptor("fabric.mod.json"); data != nil {
		var doc struct {
			ID      string                     `json:"id"`
			Name    string                     `json:"name"`
			Version string                     `json:"version"`
			Depends map[string]json.RawMessage `json:"depends"`
		}
		if json.Unmarshal(data, &doc) == nil {
			addLoader(domain.LoaderFabric)
			fillPrimary(doc.ID, doc.Name, doc.Version)
			for _, r := range decodeStringOrSlice(doc.Depends["minecraft"]) {
				addRange(r)
			}
		}
	}

	if data := readDescriptor("quilt.mod.json"); data != nil {
		var doc struct {
			QuiltLoader struct {
				ID       string `json:"id"`
				Version  string `json:"version"`
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Depends []json.RawMessage `json:"depends"`
			} `json:"quilt_loader"`
		}
		if json.Unmarshal(data, &doc) == nil {
			addLoader(domain.LoaderQuilt)
			fillPrimary(doc.QuiltLoader.ID, doc.QuiltLoader.Metadata.Name, doc.QuiltLoader.Version)
			for _, rawDep := range doc.QuiltLoader.Depends {
				var dep struct {
					ID       string          `json:"id"`
					Versions json.RawMessage `json:"versions"`
				}
				if json.Unmarshal(rawDep, &dep) == nil && dep.ID == "minecraft" {
					for _, r := range decodeStringOrSlice(dep.Versions) {
						addRange(r)
					}
				}
			}
		}
	}

	if data := readDescriptor("META-INF/neoforge.mods.toml"); data != nil {
		if id, name, ver, ranges, _, ok := parseModsTOML(data, implVersion); ok {
			addLoader(domain.LoaderNeoForge)
			fillPrimary(id, name, ver)
			for _, r := range ranges {
				addRange(r)
			}
		}
	}

	if data := readDescriptor("META-INF/mods.toml"); data != nil {
		if id, name, ver, ranges, hasNeoForgeDep, ok := parseModsTOML(data, implVersion); ok {
			if hasNeoForgeDep {
				addLoader(domain.LoaderNeoForge)
			} else {
				addLoader(domain.LoaderForge)
			}
			fillPrimary(id, name, ver)
			for _, r := range ranges {
				addRange(r)
			}
		}
	}

	if data := readDescriptor("mcmod.info"); data != nil {
		type legacyMod struct {
			ModID     string `json:"modid"`
			Name      string `json:"name"`
			Version   string `json:"version"`
			MCVersion string `json:"mcversion"`
		}
		var mods []legacyMod
		if json.Unmarshal(data, &mods) != nil {
			var wrapped struct {
				ModList []legacyMod `json:"modList"`
			}
			if json.Unmarshal(data, &wrapped) == nil {
				mods = wrapped.ModList
			}
		}
		if len(mods) > 0 {
			addLoader(domain.LoaderForge)
			fillPrimary(mods[0].ModID, mods[0].Name, resolveJarVersion(mods[0].Version, implVersion))
			for _, m := range mods {
				addRange(m.MCVersion)
			}
		}
	}

	return meta, nil
}

// CheckCompatibility returns Japanese warning strings when JAR metadata conflicts with an instance.
func CheckCompatibility(meta *domain.JARMetadata, inst domain.Instance) []string {
	if meta == nil || len(meta.Loaders) == 0 {
		return []string{"JAR内に標準のModメタデータが見つかりませんでした"}
	}

	var warnings []string

	switch inst.Loader {
	case domain.LoaderFabric, domain.LoaderQuilt, domain.LoaderForge, domain.LoaderNeoForge:
		compatible := slices.Contains(meta.Loaders, inst.Loader) ||
			(inst.Loader == domain.LoaderQuilt && slices.Contains(meta.Loaders, domain.LoaderFabric))
		if !compatible {
			loaderNames := make([]string, len(meta.Loaders))
			for i, l := range meta.Loaders {
				loaderNames[i] = string(l)
			}
			warnings = append(warnings, fmt.Sprintf(
				"ローダーが一致しません（インスタンス: %s / JAR: %s）",
				inst.Loader, strings.Join(loaderNames, ", "),
			))
		}
	}

	if inst.MCVersion == "" || len(meta.MCVersionRanges) == 0 {
		return warnings
	}
	target, ok := parseMCVersion(inst.MCVersion)
	if !ok {
		return warnings
	}

	matched := false
	hasUnparseable := false
	for _, expr := range meta.MCVersionRanges {
		okRange, parsed := matchVersionRange(target, expr)
		if !parsed {
			hasUnparseable = true
			continue
		}
		if okRange {
			matched = true
			break
		}
	}
	if !matched && !hasUnparseable {
		warnings = append(warnings, fmt.Sprintf(
			"Minecraftバージョンが対応範囲外です（インスタンス: %s / JAR対応: %s）",
			inst.MCVersion, strings.Join(meta.MCVersionRanges, ", "),
		))
	}

	return warnings
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	// Limit metadata read to 2 MiB to guard against zip bombs.
	return io.ReadAll(io.LimitReader(rc, 2<<20))
}

func parseManifestImplVersion(data []byte) string {
	// Unfold RFC-style continuation lines starting with a single space.
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.HasPrefix(line, " ") && len(lines) > 0 {
			lines[len(lines)-1] += line[1:]
		} else {
			lines = append(lines, line)
		}
	}
	for _, line := range lines {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "Implementation-Version") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func resolveJarVersion(ver, implVersion string) string {
	if ver == "${file.jarVersion}" && implVersion != "" {
		return implVersion
	}
	return ver
}

func decodeStringOrSlice(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		if single != "" {
			return []string{single}
		}
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	return nil
}

func parseModsTOML(data []byte, implVersion string) (id, name, version string, mcRanges []string, hasNeoForgeDep bool, ok bool) {
	type tomlMod struct {
		ModID       string `toml:"modId"`
		Version     string `toml:"version"`
		DisplayName string `toml:"displayName"`
	}
	type tomlDep struct {
		ModID        string `toml:"modId"`
		VersionRange string `toml:"versionRange"`
	}
	var doc struct {
		Mods         []tomlMod            `toml:"mods"`
		Dependencies map[string][]tomlDep `toml:"dependencies"`
	}
	if _, err := toml.Decode(string(data), &doc); err != nil {
		return "", "", "", nil, false, false
	}
	if len(doc.Mods) > 0 {
		id = doc.Mods[0].ModID
		name = doc.Mods[0].DisplayName
		version = resolveJarVersion(doc.Mods[0].Version, implVersion)
	}
	for _, deps := range doc.Dependencies {
		for _, dep := range deps {
			switch strings.ToLower(dep.ModID) {
			case "minecraft":
				if dep.VersionRange != "" {
					mcRanges = append(mcRanges, dep.VersionRange)
				}
			case "neoforge":
				hasNeoForgeDep = true
			}
		}
	}
	return id, name, version, mcRanges, hasNeoForgeDep, true
}

type mcVersion struct {
	major, minor, patch int
	pre                 bool
}

func parseMCVersion(s string) (mcVersion, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return mcVersion{}, false
	}
	pre := false
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		if s[idx] == '-' {
			pre = true
		}
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return mcVersion{}, false
	}
	nums := [3]int{}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return mcVersion{}, false
		}
		nums[i] = n
	}
	return mcVersion{major: nums[0], minor: nums[1], patch: nums[2], pre: pre}, true
}

func compareMCVersion(a, b mcVersion) int {
	if a.major != b.major {
		return a.major - b.major
	}
	if a.minor != b.minor {
		return a.minor - b.minor
	}
	if a.patch != b.patch {
		return a.patch - b.patch
	}
	if a.pre != b.pre {
		if a.pre {
			return -1
		}
		return 1
	}
	return 0
}

func matchVersionRange(target mcVersion, expr string) (matched bool, parsed bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" || expr == "*" {
		return true, true
	}

	if strings.HasPrefix(expr, "[") || strings.HasPrefix(expr, "(") {
		return matchMavenRange(target, expr)
	}

	if strings.Contains(expr, "||") {
		anyParsed := false
		for _, part := range strings.Split(expr, "||") {
			m, p := matchVersionRange(target, part)
			if !p {
				return false, false
			}
			anyParsed = true
			if m {
				return true, true
			}
		}
		return false, anyParsed
	}

	for _, clause := range strings.Fields(expr) {
		m, p := matchSingleClause(target, clause)
		if !p {
			return false, false
		}
		if !m {
			return false, true
		}
	}
	return true, true
}

func matchMavenRange(target mcVersion, expr string) (bool, bool) {
	// Split union intervals like "[1.20,1.20.4],[1.21,)" while preserving inner commas.
	var intervals []string
	start := -1
	for i := 0; i < len(expr); i++ {
		switch expr[i] {
		case '[', '(':
			if start != -1 {
				return false, false
			}
			start = i
		case ']', ')':
			if start == -1 {
				return false, false
			}
			intervals = append(intervals, expr[start:i+1])
			start = -1
		case ',', ' ', '\t':
		default:
			if start == -1 {
				return false, false
			}
		}
	}
	if start != -1 || len(intervals) == 0 {
		return false, false
	}

	for _, iv := range intervals {
		openInc := iv[0] == '['
		closeInc := iv[len(iv)-1] == ']'
		body := iv[1 : len(iv)-1]
		if !strings.Contains(body, ",") {
			if !openInc || !closeInc {
				return false, false
			}
			v, ok := parseMCVersion(body)
			if !ok {
				return false, false
			}
			if compareMCVersion(target, v) == 0 {
				return true, true
			}
			continue
		}

		loStr, hiStr, _ := strings.Cut(body, ",")
		loStr = strings.TrimSpace(loStr)
		hiStr = strings.TrimSpace(hiStr)

		ok := true
		if loStr != "" {
			lo, parsed := parseMCVersion(loStr)
			if !parsed {
				return false, false
			}
			cmp := compareMCVersion(target, lo)
			if (openInc && cmp < 0) || (!openInc && cmp <= 0) {
				ok = false
			}
		}
		if hiStr != "" {
			hi, parsed := parseMCVersion(hiStr)
			if !parsed {
				return false, false
			}
			cmp := compareMCVersion(target, hi)
			if (closeInc && cmp > 0) || (!closeInc && cmp >= 0) {
				ok = false
			}
		}
		if ok {
			return true, true
		}
	}
	return false, true
}

func matchSingleClause(target mcVersion, clause string) (bool, bool) {
	clause = strings.TrimSpace(clause)
	if clause == "*" || clause == "x" || clause == "X" {
		return true, true
	}

	if strings.HasPrefix(clause, "~") {
		v, ok := parseMCVersion(clause[1:])
		if !ok {
			return false, false
		}
		hi := mcVersion{major: v.major, minor: v.minor + 1}
		return compareMCVersion(target, v) >= 0 && compareMCVersion(target, hi) < 0, true
	}

	if strings.HasPrefix(clause, "^") {
		v, ok := parseMCVersion(clause[1:])
		if !ok {
			return false, false
		}
		hi := mcVersion{major: v.major + 1}
		return compareMCVersion(target, v) >= 0 && compareMCVersion(target, hi) < 0, true
	}

	for _, op := range []string{">=", "<=", ">", "<", "="} {
		if !strings.HasPrefix(clause, op) {
			continue
		}
		rest := strings.TrimSpace(clause[len(op):])
		if lo, hi, isWild := parseWildcardRange(rest); isWild {
			switch op {
			case ">=":
				return compareMCVersion(target, lo) >= 0, true
			case ">":
				return compareMCVersion(target, hi) >= 0, true
			case "<=":
				return compareMCVersion(target, hi) < 0, true
			case "<":
				return compareMCVersion(target, lo) < 0, true
			case "=":
				return compareMCVersion(target, lo) >= 0 && compareMCVersion(target, hi) < 0, true
			}
		}
		v, ok := parseMCVersion(rest)
		if !ok {
			return false, false
		}
		cmp := compareMCVersion(target, v)
		switch op {
		case ">=":
			return cmp >= 0, true
		case "<=":
			return cmp <= 0, true
		case ">":
			return cmp > 0, true
		case "<":
			return cmp < 0, true
		case "=":
			return cmp == 0, true
		}
	}

	if lo, hi, isWild := parseWildcardRange(clause); isWild {
		return compareMCVersion(target, lo) >= 0 && compareMCVersion(target, hi) < 0, true
	}

	v, ok := parseMCVersion(clause)
	if !ok {
		return false, false
	}
	return compareMCVersion(target, v) == 0, true
}

func parseWildcardRange(s string) (lo, hi mcVersion, ok bool) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) < 2 || len(parts) > 3 {
		return mcVersion{}, mcVersion{}, false
	}
	last := parts[len(parts)-1]
	if last != "x" && last != "X" && last != "*" {
		return mcVersion{}, mcVersion{}, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < 0 {
		return mcVersion{}, mcVersion{}, false
	}
	if len(parts) == 2 {
		return mcVersion{major: major}, mcVersion{major: major + 1}, true
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil || minor < 0 {
		return mcVersion{}, mcVersion{}, false
	}
	return mcVersion{major: major, minor: minor}, mcVersion{major: major, minor: minor + 1}, true
}
