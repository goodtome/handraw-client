package resources

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed all:builtin
var builtinPackFS embed.FS

type builtinMeta struct {
	Version string `json:"version"`
}

// BuiltinVersion returns the version of the embedded official reference snapshot.
func BuiltinVersion() string {
	b, err := builtinPackFS.ReadFile("builtin/references/version.json")
	if err != nil {
		return "0.0.0"
	}
	var m builtinMeta
	if json.Unmarshal(b, &m) == nil && strings.TrimSpace(m.Version) != "" {
		return strings.TrimSpace(m.Version)
	}
	return "0.0.0"
}

// HasBuiltinMarker reports whether dir was populated by EnsureBuiltin (and not
// replaced by a signed remote/bundled manifest pack).
func HasBuiltinMarker(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err == nil {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, "builtin_version.json"))
	return err == nil
}

// IsLegacyDateManifestDir reports whether dir contains a pre-v2 date-stamped
// manifest.json (e.g. "2026.11.17.1") that must never overwrite a v2+ builtin
// pack and should be upgraded via EnsureBuiltin (#236, #264).
func IsLegacyDateManifestDir(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	return isLegacyDateManifest(filepath.Join(dir, "manifest.json"))
}

// ShouldUpgradeBuiltin reports whether dir should run EnsureBuiltin on startup:
// true for builtin-seeded directories AND for legacy pre-v2 date-stamped
// manifest packs (e.g. "2026.11.17.1") that must migrate to the embedded v2+
// snapshot (#236, #264). False for newer signed semver manifest packs or
// user-placed directories without markers.
func ShouldUpgradeBuiltin(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	if HasBuiltinMarker(dir) {
		return true
	}
	return IsLegacyDateManifestDir(dir)
}

// isLegacyDateManifest reports whether manifestPath is a pre-v2 date-stamped
// standalone pack (e.g. "2026.11.17.1") created before #212 decoupled client
// reference packs. Such legacy manifests must be upgraded to the embedded v2+
// reference pack instead of freezing the user's styles/layouts forever (#236).
func isLegacyDateManifest(manifestPath string) bool {
	b, err := os.ReadFile(manifestPath)
	if err != nil {
		return false
	}
	var m builtinMeta
	if json.Unmarshal(b, &m) != nil {
		return false
	}
	v := strings.TrimPrefix(strings.TrimSpace(m.Version), "v")
	if v == "" {
		return false
	}
	first := strings.SplitN(v, ".", 2)[0]
	n, err := strconv.Atoi(first)
	return err == nil && n >= 2020 && n <= 2099
}

// EnsureBuiltin materializes the embedded official reference pack (styles,
// layouts, colors, tones, capabilities, aliases, and layout prompts) into dir
// when no resource pack is installed yet, and seamlessly upgrades older
// builtin-seeded copies (or legacy pre-v2 date-stamped manifests) without
// disturbing cached images or newer signed packs (#178, #236).
func EnsureBuiltin(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errors.New("empty resource pack directory")
	}
	manifestPath := filepath.Join(dir, "manifest.json")
	stylesPath := filepath.Join(dir, "references", "styles.json")
	// Never overwrite a non-legacy signed remote or bundled pack that carries manifest.json.
	if _, err := os.Stat(manifestPath); err == nil {
		if _, err2 := os.Stat(stylesPath); err2 == nil {
			if !isLegacyDateManifest(manifestPath) {
				return nil
			}
		}
	}

	embeddedVer := BuiltinVersion()
	markerPath := filepath.Join(dir, "builtin_version.json")
	legacyManifest := isLegacyDateManifest(manifestPath)

	if _, err := os.Stat(stylesPath); err == nil {
		if mb, mErr := os.ReadFile(markerPath); mErr == nil {
			var installed builtinMeta
			// Never skip when a legacy date-stamped manifest.json is still present
			// alongside builtin_version.json (self-heals after #264 downgrade loop).
			if !legacyManifest && json.Unmarshal(mb, &installed) == nil && compareBuiltinSemver(installed.Version, embeddedVer) >= 0 {
				return nil
			}
		} else if !legacyManifest {
			// Existing non-builtin pack without manifest.json (e.g. user-placed pack): keep intact.
			return nil
		}
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	err := fs.WalkDir(builtinPackFS, "builtin", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel := strings.TrimPrefix(path, "builtin")
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			return nil
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := builtinPackFS.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		tmp := dst + ".tmp"
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return os.WriteFile(dst, data, 0o644)
		}
		return nil
	})
	if err != nil {
		return err
	}

	if isLegacyDateManifest(manifestPath) {
		_ = os.Remove(manifestPath)
	}
	metaBytes, _ := json.MarshalIndent(builtinMeta{Version: embeddedVer}, "", "  ")
	return os.WriteFile(markerPath, append(metaBytes, '\n'), 0o644)
}

func compareBuiltinSemver(a, b string) int {
	parse := func(v string) []int {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if i := strings.IndexAny(v, "-+"); i >= 0 {
			v = v[:i]
		}
		parts := strings.Split(v, ".")
		out := make([]int, len(parts))
		for i, p := range parts {
			n, _ := strconv.Atoi(p)
			out[i] = n
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}
