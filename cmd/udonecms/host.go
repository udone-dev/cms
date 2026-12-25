package main

import (
	"bytes"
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
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/udone-dev/cms/internal/auth"
	"github.com/udone-dev/cms/internal/db"
	"github.com/udone-dev/cms/internal/github"
	"github.com/udone-dev/cms/internal/live"
	"github.com/udone-dev/cms/internal/schema"
	"github.com/udone-dev/cms/internal/server"
	"github.com/udone-dev/cms/internal/store"
)

const (
	// syncEvery is how often a site's branch is looked at for changes from
	// elsewhere. Publishing looks too.
	syncEvery       = time.Minute
	smtpPasswordEnv = "UDONECMS_SMTP_PASSWORD"
)

var (
	siteIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	repoPattern   = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
)

// hostConfig is the file of udonecms host.
type hostConfig struct {
	Origin string `yaml:"origin"`
	GitHub struct {
		AppID int64  `yaml:"app_id"`
		Key   string `yaml:"key"` // file
		URL   string `yaml:"url"`
	} `yaml:"github"`
	SMTP struct {
		Host string `yaml:"host"`
		Port int    `yaml:"port"`
		User string `yaml:"user"`
		From string `yaml:"from"`
	} `yaml:"smtp"`
	Sites []hostedSite `yaml:"sites"`
}

type hostedSite struct {
	ID      string   `yaml:"id"`
	Name    string   `yaml:"name"`
	Repo    string   `yaml:"repo"`
	Branch  string   `yaml:"branch"`
	Config  string   `yaml:"config"`
	Live    string   `yaml:"live"`
	Writers []string `yaml:"writers"`
}

func readHostConfig(content []byte) (*hostConfig, error) {
	cfg := &hostConfig{}
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil {
		return nil, err
	}
	origin, err := parseOrigin(cfg.Origin)
	if err != nil {
		return nil, fmt.Errorf("origin: %w", err)
	}
	if cfg.GitHub.AppID == 0 || cfg.GitHub.Key == "" {
		return nil, errors.New("github: app_id and key are needed")
	}
	if len(cfg.Sites) == 0 {
		return nil, errors.New("sites: there is none")
	}
	if cfg.SMTP.Port == 0 {
		cfg.SMTP.Port = 587
	}
	ids, hosts := make(map[string]bool), map[string]bool{origin.Host: true}
	for i := range cfg.Sites {
		site := &cfg.Sites[i]
		if !siteIDPattern.MatchString(site.ID) || ids[site.ID] {
			return nil, fmt.Errorf("sites: id %q has to be lowercase letters, digits and dashes, and of one site", site.ID)
		}
		ids[site.ID] = true
		if !repoPattern.MatchString(site.Repo) {
			return nil, fmt.Errorf("sites: %s: repo %q is not owner/name", site.ID, site.Repo)
		}
		if len(site.Writers) == 0 {
			return nil, fmt.Errorf("sites: %s: writers: there is none", site.ID)
		}
		if site.Live != "" {
			address, err := parseOrigin(site.Live)
			if err != nil {
				return nil, fmt.Errorf("sites: %s: live: %w", site.ID, err)
			}
			if hosts[address.Host] {
				return nil, fmt.Errorf("sites: %s: live: %s is taken; it has to be an address of its own", site.ID, address.Host)
			}
			hosts[address.Host] = true
		}
		if site.Name == "" {
			site.Name = site.ID
		}
		if site.Branch == "" {
			site.Branch = "main"
		}
		if site.Config == "" {
			site.Config = "admin/config.yml"
		}
	}
	return cfg, nil
}

func parseOrigin(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || strings.Trim(parsed.Path, "/") != "" {
		return nil, fmt.Errorf("%q is not an address such as https://cms.example.com", raw)
	}
	return parsed, nil
}

func (s hostedSite) allows(email string) bool {
	for _, writer := range s.Writers {
		if strings.EqualFold(strings.TrimSpace(writer), email) {
			return true
		}
	}
	return false
}

// checksOf is the checks of one repository's commits.
type checksOf struct {
	app  *github.App
	repo string
}

