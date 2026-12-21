package callbacks

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/clause"
	"github.com/ormy-go/ormy/schema"
	"github.com/ormy-go/ormy/utils"
)

func Query(db *ormy.DB) {
	if db.Error == nil {
		BuildQuerySQL(db)

		if !db.DryRun && db.Error == nil {
			rows, err := db.Statement.ConnPool.QueryContext(db.Statement.Context, db.Statement.SQLForExecution(), db.Statement.Vars...)
			if err != nil {
				db.AddError(err)
				return
			}
			defer func() {
				db.AddError(rows.Close())
			}()
			ormy.Scan(rows, db, 0)

			if db.Statement.Result != nil {
				db.Statement.Result.RowsAffected = db.RowsAffected
			}
		}
	}
}

func BuildQuerySQL(db *ormy.DB) {
	if db.Statement.Schema != nil {
		for _, c := range db.Statement.Schema.QueryClauses {
			db.Statement.AddClause(c)
		}
	}

	if db.Statement.SQL.Len() != 0 {
		return
	}

	db.Statement.SQL.Grow(100)
	addDestConditions(db.Statement)
	clauseSelect := clause.Select{Distinct: db.Statement.Distinct, Columns: queryColumns(db)}

	// inline joins
	fromClause, _ := db.Statement.Clauses["FROM"].Expression.(clause.From)
	if len(db.Statement.Joins) != 0 || len(fromClause.Joins) != 0 {
		if len(db.Statement.Selects) == 0 && len(db.Statement.Omits) == 0 && db.Statement.Schema != nil {
			clauseSelect.Columns = tableColumns(db.Statement.Table, db.Statement.Schema.DBNames)
		}

		joins := joinBuilder{
			db: db, joins: fromClause.Joins, columns: clauseSelect.Columns,
			aliases: map[string]string{clause.CurrentTable: clause.CurrentTable},
		}
		for idx := range db.Statement.Joins {
			joins.add(idx)
		}
		fromClause.Joins, clauseSelect.Columns = joins.joins, joins.columns

		db.Statement.AddClause(fromClause)
	} else {
		db.Statement.AddClauseIfNotExists(clause.From{})
	}

	db.Statement.AddClauseIfNotExists(clauseSelect)

	db.Statement.Build(db.Statement.BuildClauses...)
}

// addDestConditions limits the query to the primary key set in the struct it reads into.
func addDestConditions(stmt *ormy.Statement) {
	if stmt.ReflectValue.Kind() != reflect.Struct || stmt.ReflectValue.Type() != stmt.Schema.ModelType {
		return
	}

	var conds []clause.Expression
	for _, primaryField := range stmt.Schema.PrimaryFields {
		if v, isZero := primaryField.ValueOf(stmt.Context, stmt.ReflectValue); !isZero {
			conds = append(conds, clause.Eq{Column: clause.Column{Table: stmt.Table, Name: primaryField.DBName}, Value: v})
		}
	}

	if len(conds) > 0 {
		stmt.AddConditions(conds...)
	}
}

// queryColumns returns the columns of a query without joins, nil for all of them.
func queryColumns(db *ormy.DB) []clause.Column {
	stmt := db.Statement
	switch {
	case len(stmt.Selects) > 0:
		return selectsColumns(stmt)
	case stmt.Schema == nil:
		return nil
	case len(stmt.Omits) > 0:
		selectColumns, _ := stmt.SelectAndOmitColumns(false, false)
		columns := make([]clause.Column, 0, len(stmt.Schema.DBNames))
		for _, dbName := range stmt.Schema.DBNames {
			if isSelected(selectColumns, false, dbName) {
				columns = append(columns, clause.Column{Table: stmt.Table, Name: dbName})
			}
		}
		return columns
	case stmt.ReflectValue.IsValid():
		return destColumns(db)
	}
	return nil
}

func selectsColumns(stmt *ormy.Statement) []clause.Column {
	columns := make([]clause.Column, len(stmt.Selects))
	for idx, name := range stmt.Selects {
		columns[idx] = clause.Column{Name: name, Raw: true}
		if stmt.Schema != nil {
			if f := stmt.Schema.LookUpField(name); f != nil {
				columns[idx] = clause.Column{Name: f.DBName}
			}
		}
	}
	return columns
}

