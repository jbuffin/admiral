package commodore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/cadence"
)

const (
	githubAPI  = "https://api.github.com"
	pluginName = "jasonbuffin"
	// Both manifests are a few KB; anything near this size is neither.
	maxManifest = 1 << 20
)

var (
	dottedVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,3}$`)
	// Allowlisted, so a source can never leave the repository's contents on the API.
	pathSegment = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

type LatestOptions struct {
	BaseURL string        // the GitHub API's origin; default https://api.github.com
	Client  *http.Client  // default has a request timeout
	Clock   cadence.Clock // default is the real one
	// Enabled is read at every tick; Changed (may be nil) says the answer may have changed.
	Enabled func() bool
	Changed <-chan struct{}
}

// LatestCheck keeps the version of the Commodore plugin on the default branch of jbuffin/skills.
type LatestCheck struct {
	opts LatestOptions

	mu     sync.Mutex
	latest string
}

func NewLatestCheck(o LatestOptions) *LatestCheck {
	if o.BaseURL == "" {
		o.BaseURL = githubAPI
	}
	if o.Client == nil {
		o.Client = &http.Client{Timeout: 15 * time.Second}
	}
	if o.Clock == nil {
		o.Clock = cadence.Real{}
	}
	if o.Enabled == nil {
		o.Enabled = func() bool { return true }
	}
	return &LatestCheck{opts: o}
}

// Run blocks until ctx ends.
func (c *LatestCheck) Run(ctx context.Context) {
	cadence.Schedule{Clock: c.opts.Clock, FirstCheckEnv: "ADMIRAL_COMMODORE_FIRST_CHECK", Enabled: c.opts.Enabled, Changed: c.opts.Changed,
		Check: c.check, Forget: func() { c.keep("") }}.Run(ctx)
}

// Latest is "" until a check has worked.
func (c *LatestCheck) Latest() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.latest
}

func (c *LatestCheck) keep(version string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.latest = version
}

// check keeps the last good version when this one fails.
func (c *LatestCheck) check(ctx context.Context) {
	if version, err := c.read(ctx); err == nil {
		c.keep(version)
	}
}

// read follows the marketplace to the plugin's manifest, so a move of the plugin root needs no change here.
func (c *LatestCheck) read(ctx context.Context) (string, error) {
	var market struct {
		Plugins []struct {
			Name   string          `json:"name"`
			Source json.RawMessage `json:"source"` // other plugins' sources may be objects
		} `json:"plugins"`
	}
	if err := c.file(ctx, ".claude-plugin/marketplace.json", &market); err != nil {
		return "", err
	}
	for _, p := range market.Plugins {
		if p.Name != pluginName {
			continue
		}
		dir, err := pluginDir(p.Source)
		if err != nil {
			return "", err
		}
		var manifest struct {
			Version string `json:"version"`
		}
		if err := c.file(ctx, dir+"/.claude-plugin/plugin.json", &manifest); err != nil {
			return "", err
		}
		if !dottedVersion.MatchString(manifest.Version) {
			return "", errors.New("the plugin's version is not dotted digits")
		}
		return manifest.Version, nil
	}
	return "", errors.New("the marketplace lists no " + pluginName + " plugin")
}

func pluginDir(source json.RawMessage) (string, error) {
	var dir string
	if err := json.Unmarshal(source, &dir); err != nil {
		return "", err
	}
	dir = strings.TrimPrefix(dir, "./")
	for _, s := range strings.Split(dir, "/") {
		if s == "." || s == ".." || !pathSegment.MatchString(s) {
			return "", fmt.Errorf("plugin source %q is not a folder in the repository", dir)
		}
	}
	return dir, nil
}

func (c *LatestCheck) file(ctx context.Context, path string, into any) error {
	url := strings.TrimSuffix(c.opts.BaseURL, "/") + "/repos/" + marketplaceRepo + "/contents/" + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Admiral (+https://github.com/jbuffin/admiral)")
	req.Header.Set("Accept", "application/vnd.github.raw")
	resp, err := c.opts.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifest+1))
	if err != nil {
		return err
	}
	if len(body) > maxManifest {
		return fmt.Errorf("GET %s: more than %d bytes", url, maxManifest)
	}
	return json.Unmarshal(body, into)
}

// behind is false unless both are dotted digits; a missing part counts as zero.
func behind(installed, latest string) bool {
	if !dottedVersion.MatchString(installed) || !dottedVersion.MatchString(latest) {
		return false
	}
	return slices.Compare(versionParts(installed), versionParts(latest)) < 0
}

func versionParts(v string) []int {
	out := make([]int, 4)
	for i, s := range strings.Split(v, ".") {
		// The pattern leaves overflow as the only error, and Atoi answers that with the largest int.
		out[i], _ = strconv.Atoi(s)
	}
	return out
}
