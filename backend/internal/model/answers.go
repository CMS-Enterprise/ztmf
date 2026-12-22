package model

import (
	"context"
	"fmt"

	"github.com/Masterminds/squirrel"
	"github.com/jackc/pgx/v5"
)

type Answer struct {
	DataCall              string
	FismaSystemID         int32
	FismaAcronym          string
	DataCenterEnvironment string
	Pillar                string
	Question              string
	FunctionID            int32
	Function              string
	Description           string
	// The selected option and its notes are nil for an applicable function the
	// system has not answered in this data call: FindAnswers left joins scores
	// off the questionnaire, so an unanswered function still yields a row but
	// carries no score. The export renders these as blank, which distinguishes a
	// never-answered function from one genuinely answered at score 0.
	OptionDescription     *string
	OptionName            *string
	Score                 *int
	Notes                 *string
	NotesIsAISummary      *bool `db:"notes_is_ai_summary"`
	// Per-system target maturity (#398); nil when no target has been asserted
	// (the export renders the Advanced default in that case).
	TargetMaturityTier          *string `db:"target_maturity_tier"`
	TargetMaturityJustification *string `db:"target_maturity_justification"`
}

type FindAnswersInput struct {
	FismaSystemIDs []*int32 `schema:"fsids"`
	DataCallID     int32
	// UserID is the caller's per-user scope, set from the session by the
	// controller, never from the request. schema:"-" so ?UserID= is a 400 unknown
	// key rather than a silent scope redirect (ztmf-misc#268); OpDivScope carries
	// the same guard for the OpDiv fields.
	UserID *string `schema:"-"`
	OpDivScope
}

// FindAnswers queries the DB and returns a fully comprehensive set of fields and values
// leveraging all the necessary joins that would otherwise require multiple DB calls
// if using lower-level methods such as FindFismaSystems, FindScores, FindQuestions, etc
// this is primarily meant for use in exporting to spreadsheets
func FindAnswers(ctx context.Context, input FindAnswersInput) ([]*Answer, error) {
	sqlb := stmntBuilder.Select("datacalls.datacall, fismasystems.fismasystemid, fismasystems.fismaacronym, fismasystems.datacenterenvironment, fismasystems.target_maturity_tier, fismasystems.target_maturity_justification, pillars.pillar, questions.question, functions.functionid, functions.function, functions.description, functionoptions.description AS optiondescription, functionoptions.optionname, functionoptions.score, scores.notes, scores.notes_is_ai_summary").
		From("fismasystems").
		// Applicable functions only, resolved exactly as scoring resolves them, so
		// the export cannot show an answer the dashboard does not count
		// (ztmf-misc#384). The answered branch is the fallback for a system with no
		// applicable catalog at all - a DECOMMISSIONED or unmapped environment -
		// which would otherwise export nothing instead of its recorded history.
		//
		// The version pin (ztmf-misc#395) sits inside the applicable branch and
		// its "no catalog" test, not in the top-level WHERE: the answered branch
		// self-pins through the system's own scores, and a top-level predicate
		// would delete that history.
		InnerJoin(fmt.Sprintf(`functions ON (
			(EXISTS (SELECT 1 FROM datacenterenvironments dce
			         WHERE dce.datacenterenvironment=fismasystems.datacenterenvironment
			           AND dce.scoring_key=functions.datacenterenvironment)
			 AND %s)
			OR (
			    NOT EXISTS (SELECT 1 FROM datacenterenvironments dceany
			                INNER JOIN functions applicable ON applicable.datacenterenvironment=dceany.scoring_key
			                WHERE dceany.datacenterenvironment=fismasystems.datacenterenvironment
			                  AND %s)
			    AND EXISTS (SELECT 1 FROM scores answered
			                INNER JOIN functionoptions answeredopt ON answeredopt.functionoptionid=answered.functionoptionid
			                WHERE answered.fismasystemid=fismasystems.fismasystemid
			                  AND answered.datacallid=?
			                  AND answeredopt.functionid=functions.functionid)
			)
		)`,
			questionnaireVersionSQL("functions.versionid", "?"),
			questionnaireVersionSQL("applicable.versionid", "?"),
		), input.DataCallID, input.DataCallID, input.DataCallID).
		InnerJoin("questions ON questions.questionid=functions.questionid").
		InnerJoin("pillars ON pillars.pillarid=questions.pillarid").
		InnerJoin("datacalls ON datacalls.datacallid=?", input.DataCallID).
		LeftJoin("scores ON scores.fismasystemid=fismasystems.fismasystemid AND scores.datacallid=? AND scores.functionoptionid IN (SELECT selected.functionoptionid FROM functionoptions selected WHERE selected.functionid=functions.functionid)", input.DataCallID).
		LeftJoin("functionoptions ON functionoptions.functionoptionid=scores.functionoptionid").
		Where("(fismasystems.decommissioned=FALSE OR scores.scoreid IS NOT NULL)").
		// Top-level WHERE so it covers both branches of the functions join above.
		// The scoring key needs a subquery because no dce alias is in scope here.
		Where(
			reducedPillarScopeSQL(
				"(SELECT dcescope.scoring_key FROM datacenterenvironments dcescope WHERE dcescope.datacenterenvironment=fismasystems.datacenterenvironment)",
				"pillars.pillar",
				"?",
			),
			input.DataCallID,
		).
		// functions.ordr follows questions.ordr so the export walks the catalog in
		// the same sequence as the questionnaire (FindQuestionsByFismaSystem).
		// questionid is the tiebreaker, not decoration: the ordr columns are 0 for
		// any row the backfills could not rank (the empire seed's fictional
		// function names), and rows tied on the sort key would otherwise come back
		// in heap order, which shifts whenever a row is rewritten. functionid no
		// longer breaks a tie now that both branches resolve one catalog; scoreid
		// is kept as a last resort. It used to be load-bearing for duplicate score
		// rows on one function (ztmf#491), which migration 0061 now prevents, but
		// it costs nothing and keeps the export deterministic if a duplicate ever
		// reappears.
		OrderBy("fismasystems.fismasystemid, pillars.ordr, questions.ordr, functions.ordr, questions.questionid, functions.functionid, scores.scoreid ASC")

	if input.UserID != nil {
		sqlb = sqlb.InnerJoin("users_fismasystems ON users_fismasystems.userid=? AND users_fismasystems.fismasystemid=fismasystems.fismasystemid", input.UserID)
	}

	// OpDiv scope (fail-closed): an OpDiv-restricted caller with no grants gets
	// no rows rather than every row. Shared with every other list query.
	if f := input.OpDivWhere(squirrel.Eq{"fismasystems.opdiv_id": input.OpDivIDs}); f != nil {
		sqlb = sqlb.Where(f)
	}

	if len(input.FismaSystemIDs) > 0 {
		sqlb = sqlb.Where(squirrel.Eq{"fismasystems.fismasystemid": input.FismaSystemIDs})
	}

	return query(ctx, sqlb, pgx.RowToAddrOfStructByName[Answer])

}
