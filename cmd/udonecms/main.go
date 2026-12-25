// Command udonecms serves an editor for the Markdown content of a static site.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/udone-dev/cms/internal/auth"
	"github.com/udone-dev/cms/internal/db"
	"github.com/udone-dev/cms/internal/live"
	"github.com/udone-dev/cms/internal/schema"
	"github.com/udone-dev/cms/internal/server"
	"github.com/udone-dev/cms/internal/store"
)

var (
	version = "dev"
	date    = ""
)

// installedVersion is the version a release build was linked with. A binary from
// "go install …@v0.1.1" has none, but Go records the module's version in it.
func installedVersion(linked string, info *debug.BuildInfo) string {
	if linked != "dev" || info == nil {
		return linked
	}
	module := strings.TrimPrefix(info.Main.Version, "v")
	if module == "" || module == "(devel)" {
		return linked
	}
	return module
}

func formatVersion(ver, buildDate string) string {
	if buildDate != "" {
		return fmt.Sprintf("udonecms %s (%s)", ver, buildDate)
	}
	return fmt.Sprintf("udonecms %s", ver)
}

type errWriter struct {
	w   io.Writer
	err error
}

func (ew *errWriter) printf(format string, args ...any) {
	if ew.err != nil {
		return
	}
	_, ew.err = fmt.Fprintf(ew.w, format, args...)
}

func runTypes(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("udonecms types", flag.ContinueOnError)
	fs.SetOutput(stderr)

	rootDir := fs.String("root", ".", "site repository root directory")
	configRel := fs.String("config", "admin/config.yml", "path to CMS config relative to -root")
	outPath := fs.String("out", "", "output file path (writes to stdout when empty)")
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

	generated := schema.GenerateTypeScript(sch)
	if *outPath != "" {
		if err := os.WriteFile(*outPath, []byte(generated), 0o644); err != nil {
			return fmt.Errorf("write %q: %w", *outPath, err)
		}
		return nil
	}
	_, err = io.WriteString(stdout, generated)
	return err
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintf(os.Stderr, "udonecms: %v\n", err)
		os.Exit(1)
	}
}

const usage = `udonecms edits the Markdown content of a static site.

Usage: udonecms <command> [flags]

  serve     serve the editor, at http://127.0.0.1:4199 unless -addr says otherwise
  host      serve one editor for several sites on GitHub, to people who sign in
  types     write TypeScript types for the content that admin/config.yml describes
  version   print the version

Run "udonecms <command> -h" for a command's flags.
`

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		_, err := io.WriteString(stdout, usage)
		return err
	}
	switch args[0] {
	case "serve":
		return runServe(ctx, args[1:], stdout, stderr)
	case "host":
		return runHost(ctx, args[1:], stdout, stderr)
	case "types":
		return runTypes(args[1:], stdout, stderr)
	case "version", "-version", "--version":
		info, _ := debug.ReadBuildInfo()
		_, err := fmt.Fprintln(stdout, formatVersion(installedVersion(version, info), date))
		return err
	case "help", "-h", "-help", "--help":
		_, err := io.WriteString(stdout, usage)
		return err
	default:
		return fmt.Errorf("unknown command %q; run \"udonecms help\" for the commands", args[0])
	}
}

// buildSettings is the build command and output directory in effect: a flag that
// was given, even as empty, wins over the config file.
func buildSettings(fs *flag.FlagSet, flags, config schema.Build) schema.Build {
	out := config
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "build":
			out.Command = flags.Command
		case "dist":
			out.Output = flags.Output
		}
	})
	return out
}

