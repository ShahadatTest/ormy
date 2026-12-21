package callbacks

import (
	"database/sql"
	"reflect"
	"sort"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/clause"
	"github.com/ormy-go/ormy/schema"
	"github.com/ormy-go/ormy/utils"
)

func SetupUpdateReflectValue(db *ormy.DB) {
	if db.Error != nil || db.Statement.Schema == nil {
		return
	}
	if db.Statement.ReflectValue.CanAddr() && db.Statement.Model == db.Statement.Dest {
		return
	}

	db.Statement.ReflectValue = updateReflectValue(db.Statement)

	if dest, ok := db.Statement.Dest.(map[string]interface{}); ok {
		for _, rel := range db.Statement.Schema.Relationships.BelongsTo {
			if _, ok := dest[rel.Name]; ok {
				db.AddError(rel.Field.Set(db.Statement.Context, db.Statement.ReflectValue, dest[rel.Name]))
			}
		}
	}
}

// updateReflectValue returns the value of the model to update, or a copy of a zero one.
func updateReflectValue(stmt *ormy.Statement) reflect.Value {
	rv := reflect.ValueOf(stmt.Model)
	for rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}

	// A zero-value model such as Model(&User{}) only names the table, and a base query reused
	// through Session shares it. Write this update's values into a copy, so they don't turn
	// into WHERE conditions of later updates. RETURNING still scans into the caller's model.
	// shortcut: a shared zero model with RETURNING still gets the returned key, add a per-call copy if that shows up.
	if rv.Kind() == reflect.Struct && rv.CanAddr() && rv.IsZero() {
		if _, returning := stmt.Clauses["RETURNING"]; !returning {
			return reflect.New(rv.Type()).Elem()
		}
	}
	return rv
}

// BeforeUpdate before update hooks
func BeforeUpdate(db *ormy.DB) {
	if db.Error == nil && db.Statement.Schema != nil && !db.Statement.SkipHooks && (db.Statement.Schema.BeforeSave || db.Statement.Schema.BeforeUpdate) {
		callMethod(db, func(value interface{}, tx *ormy.DB) (called bool) {
			if db.Statement.Schema.BeforeSave {
				if i, ok := value.(BeforeSaveInterface); ok {
					called = true
					db.AddError(i.BeforeSave(tx))
				}
			}

			if db.Statement.Schema.BeforeUpdate {
				if i, ok := value.(BeforeUpdateInterface); ok {
					called = true
					db.AddError(i.BeforeUpdate(tx))
				}
			}

			return called
		})
	}
}

// Update update hook
func Update(config *Config) func(db *ormy.DB) {
	supportReturning := utils.Contains(config.UpdateClauses, "RETURNING")

	return func(db *ormy.DB) {
		if db.Error != nil {
			return
		}

		if db.Statement.Schema != nil {
			for _, c := range db.Statement.Schema.UpdateClauses {
				db.Statement.AddClause(c)
			}
		}

		if db.Statement.SQL.Len() == 0 {
			if _, ok := db.Statement.Clauses["SET"]; !ok {
				defer delete(db.Statement.Clauses, "SET")
			}
			if !buildUpdate(db.Statement) {
				return
			}
		}

		checkMissingWhereConditions(db)

		if db.DryRun || db.Error != nil {
			return
		}

		if ok, mode := hasReturning(db, supportReturning); ok {
			queryReturning(db, func(rows *sql.Rows) {
				dest := db.Statement.Dest
				db.Statement.Dest = db.Statement.ReflectValue.Addr().Interface()
				ormy.Scan(rows, db, mode)
				db.Statement.Dest = dest
			})
		} else {
			execUpdate(db)
		}
	}
}

// buildUpdate builds the UPDATE, and returns false if there is nothing to set.
func buildUpdate(stmt *ormy.Statement) bool {
	stmt.SQL.Grow(180)
	stmt.AddClauseIfNotExists(clause.Update{})
	if _, ok := stmt.Clauses["SET"]; !ok {
		set := ConvertToAssignments(stmt)
		if len(set) == 0 {
			return false
		}
		stmt.AddClause(set)
	}

	stmt.Build(stmt.BuildClauses...)
	return true
}

