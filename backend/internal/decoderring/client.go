// Package decoderring reads decoder ring's control mappings (ztmf-misc#446).
// Decoder ring is the source of truth; this keeps the last copy it served and
// revalidates it at most once per freshFor, so a reseed shows within seconds and
// an unchanged catalog costs a 304.
package decoderring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"
)

// APIKeyHeader carries the shared secret decoder ring requires on its mappings route.
const APIKeyHeader = "X-Decoder-Ring-Key"

// Control is one control or enhancement mapped to a ZTMM function.
type Control struct {
	ControlNumber       string   `json:"controlNumber"`
	OscalID             *string  `json:"oscalId"`
	Title               string   `json:"title"`
	ParentControlNumber *string  `json:"parentControlNumber"`
	Maturities          []string `json:"maturities"`
	// Catalog baselines the control is in: Low, Moderate, High and HVA or
	// Supplemental for ARS; Low, Moderate, High and Privacy for NIST. Empty when
	// the control is in none.
	Baselines []string `json:"baselines"`
	// CISA's KEY, SUPPORTING or INFORMATIVE; only catalogs with CISA's mapping (NIST) carry it.
	Designation *string `json:"designation,omitempty"`
	// CISA marks it If Applicable: it counts only where relevant to the system's scope.
	IfApplicable bool `json:"ifApplicable,omitempty"`
}

// Mappings is decoder ring's GET /api/v1/ztmm-mappings body.
type Mappings struct {
	CatalogKey   string               `json:"catalogKey"`
	CatalogLabel string               `json:"catalogLabel"`
	Functions    map[string][]Control `json:"functions"`
}

// Client fetches Mappings from one decoder ring deployment.
type Client struct {
	baseURL string
	http    *http.Client
	apiKey  APIKey

	exports exportCache
	// Every user's exports reach decoder ring from one NAT address, so they
	// share its per-address WAF limit; this keeps ZTMF under it.
	exportLimit *rate.Limiter

	// One fetch at a time: concurrent reads share it instead of each calling decoder ring.
	flight singleflight.Group

	mu     sync.RWMutex
	etag   string
	cached *Mappings
	// When decoder ring last confirmed cached; reads within freshFor skip it.
	checkedAt time.Time
	freshFor  time.Duration
	// After a failed fetch, reads skip decoder ring until this time, so a hung
	// decoder ring costs one timeout per cooldown rather than one per read.
	retryAt time.Time
	now     func() time.Time
}

// freshFor is how long a confirmed copy is served without asking decoder ring
// again: at most one revalidation per window however busy ZTMF is, and a reseed
// shows within it.
const freshFor = 15 * time.Second

// failureCooldown is how long reads skip decoder ring after a failed fetch.
const failureCooldown = 30 * time.Second

var errCoolingDown = errors.New("decoder ring failed recently; not retrying yet")

// maxBodyBytes caps a mappings response; the ARS catalog's is about 100 KB.
const maxBodyBytes = 4 << 20

// NewClient reads from the decoder ring at baseURL, e.g.
// https://dev.decoderring.cloud.cms.gov. Plain http is refused unless
// allowHTTP, which only local development and tests should set.
func NewClient(baseURL string, allowHTTP bool) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("decoder ring URL %q is not an absolute URL", baseURL)
	}
	if u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
		return nil, fmt.Errorf("decoder ring URL %q must use https", baseURL)
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http: &http.Client{
			// Short, so a decoder ring outage costs a questionnaire read little
			// before the last good copy is served instead.
			Timeout: 2 * time.Second,
			// Never follow a redirect: decoder ring's API does not send one, and
			// following one could point this VPC-resident client anywhere.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now:         time.Now,
		freshFor:    freshFor,
		exportLimit: rate.NewLimiter(exportRate, exportBurst),
	}, nil
}

// APIKey supplies the key decoder ring requires on its mappings route. reread
// asks for it again after decoder ring refused the last one, e.g. once it rotated.
type APIKey func(ctx context.Context, reread bool) (string, error)

// SetAPIKey sends key on every mappings read; empty sends none.
func (c *Client) SetAPIKey(key string) {
	c.apiKey = nil
	if key != "" {
		c.apiKey = func(context.Context, bool) (string, error) { return key, nil }
	}
}

// SetAPIKeySource reads the key from source on each mappings read. A source that
// fails turns the controls off until a later read succeeds; it never fails the API.
func (c *Client) SetAPIKeySource(source APIKey) { c.apiKey = source }

