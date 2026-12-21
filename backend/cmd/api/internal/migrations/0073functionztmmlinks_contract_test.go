package migrations

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFunctionZtmmLinksMatchDecoderRing checks the ZTMM ids 0073 links to
// against each Decoder Ring catalog's real response (the fixtures the client's
// contract test reads): every one must exist in both. A renamed id would
// otherwise empty its questions with no error anywhere. The fixtures stay local
// (make decoder-ring-fixtures), so this runs only where they are; Decoder Ring's
// consumer integration test holds the same list in CI.
func TestFunctionZtmmLinksMatchDecoderRing(t *testing.T) {
	up, _ := migrationSQL(t, "link function lineages to the ZTMM functions decoder ring maps controls to")
	var linked []string
	for _, m := range regexp.MustCompile(`\('[^']+',\s+'([a-z-]+\.[A-Za-z0-9-]+)'\)`).FindAllStringSubmatch(up, -1) {
		if !slices.Contains(linked, m[1]) {
			linked = append(linked, m[1])
		}
	}
	require.NotEmpty(t, linked)

	missingFrom := func(path string) []string {
		body, err := os.ReadFile(path)
		require.NoError(t, err)
		var catalog struct {
			Functions map[string]json.RawMessage `json:"functions"`
		}
		require.NoError(t, json.Unmarshal(body, &catalog))
		var missing []string
		for _, id := range linked {
			if _, ok := catalog.Functions[id]; !ok {
				missing = append(missing, id)
			}
		}
		slices.Sort(missing)
		return missing
	}

	for _, catalog := range []string{"ars", "nist"} {
		if path := "../../../../internal/decoderring/testdata/ztmm-mappings-" + catalog + ".json"; fileExists(path) {
			assert.Empty(t, missingFrom(path), "%s must have every linked function", catalog)
		}
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
