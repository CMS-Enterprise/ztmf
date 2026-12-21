package controller

import (
	"context"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/CMS-Enterprise/ztmf/backend/internal/config"
	"github.com/CMS-Enterprise/ztmf/backend/internal/decoderring"
	"github.com/CMS-Enterprise/ztmf/backend/internal/model"
	"github.com/gorilla/mux"
)

type FunctionControl struct {
	decoderring.Control
	// Empty when the catalog's public URL is unset.
	Href string `json:"href,omitempty"`
}

// mappingsSource is the decoder ring client, swapped in tests.
type mappingsSource interface {
	Mappings(ctx context.Context) (*decoderring.Mappings, bool, error)
}

// controlsExporter is decoder ring's export, swapped in tests.
type controlsExporter interface {
	Export(ctx context.Context) ([]byte, error)
}

// catalog is one decoder ring deployment: its client, nil when not configured,
// and the address browsers open its control pages at.
type catalog struct {
	source    mappingsSource
	exporter  controlsExporter
	publicURL string
}

var (
	decoderRingOnce sync.Once
	arsCatalog      catalog
	nistCatalog     catalog
)

func decoderRingCatalogs() (ars, nist catalog) {
	decoderRingOnce.Do(func() {
		cfg := config.GetInstance()
		var identity decoderring.Identity
		if cfg.DecoderRing.IAMAuth {
			identity = decoderring.AWSIdentity()
		}
		// Plain http only where decoder ring runs beside the API on one machine.
		arsCatalog, nistCatalog = buildCatalogs(cfg.DecoderRing, identity, cfg.IsLocalOrTest())
	})
	return arsCatalog, nistCatalog
}

// buildCatalogs reads both catalogs from the one decoder ring, each with its own cache.
func buildCatalogs(dr config.DecoderRing, identity decoderring.Identity, allowHTTP bool) (ars, nist catalog) {
	ars = newCatalog(decoderring.ARS, dr.ArsURL, dr.ArsPublicURL, dr.ArsDialAddr, identity, allowHTTP)
	if dr.NistEnabled {
		// No public URL: HHS users can't reach decoder ring, so NIST systems get no links.
		nist = newCatalog(decoderring.NIST, dr.ArsURL, "", dr.ArsDialAddr, identity, allowHTTP)
	}
	return ars, nist
}

func newCatalog(name decoderring.Catalog, url, publicURL, dialAddr string, identity decoderring.Identity, allowHTTP bool) catalog {
	if url == "" {
		return catalog{}
	}
	client, err := decoderring.NewClient(url, name, allowHTTP)
	if err != nil {
		log.Printf("decoderring: %s catalog off: %v", name, err)
		return catalog{}
	}
	client.SetIdentity(identity)
	if dialAddr != "" {
		if _, _, err := net.SplitHostPort(dialAddr); err != nil {
			log.Printf("decoderring: %s catalog off: dial address %q is not host:port", name, dialAddr)
			return catalog{}
		}
		client.SetDialAddr(dialAddr)
	}
	return catalog{source: client, exporter: client, publicURL: publicURL}
}

// usesArs reports whether a system in this OpDiv reads the CMS ARS catalog
// rather than NIST SP 800-53.
func usesArs(opdivCode string, arsOpDivs []string) bool {
	return slices.ContainsFunc(arsOpDivs, func(code string) bool {
		return strings.EqualFold(strings.TrimSpace(code), opdivCode)
	})
}

// catalogForSystem picks a system's catalog by its OpDiv, gated as reading the
// system is.
func catalogForSystem(ctx context.Context, id int32) (catalog, error) {
	ars, nist := decoderRingCatalogs()
	sys, err := model.FindSystemOpDiv(ctx, id)
	if err != nil {
		return catalog{}, err
	}
	user := model.UserFromContext(ctx)
	if !user.CanAccessFismaSystem(sys.OpDivID, sys.FismaSystemID) {
		return catalog{}, ErrForbidden
	}
	if sys.Code != nil && usesArs(*sys.Code, config.GetInstance().DecoderRing.ArsOpDivs) {
		if !canOpenArsLinks(user) {
			ars.publicURL = ""
		}
		return ars, nil
	}
	return nist, nil
}

