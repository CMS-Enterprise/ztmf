package decoderring

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// maxExportBytes caps an export; every mapped ARS control is about 230 KB.
const maxExportBytes = 16 << 20

// exportTimeout allows for decoder ring building the file, which its own route
// bounds well under this.
const exportTimeout = 30 * time.Second

// Export returns decoder ring's xlsx export of exactly these controls, each
// without its enhancements unless picked. A busy decoder ring (429) is retried
// once, after the wait it asks for, up to a few seconds.
func (c *Client) Export(ctx context.Context, picks []string) ([]byte, error) {
	q := url.Values{
		"pick":         {strings.Join(picks, ",")},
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
		if res.StatusCode == http.StatusTooManyRequests && attempt == 0 {
			res.Body.Close()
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
