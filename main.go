// Command mainstreet sends customers into the shops of 402 Main Street and tells who left happy.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

// program is what people have to type: "mainstreet" if they have the finished program, and otherwise "go run .".
var program = "go run ."

func init() {
	if strings.HasPrefix(filepath.Base(os.Args[0]), "mainstreet") {
		program = "mainstreet"
	}
}

const usage = `402 Main Street: the same one-cent shop, in every web framework.

  %[1]s list                      the shops on the street, and the empty lots
  %[1]s customers                 who comes to visit, and what they want
  %[1]s visit express             send every customer into a shop
  %[1]s visit express dropped     send one customer, and hear every word
  %[1]s visit all                 visit the whole street
  %[1]s open koa your-name        open a shop on an empty lot, under your GitHub name
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch err := run(ctx, os.Args[1:], os.Stdout); {
	case err == nil:
	case errors.Is(err, flag.ErrHelp):
		fmt.Printf(usage, program)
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
	switch command, rest := args[0], args[1:]; command {
	case "help", "-h", "-help", "--help":
		return flag.ErrHelp
	case "customers":
		return customers(out)
	case "list", "visit", "open":
		root, err := findStreet()
		if err != nil {
			return err
		}
		switch command {
		case "list":
			return list(root, rest, out)
		case "visit":
			return visit(ctx, root, rest, out)
		default:
			return open(root, rest, out)
		}
	default:
		return fmt.Errorf("there is no command %q, see: %s help", command, program)
	}
}

// save writes something for the web page.
func save(file string, what any) error {
	raw, err := json.MarshalIndent(what, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, append(raw, '\n'), 0o644)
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
			return "", errors.New("there are no shops here. Get the street, and run this inside:\n\n  git clone https://github.com/jvelie/402-main-street")
		}
		dir = up
	}
}