// Mappings returns the current mappings. stale is true when decoder ring could
// not be reached and the last good copy was served; with no copy, err is set.
func (c *Client) Mappings(ctx context.Context) (m *Mappings, stale bool, err error) {
	c.mu.RLock()
	etag, cached, retryAt, checkedAt := c.etag, c.cached, c.retryAt, c.checkedAt
	c.mu.RUnlock()
	if cached != nil && c.now().Before(checkedAt.Add(c.freshFor)) {
		return cached, false, nil
	}

	var fresh *Mappings
	var newEtag string
	if c.now().Before(retryAt) {
		err = errCoolingDown
	} else if fresh, newEtag, err = c.fetchShared(ctx, etag); err != nil {
		c.mu.Lock()
		c.retryAt = c.now().Add(failureCooldown)
		c.mu.Unlock()
	}
	switch {
	case err != nil && cached != nil:
		if err != errCoolingDown {
			log.Printf("decoderring: serving last good mappings: %v", err)
		}
		return cached, true, nil
	case err != nil:
		if err != errCoolingDown {
			log.Printf("decoderring: no mappings to serve: %v", err)
		}
		return nil, false, err
	case fresh == nil: // 304
		c.mu.Lock()
		if c.etag == etag {
			c.checkedAt = c.now()
		}
		c.mu.Unlock()
		return cached, false, nil
	}

	c.mu.Lock()
	// Only over the copy this read revalidated: a slower read that started
	// before a reseed must not replace a newer copy another read stored.
	if c.etag == etag {
		c.etag, c.cached, c.checkedAt = newEtag, fresh, c.now()
	}
	c.mu.Unlock()
	return fresh, false, nil
}

// fetchShared runs one fetch for every concurrent read revalidating the same
// copy. It is detached from the caller, so a user moving on mid-fetch is not
// read as decoder ring failing (which would cool every reader down) and the
// answer still lands in the cache; the client timeout bounds it.
func (c *Client) fetchShared(ctx context.Context, etag string) (*Mappings, string, error) {
	type result struct {
		m    *Mappings
		etag string
	}
	v, err, _ := c.flight.Do(etag, func() (any, error) {
		m, newEtag, err := c.fetch(context.WithoutCancel(ctx), etag)
		return result{m, newEtag}, err
	})
	r, _ := v.(result)
	return r.m, r.etag, err
}

var errUnauthorized = errors.New("decoder ring refused the API key")

// fetch returns nil mappings on a 304. A refused key is read again once and the
// request retried, so a rotation needs no ZTMF redeploy.
func (c *Client) fetch(ctx context.Context, etag string) (*Mappings, string, error) {
	m, newEtag, err := c.fetchWithKey(ctx, etag, false)
	if errors.Is(err, errUnauthorized) && c.apiKey != nil {
		return c.fetchWithKey(ctx, etag, true)
	}
	return m, newEtag, err
}

func (c *Client) fetchWithKey(ctx context.Context, etag string, reread bool) (*Mappings, string, error) {
	var key string
	if c.apiKey != nil {
		var err error
		if key, err = c.apiKey(ctx, reread); err != nil {
			return nil, "", fmt.Errorf("decoder ring API key: %w", err)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/ztmm-mappings", nil)
	if err != nil {
		return nil, "", err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if key != "" {
		req.Header.Set(APIKeyHeader, key)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()

	switch res.StatusCode {
	case http.StatusNotModified:
		if etag == "" {
			return nil, "", fmt.Errorf("decoder ring answered 304 to an unconditional request")
		}
		return nil, etag, nil
	case http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(res.Body, maxBodyBytes+1))
		if err != nil {
			return nil, "", fmt.Errorf("reading decoder ring mappings: %w", err)
		}
		if len(body) > maxBodyBytes {
			return nil, "", fmt.Errorf("decoder ring mappings exceed %d bytes", maxBodyBytes)
		}
		var m Mappings
		if err := json.Unmarshal(body, &m); err != nil {
			return nil, "", fmt.Errorf("decoding decoder ring mappings: %w", err)
		}
		return &m, res.Header.Get("ETag"), nil
	case http.StatusUnauthorized:
		return nil, "", errUnauthorized
	default:
		return nil, "", fmt.Errorf("decoder ring answered %s", res.Status)
	}
}

// ControlHref is the decoder ring page for a control, under publicURL, the
// address browsers reach decoder ring at. An enhancement opens on its base
// control's page, as decoder ring's own links do; one whose base is outside the
// catalog keeps its own address, which decoder ring resolves.
func ControlHref(publicURL string, c Control) string {
	base := strings.TrimRight(publicURL, "/") + "/control/"
	if p := c.ParentControlNumber; p != nil {
		if enh, ok := strings.CutPrefix(c.ControlNumber, *p+"("); ok && strings.HasSuffix(enh, ")") {
			return base + url.PathEscape(*p) + "?enh=" + url.QueryEscape(strings.TrimSuffix(enh, ")"))
		}
	}
	return base + url.PathEscape(c.ControlNumber)
}
