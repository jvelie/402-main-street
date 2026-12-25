package shop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Rent opens a shop on an empty lot. It starts as a copy of the shop next door, with its own sign.
func Rent(root string, lot Lot, keeper string) (Shop, error) {
	if keeper = strings.TrimPrefix(keeper, "@"); !github.MatchString(keeper) {
		return Shop{}, fmt.Errorf("%q can't be a GitHub name", keeper)
	}
	if !slug.MatchString(lot.Slug) {
		return Shop{}, fmt.Errorf("%q can't be the name of a folder here: use only a-z, 0-9 and single dashes", lot.Slug)
	}
	next, err := Load(filepath.Join(root, "shops", lot.From))
	if err != nil {
		return Shop{}, err
	}
	dir := filepath.Join(root, "shops", lot.Slug)
	if _, err := os.Stat(dir); err == nil {
		return Shop{}, fmt.Errorf("there already is something in %s", dir)
	}

	s := next
	s.Slug, s.Name, s.Language, s.Keeper = "", lot.Name, lot.Language, keeper
	s.Unhappy = nil // a new shop starts without excuses
	var sign bytes.Buffer
	pen := json.NewEncoder(&sign)
	pen.SetEscapeHTML(false)
	pen.SetIndent("", "  ")
	if err := pen.Encode(s); err != nil {
		return Shop{}, err
	}

	if err := copyShop(root, next.Dir, dir); err != nil {
		return Shop{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "shop.json"), sign.Bytes(), 0o644); err != nil {
		return Shop{}, err
	}
	return Load(dir)
}

// Files reads the shop's code, without its sign.
func (s Shop) Files(root string) (map[string]string, error) {
	names, err := written(root, s.Dir)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	for _, name := range names {
		if name == "shop.json" || name == "go.sum" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.Dir, name))
		if err != nil {
			return nil, err
		}
		files[name] = string(raw)
	}
	return files, nil
}

func copyShop(root, from, to string) error {
	names, err := written(root, from)
	if err != nil {
		return err
	}
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(from, name))
		if err != nil {
			return err
		}
		target := filepath.Join(to, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, raw, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// written lists the files in a folder that people wrote. It leaves out what .gitignore names.
func written(root, dir string) ([]string, error) {
	junk := map[string]bool{}
	for _, folder := range []string{root, dir} {
		if err := ignored(folder, junk); err != nil {
			return nil, err
		}
	}
	var names []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && junk[d.Name()]:
			return fs.SkipDir
		case d.IsDir() || junk[d.Name()]:
			return nil
		}
		name, err := filepath.Rel(dir, path)
		names = append(names, filepath.ToSlash(name))
		return err
	})
	return names, err
}

// ignored adds the names in a folder's .gitignore. It only looks at the last part of each line, and
// doesn't know patterns such as *.log.
func ignored(folder string, junk map[string]bool) error {
	list, err := os.ReadFile(filepath.Join(folder, ".gitignore"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for line := range strings.Lines(string(list)) {
		if name := strings.Trim(strings.TrimSpace(line), "/"); name != "" && !strings.HasPrefix(name, "#") {
			junk[filepath.Base(name)] = true
		}
	}
	return nil
}
