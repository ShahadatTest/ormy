package clause_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/clause"
	"github.com/ormy-go/ormy/utils/tests"
)

func TestFirstKeepsOrderExpression(t *testing.T) {
	order := clause.OrderBy{Expression: clause.Expr{
		SQL: "CASE WHEN name = ? THEN 0 ELSE 1 END", Vars: []any{"b"},
	}}
	query := db.Session(&ormy.Session{DryRun: true}).Order(order).First(&tests.User{})
	const want = "SELECT * FROM `users` WHERE `users`.`deleted_at` IS NULL ORDER BY CASE WHEN name = ? THEN 0 ELSE 1 END, `users`.`id` LIMIT ?"
	if got := query.Statement.SQL.String(); got != want {
		t.Errorf("First SQL = %q, want %q", got, want)
	}
	if wantVars := []any{"b", 1}; !reflect.DeepEqual(query.Statement.Vars, wantVars) {
		t.Errorf("First vars = %v, want %v", query.Statement.Vars, wantVars)
	}
}

func TestOrderBy(t *testing.T) {
	results := []struct {
		Clauses []clause.Interface
		Result  string
		Vars    []interface{}
	}{
		{
			[]clause.Interface{clause.Select{}, clause.From{}, clause.OrderBy{
				Columns: []clause.OrderByColumn{{Column: clause.PrimaryColumn, Desc: true}},
			}},
			"SELECT * FROM `users` ORDER BY `users`.`id` DESC", nil,
		},
		{
			[]clause.Interface{
				clause.Select{}, clause.From{}, clause.OrderBy{
					Columns: []clause.OrderByColumn{{Column: clause.PrimaryColumn, Desc: true}},
				}, clause.OrderBy{
					Columns: []clause.OrderByColumn{{Column: clause.Column{Name: "name"}}},
				},
			},
			"SELECT * FROM `users` ORDER BY `users`.`id` DESC,`name`", nil,
		},
		{
			[]clause.Interface{
				clause.Select{}, clause.From{}, clause.OrderBy{
					Columns: []clause.OrderByColumn{{Column: clause.PrimaryColumn, Desc: true}},
				}, clause.OrderBy{
					Columns: []clause.OrderByColumn{{Column: clause.Column{Name: "name"}, Reorder: true}},
				},
			},
			"SELECT * FROM `users` ORDER BY `name`", nil,
		},
		{
			[]clause.Interface{
				clause.Select{}, clause.From{}, clause.OrderBy{
					Expression: clause.Expr{SQL: "FIELD(id, ?)", Vars: []interface{}{[]int{1, 2, 3}}, WithoutParentheses: true},
				},
			},
			"SELECT * FROM `users` ORDER BY FIELD(id, ?,?,?)",
			[]interface{}{1, 2, 3},
		},
	}

	for idx, result := range results {
		t.Run(fmt.Sprintf("case #%v", idx), func(t *testing.T) {
			checkBuildClauses(t, result.Clauses, result.Result, result.Vars)
		})
	}
}
