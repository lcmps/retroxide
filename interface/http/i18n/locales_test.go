package i18n

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestCatalogsContainsValidCatalogs(t *testing.T) {
	catalogs, err := Catalogs()
	if err != nil {
		t.Fatal(err)
	}
	for _, locale := range []string{"en", "pt-BR"} {
		content, ok := catalogs[locale]
		if !ok {
			t.Fatalf("catalog %q is missing", locale)
		}
		var entries map[string]string
		if err := json.Unmarshal(content, &entries); err != nil {
			t.Fatalf("catalog %q is invalid JSON: %v", locale, err)
		}
		if entries["common.actions.cancel"] == "" {
			t.Fatalf("catalog %q is missing common.actions.cancel", locale)
		}
	}
}

// translationCall matches a translation in the frontend: a call with a key and its English text,
// such as t('library.title', 'Library').
var translationCall = regexp.MustCompile(`\(\s*(['"])([a-z][a-zA-Z0-9_]*(?:\.[a-zA-Z0-9_]+)+)['"]\s*,\s*(?:'((?:[^'\\]|\\.)*)'|"((?:[^"\\]|\\.)*)"|` + "`" + `((?:[^` + "`" + `\\$]|\\.)*)` + "`" + `)`)

// The frontend loads only the shown language's catalog, and shows the English written in the
// code for a key the catalog lacks. So that English must be the catalog's, and every key the
// code uses must be in both catalogs; Portuguese may add only the names of server settings, whose
// English comes from the server.
func TestCatalogsMatchTheFrontend(t *testing.T) {
	catalogs, err := Catalogs()
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]map[string]string{}
	for _, locale := range []string{"en", "pt-BR"} {
		var catalog map[string]string
		if err := json.Unmarshal(catalogs[locale], &catalog); err != nil {
			t.Fatal(err)
		}
		entries[locale] = catalog
	}
	for key := range entries["en"] {
		if _, ok := entries["pt-BR"][key]; !ok {
			t.Errorf("pt-BR lacks %s", key)
		}
	}
	for key := range entries["pt-BR"] {
		if _, ok := entries["en"][key]; !ok && !strings.HasPrefix(key, "settings.items.") {
			t.Errorf("pt-BR has %s, which en lacks", key)
		}
	}

	unescape := strings.NewReplacer(`\'`, `'`, `\"`, `"`, "\\`", "`")
	used := 0
	err = filepath.WalkDir(filepath.Join("..", "..", "..", "frontend", "src"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.Contains(path, ".test.") ||
			!(strings.HasSuffix(path, ".svelte") || strings.HasSuffix(path, ".ts")) {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range translationCall.FindAllStringSubmatch(string(content), -1) {
			key, english := match[2], unescape.Replace(match[3]+match[4]+match[5])
			used++
			if want, ok := entries["en"][key]; !ok {
				t.Errorf("%s uses %s, which en.json lacks", path, key)
			} else if want != english {
				t.Errorf("%s gives %s as %q, en.json as %q", path, key, english, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if used < 500 {
		t.Fatalf("found %d translations in the frontend; the pattern no longer matches its code", used)
	}
}

// quotedKey matches a catalog key written as a string anywhere in the frontend, and keyPrefix
// the start of a key built at run time, such as `audit.actions.${action}`.
var (
	quotedKey = regexp.MustCompile("['\"`]([a-z][a-zA-Z0-9_]*(?:\\.[a-zA-Z0-9_-]+)+)['\"`]")
	keyPrefix = regexp.MustCompile("`([a-z][a-zA-Z0-9_]*(?:\\.[a-zA-Z0-9_]+)*\\.)\\$\\{")
)

// Every string in the catalogs is one the frontend can show: written out as a key, or under the
// start of a key it builds from a value the server sends.
func TestCatalogsHoldOnlyWhatTheFrontendUses(t *testing.T) {
	catalogs, err := Catalogs()
	if err != nil {
		t.Fatal(err)
	}
	var english map[string]string
	if err := json.Unmarshal(catalogs["en"], &english); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	var prefixes []string
	err = filepath.WalkDir(filepath.Join("..", "..", "..", "frontend", "src"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.Contains(path, ".test.") ||
			!(strings.HasSuffix(path, ".svelte") || strings.HasSuffix(path, ".ts")) {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range quotedKey.FindAllStringSubmatch(string(content), -1) {
			keys[match[1]] = true
		}
		for _, match := range keyPrefix.FindAllStringSubmatch(string(content), -1) {
			prefixes = append(prefixes, match[1])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(prefixes) == 0 {
		t.Fatal("found no keys built at run time; the pattern no longer matches the frontend's code")
	}
	for key := range english {
		if keys[key] || slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(key, prefix) }) {
			continue
		}
		t.Errorf("en.json has %s, which the frontend never uses", key)
	}
}
