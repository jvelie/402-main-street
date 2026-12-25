package main

import (
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jvelie/402-main-street/internal/customer"
	"github.com/jvelie/402-main-street/internal/shop"
)

// A street is only useful if its signs are true, so every difference between a sign and a visit counts.
func TestSurprises(t *testing.T) {
	sign := map[string]string{"web": "no time yet"}
	happy := func(id string) customer.Visit { return customer.Visit{Customer: id, Happy: true} }
	unhappy := func(id string) customer.Visit {
		return customer.Visit{Customer: id, Problem: "no joke\nno poem", Talk: []customer.Line{{Who: "shop", Said: "sorry"}}}
	}
	for name, test := range map[string]struct {
		day       day
		surprises int
		says      string
	}{
		"as the sign says":    {day{Visits: []customer.Visit{happy("buy"), unhappy("web")}}, 0, "1 of 2 left happy, as the sign says"},
		"worse than the sign": {day{Visits: []customer.Visit{unhappy("buy"), unhappy("web")}}, 1, "sorry"},
		"better than it says": {day{Visits: []customer.Visit{happy("buy"), happy("web")}}, 1, `take "web" off its list`},
		"closed":              {day{Closed: "no key"}, 1, "did not open: no key"},
	} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			test.day.Shop = shop.Shop{Name: "Test", Unhappy: sign}
			if got := test.day.print(&out, false); got != test.surprises {
				t.Errorf("%d surprises, want %d", got, test.surprises)
			}
			if !strings.Contains(out.String(), test.says) || strings.Contains(out.String(), "\nno poem") {
				t.Errorf("doesn't say %q, or not in the right place:\n%s", test.says, &out)
			}
		})
	}
}

func TestWrongCommands(t *testing.T) {
	check := func(args, says string) {
		t.Helper()
		if err := run(t.Context(), strings.Fields(args), io.Discard); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: got %v, want to hear %s", args, err, says)
		}
	}
	for args, says := range map[string]string{
		"vist express":              `no command "vist"`,
		"visit":                     "which shop?",
		"visit -job 1 express":      "-job",
		"visit nobody":              `no shop called "nobody"`,
		"visit express somebody":    `no customer called "somebody"`,
		"visit -json x express buy": "don't name any",
		"open":                      "which framework",
	} {
		check(args, says)
	}

	// Somebody who only has the program can still ask for help.
	t.Chdir(t.TempDir())
	check("list", "git clone")
	check("help", flag.ErrHelp.Error())
	if err := run(t.Context(), []string{"customers"}, io.Discard); err != nil {
		t.Error(err)
	}
}

// The web page is drawn from two kinds of files. What a shop's visit writes can't say anything about its sign or its
// code, because the shop was running next to it.
func TestForThePage(t *testing.T) {
	file := filepath.Join(t.TempDir(), "visits", "street.json")
	if err := run(t.Context(), []string{"list", "-json", file}, io.Discard); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var all street
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Customers) != len(customer.All) || all.Inspector.Story == "" || len(all.Shops) == 0 || len(all.Lots) == 0 {
		t.Errorf("something is missing: %.200s", raw)
	}
	for _, s := range all.Shops {
		if s.Slug == "" || s.Name == "" || s.Files[s.Code] == "" {
			t.Errorf("%s: no sign or no code", s.Slug)
		}
	}

	raw, err = json.Marshal(day{Shop: shop.Shop{Name: "Test", Slug: "test"}, Closed: "no key"})
	if err != nil {
		t.Fatal(err)
	}
	var visit map[string]any
	if err := json.Unmarshal(raw, &visit); err != nil {
		t.Fatal(err)
	}
	if visit["closed"] != "no key" || visit["name"] != nil || visit["slug"] != nil || visit["Shop"] != nil {
		t.Errorf("a visit's file should only say how the visit went: %s", raw)
	}
}

// Everything on the real street has to be in order before anybody visits it.
func TestRealStreet(t *testing.T) {
	shops, err := shop.All(".")
	if err != nil {
		t.Fatal(err)
	}
	complete := map[string]bool{}
	for _, s := range shops {
		complete[s.Slug] = len(s.Unhappy) == 0
	}
	lots, err := shop.EmptyLots(".", nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, l := range lots {
		if l.Name == "" || l.Language == "" || seen[l.Slug] || !complete[l.From] {
			t.Errorf("empty lot %+v: it needs a name, a language, its own slug, and a shop with only happy customers to start from", l)
		}
		seen[l.Slug] = true
	}
}