// destColumns returns the columns of the struct the query reads into, if QueryFields asks for them or the struct isn't
// the model (a smaller struct).
func destColumns(db *ormy.DB) []clause.Column {
	queryFields := db.QueryFields
	if !queryFields {
		switch db.Statement.ReflectValue.Kind() {
		case reflect.Struct:
			queryFields = db.Statement.ReflectValue.Type() != db.Statement.Schema.ModelType
		case reflect.Slice:
			queryFields = db.Statement.ReflectValue.Type().Elem() != db.Statement.Schema.ModelType
		}
	}
	if !queryFields {
		return nil
	}

	stmt := ormy.Statement{DB: db}
	if err := stmt.Parse(db.Statement.Dest); err == nil && (db.QueryFields || stmt.Schema.ModelType != db.Statement.Schema.ModelType) {
		return tableColumns(db.Statement.Table, stmt.Schema.DBNames)
	}
	return nil
}

func tableColumns(table string, dbNames []string) []clause.Column {
	columns := make([]clause.Column, len(dbNames))
	for idx, dbName := range dbNames {
		columns[idx] = clause.Column{Table: table, Name: dbName}
	}
	return columns
}

// joinBuilder collects the joins of a query and the columns they select.
type joinBuilder struct {
	db      *ormy.DB
	joins   []clause.Join
	columns []clause.Column
	aliases map[string]string // table aliases by relation path, like "Manager__Company"
}

// add adds the statement's join at index: a relation, relations nested like "Manager.Company", or raw SQL.
// It takes an index because the type of Statement.Joins has no exported name.
func (b *joinBuilder) add(index int) {
	join := b.db.Statement.Joins[index]
	relations := joinRelations(b.db.Statement.Schema, join.Name)
	if len(relations) == 0 {
		b.joins = append(b.joins, clause.Join{
			Expression: clause.NamedExpr{SQL: join.Name, Vars: join.Conds},
		})
		return
	}

	parentTableName := clause.CurrentTable
	for idx, rel := range relations {
		// joins table alias like "Manager, Company, Manager__Company"
		curAliasName := rel.Name
		if parentTableName != clause.CurrentTable {
			curAliasName = utils.NestedRelationName(parentTableName, curAliasName)
		}

		if _, ok := b.aliases[curAliasName]; !ok {
			aliasName := curAliasName
			if idx == len(relations)-1 && join.Alias != "" {
				aliasName = join.Alias
			}

			b.addRelation(index, aliasName, b.aliases[parentTableName], rel)
			b.aliases[curAliasName] = aliasName
		}

		parentTableName = curAliasName
	}
}

// joinRelations returns the relations a join goes through, none if its name is raw SQL.
func joinRelations(s *schema.Schema, name string) []*schema.Relationship {
	if s == nil {
		return nil
	}
	if relation, ok := s.Relationships.Relations[name]; ok {
		return []*schema.Relationship{relation}
	}

	// handle nested join like "Manager.Company"
	names := strings.Split(name, ".")
	relations := make([]*schema.Relationship, 0, len(names))
	currentRelations := s.Relationships.Relations
	for _, relname := range names {
		relation, ok := currentRelations[relname]
		if !ok {
			return nil // incomplete match, only treated as raw sql
		}
		relations = append(relations, relation)
		currentRelations = relation.FieldSchema.Relationships.Relations
	}
	return relations
}

// addRelation joins the table of one relation and selects its columns.
func (b *joinBuilder) addRelation(index int, tableAliasName, parentTableName string, relation *schema.Relationship) {
	join := b.db.Statement.Joins[index]
	columnStmt := ormy.Statement{
		Table: tableAliasName, DB: b.db, Schema: relation.FieldSchema,
		Selects: join.Selects, Omits: join.Omits,
	}

	selectColumns, restricted := columnStmt.SelectAndOmitColumns(false, false)
	for _, s := range relation.FieldSchema.DBNames {
		if isSelected(selectColumns, restricted, s) {
			b.columns = append(b.columns, clause.Column{
				Table: tableAliasName,
				Name:  s,
				Alias: utils.NestedRelationName(tableAliasName, s),
			})
		}
	}

	if join.Expression != nil {
		b.joins = append(b.joins, clause.Join{
			Type:       join.JoinType,
			Expression: join.Expression,
		})
		return
	}

	exprs := joinReferences(relation, tableAliasName, parentTableName)
	if on, ok := b.joinConditions(relation, tableAliasName, join.On); ok {
		exprs = append(exprs, on)
	}
	b.joins = append(b.joins, clause.Join{
		Type:  join.JoinType,
		Table: clause.Table{Name: relation.FieldSchema.Table, Alias: tableAliasName},
		ON:    clause.Where{Exprs: exprs},
	})
}

