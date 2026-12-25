package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jvelie/402-main-street/internal/bank"
	"github.com/jvelie/402-main-street/internal/customer"
	"github.com/jvelie/402-main-street/internal/shop"
)

// walk is everything there is to see on the street. The web page is drawn from it.
type walk struct {
	Date      time.Time           `json:"date"`
	Customers []customer.Customer `json:"customers"`
	Shops     []day               `json:"shops"`
	Lots      []shop.Lot          `json:"lots"`
}

// day is what happened in one shop.
type day struct {
	shop.Shop
	Files      map[string]string `json:"files,omitempty"` // the shop's code
	Visits     []customer.Visit  `json:"visits"`
	Inspection *customer.Visit   `json:"inspection,omitempty"` // only if everybody left happy
	Closed     string            `json:"closed,omitempty"`     // why the shop didn't open
}

func visit(ctx context.Context, root string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("visit", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	jobs := flags.Int("jobs", 4, "how many shops to visit at the same time")
	save := flags.String("json", "", "a file to save everything in")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() == 0 {
		return errors.New("which shop? For example: mainstreet visit express")
	}

	who, err := pick(flags.Args()[1:])
	if err != nil {
		return err
	}
	var shops []shop.Shop
	if name := flags.Arg(0); name == "all" {
		shops, err = shop.All(root)
	} else {
		shops = make([]shop.Shop, 1)
		shops[0], err = shop.Load(filepath.Join(root, "shops", strings.ToLower(name)))
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("there is no shop called %q, see: mainstreet list", name)
		}
	}
	if err != nil {
		return err
	}
	var lots []shop.Lot
	if *save != "" { // now, because nobody wants to hear after the visit that some sign is wrong
		street, err := shop.All(root)
		if err != nil {
			return err
		}
		if lots, err = shop.EmptyLots(root, street); err != nil {
			return err
		}
	}

	days := make([]day, len(shops))
	surprises := 0
	var street sync.WaitGroup
	var printer sync.Mutex
	doors := make(chan struct{}, max(1, *jobs))
	for i, s := range shops {
		street.Go(func() {
			doors <- struct{}{}
			defer func() { <-doors }()
			days[i] = spendDay(ctx, s, who, func(news string) { fmt.Fprintln(os.Stderr, news) })
			printer.Lock()
			defer printer.Unlock()
			surprises += days[i].print(out, flags.NArg() > 1)
		})
	}
	street.Wait()

	if ctx.Err() != nil {
		return errors.New("stopped")
	}
	if *save != "" {
		if err := write(*save, root, days, lots); err != nil {
			return err
		}
	}
	if surprises > 0 {
		return errors.New("\nThe street is not as its signs say. Look for the lines marked with !")
	}
	return nil
}

// write saves the walk for the web page.
func write(file, root string, days []day, lots []shop.Lot) error {
	for i := range days {
		var err error
		if days[i].Files, err = days[i].Shop.Files(root); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(walk{Date: time.Now().UTC(), Customers: customer.All, Shops: days, Lots: lots}, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, append(raw, '\n'), 0o644)
}

func pick(ids []string) ([]customer.Customer, error) {
	if len(ids) == 0 {
		return customer.All, nil
	}
	var who []customer.Customer
	for _, id := range ids {
		c, ok := customer.Find(id)
		if !ok {
			return nil, fmt.Errorf("there is no customer called %q, see: mainstreet customers", id)
		}
		who = append(who, c)
	}
	return who, nil
}

// spendDay opens a shop and its bank, lets the customers in one after another, and closes both.
func spendDay(ctx context.Context, s shop.Shop, who []customer.Customer, tell func(news string)) day {
	b, err := bank.Open()
	if err != nil {
		return day{Shop: s, Closed: err.Error()}
	}
	defer b.Close()
	if len(s.Install) > 0 {
		tell(s.Name + " gets its packages: " + strings.Join(s.Install, " "))
	}
	if err := s.Prepare(ctx); err != nil {
		return day{Shop: s, Closed: err.Error()}
	}
	tell(s.Name + " opens, and writes everything down in " + s.Log())
	open, err := s.Open(ctx, b)
	if err != nil {
		return day{Shop: s, Closed: err.Error()}
	}
	defer open.Close()

	tell("The customers are on their way to " + s.Name)
	d := day{Shop: s}
	address := customer.Shop{URL: open.URL, PayTo: shop.PayTo}
	happy := 0
	for _, c := range who {
		if ctx.Err() != nil {
			return d
		}
		v := c.Send(ctx, address, b)
		d.Visits = append(d.Visits, v)
		happy += b2i(v.Happy)
	}
	if happy == len(customer.All) {
		v := customer.Inspector.Send(ctx, address, b)
		d.Inspection = &v
	}
	return d
}

// print writes down the day, and returns how many things were not as the shop's sign says.
func (d day) print(out io.Writer, everyWord bool) int {
	fmt.Fprintf(out, "\n%s (%s)\n", d.Name, d.Describe())
	if d.Closed != "" {
		fmt.Fprintf(out, "! did not open: %s\n", d.Closed)
		return 1
	}
	visits := d.Visits
	if d.Inspection != nil {
		visits = append(slices.Clone(visits), *d.Inspection)
	}
	surprises, happy := 0, 0
	say := func(what string) {
		fmt.Fprintf(out, "%24s%s\n", "", strings.ReplaceAll(what, "\n", "\n"+strings.Repeat(" ", 24)))
	}
	for i, v := range visits {
		c, _ := customer.Find(v.Customer)
		reason, known := d.Unhappy[v.Customer]
		surprise := v.Happy == known
		mark, mood := " ", "happy"
		if surprise {
			mark = "!"
			surprises++
		}
		if !v.Happy {
			mood = "UNHAPPY"
		} else if i < len(d.Visits) {
			happy++
		}
		fmt.Fprintf(out, "%s %-8s %-12s %s\n", mark, mood, v.Customer, c.Name)
		if !v.Happy {
			say(v.Problem)
		}
		switch {
		case surprise && v.Happy:
			say(fmt.Sprintf("shop.json says: %s\nThis is solved, so take %q off its list.", reason, v.Customer))
		case surprise || everyWord:
			for _, line := range v.Talk {
				say(line.String())
			}
		}
	}
	fmt.Fprintf(out, "  %d of %d left happy%s\n", happy, len(d.Visits), strings.Repeat(", as the sign says", b2i(surprises == 0)))
	if surprises > 0 {
		fmt.Fprintf(out, "  What the shop said is in %s\n", d.Log())
	}
	return surprises
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
