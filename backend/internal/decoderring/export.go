package decoderring

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// ErrRateLimited means ZTMF's share of decoder ring's export limit is spent for now.
var ErrRateLimited = errors.New("decoder ring export rate limited")

// Decoder ring's WAF allows 100 exports per 5 minutes per address; ZTMF keeps to 60, 10 at once.
const (
	exportRate  = rate.Limit(60.0 / 300)
	exportBurst = 10
)

// maxCachedExports bounds the cache: about one file per question plus a few
// whole-system variants, so 10 MB at most; a whole-system export is about 230 KB.
const maxCachedExports = 128

// maxExportBytes caps an export; every mapped ARS control is about 230 KB.
const maxExportBytes = 16 << 20

// exportTimeout allows for decoder ring building the file, which its own route
// bounds well under this.
const exportTimeout = 30 * time.Second

// Export returns decoder ring's xlsx export of exactly these controls, each
// without its enhancements unless picked. A file is reused until the mappings
// change, so every system's whole-system export (the same picks) costs decoder
// ring one call per reseed. A busy decoder ring (429) is retried once, after the
// wait it asks for, up to a few seconds.
func (c *Client) Export(ctx context.Context, picks []string) ([]byte, error) {
	c.mu.RLock()
	etag := c.etag
	c.mu.RUnlock()
	key := strings.Join(picks, ",")
	if body, ok := c.exports.get(etag, key); ok {
		return body, nil
	}
	if !c.exportLimit.Allow() {
		return nil, ErrRateLimited
	}
	body, err := c.fetchExport(ctx, key)
	if err != nil {
		return nil, err
	}
	c.exports.put(etag, key, body)
	return body, nil
}

func (c *Client) fetchExport(ctx context.Context, picks string) ([]byte, error) {
	q := url.Values{
		"pick":         {picks},
		"enhancements": {"without"},
		"format":       {"xlsx"},
	}
	client := *c.http
	client.Timeout = exportTimeout
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/export?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode == http.StatusTooManyRequests {
			res.Body.Close()
			if attempt > 0 {
				return nil, ErrRateLimited
			}
			if err := sleep(ctx, retryAfter(res.Header.Get("Retry-After"))); err != nil {
				return nil, err
			}
			continue
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("decoder ring export answered %s", res.Status)
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, maxExportBytes+1))
		if err != nil {
			return nil, fmt.Errorf("reading decoder ring export: %w", err)
		}
		if len(body) > maxExportBytes {
			return nil, fmt.Errorf("decoder ring export exceeds %d bytes", maxExportBytes)
		}
		return body, nil
	}
}

// exportCache holds export files for one version of the mappings: a reseed
// changes the ETag, which empties it. Callers must not modify a returned file.
type exportCache struct {
	mu    sync.Mutex
	etag  string
	files map[string][]byte
	order []string
}

func (e *exportCache) get(etag, key string) ([]byte, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if etag == "" || etag != e.etag {
		return nil, false
	}
	body, ok := e.files[key]
	return body, ok
}

func (e *exportCache) put(etag, key string, body []byte) {
	if etag == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if etag != e.etag {
		e.etag, e.files, e.order = etag, map[string][]byte{}, nil
	}
	if _, ok := e.files[key]; ok {
		return
	}
	if len(e.order) == maxCachedExports {
		delete(e.files, e.order[0])
		e.order = e.order[1:]
	}
	e.files[key] = body
	e.order = append(e.order, key)
}

// retryAfter reads a Retry-After in seconds, held to 1-5.
func retryAfter(header string) time.Duration {
	s, err := strconv.Atoi(header)
	if err != nil || s < 1 {
		s = 1
	}
	return time.Duration(min(s, 5)) * time.Second
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
