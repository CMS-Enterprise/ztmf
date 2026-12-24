package controller

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gorilla/mux"

	"github.com/CMS-Enterprise/ztmf/backend/cmd/api/internal/spreadsheet"
	"github.com/CMS-Enterprise/ztmf/backend/internal/decoderring"
	"github.com/CMS-Enterprise/ztmf/backend/internal/model"
)

// Errors are JSON and the 200 is xlsx: swag types each response by the @Produce above it.
// @Summary		Export a system's controls for its questions, from decoder ring
// @Description	Decoder ring's xlsx export of every control mapped to the system's questions, with a ZTMF questions sheet listing each question's controls and the next-level ones filled.
// @Tags			fismasystems
// @Security		bearerAuth
// @Param			fismasystemid	path	int	true	"System; its OpDiv picks the catalog"
// @Param			datacallid		query	int	true	"Data call whose answers set the next level"
// @Param			functionid		query	int	false	"Only this question's function"
// @Param			needed			query	bool	false	"Only the controls the system needs, as the questionnaire lists them"
// @Produce		json
// @Failure		400	{object}	apiResponse[any]
// @Failure		403	{object}	apiResponse[any]
// @Failure		404	{object}	apiResponse[any]
// @Failure		429	{object}	apiResponse[any]	"Too many exports; try again shortly"
// @Failure		503	{object}	apiResponse[any]
// @Produce		application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Success		200
// @Router			/fismasystems/{fismasystemid}/controls/export [get]
func ExportSystemControls(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	systemID, valid := pathInt32(mux.Vars(r)["fismasystemid"])
	if !valid {
		respond(w, r, nil, ErrNotFound)
		return
	}
	dataCallID, valid := pathInt32(r.URL.Query().Get("datacallid"))
	if !valid {
		respond(w, r, nil, ErrInvalidQueryParam)
		return
	}
	neededOnly := r.URL.Query().Get("needed") == "true"
	var functionID int32
	if raw := r.URL.Query().Get("functionid"); raw != "" {
		if functionID, valid = pathInt32(raw); !valid {
			respond(w, r, nil, ErrInvalidQueryParam)
			return
		}
	}
	cat, err := catalogForSystem(ctx, systemID)
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	if cat.source == nil || cat.exporter == nil {
		respond(w, r, nil, ErrNotFound)
		return
	}
	sys, err := model.FindFismaSystem(ctx, model.FindFismaSystemsInput{FismaSystemID: &systemID})
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	dataCall, err := model.FindDataCallByID(ctx, dataCallID)
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	input := model.FindAnswersInput{FismaSystemIDs: []*int32{&systemID}, DataCallID: dataCallID}
	scopeFindAnswersInput(model.UserFromContext(ctx), &input)
	answers, err := model.FindAnswers(ctx, input)
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	question, function := "", ""
	if functionID != 0 {
		if answers = onlyFunction(answers, functionID); len(answers) == 0 {
			respond(w, r, nil, ErrNotFound)
			return
		}
		question, function = answers[0].Question, answers[0].Function
	}
	functionIDs := make([]int32, 0, len(answers))
	for _, a := range answers {
		functionIDs = append(functionIDs, a.FunctionID)
	}
	links, err := model.FindZtmmFunctionIDsByFunctions(ctx, functionIDs)
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	_, m := readMappings(ctx, cat.source, cat.publicURL)
	if m == nil {
		respond(w, r, nil, ErrServiceUnavailable)
		return
	}
	profile, source := systemProfile(ctx, sys)
	rows, picks := controlRows(answers, links, m, cat.publicURL, profile, neededOnly)
	if len(picks) == 0 {
		respond(w, r, nil, ErrNotFound)
		return
	}
	body, err := cat.exporter.Export(ctx)
	if errors.Is(err, decoderring.ErrRateLimited) {
		respond(w, r, nil, ErrTooManyRequests)
		return
	}
	if err != nil {
		log.Printf("ExportSystemControls: decoder ring export (fismasystemid=%d): %v", systemID, err)
		respond(w, r, nil, ErrServiceUnavailable)
		return
	}
	file, err := spreadsheet.OpenTrimmed(body, picks)
	if err != nil {
		log.Printf("ExportSystemControls: reading decoder ring's export: %v", err)
		respond(w, r, nil, ErrServiceUnavailable)
		return
	}
	defer file.Close()
	// Never send a file from another catalog than the mappings checked: ARS must not reach a NIST system.
	if name, err := spreadsheet.CatalogOf(file); err != nil || name != m.CatalogLabel {
		log.Printf("ExportSystemControls: decoder ring's export is %q (err %v), want %q", name, err, m.CatalogLabel)
		respond(w, r, nil, ErrServiceUnavailable)
		return
	}
	fips := "Unknown"
	if profile != nil {
		fips = profile.level
		if profile.hva != nil && *profile.hva {
			fips += ", HVA"
		}
		if source == "insights" {
			fips += " (from Insights)"
		}
	}
	summary := spreadsheet.ControlsContext{
		System:   fmt.Sprintf("%s (%s)", sys.FismaAcronym, sys.FismaName),
		DataCall: dataCall.DataCall,
		Question: question,
		Fips:     fips,
		Exported: time.Now(),
	}
	if err := spreadsheet.AddSystemControls(file, summary, rows); err != nil {
		respond(w, r, nil, err)
		return
	}
	// The page shows decoder ring's links only to users who can reach it; so does the file.
	withLinks := cat.publicURL != ""
	if !withLinks {
		if err := spreadsheet.RemoveDecoderRingLinks(file); err != nil {
			respond(w, r, nil, err)
			return
		}
	}
	out, err := spreadsheet.Write(file, withLinks)
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	// Unquoted, as the datacall export's: the UI splits the header on filename=.
	w.Header().Set("Content-Disposition", "attachment; filename="+exportFileName(sys.FismaAcronym, function, dataCall.DataCall))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	if _, err := w.Write(out); err != nil {
		log.Printf("ExportSystemControls: writing xlsx (fismasystemid=%d): %v", systemID, err)
	}
}

