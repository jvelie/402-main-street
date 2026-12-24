// Command mainstreet sends customers into the shops of 402 Main Street and tells who left happy.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/jvelie/402-main-street/internal/shop"
)

const usage = `402 Main Street: the same one-cent shop, in every web framework.

  mainstreet list                      the shops on the street, and the empty lots
  mainstreet customers                 who comes to visit, and what they want
  mainstreet visit express             send every customer into a shop
  mainstreet visit express dropped     send one customer, and hear every word
  mainstreet visit all                 visit the whole street

Without the program, use "go run ." in place of "mainstreet".
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch err := run(ctx, os.Args[1:], os.Stdout); {
	case err == nil:
	case errors.Is(err, flag.ErrHelp):
		fmt.Print(usage)
	default:
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return flag.ErrHelp
	}
	root, err := findStreet()
	if err != nil {
		return err
	}
	switch command, rest := args[0], args[1:]; command {
	case "list":
		return list(root, out)
	case "customers":
		return customers(out)
	case "visit":
		return visit(ctx, root, rest, out)
	default:
		return flag.ErrHelp
	}
}

// findStreet looks for the shops in this folder and the ones around it.
func findStreet() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "shops", "empty-lots.json")); err == nil {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", errors.New("there are no shops here: run this inside a copy of 402-main-street")
		}
		dir = up
	}
}

func list(root string, out io.Writer) error {
	shops, err := shop.All(root)
	if err != nil {
		return err
	}
	lots, err := shop.EmptyLots(root, shops)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Open shops")
	for _, s := range shops {
		fmt.Fprintf(out, "  %-14s %-24s %s\n", s.Slug, s.Name, s.Describe())
	}
	fmt.Fprintln(out, "\nEmpty lots")
	for _, l := range lots {
		fmt.Fprintf(out, "  %-14s %-24s %s\n", l.Slug, l.Name, l.Language)
	}
	return nil
}