func execUpdate(db *ormy.DB) {
	result, err := db.Statement.ConnPool.ExecContext(db.Statement.Context, db.Statement.SQLForExecution(), db.Statement.Vars...)

	if db.AddError(err) == nil {
		db.RowsAffected, _ = result.RowsAffected()
	}

	if db.Statement.Result != nil {
		db.Statement.Result.Result = result
		db.Statement.Result.RowsAffected = db.RowsAffected
	}
}

// AfterUpdate after update hooks
func AfterUpdate(db *ormy.DB) {
	if db.Error == nil && db.Statement.Schema != nil && !db.Statement.SkipHooks && (db.Statement.Schema.AfterSave || db.Statement.Schema.AfterUpdate) {
		callMethod(db, func(value interface{}, tx *ormy.DB) (called bool) {
			if db.Statement.Schema.AfterUpdate {
				if i, ok := value.(AfterUpdateInterface); ok {
					called = true
					db.AddError(i.AfterUpdate(tx))
				}
			}

			if db.Statement.Schema.AfterSave {
				if i, ok := value.(AfterSaveInterface); ok {
					called = true
					db.AddError(i.AfterSave(tx))
				}
			}

			return called
		})
	}
}

// ConvertToAssignments convert to update assignments
func ConvertToAssignments(stmt *ormy.Statement) (set clause.Set) {
	a := assigner{stmt: stmt}
	a.selectColumns, a.restricted = stmt.SelectAndOmitColumns(false, true)

	updatingValue := reflect.ValueOf(stmt.Dest)
	for updatingValue.Kind() == reflect.Pointer {
		updatingValue = updatingValue.Elem()
	}

	a.savesModel = updatingValue.CanAddr() && stmt.Dest == stmt.Model
	if !a.savesModel {
		addModelConditions(stmt)
	}

	switch value := updatingValue.Interface().(type) {
	case map[string]interface{}:
		return a.fromMap(value)
	default:
		return a.fromStruct(updatingValue)
	}
}

// addModelConditions limits the update to the records in the statement's model, if they have a primary key.
func addModelConditions(stmt *ormy.Statement) {
	switch stmt.ReflectValue.Kind() {
	case reflect.Slice, reflect.Array:
		if hasPrimaryKeys(stmt) {
			_, primaryValues := schema.GetIdentityFieldValuesMap(stmt.Context, stmt.ReflectValue, stmt.Schema.PrimaryFields)
			column, values := schema.ToQueryValues("", stmt.Schema.PrimaryFieldDBNames, primaryValues)
			stmt.AddConditions(clause.IN{Column: column, Values: values})
		}
	case reflect.Struct:
		for _, field := range stmt.Schema.PrimaryFields {
			if value, isZero := field.ValueOf(stmt.Context, stmt.ReflectValue); !isZero {
				stmt.AddConditions(clause.Eq{Column: field.DBName, Value: value})
			}
		}
	}
}

// hasPrimaryKeys reports whether the last record of the statement's slice has a primary key.
func hasPrimaryKeys(stmt *ormy.Statement) bool {
	size := stmt.ReflectValue.Len()
	if size == 0 {
		return false
	}
	for _, field := range stmt.Schema.PrimaryFields {
		if _, isZero := field.ValueOf(stmt.Context, stmt.ReflectValue.Index(size-1)); !isZero {
			return true
		}
	}
	return len(stmt.Schema.PrimaryFields) == 0
}

// assigner makes the assignments of an UPDATE, and sets the assigned values in the statement's model.
type assigner struct {
	stmt          *ormy.Statement
	selectColumns map[string]bool
	restricted    bool
	savesModel    bool // the values come from the model itself
}

// setModel sets field in each record of the statement's model.
func (a assigner) setModel(field *schema.Field, value interface{}) {
	if !a.stmt.ReflectValue.CanAddr() {
		return
	}
	switch a.stmt.ReflectValue.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < a.stmt.ReflectValue.Len(); i++ {
			_ = field.Set(a.stmt.Context, a.stmt.ReflectValue.Index(i), value)
		}
	case reflect.Struct:
		_ = field.Set(a.stmt.Context, a.stmt.ReflectValue, value)
	}
}