var fileUnsafe = regexp.MustCompile(`[^A-Za-z0-9._]+`)

// exportFileName is e.g. DS2-controls-FY2026-Data-Call.xlsx, or for one
// function DS2-AccessManagement-controls-FY2026-Data-Call.xlsx.
func exportFileName(acronym, function, dataCall string) string {
	name := acronym + "-controls-" + dataCall
	if function != "" {
		name = acronym + "-" + function + "-controls-" + dataCall
	}
	return strings.Trim(fileUnsafe.ReplaceAllString(name, "-"), "-.") + ".xlsx"
}

// onlyFunction keeps one function's answers: none when the system does not
// answer it in this data call.
func onlyFunction(answers []*model.Answer, functionID int32) []*model.Answer {
	var out []*model.Answer
	for _, a := range answers {
		if a.FunctionID == functionID {
			out = append(out, a)
		}
	}
	return out
}

// controlRows lists each answered or applicable function's controls, in the
// questionnaire's order, and the controls to keep from decoder ring's export.
// With neededOnly, a control the system's FIPS level doesn't need is left out.
func controlRows(answers []*model.Answer, links map[int32][]string, m *decoderring.Mappings, publicURL string, p *controlProfile, neededOnly bool) ([]spreadsheet.ControlRow, []string) {
	var rows []spreadsheet.ControlRow
	var picks []string
	seen := map[int32]bool{}
	for _, a := range answers {
		// A duplicated answer repeats its function; list it once.
		if seen[a.FunctionID] {
			continue
		}
		seen[a.FunctionID] = true
		answer, answerMaturity := "Not answered", ""
		if a.Score != nil {
			answer = fmt.Sprintf("%d", *a.Score)
			if a.OptionName != nil && *a.OptionName != "" {
				answer = *a.OptionName
			}
			answerMaturity = maturityName(*a.Score)
		}
		for _, c := range functionControls(m, publicURL, links[a.FunctionID]).Controls {
			if neededOnly && p != nil && requirementFor(c.Baselines, *p) == "not-required" {
				continue
			}
			row := spreadsheet.ControlRow{
				Pillar:         a.Pillar,
				Question:       a.Question,
				Function:       a.Function,
				Answer:         answer,
				AnswerMaturity: answerMaturity,
				Control:        c.ControlNumber,
				Title:          c.Title,
				Maturities:     titleCaseAll(c.Maturities),
				Required:       "Unknown (no FIPS level)",
				CISA:           cisaLabel(c.Control),
				Href:           c.Href,
			}
			if p != nil {
				row.Target = maturityName(targetFor(*p))
				row.Required = map[string]string{"required": "Yes", "not-required": "No", "unknown": "Depends (HVA or PII)"}[requirementFor(c.Baselines, *p)]
				row.NextLevel = a.Score != nil && isNextLevel(c.Control, *p, *a.Score)
			}
			rows = append(rows, row)
			if !slices.Contains(picks, c.ControlNumber) {
				picks = append(picks, c.ControlNumber)
			}
		}
	}
	return rows, picks
}

