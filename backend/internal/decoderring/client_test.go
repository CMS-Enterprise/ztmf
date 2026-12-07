package decoderring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testClient reads from an httptest server, which serves plain http, and
// revalidates on every read unless a test sets freshFor.
func testClient(t *testing.T, url string) *Client {
	t.Helper()
	c, err := NewClient(url, true)
	if err != nil {
		t.Fatal(err)
	}
	c.freshFor = 0
	return c
}

const body = `{"catalogKey":"cms-ars-5.2","catalogLabel":"CMS ARS 5.2","functions":{"data.logging":[{"controlNumber":"AU-02","oscalId":"au-2","title":"Event Logging","parentControlNumber":null,"maturities":["INITIAL"]}]}}`

func TestMappingsRevalidatesWithETag(t *testing.T) {
	var conditional atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			conditional.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Write([]byte(body))
	}))
	defer srv.Close()

	c := testClient(t, srv.URL+"/")
	for range 2 {
		m, stale, err := c.Mappings(context.Background())
		if err != nil || stale {
			t.Fatalf("Mappings() stale=%v err=%v", stale, err)
		}
		if got := m.Functions["data.logging"][0].Title; got != "Event Logging" {
			t.Fatalf("title = %q", got)
		}
	}
	if conditional.Load() != 1 {
		t.Fatalf("conditional requests = %d, want 1", conditional.Load())
	}
}

func TestMappingsServesLastGoodCopyWhenUnreachable(t *testing.T) {
	up := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Write([]byte(body))
	}))
	defer srv.Close()

	c := testClient(t, srv.URL)
	if _, _, err := c.Mappings(context.Background()); err != nil {
		t.Fatal(err)
	}
	up = false
	m, stale, err := c.Mappings(context.Background())
	if err != nil || !stale || m == nil {
		t.Fatalf("Mappings() m=%v stale=%v err=%v, want the cached copy marked stale", m, stale, err)
	}
}

func TestMappingsErrorsWithNothingCached(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()

	if _, _, err := testClient(t, srv.URL).Mappings(context.Background()); err == nil {
		t.Fatal("want an error")
	}
}

func TestControlHref(t *testing.T) {
	parent := "AC-02"
	tests := []struct {
		name string
		c    Control
		want string
	}{
		{"base control", Control{ControlNumber: "AC-02"}, "http://dr.test/control/AC-02"},
		{"enhancement", Control{ControlNumber: "AC-02(01)", ParentControlNumber: &parent}, "http://dr.test/control/AC-02?enh=01"},
		{"enhancement without its base", Control{ControlNumber: "AU-13(03)"}, "http://dr.test/control/AU-13%2803%29"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ControlHref("http://dr.test/", tt.c); got != tt.want {
				t.Errorf("ControlHref() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMappingsCoolsDownAfterAFailure(t *testing.T) {
	var hits atomic.Int32
	up := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !up {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Write([]byte(body))
	}))
	defer srv.Close()

	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	c := testClient(t, srv.URL)
	c.now = func() time.Time { return now }
	read := func() bool {
		t.Helper()
		_, stale, err := c.Mappings(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return stale
	}

	read()
	up = false
	first, second := read(), read()
	if !first || !second {
		t.Fatal("want the cached copy, marked stale, while decoder ring is down")
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2: the read inside the cooldown must not call decoder ring", hits.Load())
	}

	up = true
	now = now.Add(failureCooldown)
	if read() {
		t.Fatal("want a fresh read once the cooldown has passed")
	}
	if hits.Load() != 3 {
		t.Fatalf("hits = %d, want 3", hits.Load())
	}
}

func TestMappingsIgnoresACallerThatGaveUp(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("ETag", `"v1"`)
		w.Write([]byte(body))
	}))
	defer srv.Close()

	c := testClient(t, srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, stale, err := c.Mappings(ctx); err != nil || stale {
		t.Fatalf("Mappings(cancelled) stale=%v err=%v, want a normal read", stale, err)
	}
	if _, stale, err := c.Mappings(context.Background()); err != nil || stale {
		t.Fatalf("next read stale=%v err=%v, want no cooldown", stale, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2", hits.Load())
	}
}

func TestNewClientRefusesPlainHTTPUnlessAllowed(t *testing.T) {
	if _, err := NewClient("http://dr.test", false); err == nil {
		t.Error("want plain http refused")
	}
	if _, err := NewClient("https://dr.test", false); err != nil {
		t.Errorf("https refused: %v", err)
	}
	if _, err := NewClient("dr.test", true); err == nil {
		t.Error("want a URL with no scheme or host refused")
	}
}

func TestMappingsDoesNotFollowRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		w.Write([]byte(body))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer srv.Close()

	if _, _, err := testClient(t, srv.URL).Mappings(context.Background()); err == nil {
		t.Fatal("want a redirect treated as a failure")
	}
	if elsewhere.Load() != 0 {
		t.Fatal("the redirect was followed")
	}
}

func TestMappingsRefusesAnOversizedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"catalogLabel":"`))
		w.Write([]byte(strings.Repeat("x", maxBodyBytes)))
		w.Write([]byte(`"}`))
	}))
	defer srv.Close()

	_, _, err := testClient(t, srv.URL).Mappings(context.Background())
	if err == nil || !strings.Contains(err.Error(), "exceed") {
		t.Fatalf("err = %v, want the size cap", err)
	}
}

