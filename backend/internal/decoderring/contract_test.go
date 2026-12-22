package decoderring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
)

// The fixtures are real /api/v1/ztmm-mappings responses from each catalog,
// refreshed with `make decoder-ring-fixtures`. Only NIST's is committed; ARS's
// stays local. Decoder Ring holds its side of this contract in its own
// consumer integration test.
var catalogFixtures = map[string]string{
	"cms-ars-5.2":    "testdata/ztmm-mappings-ars.json",
	"nist-800-53-r5": "testdata/ztmm-mappings-nist.json",
}

func TestClientReadsEachCatalogsResponse(t *testing.T) {
	maturities := []string{"TRADITIONAL", "INITIAL", "ADVANCED", "OPTIMAL", "TBD"}
	designations := []string{"KEY", "SUPPORTING", "INFORMATIVE"}
	for catalogKey, path := range catalogFixtures {
		t.Run(catalogKey, func(t *testing.T) {
			body, err := os.ReadFile(path)
			if os.IsNotExist(err) {
				t.Skipf("%s: run make decoder-ring-fixtures", path)
			}
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"fixture"`)
				w.Write(body)
			}))
			defer srv.Close()

			m, _, err := testClient(t, srv.URL).Mappings(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if m.CatalogKey != catalogKey || m.CatalogLabel == "" || len(m.Functions) == 0 {
				t.Fatalf("catalog = %q %q with %d functions", m.CatalogKey, m.CatalogLabel, len(m.Functions))
			}
			for id, controls := range m.Functions {
				for _, c := range controls {
					if c.ControlNumber == "" || c.Title == "" || len(c.Maturities) == 0 {
						t.Errorf("%s: control %+v is missing a number, title or maturity", id, c)
					}
					for _, mat := range c.Maturities {
						if !slices.Contains(maturities, mat) {
							t.Errorf("%s %s: unknown maturity %q", id, c.ControlNumber, mat)
						}
					}
					if c.Designation != nil && !slices.Contains(designations, *c.Designation) {
						t.Errorf("%s %s: unknown designation %q", id, c.ControlNumber, *c.Designation)
					}
				}
			}
		})
	}
}
