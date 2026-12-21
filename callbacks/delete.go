package callbacks

import (
	"database/sql"
	"reflect"
	"strings"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/clause"
	"github.com/ormy-go/ormy/schema"
	"github.com/ormy-go/ormy/utils"
)

func BeforeDelete(db *ormy.DB) {
	if db.Error == nil && db.Statement.Schema != nil && !db.Statement.SkipHooks && db.Statement.Schema.BeforeDelete {
		callMethod(db, func(value interface{}, tx *ormy.DB) bool {
			if i, ok := value.(BeforeDeleteInterface); ok {
				db.AddError(i.BeforeDelete(tx))
				return true
			}

			return false
		})
	}
}

func DeleteBeforeAssociations(db *ormy.DB) {
	if db.Error != nil || db.Statement.Schema == nil {
		return
	}

	selectColumns, restricted := db.Statement.SelectAndOmitColumns(true, false)
	if !restricted {
		return
	}

	for column, v := range selectColumns {
		rel, ok := db.Statement.Schema.Relationships.Relations[column]
		if !v || !ok {
			continue
		}

		var err error
		switch rel.Type {
		case schema.HasOne, schema.HasMany:
			err = deleteRelated(db, rel, column)
		case schema.Many2Many:
			err = deleteJoinRecords(db, rel)
		}
		if err != nil {
			return
		}
	}
}

// deleteRelated deletes the related records of a has one or has many relation, selected as column.
func deleteRelated(db *ormy.DB, rel *schema.Relationship, column string) error {
	queryConds := rel.ToQueryConditions(db.Statement.Context, db.Statement.ReflectValue)
	for _, cond := range queryConds {
		if c, ok := cond.(clause.IN); ok && len(c.Values) == 0 {
			return nil
		}
	}

	modelValue := reflect.New(rel.FieldSchema.ModelType).Interface()
	tx := db.Session(&ormy.Session{NewDB: true}).Model(modelValue)
	if db.Statement.Unscoped {
		tx = tx.Unscoped()
	}
	if selects := nestedSelects(db.Statement.Selects, column+"."); len(selects) > 0 {
		tx = tx.Select(selects)
	}

	return db.AddError(tx.Clauses(clause.Where{Exprs: queryConds}).Delete(modelValue).Error)
}

// nestedSelects returns the selects that apply to one relation, given its "Name." prefix.
func nestedSelects(selects []string, prefix string) []string {
	nested := make([]string, 0, len(selects))
	for _, s := range selects {
		if s == clause.Associations {
			nested = append(nested, s)
		} else if name, ok := strings.CutPrefix(s, prefix); ok {
			nested = append(nested, name)
		}
	}
	return nested
}

// deleteJoinRecords deletes the join table's records of a many to many relation, not the related records.
func deleteJoinRecords(db *ormy.DB, rel *schema.Relationship) error {
	var (
		queryConds     = make([]clause.Expression, 0, len(rel.References))
		foreignFields  = make([]*schema.Field, 0, len(rel.References))
		relForeignKeys = make([]string, 0, len(rel.References))
		modelValue     = reflect.New(rel.JoinTable.ModelType).Interface()
		table          = rel.JoinTable.Table
		tx             = db.Session(&ormy.Session{NewDB: true}).Model(modelValue).Table(table)
	)

	for _, ref := range rel.References {
		if ref.OwnPrimaryKey {
			foreignFields = append(foreignFields, ref.PrimaryKey)
			relForeignKeys = append(relForeignKeys, ref.ForeignKey.DBName)
		} else if ref.PrimaryValue != "" {
			queryConds = append(queryConds, clause.Eq{
				Column: clause.Column{Table: rel.JoinTable.Table, Name: ref.ForeignKey.DBName},
				Value:  ref.PrimaryValue,
			})
		}
	}

	_, foreignValues := schema.GetIdentityFieldValuesMap(db.Statement.Context, db.Statement.ReflectValue, foreignFields)
	column, values := schema.ToQueryValues(table, relForeignKeys, foreignValues)
	queryConds = append(queryConds, clause.IN{Column: column, Values: values})

	return db.AddError(tx.Clauses(clause.Where{Exprs: queryConds}).Delete(modelValue).Error)
}

func Delete(config *Config) func(db *ormy.DB) {
	supportReturning := utils.Contains(config.DeleteClauses, "RETURNING")

	return func(db *ormy.DB) {
		if db.Error != nil {
			return
		}

		if db.Statement.Schema != nil {
			for _, c := range db.Statement.Schema.DeleteClauses {
				db.Statement.AddClause(c)
			}
		}

		if db.Statement.SQL.Len() == 0 {
			buildDelete(db.Statement)
		}

		checkMissingWhereConditions(db)

		if db.DryRun || db.Error != nil {
			return
		}

		if ok, mode := hasReturning(db, supportReturning); ok {
			queryReturning(db, func(rows *sql.Rows) {
				ormy.Scan(rows, db, mode)
			})
			return
		}

		result, err := db.Statement.ConnPool.ExecContext(db.Statement.Context, db.Statement.SQLForExecution(), db.Statement.Vars...)
		if db.AddError(err) == nil {
			db.RowsAffected, _ = result.RowsAffected()

			if db.Statement.Result != nil {
				db.Statement.Result.Result = result
				db.Statement.Result.RowsAffected = db.RowsAffected
			}
		}
	}
}

func buildDelete(stmt *ormy.Statement) {
	stmt.SQL.Grow(100)
	stmt.AddClauseIfNotExists(clause.Delete{})

	if stmt.Schema != nil {
		addPrimaryKeyConditions(stmt, stmt.ReflectValue)
		if stmt.ReflectValue.CanAddr() && stmt.Dest != stmt.Model && stmt.Model != nil {
			addPrimaryKeyConditions(stmt, reflect.ValueOf(stmt.Model))
		}
	}

	stmt.AddClauseIfNotExists(clause.From{})

	stmt.Build(stmt.BuildClauses...)
}

// addPrimaryKeyConditions limits the statement to the records in value that have a primary key, if any does.
func addPrimaryKeyConditions(stmt *ormy.Statement, value reflect.Value) {
	_, queryValues := schema.GetIdentityFieldValuesMap(stmt.Context, value, stmt.Schema.PrimaryFields)
	column, values := schema.ToQueryValues(stmt.Table, stmt.Schema.PrimaryFieldDBNames, queryValues)

	if len(values) > 0 {
		stmt.AddConditions(clause.IN{Column: column, Values: values})
	}
}

func AfterDelete(db *ormy.DB) {
	if db.Error == nil && db.Statement.Schema != nil && !db.Statement.SkipHooks && db.Statement.Schema.AfterDelete {
		callMethod(db, func(value interface{}, tx *ormy.DB) bool {
			if i, ok := value.(AfterDeleteInterface); ok {
				db.AddError(i.AfterDelete(tx))
				return true
			}
			return false
		})
	}
}