func runServe(ctx context.Context, args []string, stdout, stderr io.Writer) (retErr error) {
	fs := flag.NewFlagSet("udonecms serve", flag.ContinueOnError)
	fs.SetOutput(stderr)

	rootDir := fs.String("root", ".", "site repository root directory")
	configRel := fs.String("config", "admin/config.yml", "path to CMS config relative to -root")
	addr := fs.String("addr", "127.0.0.1:4199", "HTTP listen address")
	buildCmd := fs.String("build", "", "build command run on publish and preview, in place of the config's build.command")
	distRel := fs.String("dist", "", "built output directory relative to -root, in place of the config's build.output")
	autoCommit := fs.Bool("commit", true, "automatically commit published changes to local Git")
	autoPush := fs.Bool("push", false, "automatically git push after committing published changes")
	siteID := fs.String("site-id", "default", "site identifier")

	dbPath := fs.String("db", ".udone-cms.db", "SQLite database path (relative to -root, or empty to disable drafts/auth)")
	enableAuth := fs.Bool("auth", false, "enable email magic-link + passkey authentication")
	adminEmail := fs.String("admin-email", "", "seed an initial admin user (implies -auth)")
	origin := fs.String("origin", "", "public origin URL for auth cookies and WebAuthn (defaults to http://<addr>)")
	rpID := fs.String("rp-id", "", "WebAuthn RP ID (defaults to hostname of -origin)")

	smtpHost := fs.String("smtp-host", "", "SMTP host for sending magic-link emails (defaults to log output)")
	smtpPort := fs.Int("smtp-port", 587, "SMTP port")
	smtpUser := fs.String("smtp-user", "", "SMTP username")
	smtpPass := fs.String("smtp-pass", "", "SMTP password")
	smtpFrom := fs.String("smtp-from", "", "SMTP From address")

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

	isUdone, err := live.IsUdone(absRoot)
	if err != nil {
		// Another tool may read what is no JSON to us, as with comments in it.
		logger.Warn("not taken as a site built with udone", "err", err)
	}
	if isUdone && sch.Build == (schema.Build{}) {
		sch.Build = schema.Build{Command: "udone build", Output: "dist"}
	}
	build := buildSettings(fs, schema.Build{Command: *buildCmd, Output: *distRel}, sch.Build)

	var conn *sql.DB
	var draftStore *store.DraftStore
	var authSvc *auth.Service

	authOn := *enableAuth || strings.TrimSpace(*adminEmail) != ""
	if *dbPath != "" {
		resolvedDB := *dbPath
		if !filepath.IsAbs(resolvedDB) {
			resolvedDB = filepath.Join(absRoot, resolvedDB)
		}
		conn, err = db.Open(ctx, resolvedDB)
		if err != nil {
			return err
		}
		defer func() {
			retErr = errors.Join(retErr, conn.Close())
		}()
		draftStore = store.NewDraftStore(conn, *siteID)
	} else if authOn {
		return fmt.Errorf("-auth requires -db to be set")
	}

	originURL := strings.TrimSpace(*origin)
	if originURL == "" {
		originURL = defaultOriginURL(*addr)
	}
	secureCookie := false
	if parsed, pErr := url.Parse(originURL); pErr == nil && parsed.Scheme == "https" {
		secureCookie = true
	}

	if authOn {
		var mailer auth.Mailer = &auth.LogMailer{Logger: logger}
		if *smtpHost != "" {
			mailer, err = auth.NewSMTPMailer(auth.SMTPConfig{
				Host: *smtpHost,
				Port: *smtpPort,
				User: *smtpUser,
				Pass: *smtpPass,
				From: *smtpFrom,
			})
			if err != nil {
				return err
			}
		}
		authSvc, err = auth.NewService(auth.Config{
			DB:            conn,
			Origin:        originURL,
			RPID:          *rpID,
			RPDisplayName: "Udone CMS",
			Mailer:        mailer,
			Logger:        logger,
		})
		if err != nil {
			return err
		}
		if strings.TrimSpace(*adminEmail) != "" {
			if _, err := authSvc.EnsureUser(ctx, *adminEmail, "admin"); err != nil {
				return fmt.Errorf("seed admin user: %w", err)
			}
		}
	}

	draftPreviewDir := ""
	if build.Command != "" && draftStore != nil {
		draftPreviewDir = filepath.Join(os.TempDir(), "udonecms-draft-"+*siteID)
		if err := os.MkdirAll(draftPreviewDir, 0o755); err != nil {
			return fmt.Errorf("create draft preview dir: %w", err)
		}
	}

	gitStore, err := store.NewLocalGitStore(store.Options{
		SiteID:          *siteID,
		RootDir:         absRoot,
		Schema:          sch,
		AutoCommit:      *autoCommit,
		AutoPush:        *autoPush,
		BuildCmd:        build.Command,
		DraftPreviewDir: draftPreviewDir,
		DistRelDir:      build.Output,
		Logger:          logger,
	})
	if err != nil {
		return err
	}
	defer func() {
		retErr = errors.Join(retErr, gitStore.Close())
	}()

	distDir := ""
	if build.Output != "" {
		if filepath.IsAbs(build.Output) {
			distDir = build.Output
		} else {
			distDir = filepath.Join(absRoot, build.Output)
		}
	}

	originHost := "127.0.0.1"
	originScheme := "http"
	if parsed, pErr := url.Parse(originURL); pErr == nil {
		if parsed.Hostname() != "" {
			originHost = parsed.Hostname()
		}
		if parsed.Scheme != "" {
			originScheme = parsed.Scheme
		}
	}

	var servers []*http.Server
	errCh := make(chan error, 3)
	started := false
	shutdownAll := func() error {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		var joined error
		for _, s := range servers {
			joined = errors.Join(joined, s.Shutdown(shutdownCtx))
		}
		return joined
	}
	defer func() {
		if !started && len(servers) > 0 {
			retErr = errors.Join(retErr, shutdownAll())
		}
	}()

	startPreviewServer := func(dir string, protect bool) (string, error) {
		ln, lErr := net.Listen("tcp", "127.0.0.1:0")
		if lErr != nil {
			return "", fmt.Errorf("listen preview server: %w", lErr)
		}
		var pHandler http.Handler
		if protect && authSvc != nil {
			pHandler = server.NewPreviewHandler(dir, authSvc)
		} else {
			pHandler = server.NewPreviewHandler(dir, nil)
		}
		pSrv := &http.Server{
			Handler:           pHandler,
			ReadHeaderTimeout: 5 * time.Second,
		}
		servers = append(servers, pSrv)
		go func() {
			if serveErr := pSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				errCh <- serveErr
			}
		}()
		_, port, sErr := net.SplitHostPort(ln.Addr().String())
		if sErr != nil {
			return "", fmt.Errorf("parse preview port: %w", sErr)
		}
		return fmt.Sprintf("%s://%s:%s/", originScheme, originHost, port), nil
	}

	useLoopbackPreviews := originScheme == "http" && isLoopbackHost(originHost)
	previewURL := ""
	if distDir != "" && useLoopbackPreviews {
		previewURL, err = startPreviewServer(distDir, false)
		if err != nil {
			return err
		}
	}
	draftPreviewURL := ""
	if draftPreviewDir != "" && useLoopbackPreviews {
		draftPreviewURL, err = startPreviewServer(draftPreviewDir, authOn)
		if err != nil {
			return err
		}
	}

	serverCfg := server.Config{
		SiteID:          *siteID,
		Schema:          sch,
		Store:           gitStore,
		DistDir:         distDir,
		DraftDistDir:    draftPreviewDir,
		PreviewURL:      previewURL,
		AllowedOrigin:   originURL,
		DraftPreviewURL: draftPreviewURL,
		SecureCookie:    secureCookie,
		Logger:          logger,
	}
	if draftStore != nil {
		serverCfg.Drafts = draftStore
	}
	// Before the live page, whose copy of the site is another editor's if one is
	// at this address already.
	var listen net.ListenConfig
	ln, err := listen.Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	// udone dev asks for no sign-in, so not with -auth.
	if isUdone && useLoopbackPreviews && !authOn {
		copied, site, err := startLive(ctx, gitStore, live.Dir(absRoot, ln.Addr().String()))
		if err != nil {
			logger.Warn("the live page is off", "err", err)
		} else {
			defer func() { retErr = errors.Join(retErr, site.Close(), copied.Close()) }()
			serverCfg.Live, serverCfg.LiveURL = copied, site.URL
		}
	}
	if authSvc != nil {
		serverCfg.Auth = authSvc
	}
	handler, err := server.New(serverCfg)
	if err != nil {
		return errors.Join(err, ln.Close())
	}

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	servers = append(servers, srv)
	started = true

	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
	}()

	ew := &errWriter{w: stdout}
	ew.printf("udonecms listening on %s/\n", originURL)
	ew.printf("  root:   %s\n", absRoot)
	ew.printf("  config: %s\n", cfgPath)
	ew.printf("  auth:   %v\n", authOn)
	if build.Command != "" {
		ew.printf("  build:  %s\n", build.Command)
	}
	if previewURL != "" {
		ew.printf("  preview: %s\n", previewURL)
	}
	if serverCfg.LiveURL != "" {
		ew.printf("  live:    %s\n", serverCfg.LiveURL)
	}
	if draftPreviewURL != "" {
		ew.printf("  draft:   %s\n", draftPreviewURL)
	}
	if ew.err != nil {
		return errors.Join(fmt.Errorf("write startup banner: %w", ew.err), shutdownAll())
	}

	select {
	case err := <-errCh:
		return errors.Join(err, shutdownAll())
	case <-ctx.Done():
		return shutdownAll()
	}
}

// startLive copies the site to dir and serves the copy.
func startLive(ctx context.Context, site *store.LocalGitStore, dir string) (*store.LiveCopy, *live.Site, error) {
	copied, err := site.NewLiveCopy(dir)
	if err != nil {
		return nil, nil, err
	}
	served, err := live.Start(ctx, dir)
	if err != nil {
		return nil, nil, errors.Join(err, copied.Close())
	}
	return copied, served, nil
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func defaultOriginURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}
