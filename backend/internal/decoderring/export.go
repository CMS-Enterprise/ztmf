package decoderring

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// ErrRateLimited means decoder ring is refusing exports for now and ZTMF has no copy to serve.
var ErrRateLimited = errors.New("decoder ring export rate limited")

// maxExportBytes caps an export; the whole ARS catalog is about 400 KB, NIST's about 800 KB.
const maxExportBytes = 16 << 20

// exportTimeout allows for decoder ring building the file, which its own route
// bounds well under this.
const exportTimeout = 30 * time.Second

// exportFreshFor is how long the cached catalog is used before asking decoder ring
// whether it changed: a control edit or redeploy shows within it.
const exportFreshFor = time.Minute

// exportCache is decoder ring's whole-catalog export and its ETag. Callers must
// not modify body.
type exportCache struct {
	mu        sync.Mutex
	body      []byte
	etag      string
	checkedAt time.Time
	// After a failed fetch with no file to serve, exports skip decoder ring until
	// this time, so a down decoder ring costs one timeout per cooldown.
	retryAt time.Time
}

// Export returns decoder ring's xlsx export of its whole catalog, which callers
// trim to the controls they need. One file serves every system, revalidated
// against decoder ring's ETag at most once per exportFreshFor. If decoder ring
// can't be reached, the last good file is served.
func (c *Client) Export(ctx context.Context) ([]byte, error) {
	c.exports.mu.Lock()
	body, etag, checkedAt, retryAt := c.exports.body, c.exports.etag, c.exports.checkedAt, c.exports.retryAt
	c.exports.mu.Unlock()
	if body != nil && c.now().Before(checkedAt.Add(exportFreshFor)) {
		return body, nil
	}
	if body == nil && c.now().Before(retryAt) {
		return nil, errCoolingDown
	}
	v, err, _ := c.flight.Do("export", func() (any, error) {
		return c.revalidateExport(context.WithoutCancel(ctx), body, etag)
	})
	if err != nil {
		return nil, err
	}
	return v.([]byte), nil
}

// revalidateExport asks decoder ring for the catalog unless it still has etag. A
// failure with a copy in hand serves the copy until the next window.
func (c *Client) revalidateExport(ctx context.Context, body []byte, etag string) ([]byte, error) {
	fresh, newEtag, err := c.fetchExport(ctx, etag)
	c.exports.mu.Lock()
	defer c.exports.mu.Unlock()
	c.exports.checkedAt = c.now()
	switch {
	case err != nil && body != nil:
		log.Printf("decoderring: serving last good export: %v", err)
		return body, nil
	case err != nil:
		c.exports.retryAt = c.now().Add(failureCooldown)
		return nil, err
	case fresh == nil: // 304
		return body, nil
	}
	c.exports.body, c.exports.etag = fresh, newEtag
	return fresh, nil
}

// fetchExport returns a nil body on a 304. A busy decoder ring (429) is retried
// once, after the wait it asks for, up to a few seconds.
func (c *Client) fetchExport(ctx context.Context, etag string) ([]byte, string, error) {
	client := *c.http
	client.Timeout = exportTimeout
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/export?format=xlsx&framework="+framework[c.catalog], nil)
		if err != nil {
			return nil, "", err
		}
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		if res.StatusCode == http.StatusTooManyRequests {
			res.Body.Close()
			if attempt > 0 {
				return nil, "", ErrRateLimited
			}
			if err := sleep(ctx, retryAfter(res.Header.Get("Retry-After"))); err != nil {
				return nil, "", err
			}
			continue
		}
		defer res.Body.Close()
		switch res.StatusCode {
		case http.StatusNotModified:
			if etag == "" {
				return nil, "", fmt.Errorf("decoder ring answered 304 to an unconditional export")
			}
			return nil, etag, nil
		case http.StatusOK:
		default:
			return nil, "", fmt.Errorf("decoder ring export answered %s", res.Status)
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, maxExportBytes+1))
		if err != nil {
			return nil, "", fmt.Errorf("reading decoder ring export: %w", err)
		}
		if len(body) > maxExportBytes {
			return nil, "", fmt.Errorf("decoder ring export exceeds %d bytes", maxExportBytes)
		}
		return body, res.Header.Get("ETag"), nil
	}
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
