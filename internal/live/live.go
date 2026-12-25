// Package live runs udone dev on a copy of the site, for the editor to show an
// entry on the site's own page while it is written: the page reloads as the
// copy changes.
package live

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// startTimeout is how long udone dev has to answer: it may have packages to
// download the first time.
const startTimeout = 60 * time.Second

// Site is a copy being served.
type Site struct {
	URL  string // ending in a slash
	cmd  *exec.Cmd
	done chan struct{}
	err  error // of the process; set when done is closed
}

// IsUdone reports whether the site at root is built with udone: its
// package.json has udone's settings.
func IsUdone(root string) (bool, error) {
	content, err := os.ReadFile(filepath.Join(root, "package.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var manifest struct {
		Udone json.RawMessage `json:"udone"`
	}
	if err := json.Unmarshal(content, &manifest); err != nil {
		return false, fmt.Errorf("package.json: %w", err)
	}
	return manifest.Udone != nil, nil
}

// Dir is where the copy of the site at root is, for the editor at addr: the same
// each time, so that a run that was killed leaves one copy, not one more.
func Dir(root, addr string) string {
	sum := sha256.Sum256([]byte(root + "\n" + addr))
	return filepath.Join(os.TempDir(), "udonecms-live-"+hex.EncodeToString(sum[:8]))
}

// Start serves the site at dir, and returns once it answers.
func Start(ctx context.Context, dir string) (site *Site, err error) {
	udone, err := findUdone()
	if err != nil {
		return nil, err
	}
	addr, err := freeAddr(ctx)
	if err != nil {
		return nil, err
	}
	s := &Site{URL: "http://" + addr + "/", cmd: exec.CommandContext(ctx, udone, "dev", "-addr", addr, dir), done: make(chan struct{})}
	if err := s.cmd.Start(); err != nil {
		return nil, fmt.Errorf("start udone dev: %w", err)
	}
	go func() {
		s.err = s.cmd.Wait()
		close(s.done)
	}()
	if err := s.wait(ctx); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// Done is closed when udone dev has ended.
func (s *Site) Done() <-chan struct{} { return s.done }

// Close stops udone dev.
func (s *Site) Close() error {
	select {
	case <-s.done:
	default:
		if err := s.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return err
		}
	}
	// It ends by being killed, which is no error here.
	var exit *exec.ExitError
	<-s.done
	if s.err != nil && !errors.As(s.err, &exit) && !errors.Is(s.err, context.Canceled) {
		return s.err
	}
	return nil
}

// wait waits until the site answers.
func (s *Site) wait(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
		if err != nil {
			return err
		}
		if res, err := http.DefaultClient.Do(req); err == nil {
			return res.Body.Close()
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("udone dev did not answer at %s: %w", s.URL, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// findUdone is the udone on the PATH, or where its installer puts it.
func findUdone() (string, error) {
	if path, err := exec.LookPath("udone"); err == nil {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, ".udone", "bin", "udone")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("udone is not installed: %w", err)
	}
	return path, nil
}

// freeAddr is a loopback address with a port that was free just now.
func freeAddr(ctx context.Context) (string, error) {
	var config net.ListenConfig
	ln, err := config.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	return ln.Addr().String(), ln.Close()
}