func TestMappingsSharesOneFetchAcrossConcurrentReads(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-release
		w.Header().Set("ETag", `"v1"`)
		w.Write([]byte(body))
	}))
	defer srv.Close()

	c := testClient(t, srv.URL)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Mappings(context.Background())
		}()
	}
	for hits.Load() < 1 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want the reads to share one fetch", hits.Load())
	}
}

func TestMappingsAsksDecoderRingAtMostOncePerWindow(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Write([]byte(body))
	}))
	defer srv.Close()

	c := testClient(t, srv.URL)
	c.freshFor = 15 * time.Second
	clock := time.Now()
	c.now = func() time.Time { return clock }
	read := func() {
		t.Helper()
		if m, stale, err := c.Mappings(context.Background()); m == nil || stale || err != nil {
			t.Fatalf("m=%v stale=%v err=%v", m, stale, err)
		}
	}

	read()
	read()
	clock = clock.Add(14 * time.Second)
	read()
	if hits.Load() != 1 {
		t.Fatalf("hits within the window = %d, want 1", hits.Load())
	}
	clock = clock.Add(2 * time.Second) // past the window: revalidate, a 304
	read()
	read()
	if hits.Load() != 2 {
		t.Errorf("hits = %d, want 2: one revalidation per window", hits.Load())
	}
}

func TestMappingsRereadsARefusedKeyOnce(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get(APIKeyHeader))
		if r.Header.Get(APIKeyHeader) != "new" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()
	c := testClient(t, srv.URL)
	key := "old"
	c.SetAPIKeySource(func(_ context.Context, reread bool) (string, error) {
		if reread {
			key = "new" // rotated since the last read
		}
		return key, nil
	})

	if _, _, err := c.Mappings(context.Background()); err != nil {
		t.Fatalf("want the rotated key read and the request retried: %v", err)
	}
	if !slices.Equal(sent, []string{"old", "new"}) {
		t.Errorf("keys sent = %v, want old then new", sent)
	}
}

func TestMappingsWithAKeyStillRefusedIsUnavailable(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	c := testClient(t, srv.URL)
	c.SetAPIKey("wrong")

	if _, _, err := c.Mappings(context.Background()); err == nil {
		t.Fatal("want an error while decoder ring refuses the key")
	}
	if hits.Load() != 2 {
		t.Errorf("hits = %d, want 2: one retry with the key read again, no more", hits.Load())
	}
}

func TestMappingsWithAFailingKeySourceIsUnavailable(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(body))
	}))
	defer srv.Close()
	c := testClient(t, srv.URL)
	c.SetAPIKeySource(func(context.Context, bool) (string, error) {
		return "", errors.New("AccessDeniedException")
	})

	if _, _, err := c.Mappings(context.Background()); err == nil {
		t.Fatal("want an error when the key cannot be read")
	}
	if hits.Load() != 0 {
		t.Errorf("hits = %d, want 0: nothing is sent to decoder ring without its key", hits.Load())
	}
}
