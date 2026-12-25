// Package shop knows the shops on the street: it reads their signs, opens them and closes them.
package shop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jvelie/402-main-street/internal/customer"
)

// Ways a shop can take payments.
const (
	Official  = "official"  // with a package from the x402 project
	Community = "community" // with a package from somebody else
	ByHand    = "by hand"   // with nothing but the framework
)

// Shop is a folder with a shop in it. Its sign is the file shop.json.
type Shop struct {
	Slug string `json:"slug,omitempty"` // the name of the folder
	Dir  string `json:"-"`

	Name     string `json:"name"`     // the framework
	Language string `json:"language"` // the language it is written in
	Made     string `json:"made"`     // official, community or by hand
	X402     string `json:"x402"`     // the package that takes the payments, if there is one
	Keeper   string `json:"keeper"`   // the GitHub name of whoever looks after the shop
	Code     string `json:"code"`     // the file to read, and to copy

	Image   string            `json:"image"`             // a Docker image with everything the shop needs
	Install []string          `json:"install,omitempty"` // gets the shop's packages
	Start   []string          `json:"start"`             // opens the shop; {port} stands for its number
	Env     map[string]string `json:"env,omitempty"`

	Unhappy map[string]string `json:"unhappy,omitempty"` // customers who don't leave happy yet, and why
}

// Lot is a place on the street where nobody has opened a shop yet.
type Lot struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Language string `json:"language"`
	From     string `json:"from"` // the shop that is easiest to start from
}

var (
	slug   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	image  = regexp.MustCompile(`^[a-z0-9][\w./:@-]*$`)
	github = regexp.MustCompile(`^[a-zA-Z0-9]+(-[a-zA-Z0-9]+)*$`)
)

// Load reads the sign of the shop in a folder.
func Load(dir string) (Shop, error) {
	file := filepath.Join(dir, "shop.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		return Shop{}, err
	}
	if bytes.HasPrefix(raw, []byte("\ufeff")) {
		return Shop{}, fmt.Errorf("%s starts with a byte order mark: save it as UTF-8 without one", file)
	}
	var s Shop
	sign := json.NewDecoder(bytes.NewReader(raw))
	sign.DisallowUnknownFields()
	if err := sign.Decode(&s); err != nil {
		return Shop{}, fmt.Errorf("%s: %w", file, err)
	}
	if _, err := sign.Token(); err != io.EOF {
		return Shop{}, fmt.Errorf("%s: there is something behind the last bracket", file)
	}
	s.Slug, s.Dir = filepath.Base(dir), dir
	if err := s.check(); err != nil {
		return Shop{}, fmt.Errorf("%s: %w", file, err)
	}
	return s, nil
}

func (s Shop) check() error {
	var wrong []error
	say := func(ok bool, format string, args ...any) {
		if !ok {
			wrong = append(wrong, fmt.Errorf(format, args...))
		}
	}
	say(slug.MatchString(s.Slug), "the folder name %q may only have a-z, 0-9 and single dashes", s.Slug)
	say(s.Name != "", "name is missing")
	say(s.Language != "", "language is missing")
	say(github.MatchString(s.Keeper), "keeper has to be your GitHub name, not %q", s.Keeper)
	say(image.MatchString(s.Image), "image has to name a Docker image that has everything the shop needs, not %q", s.Image)
	say(len(s.Start) > 0, "start is missing: how does the shop open?")
	say(slices.Contains([]string{Official, Community, ByHand}, s.Made), "made has to be %q, %q or %q", Official, Community, ByHand)
	say((s.Made == ByHand) == (s.X402 == ""), "x402 names the package that takes the payments, unless the shop is made by hand")
	say(s.hasFile(s.Code), "code has to name the file that people should read, and there is no file %q in this folder", s.Code)
	for id, why := range s.Unhappy {
		c, known := customer.Find(id)
		say(known, "unhappy: there is no customer %q", id)
		say(why != "", "unhappy: say why %q isn't happy", id)
		say(c.Group != customer.Ordinary, "unhappy: a shop can't open until %q is happy", id)
		say(id != customer.Inspector.ID, "unhappy: a shop that can be cheated can't open")
	}
	return errors.Join(wrong...)
}

// hasFile tells whether a file is in the shop's folder. Windows doesn't care about capital letters, but Linux does.
func (s Shop) hasFile(name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	files, _ := os.ReadDir(filepath.Join(s.Dir, path.Dir(name)))
	return slices.ContainsFunc(files, func(f fs.DirEntry) bool { return f.Name() == path.Base(name) && f.Type().IsRegular() })
}

// All reads every shop on the street, in alphabetical order. A folder without a sign is not a shop. Git leaves
// such folders behind, with only a shop.log or some packages in them.
func All(root string) ([]Shop, error) {
	folders, err := os.ReadDir(filepath.Join(root, "shops"))
	if err != nil {
		return nil, err
	}
	var shops []Shop
	var wrong []error
	for _, f := range folders {
		if !f.IsDir() {
			continue
		}
		switch s, err := Load(filepath.Join(root, "shops", f.Name())); {
		case err == nil:
			shops = append(shops, s)
		case !errors.Is(err, fs.ErrNotExist):
			wrong = append(wrong, err)
		}
	}
	return shops, errors.Join(wrong...)
}

// EmptyLots reads which shops are still missing. A lot stops being empty when its shop opens.
func EmptyLots(root string, shops []Shop) ([]Lot, error) {
	file := filepath.Join(root, "shops", "empty-lots.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var lots []Lot
	if err := json.Unmarshal(raw, &lots); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return slices.DeleteFunc(lots, func(l Lot) bool {
		return slices.ContainsFunc(shops, func(s Shop) bool { return s.Slug == l.Slug })
	}), nil
}

// Log is the file with everything that the shop has printed.
func (s Shop) Log() string { return "shops/" + s.Slug + "/shop.log" }

// Describe says in a few words how the shop takes payments.
func (s Shop) Describe() string {
	return strings.Join(slices.DeleteFunc([]string{s.Language, s.Made, s.X402}, func(w string) bool { return w == "" }), ", ")
}
