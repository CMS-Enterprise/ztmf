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
// contract test reads): every one must exist in ARS, and NIST may lack only the
// functions CISA's mapping does not cover. A renamed id would otherwise empty
// its questions with no error anywhere.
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

	// ARS's fixture stays local (make decoder-ring-fixtures), so this half runs only where it is.
	if ars := "../../../../internal/decoderring/testdata/ztmm-mappings-ars.json"; fileExists(ars) {
		assert.Empty(t, missingFrom(ars), "ARS must have every linked function")
	}
	assert.Equal(t, []string{
		"applications.governance-and-enforcement-capability",
		"cross-cutting.automation-and-orchestration",
		"cross-cutting.governance-and-enforcement",
		"cross-cutting.visibility-and-analytics",
		"data.governance-and-enforcement-capability",
		"data.logging",
		"devices.governance-and-enforcement-capability",
		"identity.governance-and-enforcement-capability",
		"networks.governance-and-enforcement-capability",
	}, missingFrom("../../../../internal/decoderring/testdata/ztmm-mappings-nist.json"), "NIST may lack only what CISA's mapping does not cover")
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
