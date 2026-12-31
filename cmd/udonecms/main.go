// Command udonecms serves an editor for the Markdown content of a static site.
package main

import (
	"context"
	"encoding/json"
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

// inRoot is path, taken from root unless it is absolute.
func inRoot(root, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(root, path)
}

// readSchema reads the CMS config at path.
func readSchema(path string) (*schema.Schema, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	sch, err := schema.ParseDecapConfig(content)
	if err != nil {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}
	return sch, nil
}

// parseFlags parses args, which are flags alone. The flag package stops at anything
// else, so in "serve site -auth" it would leave -auth unread and say nothing.
func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q; run \"%s -h\" for the flags", fs.Arg(0), fs.Name())
	}
	return nil
}

func runTypes(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("udonecms types", flag.ContinueOnError)
	fs.SetOutput(stderr)

	rootDir := fs.String("root", ".", "site repository root directory")
	configRel := fs.String("config", "admin/config.yml", "path to CMS config relative to -root")
	outPath := fs.String("out", "", "output file path (writes to stdout when empty)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}

	absRoot, err := filepath.Abs(*rootDir)
	if err != nil {
		return fmt.Errorf("resolve root: %w", err)
	}
	sch, err := readSchema(inRoot(absRoot, *configRel))
	if err != nil {
		return err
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
func buildSettings(fs *flag.FlagSet, config schema.Build) schema.Build {
	out := config
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "build":
			out.Command = f.Value.String()
		case "dist":
			out.Output = f.Value.String()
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
	fs.String("build", "", "build command run on publish and preview, in place of the config's build.command")
	fs.String("dist", "", "built output directory relative to -root, in place of the config's build.output")
	autoCommit := fs.Bool("commit", true, "automatically commit published changes to local Git")
	autoPush := fs.Bool("push", false, "automatically git push after committing published changes")
	siteID := fs.String("site-id", "", "name of the site in the editor (defaults to its directory's)")

	dbPath := fs.String("db", ".udone-cms.db", "SQLite database of the accounts with -auth, relative to -root")
	enableAuth := fs.Bool("auth", false, "enable email magic-link + passkey authentication")
	adminEmail := fs.String("admin-email", "", "seed an initial admin user (implies -auth)")
	origin := fs.String("origin", "", "public origin URL for auth cookies and WebAuthn (defaults to http://<addr>)")
	rpID := fs.String("rp-id", "", "WebAuthn RP ID (defaults to hostname of -origin)")

	smtpHost := fs.String("smtp-host", "", "SMTP host for sending magic-link emails (defaults to log output)")
	smtpPort := fs.Int("smtp-port", 587, "SMTP port")
	smtpUser := fs.String("smtp-user", "", "SMTP username")
	smtpPass := fs.String("smtp-pass", "", "SMTP password")
	smtpFrom := fs.String("smtp-from", "", "SMTP From address")

	if err := parseFlags(fs, args); err != nil {
		return err
	}

	absRoot, err := filepath.Abs(*rootDir)
	if err != nil {
		return fmt.Errorf("resolve root: %w", err)
	}
	if *siteID == "" {
		*siteID = filepath.Base(absRoot)
	}
	cfgPath := inRoot(absRoot, *configRel)
	sch, err := readSchema(cfgPath)
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	isUdone, err := builtWithUdone(absRoot)
	if err != nil {
		// Another tool may read what is no JSON to us, as with comments in it.
		logger.Warn("not taken as a site built with udone", "err", err)
	}
	if isUdone && sch.Build == (schema.Build{}) {
		sch.Build = schema.Build{Command: "udone build", Output: "dist"}
	}
	build := buildSettings(fs, sch.Build)

	originURL := strings.TrimSpace(*origin)
	if originURL == "" {
		originURL = defaultOriginURL(*addr)
	}
	parsedOrigin, err := url.Parse(originURL)
	if err != nil {
		parsedOrigin = &url.URL{} // server.New refuses originURL
	}

	var authSvc *auth.Service
	authOn := *enableAuth || strings.TrimSpace(*adminEmail) != ""
	if authOn {
		conn, err := db.Open(ctx, inRoot(absRoot, *dbPath))
		if err != nil {
			return err
		}
		defer func() {
			retErr = errors.Join(retErr, conn.Close())
		}()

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
	if build.Command != "" {
		// A preview deletes this directory first, so a name with "../" in it may
		// not lead out of the temporary one.
		name := strings.NewReplacer("/", "-", `\`, "-").Replace(*siteID)
		draftPreviewDir = filepath.Join(os.TempDir(), "udonecms-draft-"+name)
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
		distDir = inRoot(absRoot, build.Output)
	}

	var servers []*http.Server
	errCh := make(chan error, 3) // the editor and two previews
	defer func() {
		// Shutdown waits over 5 seconds for a connection that has sent nothing yet,
		// as browsers open them, so a shorter limit would make that an error.
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		for _, s := range servers {
			retErr = errors.Join(retErr, s.Shutdown(shutdownCtx))
		}
	}()
	serve := func(ln net.Listener, handler http.Handler) {
		srv := &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
		}
		servers = append(servers, srv)
		go func() {
			if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	var listen net.ListenConfig
	servePreview := func(handler http.Handler) (string, error) {
		listenHost := "127.0.0.1"
		if parsedOrigin.Hostname() == "::1" {
			listenHost = "::1"
		}
		ln, err := listen.Listen(ctx, "tcp", net.JoinHostPort(listenHost, "0"))
		if err != nil {
			return "", fmt.Errorf("listen preview server: %w", err)
		}
		_, port, err := net.SplitHostPort(ln.Addr().String())
		if err != nil {
			return "", errors.Join(fmt.Errorf("parse preview port: %w", err), ln.Close())
		}
		serve(ln, handler)
		return "http://" + net.JoinHostPort(parsedOrigin.Hostname(), port) + "/", nil
	}

	useLoopbackPreviews := parsedOrigin.Scheme == "http" && isLoopbackHost(parsedOrigin.Hostname())
	previewURL := ""
	if distDir != "" && useLoopbackPreviews {
		previewURL, err = servePreview(server.NewPreviewHandler(distDir, nil))
		if err != nil {
			return err
		}
	}
	draftPreviewURL := ""
	if draftPreviewDir != "" && useLoopbackPreviews {
		handler := server.NewPreviewHandler(draftPreviewDir, nil)
		if authSvc != nil {
			handler = server.NewPreviewHandler(draftPreviewDir, authSvc)
		}
		draftPreviewURL, err = servePreview(handler)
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
		SecureCookie:    parsedOrigin.Scheme == "https",
		Logger:          logger,
	}
	ln, err := listen.Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	if authSvc != nil {
		serverCfg.Auth = authSvc
	}
	handler, err := server.New(serverCfg)
	if err != nil {
		return errors.Join(err, ln.Close())
	}

	serve(ln, handler)

	var banner strings.Builder
	fmt.Fprintf(&banner, "udonecms listening on %s/\n", originURL)
	fmt.Fprintf(&banner, "  root:   %s\n", absRoot)
	fmt.Fprintf(&banner, "  config: %s\n", cfgPath)
	fmt.Fprintf(&banner, "  auth:   %v\n", authOn)
	if build.Command != "" {
		fmt.Fprintf(&banner, "  build:  %s\n", build.Command)
	}
	if previewURL != "" {
		fmt.Fprintf(&banner, "  preview: %s\n", previewURL)
	}
	if draftPreviewURL != "" {
		fmt.Fprintf(&banner, "  draft:   %s\n", draftPreviewURL)
	}
	if _, err := io.WriteString(stdout, banner.String()); err != nil {
		return fmt.Errorf("write startup banner: %w", err)
	}

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return nil
	}
}

// builtWithUdone reports whether the site at root is: its package.json has
// udone's settings.
func builtWithUdone(root string) (bool, error) {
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

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func defaultOriginURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}
