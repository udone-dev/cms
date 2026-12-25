// Package github acts on repositories as a GitHub App, which an organization
// installs once: the people who write need no GitHub account.
package github

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	defaultURL = "https://github.com"
	// tokenMargin is how long before its end a token is not used any more.
	tokenMargin    = 5 * time.Minute
	requestTimeout = 20 * time.Second
	maxResponse    = 4 << 20
)

// App is a GitHub App.
type App struct {
	id     int64
	key    *rsa.PrivateKey
	url    string // where repositories are cloned from, with no slash at the end
	api    string
	client *http.Client

	mu     sync.Mutex
	tokens map[string]token // by repository
}

type token struct {
	value   string
	expires time.Time
}

// NewApp returns the app with that ID and private key, in PEM. The URL is that of
// a GitHub Enterprise Server, or empty for github.com.
func NewApp(id int64, key []byte, serverURL string) (*App, error) {
	parsed, err := jwt.ParseRSAPrivateKeyFromPEM(key)
	if err != nil {
		return nil, fmt.Errorf("github: read the app's private key: %w", err)
	}
	a := &App{
		id:     id,
		key:    parsed,
		url:    strings.TrimRight(serverURL, "/"),
		client: &http.Client{Timeout: requestTimeout},
		tokens: make(map[string]token),
	}
	if a.url == "" {
		a.url = defaultURL
	}
	a.api = a.url + "/api/v3"
	if a.url == defaultURL {
		a.api = "https://api.github.com"
	}
	return a, nil
}

// RepoURL is where repo, as "owner/name", is cloned from.
func (a *App) RepoURL(repo string) string {
	return a.url + "/" + repo + ".git"
}

// GitEnv is the environment that lets git read and write repo. A token in it is
// in no argument, which other users of the machine could list, and in no file.
func (a *App) GitEnv(ctx context.Context, repo string) ([]string, error) {
	value, err := a.token(ctx, repo)
	if err != nil {
		return nil, err
	}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + value))
	return []string{
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http." + a.url + "/.extraheader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic " + basic,
	}, nil
}

// token is a token for repo alone, which GitHub ends after an hour.
func (a *App) token(ctx context.Context, repo string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if t, ok := a.tokens[repo]; ok && time.Until(t.expires) > tokenMargin {
		return t.value, nil
	}
	_, name, ok := strings.Cut(repo, "/")
	if !ok {
		return "", fmt.Errorf("github: %q is not owner/name", repo)
	}
	now := time.Now()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: strconv.FormatInt(a.id, 10),
		// GitHub refuses one from its future, as by a clock that is ahead.
		IssuedAt:  jwt.NewNumericDate(now.Add(-time.Minute)),
		ExpiresAt: jwt.NewNumericDate(now.Add(5 * time.Minute)),
	}).SignedString(a.key)
	if err != nil {
		return "", fmt.Errorf("github: sign as the app: %w", err)
	}
	var installation struct {
		ID int64 `json:"id"`
	}
	if err := a.call(ctx, http.MethodGet, "/repos/"+repo+"/installation", signed, nil, &installation); err != nil {
		return "", fmt.Errorf("github: find the app's installation on %s: %w", repo, err)
	}
	var issued struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	ask := map[string]any{
		"repositories": []string{name},
		"permissions":  map[string]string{"contents": "write", "checks": "read"},
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", installation.ID)
	if err := a.call(ctx, http.MethodPost, path, signed, ask, &issued); err != nil {
		return "", fmt.Errorf("github: get a token for %s: %w", repo, err)
	}
	a.tokens[repo] = token{value: issued.Token, expires: issued.ExpiresAt}
	return issued.Token, nil
}

func (a *App) call(ctx context.Context, method, path, bearer string, in, out any) (err error) {
	var body io.Reader
	if in != nil {
		encoded, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.api+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	res, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	content, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		return err
	}
	if res.StatusCode >= http.StatusBadRequest {
		var problem struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(content, &problem) != nil || problem.Message == "" {
			return fmt.Errorf("GitHub answered %s", res.Status)
		}
		return fmt.Errorf("GitHub answered %s: %s", res.Status, problem.Message)
	}
	return json.Unmarshal(content, out)
}

// The states of a commit's checks.
const (
	Running = "running"
	Passed  = "passed"
	Failed  = "failed"
	Stopped = "stopped" // by a person, or as a newer commit took over
)

// Checks is how a commit's checks are: those of GitHub Actions, and of any
// host that builds the site and reports to GitHub.
type Checks struct {
	State string `json:"state"`
	// URL is the page of the check that failed or was stopped.
	URL string `json:"url,omitempty"`
}

// Checks reports how the checks of a commit are. One without any is Running:
// they take a moment to appear.
func (a *App) Checks(ctx context.Context, repo, commit string) (Checks, error) {
	bearer, err := a.token(ctx, repo)
	if err != nil {
		return Checks{}, err
	}
	var found struct {
		Runs []checkRun `json:"check_runs"`
	}
	path := "/repos/" + repo + "/commits/" + url.PathEscape(commit) + "/check-runs?per_page=100"
	if err := a.call(ctx, http.MethodGet, path, bearer, nil, &found); err != nil {
		return Checks{}, fmt.Errorf("github: read the checks of %s: %w", repo, err)
	}
	return summarize(found.Runs), nil
}

type checkRun struct {
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"html_url"`
}

func summarize(runs []checkRun) Checks {
	sum := Checks{State: Passed}
	if len(runs) == 0 {
		sum.State = Running
	}
	for _, run := range runs {
		switch {
		case run.Status != "completed":
			if sum.State == Passed {
				sum.State = Running
			}
		case run.Conclusion == "success" || run.Conclusion == "neutral" || run.Conclusion == "skipped":
		case run.Conclusion == "cancelled":
			if sum.State != Failed {
				sum = Checks{State: Stopped, URL: run.URL}
			}
		default:
			return Checks{State: Failed, URL: run.URL}
		}
	}
	return sum
}
