package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/jvelie/402-main-street/internal/customer"
	"github.com/jvelie/402-main-street/internal/shop"
)

// street is what the web page has to know, apart from how the visits went.
type street struct {
	Customers []customer.Customer `json:"customers"`
	Inspector customer.Customer   `json:"inspector"`
	Shops     []house             `json:"shops"`
	Lots      []shop.Lot          `json:"lots"`
}

// house is a shop with its code in the window.
type house struct {
	shop.Shop
	Files map[string]string `json:"files"`
}

func list(root string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("list", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	file := flags.String("json", "", "a file to save the street in, for the web page")
	if err := flags.Parse(args); err != nil {
		return err
	}
	shops, err := shop.All(root)
	if err != nil {
		return err
	}
	lots, err := shop.EmptyLots(root, shops)
	if err != nil {
		return err
	}
	if *file != "" {
		all := street{Customers: customer.All, Inspector: customer.Inspector, Lots: lots}
		for _, s := range shops {
			files, err := s.Files(root)
			if err != nil {
				return err
			}
			all.Shops = append(all.Shops, house{s, files})
		}
		return save(*file, all)
	}
	fmt.Fprintln(out, "Open shops")
	for _, s := range shops {
		fmt.Fprintf(out, "  %-19s %-19s %s", s.Slug, s.Name, s.Describe())
		if n := len(s.Unhappy); n > 0 {
			fmt.Fprintf(out, " (%d unhappy customers)", n)
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintln(out, "\nEmpty lots")
	for _, l := range lots {
		fmt.Fprintf(out, "  %-19s %-19s %s\n", l.Slug, l.Name, l.Language)
	}
	return nil
}

func customers(out io.Writer) error {
	group := ""
	for _, c := range customer.All {
		if c.Group != group {
			group = c.Group
			fmt.Fprintf(out, "\n%s\n", group)
		}
		introduce(c, out)
	}
	fmt.Fprintln(out, "\nWhen everybody is happy")
	introduce(customer.Inspector, out)
	return nil
}

func introduce(c customer.Customer, out io.Writer) {
	fmt.Fprintf(out, "  %-12s %s\n%15s%s\n%15sWants: %s.\n", c.ID, c.Name, "", c.Story, "", c.Wants)
}

// open lets somebody open a shop. For a framework that is not on the list of empty lots, they say
// which shop is closest to it.
func open(root string, args []string, out io.Writer) error {
	if len(args) < 2 || len(args) > 3 {
		return errors.New("which framework, and what is your GitHub name? For example: " + program + " open koa your-name")
	}
	framework, keeper := args[0], args[1]
	is := func(slug, name string) bool {
		return strings.EqualFold(framework, slug) || strings.EqualFold(framework, name)
	}
	shops, err := shop.All(root)
	if err != nil {
		return err
	}
	lots, err := shop.EmptyLots(root, shops)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(shops, func(s shop.Shop) bool { return is(s.Slug, s.Name) }); i >= 0 {
		return fmt.Errorf("the %s shop is already open, in shops/%s", shops[i].Name, shops[i].Slug)
	}
	i := slices.IndexFunc(lots, func(l shop.Lot) bool { return is(l.Slug, l.Name) })
	var lot shop.Lot
	if i >= 0 {
		lot = lots[i]
	}
	if len(args) == 3 {
		lot.From = args[2]
	}
	next := slices.IndexFunc(shops, func(s shop.Shop) bool { return s.Slug == lot.From })
	switch {
	case next < 0 && lot.From == "":
		return fmt.Errorf("%s is not on the list of empty lots. That's fine: say which open shop is closest to it, for example\n  %s open %s %s express", framework, program, framework, keeper)
	case next < 0:
		return fmt.Errorf("there is no shop called %q to start from, see: %s list", lot.From, program)
	}
	if i < 0 {
		lot.Slug, lot.Name, lot.Language = strings.ToLower(framework), framework, shops[next].Language
	}

	s, err := shop.Rent(root, lot, keeper)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, `The %[1]s shop is yours. For now it is a copy of the %[2]s shop, the closest one that is open. So it needs the same tools, and all customers leave happy. Now make it a %[1]s shop, and keep them happy.

  1. Rewrite it for %[1]s: shops/%[3]s/%[4]s
  2. Change its sign, too: in shops/%[3]s/shop.json, only the name, the language and the keeper are right. The rest is from the %[2]s shop. Don't forget "made" and "x402", which say how your shop takes the payments.
  3. Let the customers in, as often as you like: %[5]s visit %[3]s
  4. When they leave happy, send a pull request.
`, s.Name, shops[next].Name, s.Slug, s.Code, program)
	return nil
}