// controlProfile is what decides which controls a system needs, as the UI's
// SystemControlProfile: its FIPS level, and its HVA flag, nil when not recorded.
type controlProfile struct {
	level string
	hva   *bool
}

// profileFor is nil when the system has no FIPS level on file.
func profileFor(fips *string, hva *bool) *controlProfile {
	if fips == nil || !slices.Contains([]string{"Low", "Moderate", "High"}, *fips) {
		return nil
	}
	return &controlProfile{level: *fips, hva: hva}
}

// requirementFor mirrors the UI's (fipsBaseline.ts): the level's controls, plus
// the HVA ones for an HVA. Whether it hinges on an unrecorded HVA flag or on PII
// (NIST's Privacy baseline), it is unknown, never not required.
func requirementFor(baselines []string, p controlProfile) string {
	if slices.Contains(baselines, p.level) || (p.hva != nil && *p.hva && slices.Contains(baselines, "HVA")) {
		return "required"
	}
	if (p.hva == nil && slices.Contains(baselines, "HVA")) || slices.Contains(baselines, "Privacy") {
		return "unknown"
	}
	return "not-required"
}

// maturityTargets is the maturity each FIPS level expects, as maturityTargetFor in the UI.
var maturityTargets = map[string]int{"Low": 2, "Moderate": 3, "High": 4}

// targetFor is the system's target maturity: Optimal for an HVA, whatever its level.
func targetFor(p controlProfile) int {
	if p.hva != nil && *p.hva {
		return 4
	}
	return maturityTargets[p.level]
}

var maturityScores = map[string]int{"TRADITIONAL": 1, "INITIAL": 2, "ADVANCED": 3, "OPTIMAL": 4}

// maturityName is a 1-4 score's maturity, e.g. 3 is Advanced.
func maturityName(score int) string {
	names := []string{"Traditional", "Initial", "Advanced", "Optimal"}
	if score < 1 || score > len(names) {
		return ""
	}
	return names[score-1]
}

// isNextLevel mirrors the UI's nextLevelControls: a control the system surely
// needs, tagged above the answer and up to its FIPS level's target.
func isNextLevel(c decoderring.Control, p controlProfile, score int) bool {
	if requirementFor(c.Baselines, p) != "required" {
		return false
	}
	target := targetFor(p)
	return slices.ContainsFunc(c.Maturities, func(m string) bool {
		s := maturityScores[m]
		return s > score && s <= target
	})
}

func titleCaseAll(values []string) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = titleCase(v)
	}
	return strings.Join(out, ", ")
}

func titleCase(v string) string {
	if v == "" {
		return v
	}
	return v[:1] + strings.ToLower(v[1:])
}

func cisaLabel(c decoderring.Control) string {
	if c.Designation == nil {
		return ""
	}
	label := titleCase(*c.Designation)
	if c.IfApplicable {
		label += ", if applicable"
	}
	return label
}