func (a assigner) fromMap(value map[string]interface{}) clause.Set {
	set := make(clause.Set, 0, len(value))

	keys := make([]string, 0, len(value))
	for k := range value {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		set = a.appendMapValue(set, k, value[k])
	}

	if a.stmt.SkipHooks || a.stmt.Schema == nil {
		return set
	}
	return a.appendUpdateTimes(set, value)
}

// appendUpdateTimes assigns the current time to the auto update time fields that the map doesn't have.
func (a assigner) appendUpdateTimes(set clause.Set, value map[string]interface{}) clause.Set {
	for _, dbName := range a.stmt.Schema.DBNames {
		field := a.stmt.Schema.LookUpField(dbName)
		if field.AutoUpdateTime == 0 || value[field.Name] != nil || value[field.DBName] != nil {
			continue
		}
		// Select doesn't have to name the field, only Omit leaves it out.
		if v, ok := a.selectColumns[field.DBName]; v || !ok {
			now := a.stmt.NowFunc()
			a.setModel(field, now)
			set = append(set, clause.Assignment{Column: clause.Column{Name: field.DBName}, Value: autoUpdateTimeValue(field, now)})
		}
	}
	return set
}

// appendMapValue assigns the value of one map key, a field or column name.
func (a assigner) appendMapValue(set clause.Set, name string, value interface{}) clause.Set {
	var field *schema.Field
	if a.stmt.Schema != nil {
		field = a.stmt.Schema.LookUpField(name)
	}
	hasColumn := true
	if field != nil {
		name, hasColumn = field.DBName, field.DBName != ""
		if !hasColumn {
			name = field.Name
		}
	}
	if !isSelected(a.selectColumns, a.restricted, name) {
		return set
	}

	if hasColumn {
		assigned := value
		if _, ok := value.(*ormy.DB); ok {
			assigned = []interface{}{value}
		}
		set = append(set, clause.Assignment{Column: clause.Column{Name: name}, Value: assigned})
	}
	if field != nil {
		a.setModel(field, value)
	}
	return set
}

func (a assigner) fromStruct(updatingValue reflect.Value) clause.Set {
	stmt := a.stmt
	updatingSchema := stmt.Schema
	if !a.savesModel {
		// different schema
		updatingStmt := &ormy.Statement{DB: stmt.DB}
		if err := updatingStmt.Parse(stmt.Dest); err == nil {
			updatingSchema = updatingStmt.Schema
		}
	}

	if updatingValue.Kind() != reflect.Struct {
		stmt.AddError(ormy.ErrInvalidData)
		return nil
	}

	set := make(clause.Set, 0, len(stmt.Schema.FieldsByDBName))
	for _, dbName := range stmt.Schema.DBNames {
		field := updatingSchema.LookUpField(dbName)
		if field == nil {
			continue
		}
		if field.PrimaryKey && a.savesModel {
			if value, isZero := field.ValueOf(stmt.Context, updatingValue); !isZero {
				stmt.AddConditions(clause.Eq{Column: field.DBName, Value: value})
			}
			continue
		}
		if value, ok := a.structValue(field, updatingValue); ok {
			set = append(set, clause.Assignment{Column: clause.Column{Name: field.DBName}, Value: value})
			a.setModel(stmt.Schema.LookUpField(dbName), value)
		}
	}
	return set
}

// structValue returns the value to assign to the field's column, false if the update leaves it alone.
func (a assigner) structValue(field *schema.Field, updatingValue reflect.Value) (interface{}, bool) {
	selected, named := a.selectColumns[field.DBName]
	tracksTime := !a.stmt.SkipHooks && field.AutoUpdateTime > 0
	if (named && !selected) || (!named && a.restricted && !tracksTime) {
		return nil, false
	}

	value, isZero := field.ValueOf(a.stmt.Context, updatingValue)
	if tracksTime {
		value, isZero = autoUpdateTimeValue(field, a.stmt.NowFunc()), false
	}
	return value, (named || !isZero) && field.Updatable
}
