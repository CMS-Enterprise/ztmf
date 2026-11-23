package model

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// SystemOpDiv is what picks a system's Decoder Ring catalog: its OpDiv, for the
// access check, and that OpDiv's code. Both are nil for a system with no OpDiv.
type SystemOpDiv struct {
	FismaSystemID int32   `db:"fismasystemid"`
	OpDivID       *int32  `db:"opdiv_id"`
	Code          *string `db:"code"`
}

// FindSystemOpDiv reads a system's OpDiv and its code in one query. An unknown
// system is ErrNoData.
func FindSystemOpDiv(ctx context.Context, fismaSystemID int32) (*SystemOpDiv, error) {
	sqlb := stmntBuilder.
		Select("s.fismasystemid", "s.opdiv_id", "o.code").
		From("fismasystems s").
		LeftJoin("opdivs o ON o.opdiv_id = s.opdiv_id").
		Where("s.fismasystemid=?", fismaSystemID)

	return queryRow(ctx, sqlb, pgx.RowToStructByName[SystemOpDiv])
}

// FindZtmmFunctionIDsByFunctions returns the ZTMM function ids (ztmf-misc#446)
// linked to several functions in one query, through each one's lineage so a
// link holds in every questionnaire version. Each known, visible function maps
// to its ids (an empty list when it has none); unknown or hidden ones are left out.
func FindZtmmFunctionIDsByFunctions(ctx context.Context, functionIDs []int32) (map[int32][]string, error) {
	type row struct {
		FunctionID int32   `db:"functionid"`
		ZtmmID     *string `db:"ztmm_function_id"`
	}
	sqlb := stmntBuilder.
		Select("f.functionid", "l.ztmm_function_id").
		From("functions f").
		LeftJoin("function_ztmm_links l ON l.root_functionid = f.root_functionid").
		Where("f.functionid = ANY(?)", functionIDs).
		OrderBy("f.functionid", "l.ztmm_function_id")
	sqlb = hideDrafts(ctx, sqlb, "f.versionid")

	rows, err := query(ctx, sqlb, pgx.RowToStructByName[row])
	if err != nil {
		return nil, err
	}
	out := map[int32][]string{}
	for _, r := range rows {
		ids := out[r.FunctionID]
		if ids == nil {
			ids = []string{}
		}
		if r.ZtmmID != nil {
			ids = append(ids, *r.ZtmmID)
		}
		out[r.FunctionID] = ids
	}
	return out, nil
}
