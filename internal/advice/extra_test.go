package advice

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtraCatalogPolicy(t *testing.T) {
	home := testHome(t)
	t.Setenv("HOME", home)
	want := map[string]bool{
		"Library/Application Support/Google/GoogleUpdater/crx_cache":      true,
		"Library/Application Support/Codex/component_crx_cache":           true,
		"Library/Caches/JetBrains/DataGrip2026.2/index":                   true,
		"Library/Caches/goimports":                                        true,
		"Library/Application Support/LarkShell/update/update.noindex":     false,
		"Library/Application Support/LarkShell/update/update_downloading": false,
		"Library/Caches/com.anysphere.sand.ShipIt":                        false,
		"Library/Logs/MiniMax":                                            false,
		"Library/pnpm/store":                                              false,
		"go/pkg/mod":                                                      false,
	}
	for rel := range want {
		file(t, filepath.Join(home, rel, "sample"), "fixture")
	}
	for _, rel := range []string{
		"Library/Application Support/Google/Chrome/Default/Cookies",
		"Library/Application Support/Code/Backups",
		"Library/Application Support/Codex/Default/IndexedDB",
		"Library/Application Support/Codex/Default/Partitions/codex-browser-app/Local Storage",
		"Library/Application Support/Codex/Default/Service Worker/CacheStorage",
		"Library/Application Support/Google/GoogleUpdater/current",
		"Library/Application Support/LarkShell/update/update.task",
		"Library/Caches/JetBrains/DataGrip2026.2/LocalHistory",
		".local/share/devin/cli/_versions/1.2.3",
		".codex/sessions", ".gemini/antigravity/brain", "Library/Logs/Unknown",
	} {
		file(t, filepath.Join(home, rel, "other"), "fixture")
	}
	items := discover(t, home)
	if len(items) != len(want) {
		t.Fatalf("unexpected matches: %+v", items)
	}
	for rel, eligible := range want {
		p := filepath.Join(home, rel)
		item, ok := items[p]
		if !ok || item.Size == 0 || item.Reason == "" || (item.Action == "trash") != eligible {
			t.Errorf("unexpected policy for %q: %+v", rel, item)
		}
		// Restoring the ID and spoofing an action must not bypass the policy.
		item.Action = "trash"
		if (Check(t.Context(), home, item) == nil) != eligible {
			t.Errorf("unexpected eligibility for %q", rel)
		}
	}
}

func TestExtraCatalogExactPaths(t *testing.T) {
	home := testHome(t)
	t.Setenv("HOME", home)
	cache := filepath.Join(home, "Library/Application Support/Codex/component_crx_cache")
	file(t, filepath.Join(cache, "payload"), "fixture")
	i := discover(t, home)[cache]
	if Check(t.Context(), home, i) != nil {
		t.Fatal("cache not recognized")
	}
	for _, p := range []string{filepath.Dir(cache), cache + "_backup", cache + "/inner"} {
		file(t, filepath.Join(p, "fixture"), "test")
		bad := i
		bad.ID, bad.Path = id(p), p
		if Check(t.Context(), home, bad) == nil {
			t.Errorf("accepted inexact path %s", p)
		}
	}
	if err := os.Rename(cache, cache+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cache+".old", cache); err != nil {
		t.Fatal(err)
	}
	if Check(t.Context(), home, i) == nil || len(discover(t, home)) != 0 {
		t.Fatal("symlinked path accepted")
	}
}

func TestCatalogDistinctOnCaseInsensitiveVolumes(t *testing.T) {
	list := catalog()
	for i, a := range list {
		for _, b := range list[i+1:] {
			x, y := strings.ToLower(a.rel)+"/", strings.ToLower(b.rel)+"/"
			if strings.HasPrefix(x, y) || strings.HasPrefix(y, x) {
				t.Fatalf("paths overlap on APFS: %s and %s", a.rel, b.rel)
			}
		}
	}
}
