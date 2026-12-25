package shop

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jvelie/402-main-street/internal/bank"
)

// The test program can also be a shop, or what a shop starts. That way the tests need no other language.
func TestMain(m *testing.M) {
	switch os.Getenv("BE") {
	case "":
		os.Exit(m.Run())
	case "a shop that starts another program": // like npm and go run do
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "BE=a shop")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		_ = cmd.Run()
	case "a shop":
		if !strings.HasPrefix(os.Getenv("NO_PROXY"), "127.0.0.1") {
			panic("behind a proxy, this shop can't find its bank")
		}
		http.HandleFunc("GET /menu", func(http.ResponseWriter, *http.Request) {})
		_ = http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil)
	case "a shop without a menu":
		_ = http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil)
	case "a shop that breaks":
		println("the door is stuck" + strings.Repeat("\n  at door", 40) + "\ngoodbye")
		os.Exit(3)
	}
}

// newShop writes a shop with this sign. It starts from a good sign.
func newShop(t *testing.T, root, slug string, change func(sign map[string]any)) string {
	t.Helper()
	sign := map[string]any{
		"name": "Test", "language": "Go", "made": "by hand", "keeper": "someone", "code": "shop.txt",
		"image": "golang", "start": []string{os.Args[0]}, "env": map[string]string{"BE": "a shop"},
	}
	change(sign)
	dir := filepath.Join(root, "shops", slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(sign)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"shop.json": raw, "shop.txt": nil} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSigns(t *testing.T) {
	for name, test := range map[string]struct {
		slug   string
		change func(sign map[string]any)
		want   string // part of the problem, empty for a good sign
	}{
		"good":               {"test", func(map[string]any) {}, ""},
		"unhappy customer":   {"test", func(s map[string]any) { s["unhappy"] = map[string]string{"web": "no time yet"} }, ""},
		"folder name":        {"My_Shop", func(map[string]any) {}, `folder name "My_Shop"`},
		"typo":               {"test", func(s map[string]any) { s["langauge"] = "Go" }, "langauge"},
		"no keeper":          {"test", func(s map[string]any) { delete(s, "keeper") }, "keeper has to be"},
		"not a GitHub name":  {"test", func(s map[string]any) { s["keeper"] = "Mr. Shop" }, `not "Mr. Shop"`},
		"no image":           {"test", func(s map[string]any) { delete(s, "image") }, "image has to name"},
		"strange image":      {"test", func(s map[string]any) { s["image"] = "--privileged" }, "image has to name"},
		"no start":           {"test", func(s map[string]any) { delete(s, "start") }, "start is missing"},
		"no such code":       {"test", func(s map[string]any) { s["code"] = "main.go" }, "main.go"},
		"no code":            {"test", func(s map[string]any) { delete(s, "code") }, "code has to name"},
		"code in capitals":   {"test", func(s map[string]any) { s["code"] = "Shop.txt" }, `"Shop.txt"`},
		"code is a folder":   {"test", func(s map[string]any) { s["code"] = "." }, "code has to name"},
		"code is elsewhere":  {"test", func(s map[string]any) { s["code"] = "../test/shop.txt" }, "code has to name"},
		"other way to pay":   {"test", func(s map[string]any) { s["made"] = "with love" }, "made has to be"},
		"package missing":    {"test", func(s map[string]any) { s["made"] = Official }, "x402 names the package"},
		"package by hand":    {"test", func(s map[string]any) { s["x402"] = "some-kit" }, "x402 names the package"},
		"unknown customer":   {"test", func(s map[string]any) { s["unhappy"] = map[string]string{"bob": "?"} }, `no customer "bob"`},
		"no reason":          {"test", func(s map[string]any) { s["unhappy"] = map[string]string{"web": ""} }, `why "web"`},
		"can't sell at all":  {"test", func(s map[string]any) { s["unhappy"] = map[string]string{"buy": "too hard"} }, `can't open until "buy"`},
		"can be cheated":     {"test", func(s map[string]any) { s["unhappy"] = map[string]string{"inspector": "too hard"} }, "can't open"},
		"two things at once": {"test", func(s map[string]any) { delete(s, "keeper"); delete(s, "image") }, "image has to name"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(newShop(t, t.TempDir(), test.slug, test.change))
			switch {
			case test.want == "" && err != nil:
				t.Errorf("a good sign has a problem: %v", err)
			case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
				t.Errorf("got %v, want something about %s", err, test.want)
			}
		})
	}
}

func TestBrokenSigns(t *testing.T) {
	for change, want := range map[string]string{"%s }": "behind the last bracket", "\ufeff%s": "byte order mark"} {
		dir := newShop(t, t.TempDir(), "test", func(map[string]any) {})
		sign, err := os.ReadFile(filepath.Join(dir, "shop.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "shop.json"), fmt.Appendf(nil, change, sign), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want something about %s", err, want)
		}
	}
}