// canOpenArsLinks: the ARS decoder ring is on the CMS network, so only CMS (Okta) users get links to it.
func canOpenArsLinks(u *model.User) bool {
	return u != nil && u.IdentityProvider == "okta"
}

// maturityRank places a value off the ladder last, as decoder ring does.
func maturityRank(m string) int {
	if i := slices.Index(maturityLadder, m); i >= 0 {
		return i
	}
	return len(maturityLadder)
}

// designations are CISA's, strongest first; none ranks last.
var designations = []string{"KEY", "SUPPORTING", "INFORMATIVE"}

func designationRank(d *string) int {
	if d == nil || !slices.Contains(designations, *d) {
		return len(designations)
	}
	return slices.Index(designations, *d)
}

// maturityLadder orders a control's maturities as the ZTMM does.
var maturityLadder = []string{"TRADITIONAL", "INITIAL", "ADVANCED", "OPTIMAL", "TBD"}

// readMappings reads the catalog once, with the status and catalog fields set;
// the mappings are nil when there is nothing to list. Decoder ring being down
// never fails the request: the questionnaire still renders.
func readMappings(ctx context.Context, src mappingsSource, publicURL string) (SystemControls, *decoderring.Mappings) {
	out := SystemControls{Status: "disabled", Functions: map[int32]FunctionControls{}}
	if src == nil {
		return out, nil
	}
	m, stale, err := src.Mappings(ctx)
	if err != nil {
		out.Status = "unavailable"
		return out, nil
	}
	out.Status, out.CatalogKey, out.CatalogLabel = "ok", m.CatalogKey, m.CatalogLabel
	out.PublicURL = strings.TrimRight(publicURL, "/")
	if stale {
		out.Status = "stale"
	}
	return out, m
}

// functionControls is one function's controls, none when there is no catalog to read.
func functionControls(m *decoderring.Mappings, publicURL string, ztmmIDs []string) FunctionControls {
	fc := FunctionControls{Controls: []FunctionControl{}}
	if m != nil {
		fc.Controls, fc.NotInCatalog = mergeControls(m, publicURL, ztmmIDs)
	}
	return fc
}

// mergeControls lists the controls of every linked ZTMM function, once each, in
// control-number order, which lists an enhancement after its base control.
// notInCatalog is set when the function is linked but the catalog maps none of
// its ZTMM functions.
func mergeControls(m *decoderring.Mappings, publicURL string, ztmmIDs []string) (controls []FunctionControl, notInCatalog bool) {
	byNumber := map[string]*FunctionControl{}
	inCatalog := false
	for _, id := range ztmmIDs {
		mapped, ok := m.Functions[id]
		inCatalog = inCatalog || ok
		for _, c := range mapped {
			if seen, ok := byNumber[c.ControlNumber]; ok {
				for _, mat := range c.Maturities {
					if !slices.Contains(seen.Maturities, mat) {
						seen.Maturities = append(seen.Maturities, mat)
					}
				}
				// If Applicable as the strongest designation says: only when every
				// linked function giving it does.
				switch rank := designationRank(c.Designation); {
				case rank < designationRank(seen.Designation):
					seen.Designation, seen.IfApplicable = c.Designation, c.IfApplicable
				case rank == designationRank(seen.Designation):
					seen.IfApplicable = seen.IfApplicable && c.IfApplicable
				}
				continue
			}
			qc := FunctionControl{Control: c}
			// Lists, never null: a decoder ring without a field must not break the card.
			qc.Maturities = append([]string{}, c.Maturities...)
			if qc.Baselines == nil {
				qc.Baselines = []string{}
			}
			if publicURL != "" {
				qc.Href = decoderring.ControlHref(publicURL, c)
			}
			byNumber[c.ControlNumber] = &qc
		}
	}
	controls = []FunctionControl{}
	for _, qc := range byNumber {
		slices.SortFunc(qc.Maturities, func(a, b string) int {
			return maturityRank(a) - maturityRank(b)
		})
		controls = append(controls, *qc)
	}
	slices.SortFunc(controls, func(a, b FunctionControl) int {
		return strings.Compare(a.ControlNumber, b.ControlNumber)
	})
	return controls, len(ztmmIDs) > 0 && !inCatalog
}

