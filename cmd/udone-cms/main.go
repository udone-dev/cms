// Command udone-cms runs the standalone lightweight CMS server for static sites.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/udone-dev/cms/internal/schema"
	"github.com/udone-dev/cms/internal/server"
	"github.com/udone-dev/cms/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "udone-cms: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) (retErr error) {
	fs := flag.NewFlagSet("udone-cms", flag.ContinueOnError)
	fs.SetOutput(stderr)

	rootDir := fs.String("root", ".", "site repository root directory")
	configRel := fs.String("config", "admin/config.yml", "path to CMS config relative to -root")
	addr := fs.String("addr", "127.0.0.1:4199", "HTTP listen address")
	buildCmd := fs.String("build", "", "optional build command executed after each save (e.g. \"udone build\")")
	distRel := fs.String("dist", "", "optional built output directory relative to -root, served at /preview/")
	autoCommit := fs.Bool("commit", true, "automatically commit saved changes to local Git")
	siteID := fs.String("site-id", "default", "site identifier")

	if err := fs.Parse(args); err != nil {
		return err
	}

	absRoot, err := filepath.Abs(*rootDir)
	if err != nil {
		return fmt.Errorf("resolve root: %w", err)
	}
	cfgPath := *configRel
	if !filepath.IsAbs(cfgPath) {
		cfgPath = filepath.Join(absRoot, cfgPath)
	}
	cfgBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("read config %q: %w", cfgPath, err)
	}
	sch, err := schema.ParseDecapConfig(cfgBytes)
	if err != nil {
		return fmt.Errorf("parse config %q: %w", cfgPath, err)
	}

	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	gitStore, err := store.NewLocalGitStore(store.Options{
		SiteID:     *siteID,
		RootDir:    absRoot,
		Schema:     sch,
		AutoCommit: *autoCommit,
		BuildCmd:   *buildCmd,
		Logger:     logger,
	})
	if err != nil {
		return err
	}
	defer func() {
		retErr = errors.Join(retErr, gitStore.Close())
	}()

	distDir := ""
	if *distRel != "" {
		if filepath.IsAbs(*distRel) {
			distDir = *distRel
		} else {
			distDir = filepath.Join(absRoot, *distRel)
		}
	}

	handler, err := server.New(server.Config{
		SiteID:  *siteID,
		Schema:  sch,
		Store:   gitStore,
		DistDir: distDir,
		Logger:  logger,
	})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if serveErr := srv.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	fmt.Fprintf(stdout, "udone-cms listening on http://%s/\n", *addr)
	fmt.Fprintf(stdout, "  root:   %s\n", absRoot)
	fmt.Fprintf(stdout, "  config: %s\n", cfgPath)
	if distDir != "" {
		fmt.Fprintf(stdout, "  preview: http://%s/preview/\n", *addr)
	}

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}