func (c checksOf) State(ctx context.Context, commit string) (github.Checks, error) {
	return c.app.Checks(ctx, c.repo, commit)
}

func runHost(ctx context.Context, args []string, stdout, stderr io.Writer) (retErr error) {
	fs := flag.NewFlagSet("udonecms host", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "udonecms.yml", "file that names the sites and who writes them")
	dataDir := fs.String("data", "udonecms-data", "directory for the drafts, the accounts and the clones of the sites")
	addr := fs.String("addr", "127.0.0.1:4199", "HTTP listen address; the public one is the config's origin")
	if err := fs.Parse(args); err != nil {
		return err
	}
	content, err := os.ReadFile(*configPath)
	if err != nil {
		return err
	}
	cfg, err := readHostConfig(content)
	if err != nil {
		return fmt.Errorf("%s: %w", *configPath, err)
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))

	keyPath := cfg.GitHub.Key
	if !filepath.IsAbs(keyPath) {
		keyPath = filepath.Join(filepath.Dir(*configPath), keyPath)
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		return fmt.Errorf("read the GitHub App's key: %w", err)
	}
	app, err := github.NewApp(cfg.GitHub.AppID, key, cfg.GitHub.URL)
	if err != nil {
		return err
	}

	data, err := filepath.Abs(*dataDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	// First, for a second run to end here: it would share the clones.
	var listen net.ListenConfig
	ln, err := listen.Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	serving := false
	defer func() {
		if !serving {
			retErr = errors.Join(retErr, ln.Close())
		}
	}()
	conn, err := db.Open(ctx, filepath.Join(data, "cms.db"))
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, conn.Close()) }()
	accounts, err := hostAccounts(ctx, cfg, conn, logger)
	if err != nil {
		return err
	}

	// Everything below ends with ctx, and before what is closed above.
	ctx, cancel := context.WithCancelCause(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer cancel(nil)

	hub := server.HubConfig{Origin: cfg.Origin, Auth: accounts, Logger: logger}
	for _, site := range cfg.Sites {
		opened, err := openSite(ctx, site, cfg, app, conn, accounts, data, logger)
		if err != nil {
			return fmt.Errorf("%s: %w", site.ID, err)
		}
		defer func() {
			cancel(nil)
			retErr = errors.Join(retErr, opened.close())
		}()
		hub.Sites = append(hub.Sites, opened.hub)
		running.Go(func() { opened.keep(ctx, cancel, logger) })
	}
	handler, err := server.NewHub(hub)
	if err != nil {
		return err
	}

	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	serving = true
	running.Go(func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			cancel(err)
		}
	})
	_, err = fmt.Fprintf(stdout, "udonecms hosts %d site(s) at %s, listening on %s\n", len(hub.Sites), cfg.Origin, ln.Addr())
	if err != nil {
		cancel(err)
	}
	<-ctx.Done()
	shutdown, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	err = srv.Shutdown(shutdown)
	if errors.Is(err, context.DeadlineExceeded) {
		err = srv.Close() // a live page's socket stays open as long as the page does
	}
	if cause := context.Cause(ctx); !errors.Is(cause, context.Canceled) {
		err = errors.Join(cause, err)
	}
	return err
}

func hostAccounts(ctx context.Context, cfg *hostConfig, conn *sql.DB, logger *slog.Logger) (*auth.Service, error) {
	var mailer auth.Mailer = &auth.LogMailer{Logger: logger}
	if cfg.SMTP.Host != "" {
		smtp, err := auth.NewSMTPMailer(auth.SMTPConfig{
			Host: cfg.SMTP.Host,
			Port: cfg.SMTP.Port,
			User: cfg.SMTP.User,
			Pass: os.Getenv(smtpPasswordEnv),
			From: cfg.SMTP.From,
		})
		if err != nil {
			return nil, err
		}
		mailer = smtp
	} else {
		logger.Warn("no smtp in the config: sign-in links are written here, in the log")
	}
	accounts, err := auth.NewService(auth.Config{DB: conn, Origin: cfg.Origin, RPDisplayName: "Udone CMS", Mailer: mailer, Logger: logger})
	if err != nil {
		return nil, err
	}
	for _, site := range cfg.Sites {
		for _, writer := range site.Writers {
			if _, err := accounts.EnsureUser(ctx, writer, "editor"); err != nil {
				return nil, fmt.Errorf("%s: writers: %w", site.ID, err)
			}
		}
	}
	return accounts, nil
}

