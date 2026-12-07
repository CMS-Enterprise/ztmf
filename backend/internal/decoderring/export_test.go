package decoderring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/time/rate"
)

func TestExportAsksForExactlyThePicks(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path + "?" + r.URL.RawQuery
		w.Write([]byte("xlsx"))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, true)

	body, err := c.Export(context.Background(), []string{"AC-02", "AC-02(01)"})
	if err != nil || string(body) != "xlsx" {
		t.Fatalf("body=%q err=%v", body, err)
	}
	if got != "/api/export?enhancements=without&format=xlsx&pick=AC-02%2CAC-02%2801%29" {
		t.Errorf("request = %s", got)
	}
}

func TestExportRetriesABusyDecoderRingOnce(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, true)

	_, err := c.Export(context.Background(), []string{"AC-02"})
	if !errors.Is(err, ErrRateLimited) || calls != 2 {
		t.Errorf("err=%v calls=%d, want ErrRateLimited after one retry", err, calls)
	}
}

func TestExportFailsOnOtherStatuses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad pick", http.StatusBadRequest)
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, true)

	if _, err := c.Export(context.Background(), []string{"XX-99"}); err == nil {
		t.Error("want an error for a 400")
	}
}

func TestExportReusesAFileUntilTheMappingsChange(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte("xlsx"))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, true)
	export := func() {
		t.Helper()
		if _, err := c.Export(context.Background(), []string{"AC-02"}); err != nil {
			t.Fatal(err)
		}
	}

	// No mappings read yet: nothing to key a file on, so nothing is kept.
	export()
	export()
	c.etag = `"v1"`
	export()
	export()
	c.etag = `"v2"` // a reseed
	export()
	if calls != 4 {
		t.Errorf("decoder ring exports = %d, want 4: two unkeyed, one per mappings version", calls)
	}
}

func TestExportKeepsUnderTheSharedLimit(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte("xlsx"))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, true)
	c.exportLimit = rate.NewLimiter(0, 1)

	if _, err := c.Export(context.Background(), []string{"AC-02"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Export(context.Background(), []string{"AC-03"}); !errors.Is(err, ErrRateLimited) || calls != 1 {
		t.Errorf("err=%v calls=%d, want ErrRateLimited without calling decoder ring", err, calls)
	}
}

func TestAPIKeyGoesOnMappingsOnly(t *testing.T) {
	keys := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys[r.URL.Path] = r.Header.Get(APIKeyHeader)
		if r.URL.Path == "/api/v1/ztmm-mappings" {
			w.Write([]byte(body))
			return
		}
		w.Write([]byte("xlsx"))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, true)
	c.SetAPIKey("s3cret")

	if _, _, err := c.Mappings(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Export(context.Background(), []string{"AC-02"}); err != nil {
		t.Fatal(err)
	}
	if keys["/api/v1/ztmm-mappings"] != "s3cret" || keys["/api/export"] != "" {
		t.Errorf("keys sent = %v, want the key on mappings only", keys)
	}
}