// joinReferences returns the conditions that match the foreign keys of a joined relation.
func joinReferences(relation *schema.Relationship, tableAliasName, parentTableName string) []clause.Expression {
	exprs := make([]clause.Expression, len(relation.References))
	for idx, ref := range relation.References {
		switch {
		case ref.OwnPrimaryKey:
			exprs[idx] = clause.Eq{
				Column: clause.Column{Table: parentTableName, Name: ref.PrimaryKey.DBName},
				Value:  clause.Column{Table: tableAliasName, Name: ref.ForeignKey.DBName},
			}
		case ref.PrimaryValue == "":
			exprs[idx] = clause.Eq{
				Column: clause.Column{Table: parentTableName, Name: ref.ForeignKey.DBName},
				Value:  clause.Column{Table: tableAliasName, Name: ref.PrimaryKey.DBName},
			}
		default:
			exprs[idx] = clause.Eq{
				Column: clause.Column{Table: tableAliasName, Name: ref.ForeignKey.DBName},
				Value:  ref.PrimaryValue,
			}
		}
	}
	return exprs
}

// joinConditions returns the conditions of the joined schema (such as soft delete) and of the join itself.
func (b *joinBuilder) joinConditions(relation *schema.Relationship, tableAliasName string, on *clause.Where) (expr clause.Expr, ok bool) {
	onStmt := ormy.Statement{Table: tableAliasName, DB: b.db, Clauses: map[string]clause.Clause{}}
	for _, c := range relation.FieldSchema.QueryClauses {
		onStmt.AddClause(c)
	}

	if on != nil {
		onStmt.AddClause(on)
	}

	where, ok := onStmt.Clauses["WHERE"].Expression.(clause.Where)
	if !ok {
		return expr, false
	}
	where.Build(&onStmt)

	onSQL := onStmt.SQL.String()
	if onSQL == "" {
		return expr, false
	}

	vars := onStmt.Vars
	for idx, v := range vars {
		bindvar := strings.Builder{}
		onStmt.Vars = vars[0 : idx+1]
		b.db.BindVarTo(&bindvar, &onStmt, v)
		onSQL = strings.Replace(onSQL, bindvar.String(), "?", 1)
	}
	return clause.Expr{SQL: onSQL, Vars: vars}, true
}

func Preload(db *ormy.DB) {
	if db.Error == nil && len(db.Statement.Preloads) > 0 {
		if db.Statement.Schema == nil {
			db.AddError(fmt.Errorf("%w when using preload", ormy.ErrModelValueRequired))
			return
		}

		joins := make([]string, 0, len(db.Statement.Joins))
		for _, join := range db.Statement.Joins {
			joins = append(joins, join.Name)
		}

		tx := preloadDB(db, db.Statement.ReflectValue, db.Statement.Dest)
		if tx.Error != nil {
			return
		}

		db.AddError(preloadEntryPoint(tx, joins, &tx.Statement.Schema.Relationships, db.Statement.Preloads, db.Statement.Preloads[clause.Associations]))
	}
}

func AfterQuery(db *ormy.DB) {
	// clear the joins after query because preload need it
	if v, ok := db.Statement.Clauses["FROM"].Expression.(clause.From); ok {
		fromClause := db.Statement.Clauses["FROM"]
		fromClause.Expression = clause.From{Tables: v.Tables, Joins: utils.RTrimSlice(v.Joins, len(db.Statement.Joins))} // keep the original From Joins
		db.Statement.Clauses["FROM"] = fromClause
	}
	if db.Error == nil && db.Statement.Schema != nil && !db.Statement.SkipHooks && db.Statement.Schema.AfterFind && db.RowsAffected > 0 {
		callMethod(db, func(value interface{}, tx *ormy.DB) bool {
			if i, ok := value.(AfterFindInterface); ok {
				db.AddError(i.AfterFind(tx))
				return true
			}
			return false
		})
	}
}
