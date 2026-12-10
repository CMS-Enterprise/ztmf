package decoderring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// exportServer serves a whole-catalog export tagged etag, answering 304 to it.
func exportServer(t *testing.T, etag *string, calls *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		if r.URL.Path+"?"+r.URL.RawQuery != "/api/export?format=xlsx" {
			t.Errorf("request = %s, want the whole catalog", r.URL)
		}
		if r.Header.Get("If-None-Match") == *etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", *etag)
		w.Write([]byte("xlsx " + *etag))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestExportRevalidatesTheCatalogOncePerWindow(t *testing.T) {
	etag, calls := `"v1"`, 0
	c, _ := NewClient(exportServer(t, &etag, &calls).URL, true)
	now := time.Now()
	c.now = func() time.Time { return now }
	export := func(want string) {
		t.Helper()
		body, err := c.Export(context.Background())
		if err != nil || string(body) != want {
			t.Fatalf("body=%q err=%v, want %q", body, err, want)
		}
	}

	export(`xlsx "v1"`)
	export(`xlsx "v1"`) // within the window: no request
	now = now.Add(exportFreshFor)
	export(`xlsx "v1"`) // revalidated: 304
	etag = `"v2"`       // a control edit or redeploy
	export(`xlsx "v1"`) // still within the new window
	now = now.Add(exportFreshFor)
	export(`xlsx "v2"`)
	if calls != 3 {
		t.Errorf("decoder ring exports = %d, want 3", calls)
	}
}

func TestExportServesTheLastGoodFileWhenDecoderRingFails(t *testing.T) {
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Write([]byte("xlsx"))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, true)
	now := time.Now()
	c.now = func() time.Time { return now }

	if _, err := c.Export(context.Background()); err != nil {
		t.Fatal(err)
	}
	fail, now = true, now.Add(exportFreshFor)
	if body, err := c.Export(context.Background()); err != nil || string(body) != "xlsx" {
		t.Errorf("body=%q err=%v, want the last good file", body, err)
	}
}

func TestExportFailsWithNoFileToServe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, true)

	if _, err := c.Export(context.Background()); err == nil {
		t.Error("want an error")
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

	_, err := c.Export(context.Background())
	if !errors.Is(err, ErrRateLimited) || calls != 2 {
		t.Errorf("err=%v calls=%d, want ErrRateLimited after one retry", err, calls)
	}
}

func TestIdentityGoesOnMappingsOnly(t *testing.T) {
	keys := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys[r.URL.Path] = r.Header.Get(IdentityHeader)
		if r.URL.Path == "/api/v1/ztmm-mappings" {
			w.Write([]byte(body))
			return
		}
		w.Write([]byte("xlsx"))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, true)
	c.SetIdentity(func(context.Context) (string, error) { return "token", nil })

	if _, _, err := c.Mappings(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Export(context.Background()); err != nil {
		t.Fatal(err)
	}
	if keys["/api/v1/ztmm-mappings"] != "token" || keys["/api/export"] != "" {
		t.Errorf("identities sent = %v, want the identity on mappings only", keys)
	}
}