func TestStreet(t *testing.T) {
	root := t.TempDir()
	newShop(t, root, "first", func(map[string]any) {})
	newShop(t, root, "second", func(map[string]any) {})
	if err := os.Mkdir(filepath.Join(root, "shops", "left-behind"), 0o755); err != nil {
		t.Fatal(err)
	}
	lots := `[{"slug":"second","name":"Second","language":"Go","from":"first"},{"slug":"third","name":"Third","language":"Go","from":"first"}]`
	if err := os.WriteFile(filepath.Join(root, "shops", "empty-lots.json"), []byte(lots), 0o644); err != nil {
		t.Fatal(err)
	}
	shops, err := All(root)
	if err != nil || len(shops) != 2 || shops[0].Slug != "first" || shops[1].Slug != "second" {
		t.Fatalf("All: %v, %v", shops, err)
	}
	newShop(t, root, "third", func(s map[string]any) { s["code"] = "nowhere" })
	if _, err := All(root); err == nil {
		t.Error("nobody noticed that the sign of the third shop is wrong")
	}
	empty, err := EmptyLots(root, shops)
	if err != nil || len(empty) != 1 || empty[0].Slug != "third" {
		t.Errorf("EmptyLots: %v, %v; the second lot has a shop, only the third is empty", empty, err)
	}
}

func TestRent(t *testing.T) {
	root := t.TempDir()
	dir := newShop(t, root, "next-door", func(s map[string]any) { s["unhappy"] = map[string]string{"web": "no time yet"} })
	for name, content := range map[string]string{
		filepath.Join(root, ".gitignore"):           "# junk\nnode_modules/\nshop.log\n",
		filepath.Join(dir, "app", "route.js"):       "sell()",
		filepath.Join(dir, ".gitignore"):            "/cache/",
		filepath.Join(dir, "cache", "junk"):         "junk",
		filepath.Join(dir, "node_modules", "junk"):  "junk",
		filepath.Join(dir, "app", "node_modules.x"): "not junk",
		filepath.Join(dir, "shop.log"):              "junk",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lot := Lot{Slug: "new", Name: "New & Shiny", Language: "Ruby", From: "next-door"}

	if _, err := Rent(root, lot, ""); err == nil {
		t.Error("a shop was opened without a keeper")
	}
	s, err := Rent(root, lot, "@newcomer") // which also shows that nothing was left behind
	if err != nil {
		t.Fatal(err)
	}
	if s.Slug != "new" || s.Name != "New & Shiny" || s.Language != "Ruby" || s.Keeper != "newcomer" || len(s.Unhappy) != 0 || s.Code != "shop.txt" {
		t.Errorf("the sign is wrong: %+v", s)
	}
	files, err := s.Files(root)
	want := map[string]string{"shop.txt": "", ".gitignore": "/cache/", "app/route.js": "sell()", "app/node_modules.x": "not junk"}
	if err != nil || !maps.Equal(files, want) {
		t.Errorf("got the files %v, %v; want %v", files, err, want)
	}
	if sign, _ := os.ReadFile(filepath.Join(s.Dir, "shop.json")); !strings.Contains(string(sign), "New & Shiny") {
		t.Errorf("the sign is hard to read:\n%s", sign)
	}

	if _, err := Rent(root, lot, "somebody else"); err == nil {
		t.Error("the lot was rented twice")
	}
	lot.Slug = "../outside"
	if _, err := Rent(root, lot, "newcomer"); err == nil {
		t.Error("a shop was opened outside the street")
	}
}

func open(t *testing.T, be string) (*Running, error) {
	t.Helper()
	s, err := Load(newShop(t, t.TempDir(), "test", func(s map[string]any) { s["env"] = map[string]string{"BE": be} }))
	if err != nil {
		t.Fatal(err)
	}
	b, err := bank.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return s.Open(t.Context(), b)
}

func TestOpenAndClose(t *testing.T) {
	for _, be := range []string{"a shop", "a shop that starts another program"} {
		t.Run(be, func(t *testing.T) {
			r, err := open(t, be)
			if err != nil {
				t.Fatal(err)
			}
			address := strings.TrimPrefix(r.URL, "http://")
			r.Close()
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				conn, err := net.Dial("tcp", address)
				if err != nil {
					break // nobody is there any more
				}
				conn.Close()
				if time.Now().After(deadline) {
					t.Fatal("the shop is still open after it closed")
				}
			}
		})
	}
}

func TestShopsThatDoNotOpen(t *testing.T) {
	warmUp = 100 * time.Millisecond
	for be, wants := range map[string][]string{
		"a shop that breaks":    {"stopped before it opened", "the door is stuck", "[...]", "goodbye", "shops/test/shop.log"},
		"a shop without a menu": {"GET /menu answers 404"},
	} {
		_, err := open(t, be)
		for _, want := range wants {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: got %v, want to hear %q", be, err, want)
			}
		}
	}
}

func TestMissingProgram(t *testing.T) {
	s := Shop{Name: "Test", Dir: t.TempDir(), Install: []string{"no-such-program"}}
	if err := s.Prepare(context.Background()); err == nil || !strings.Contains(err.Error(), "needs no-such-program") {
		t.Errorf("got %v, want to hear which program is missing", err)
	}
}

func TestPortsAreDifferent(t *testing.T) {
	seen := map[int]bool{}
	for range 50 {
		port, err := freePort()
		if err != nil || seen[port] {
			t.Fatalf("got port %d again, or %v", port, err)
		}
		seen[port] = true
	}
}
