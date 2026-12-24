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
	"strings"
	"sync"

	"github.com/jvelie/402-main-street/internal/bank"
	"github.com/jvelie/402-main-street/internal/customer"
	"github.com/jvelie/402-main-street/internal/shop"
)

// day is what happened in one shop.
type day struct {
	Shop   shop.Shop        `json:"shop"`
	Visits []customer.Visit `json:"visits"`
	Err    error            `json:"-"` // why the shop didn't open
}

func customers(out io.Writer) error {
	group := ""
	for _, c := range customer.All {
		if c.Group != group {
			group = c.Group
			fmt.Fprintf(out, "\n%s\n", group)
		}
		fmt.Fprintf(out, "  %-12s %s\n%15s%s\n%15sWants: %s.\n", c.ID, c.Name, "", c.Story, "", c.Wants)
	}
	return nil
}

func visit(ctx context.Context, root string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("visit", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	jobs := flags.Int("jobs", 4, "how many shops to visit at the same time")
	save := flags.String("json", "", "a file to save everything in")
	if err := flags.Parse(args); err != nil || flags.NArg() == 0 {
		return flag.ErrHelp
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
		shops[0], err = shop.Load(filepath.Join(root, "shops", name))
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("there is no shop called %q, see: mainstreet list", name)
		}
	}
	if err != nil {
		return err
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
			days[i] = spendDay(ctx, s, who)
			printer.Lock()
			defer printer.Unlock()
			surprises += days[i].print(out, flags.NArg() > 1)
		})
	}
	street.Wait()

	if *save != "" {
		raw, err := json.MarshalIndent(days, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*save, append(raw, '\n'), 0o644); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return errors.New("stopped")
	}
	if surprises > 0 {
		return errors.New("\nThe street is not as its signs say. Look for the lines marked with !")
	}
	return nil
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
func spendDay(ctx context.Context, s shop.Shop, who []customer.Customer) day {
	b, err := bank.Open()
	if err != nil {
		return day{Shop: s, Err: err}
	}
	defer b.Close()
	if err := s.Prepare(ctx); err != nil {
		return day{Shop: s, Err: err}
	}
	open, err := s.Open(ctx, b)
	if err != nil {
		return day{Shop: s, Err: err}
	}
	defer open.Close()

	d := day{Shop: s}
	for _, c := range who {
		if ctx.Err() != nil {
			break
		}
		d.Visits = append(d.Visits, c.Send(ctx, customer.Shop{URL: open.URL, PayTo: shop.PayTo}, b))
	}
	return d
}

// print writes down the day, and returns how many things were not as the shop's sign says.
func (d day) print(out io.Writer, everyWord bool) int {
	fmt.Fprintf(out, "\n%s (%s)\n", d.Shop.Name, d.Shop.Describe())
	if d.Err != nil {
		fmt.Fprintf(out, "! did not open: %v\n", d.Err)
		return 1
	}
	surprises, happy := 0, 0
	for _, v := range d.Visits {
		c, _ := customer.Find(v.Customer)
		reason, known := d.Shop.Unhappy[v.Customer]
		surprise := v.Happy == known
		mark, mood := " ", "happy"
		if surprise {
			mark = "!"
			surprises++
		}
		if v.Happy {
			happy++
		} else {
			mood = "UNHAPPY"
		}
		fmt.Fprintf(out, "%s %-8s %-12s %s\n", mark, mood, v.Customer, c.Name)
		if !v.Happy {
			fmt.Fprintf(out, "%24s%s\n", "", v.Problem)
		}
		switch {
		case surprise && v.Happy:
			fmt.Fprintf(out, "%24sshop.json says: %s\n%24sThis is solved, so take %q off its list.\n", "", reason, "", v.Customer)
		case surprise || everyWord:
			for _, line := range v.Talk {
				fmt.Fprintf(out, "%24s%s\n", "", line)
			}
		}
	}
	fmt.Fprintf(out, "  %d of %d left happy%s\n", happy, len(d.Visits), strings.Repeat(", as the sign says", b2i(surprises == 0)))
	return surprises
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
