package shop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jvelie/402-main-street/internal/bank"
)

// PayTo is the account of every shop on the street. Nobody owns it on a real network.
const PayTo = "0x4020000000000000000000000000000000000402"

// Running is an open shop.
type Running struct {
	URL string

	log    *os.File
	tree   *tree
	closed chan struct{} // closes when the shop's process ends
}

// Prepare gets the shop's packages.
func (s Shop) Prepare(ctx context.Context) error {
	if len(s.Install) == 0 {
		return nil
	}
	cmd, err := s.command(ctx, s.Install, 0)
	if err != nil {
		return err
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w\n%s", strings.Join(s.Install, " "), err, tail(string(out)))
	}
	return nil
}

// Open starts the shop and waits until it serves its menu.
func (s Shop) Open(ctx context.Context, b *bank.Bank) (*Running, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	cmd, err := s.command(ctx, s.Start, port)
	if err != nil {
		return nil, err
	}
	cmd.Env = append(cmd.Env, "PORT="+strconv.Itoa(port), "FACILITATOR_URL="+b.URL, "PAY_TO="+PayTo, "NETWORK="+bank.Network)

	r := &Running{URL: "http://127.0.0.1:" + strconv.Itoa(port), closed: make(chan struct{})}
	if r.log, err = os.Create(filepath.Join(s.Dir, "shop.log")); err != nil {
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = r.log, r.log
	if r.tree, err = startTree(cmd); err != nil {
		r.log.Close()
		return nil, err
	}
	go func() {
		_ = cmd.Wait()
		close(r.closed)
	}()
	if err := r.waitForMenu(ctx); err != nil {
		r.Close()
		return nil, fmt.Errorf("%w\n%s", err, r.lastWords())
	}
	return r, nil
}

// Close stops the shop and everything it started.
func (r *Running) Close() {
	r.tree.kill()
	<-r.closed
	r.log.Close()
}

// lastWords is the end of what the shop printed.
func (r *Running) lastWords() string {
	out, err := os.ReadFile(r.log.Name())
	if err != nil {
		return err.Error()
	}
	return tail(string(out))
}

// waitForMenu gives a shop five minutes, because some of them compile first.
func (r *Running) waitForMenu(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var last string
	for {
		if status, err := get(ctx, r.URL+"/menu"); err == nil && status == http.StatusOK {
			return nil
		} else if err == nil {
			last = fmt.Sprintf(", GET /menu answers %d", status)
		}
		select {
		case <-r.closed:
			return errors.New("the shop stopped before it opened")
		case <-ctx.Done():
			return fmt.Errorf("the shop didn't open in time%s", last)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func get(ctx context.Context, url string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

// command prepares one of the commands on a shop's sign. It runs in the shop's folder, without a shell.
func (s Shop) command(ctx context.Context, words []string, port int) (*exec.Cmd, error) {
	args := make([]string, len(words))
	for i, w := range words {
		args[i] = strings.ReplaceAll(w, "{port}", strconv.Itoa(port))
	}
	program, err := s.find(args[0])
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, program, args[1:]...)
	cmd.Dir = s.Dir
	cmd.Env = os.Environ()
	for name, value := range s.Env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	return cmd, nil
}

// find looks up a program: ./name in the shop's folder, everything else in PATH.
func (s Shop) find(name string) (string, error) {
	if strings.HasPrefix(name, "./") {
		return exec.LookPath(filepath.Join(s.Dir, name))
	}
	path, err := exec.LookPath(name)
	if err != nil && name == "python" { // some systems only have python3
		path, err = exec.LookPath("python3")
	}
	if err != nil {
		return "", fmt.Errorf("the %s shop needs %s, which is not installed here", s.Name, name)
	}
	return path, nil
}

// ports are handed out one after another, so that shops which open at the same time get different ones.
// They start at a random place between 20000 and 30000. Above 32767, Windows and Linux give ports to other programs.
var ports = struct {
	sync.Mutex
	last int
}{last: 20000 + rand.IntN(10000)}

func freePort() (int, error) {
	ports.Lock()
	defer ports.Unlock()
	for range 1000 {
		ports.last++
		if l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(ports.last)); err == nil {
			l.Close()
			return ports.last, nil
		}
	}
	return 0, errors.New("found no free port")
}

func tail(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return "  " + strings.Join(lines[max(0, len(lines)-25):], "\n  ")
}
