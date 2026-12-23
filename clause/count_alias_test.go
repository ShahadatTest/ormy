package clause_test

import (
	"strings"
	"testing"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/utils/tests"
)

func TestCountAliasedColumn(t *testing.T) {
	for _, tc := range []struct {
		selection string
		column    string
		distinct  bool
	}{
		{"name as n", "`name`", false},
		{"CompanyID AS company", "`company_id`", true},
		{"users.name As n", "`users`.`name`", false},
	} {
		t.Run(tc.selection, func(t *testing.T) {
			query := db.Session(&ormy.Session{DryRun: true}).Model(&tests.User{}).Select(tc.selection)
			if tc.distinct {
				query = query.Distinct()
			}
			var count int64
			sql := query.Count(&count).Statement.SQL.String()
			want := "COUNT(" + tc.column + ")"
			if tc.distinct {
				want = "COUNT(DISTINCT(" + tc.column + "))"
			}
			if !strings.Contains(sql, want) {
				t.Errorf("generated SQL = %q, want %s", sql, want)
			}
		})
	}
}