// openedSite is a site that is being hosted.
type openedSite struct {
	id    string
	hub   server.HubSite
	store *store.LocalGitStore
	copy  *store.LiveCopy // nil without a live page, as is page
	page  *live.Site
}

func openSite(
	ctx context.Context,
	site hostedSite,
	cfg *hostConfig,
	app *github.App,
	conn *sql.DB,
	accounts *auth.Service,
	data string,
	logger *slog.Logger,
) (opened *openedSite, err error) {
	origin, err := parseOrigin(cfg.Origin)
	if err != nil {
		return nil, err
	}
	remote := &store.Remote{
		URL:       app.RepoURL(site.Repo),
		Branch:    site.Branch,
		Committer: "udonecms@" + origin.Hostname(),
		Env:       func(ctx context.Context) ([]string, error) { return app.GitEnv(ctx, site.Repo) },
	}
	root := filepath.Join(data, "sites", site.ID)
	if err := remote.Clone(ctx, root); err != nil {
		return nil, err
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(site.Config)))
	if err != nil {
		return nil, err
	}
	sch, err := schema.ParseDecapConfig(content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", site.Config, err)
	}
	// No build here: the site's host makes one of what is published.
	git, err := store.NewLocalGitStore(store.Options{
		SiteID: site.ID, RootDir: root, Schema: sch, Remote: remote, DistRelDir: "dist", Logger: logger,
	})
	if err != nil {
		return nil, err
	}
	opened = &openedSite{id: site.ID, store: git}
	defer func() {
		if err != nil {
			err = errors.Join(err, opened.close())
			opened = nil
		}
	}()
	if err := git.Sync(ctx); err != nil {
		logger.Warn("the site is as it was when last seen", "site_id", site.ID, "err", err)
	}

	opened.hub = server.HubSite{ID: site.ID, Name: site.Name, Allows: site.allows}
	config := server.Config{
		SiteID:        site.Name,
		Schema:        sch,
		Store:         git,
		Drafts:        store.NewDraftStore(conn, site.ID),
		Auth:          accounts,
		AllowedOrigin: cfg.Origin,
		SecureCookie:  origin.Scheme == "https",
		Allows:        site.allows,
		Publications:  checksOf{app, site.Repo},
		Logger:        logger,
	}
	if site.Live != "" {
		opened.copy, opened.page, err = startLive(ctx, git, filepath.Join(data, "live", site.ID))
		if err != nil {
			return opened, fmt.Errorf("the live page: %w", err)
		}
		if opened.hub.LiveURL, err = url.Parse(site.Live); err != nil {
			return opened, err
		}
		if opened.hub.LiveTarget, err = url.Parse(opened.page.URL); err != nil {
			return opened, err
		}
		config.Live, config.LiveURL = opened.copy, strings.TrimRight(site.Live, "/")+"/"
	}
	opened.hub.Handler, err = server.New(config)
	return opened, err
}

// keep has the site follow its branch until ctx ends. The whole program ends if
// the live page's does, for what runs it to start both again.
func (o *openedSite) keep(ctx context.Context, end context.CancelCauseFunc, logger *slog.Logger) {
	var ended <-chan struct{}
	if o.page != nil {
		ended = o.page.Done()
	}
	tick := time.NewTicker(syncEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ended:
			// Ctrl-C ends it as well, maybe before ctx.
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
				end(fmt.Errorf("%s: udone dev ended", o.id))
			}
			return
		case <-tick.C:
			if err := o.store.Sync(ctx); err != nil && ctx.Err() == nil {
				logger.Warn("could not look for changes", "site_id", o.id, "err", err)
			}
		}
	}
}

func (o *openedSite) close() error {
	var err error
	if o.page != nil {
		err = errors.Join(err, o.page.Close())
	}
	if o.copy != nil {
		err = errors.Join(err, o.copy.Close())
	}
	return errors.Join(err, o.store.Close())
}
