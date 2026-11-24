package decoderring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
	if err == nil || !strings.Contains(err.Error(), "429") || calls != 2 {
		t.Errorf("err=%v calls=%d, want a 429 error after one retry", err, calls)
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
