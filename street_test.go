package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jvelie/402-main-street/internal/shop"
)

// People write the name of their framework the way they know it.
func TestOpen(t *testing.T) {
	for args, test := range map[string]struct{ opens, says string }{
		"koa me":                 {"koa", "copy of the Bun shop"},
		"Koa me":                 {"koa", "shops/koa/shop.js"},
		"KOA me":                 {"koa", "as you like: go run . visit koa\n"},
		"koa me express":         {"koa", "copy of the Express shop"},
		"Express me":             {"", "already open, in shops/express"},
		"MyFramework me":         {"", "go run . open MyFramework me express"},
		"MyFramework me express": {"myframework", "The MyFramework shop is yours"},
		"koa me nobody":          {"", `no shop called "nobody"`},
		"../koa me express":      {"", "can't be the name of a folder"},
		"koa @me":                {"koa", "The Koa shop is yours"},
		"koa":                    {"", "what is your GitHub name?"},
	} {
		t.Run(args, func(t *testing.T) {
			root := t.TempDir()
			for name, text := range map[string]string{
				"bun/shop.json":     `{"name":"Bun","language":"JavaScript","made":"by hand","keeper":"a","code":"shop.js","image":"bun:1","start":["bun","shop.js"]}`,
				"bun/shop.js":       "serve()",
				"express/shop.json": `{"name":"Express","language":"JavaScript","made":"official","x402":"@x402/express","keeper":"a","code":"shop.mjs","image":"node:26","start":["node","shop.mjs"]}`,
				"express/shop.mjs":  "listen()",
				"empty-lots.json":   `[{"slug":"koa","name":"Koa","language":"JavaScript","from":"bun"}]`,
			} {
				file := filepath.Join(root, "shops", name)
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			var out strings.Builder
			err := open(root, strings.Fields(args), &out)
			if err != nil {
				out.WriteString(err.Error())
			}
			if (err == nil) != (test.opens != "") || !strings.Contains(out.String(), test.says) {
				t.Errorf("doesn't say %q:\n%s", test.says, &out)
			}
			if test.opens == "" {
				return
			}
			s, err := shop.Load(filepath.Join(root, "shops", test.opens))
			if err != nil {
				t.Fatal(err)
			}
			if s.Keeper != "me" || s.Slug != test.opens {
				t.Errorf("the new sign is wrong: %+v", s)
			}
		})
	}
}
