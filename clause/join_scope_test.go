package clause_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/utils/tests"
)

func TestJoinConditionsApplyScopes(t *testing.T) {
	base := db.Session(&ormy.Session{DryRun: true})
	conditions := base.Scopes(func(tx *ormy.DB) *ormy.DB {
		return tx.Scopes(func(tx *ormy.DB) *ormy.DB {
			return tx.Where(&tests.Company{Name: "example"})
		})
	})
	for _, test := range []struct {
		name string
		join func(*ormy.DB, string, ...any) *ormy.DB
	}{
		{"LEFT", (*ormy.DB).Joins},
		{"INNER", (*ormy.DB).InnerJoins},
	} {
		t.Run(test.name, func(t *testing.T) {
			query := test.join(base, "Company", conditions).Find(&[]tests.User{})
			sql := query.Statement.SQL.String()
			if !strings.Contains(sql, fmt.Sprintf("%s JOIN `companies` `Company` ON ", test.name)) ||
				!strings.Contains(strings.SplitN(sql, " WHERE ", 2)[0], "`Company`.`name` = ?") {
				t.Fatalf("expected a %s JOIN with scoped ON condition, got %s", test.name, sql)
			}
			if !reflect.DeepEqual(query.Statement.Vars, []any{"example"}) {
				t.Errorf("join variables = %v, want [example]", query.Statement.Vars)
			}
		})
	}
}

func TestJoinScopeErrorsReachTheParentQuery(t *testing.T) {
	want := errors.New("could not build join condition")
	base := db.Session(&ormy.Session{DryRun: true})
	conditions := base.Scopes(func(tx *ormy.DB) *ormy.DB {
		tx.AddError(want)
		return tx
	})
	if got := base.Joins("Company", conditions).Find(&[]tests.User{}).Error; !errors.Is(got, want) {
		t.Errorf("join returned %v, want %v", got, want)
	}
}

func TestJoinScopesApplyToSubqueries(t *testing.T) {
	base := db.Session(&ormy.Session{DryRun: true})
	subquery := base.Model(&tests.Company{}).Scopes(func(tx *ormy.DB) *ormy.DB {
		return tx.Select("id").Where("name = ?", "example")
	})
	query := base.Joins("JOIN (?) AS selected ON selected.id = users.company_id", subquery).Find(&[]tests.User{})
	if sql := query.Statement.SQL.String(); !strings.Contains(sql, "JOIN (SELECT `id` FROM `companies` WHERE name = ?)") {
		t.Fatalf("expected a scoped join subquery, got %s", sql)
	}
	if !reflect.DeepEqual(query.Statement.Vars, []any{"example"}) {
		t.Errorf("subquery variables = %v, want [example]", query.Statement.Vars)
	}
}