// SystemControls is what decoder ring maps to several of a system's functions,
// read from the system's catalog once.
type SystemControls struct {
	// ok, stale (decoder ring unreachable; its last good copy), unavailable
	// (unreachable and nothing cached) or disabled (the system's catalog has no URL).
	Status       string `json:"status"`
	CatalogKey   string `json:"catalogKey,omitempty"`
	CatalogLabel string `json:"catalogLabel,omitempty"`
	// The catalog's Decoder Ring as browsers reach it, for links the UI builds (its export).
	PublicURL string `json:"publicUrl,omitempty"`
	// Keyed by functionid. A function that is unknown or hidden is left out.
	Functions map[int32]FunctionControls `json:"functions"`
	// What the controls are marked against; null when the system has no FIPS level.
	Profile *SystemProfile `json:"profile"`
}

type FunctionControls struct {
	// The function is linked to ZTMM functions, but this catalog maps none of
	// them (Data Logging, in both catalogs today).
	NotInCatalog bool              `json:"notInCatalog,omitempty"`
	Controls     []FunctionControl `json:"controls"`
}

// maxFunctionsPerRequest bounds a batch; a questionnaire has about 50 functions.
const maxFunctionsPerRequest = 200

//	@Summary	List the decoder ring controls mapped to several of a system's functions
//	@Tags		fismasystems
//	@Produce	json
//	@Security	bearerAuth
//	@Param		fismasystemid	path		int		true	"System; its OpDiv picks the catalog: CMS ARS for the OpDivs configured for it, NIST SP 800-53 otherwise"
//	@Param		functionid		query		[]int	true	"Functions to list, repeated (at most 200)"
//	@Success	200				{object}	apiResponse[SystemControls]
//	@Failure	400				{object}	apiResponse[any]
//	@Failure	403				{object}	apiResponse[any]
//	@Failure	404				{object}	apiResponse[any]
//	@Router		/fismasystems/{fismasystemid}/controls [get]
func ListSystemControls(w http.ResponseWriter, r *http.Request) {
	systemID, valid := pathInt32(mux.Vars(r)["fismasystemid"])
	if !valid {
		respond(w, r, nil, ErrNotFound)
		return
	}
	raw := r.URL.Query()["functionid"]
	if len(raw) == 0 || len(raw) > maxFunctionsPerRequest {
		respond(w, r, nil, ErrInvalidQueryParam)
		return
	}
	functionIDs := make([]int32, 0, len(raw))
	for _, v := range raw {
		id, ok := pathInt32(v)
		if !ok {
			respond(w, r, nil, ErrInvalidQueryParam)
			return
		}
		functionIDs = append(functionIDs, id)
	}
	cat, err := catalogForSystem(r.Context(), systemID)
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	links, err := model.FindZtmmFunctionIDsByFunctions(r.Context(), functionIDs)
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	sys, err := model.FindFismaSystem(r.Context(), model.FindFismaSystemsInput{FismaSystemID: &systemID})
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	out, m := readMappings(r.Context(), cat.source, cat.publicURL)
	for functionID, ztmmIDs := range links {
		out.Functions[functionID] = functionControls(m, cat.publicURL, ztmmIDs)
	}
	out.Profile = systemProfileJSON(systemProfile(r.Context(), sys))
	respond(w, r, out, nil)
}
