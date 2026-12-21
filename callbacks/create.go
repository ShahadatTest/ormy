package callbacks

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/clause"
	"github.com/ormy-go/ormy/schema"
	"github.com/ormy-go/ormy/utils"
)

// BeforeCreate before create hooks
func BeforeCreate(db *ormy.DB) {
	if db.Error == nil && db.Statement.Schema != nil && !db.Statement.SkipHooks && (db.Statement.Schema.BeforeSave || db.Statement.Schema.BeforeCreate) {
		callMethod(db, func(value interface{}, tx *ormy.DB) (called bool) {
			if db.Statement.Schema.BeforeSave {
				if i, ok := value.(BeforeSaveInterface); ok {
					called = true
					db.AddError(i.BeforeSave(tx))
				}
			}

			if db.Statement.Schema.BeforeCreate {
				if i, ok := value.(BeforeCreateInterface); ok {
					called = true
					db.AddError(i.BeforeCreate(tx))
				}
			}
			return called
		})
	}
}

// Create create hook
func Create(config *Config) func(db *ormy.DB) {
	supportReturning := utils.Contains(config.CreateClauses, "RETURNING")

	return func(db *ormy.DB) {
		if db.Error != nil {
			return
		}

		addCreateClauses(db, supportReturning)

		// Read before Build: the mysql dialect rewrites DO NOTHING into an update of the primary key.
		numbering := newRowNumbering(db.Statement, config.LastInsertIDReversed)

		if db.Statement.SQL.Len() == 0 {
			db.Statement.SQL.Grow(180)
			db.Statement.AddClauseIfNotExists(clause.Insert{})
			db.Statement.AddClause(ConvertToCreateValues(db.Statement))

			db.Statement.Build(db.Statement.BuildClauses...)
		}

		if db.DryRun || db.Error != nil {
			return
		}

		if ok, mode := hasReturning(db, supportReturning); ok {
			createReturning(db, mode)
			return
		}

		if result := execCreate(db); result != nil && db.RowsAffected != 0 {
			numbering.setIDs(db, result, supportReturning)
		}
	}
}

// addCreateClauses adds the schema's create clauses, and a RETURNING of the columns the database fills in.
func addCreateClauses(db *ormy.DB, supportReturning bool) {
	if db.Statement.Schema == nil {
		return
	}

	if !db.Statement.Unscoped {
		for _, c := range db.Statement.Schema.CreateClauses {
			db.Statement.AddClause(c)
		}
	}

	if _, ok := db.Statement.Clauses["RETURNING"]; ok || !supportReturning {
		return
	}
	fromColumns := make([]clause.Column, 0, len(db.Statement.Schema.FieldsWithDefaultDBValue))
	for _, field := range db.Statement.Schema.FieldsWithDefaultDBValue {
		if field.Readable {
			fromColumns = append(fromColumns, clause.Column{Name: field.DBName})
		}
	}
	if len(fromColumns) > 0 {
		db.Statement.AddClause(clause.Returning{Columns: fromColumns})
	}
}

// createReturning runs the INSERT as a query and scans the rows it returns.
func createReturning(db *ormy.DB, mode ormy.ScanMode) {
	onConflict, _ := db.Statement.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if onConflict.DoNothing {
		mode |= ormy.ScanOnConflictDoNothing
	} else if len(onConflict.DoUpdates) > 0 || onConflict.UpdateAll {
		mode |= ormy.ScanUpdate
	}

	queryReturning(db, func(rows *sql.Rows) {
		ormy.Scan(rows, db, mode)
	})
}

// execCreate runs the INSERT and records its result, nil if it failed.
func execCreate(db *ormy.DB) sql.Result {
	result, err := db.Statement.ConnPool.ExecContext(
		db.Statement.Context, db.Statement.SQLForExecution(), db.Statement.Vars...,
	)
	if err != nil {
		db.AddError(err)
		return nil
	}

	db.RowsAffected, _ = result.RowsAffected()

	if db.Statement.Result != nil {
		db.Statement.Result.Result = result
		db.Statement.Result.RowsAffected = db.RowsAffected
	}
	return result
}

// rowNumbering gives the created rows their auto-increment primary keys, counted from LastInsertId.
// the @id value is correct, when: 1. without setting auto-increment primary key, 2. database AutoIncrementIncrement = 1
// In a batch only rows with an empty primary key are numbered, each LastInsertId plus its offset.
type rowNumbering struct {
	pkField     *schema.Field
	pkFieldName string
	reversed    bool // LastInsertId is the last row's instead of the first one's

	skipsRows   bool
	updatesRows bool
}

func newRowNumbering(stmt *ormy.Statement, reversed bool) rowNumbering {
	onConflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	insert, _ := stmt.Clauses["INSERT"].Expression.(clause.Insert)
	return rowNumbering{
		pkFieldName: "@id",
		reversed:    reversed,
		skipsRows:   onConflict.DoNothing || strings.Contains(strings.ToUpper(insert.Modifier), "IGNORE"),
		updatesRows: !onConflict.DoNothing && (onConflict.UpdateAll || len(onConflict.DoUpdates) > 0),
	}
}

// unknown reports whether the keys of the numbered ones among rows can't be told from LastInsertId.
//
// ON CONFLICT DO NOTHING or INSERT IGNORE can skip one of them, which shifts the rest, and nothing
// says which, so leave the IDs alone when fewer rows went in than there are numbered rows.
// shortcut: a skipped numbered row goes unnoticed when rows with their own key were inserted in its place,
// or when a mysql DSN sets clientFoundRows=true; read the IDs back by a unique key if that shows up.
//
// ON CONFLICT DO UPDATE (mysql's ON DUPLICATE KEY UPDATE) counts an updated row as 2 affected rows, or 0
// when nothing changed, and numbers only the inserted ones. When every row is numbered, they all went in
// only if RowsAffected is the number of rows; otherwise leave the IDs alone.
// shortcut: rows that bring their own key (an association save) are counted 0, 1 or 2 as well, so a batch
// with some of them is still numbered as before; a row without a key that updates another through a
// unique key there goes unnoticed.
func (n rowNumbering) unknown(numbered, rows int, rowsAffected int64) bool {
	if n.skipsRows && rowsAffected < int64(numbered) {
		return true
	}
	return n.updatesRows && numbered == rows && rowsAffected != int64(numbered)
}

func (n rowNumbering) setIDs(db *ormy.DB, result sql.Result, supportReturning bool) {
	if db.Statement.Schema != nil {
		n.pkField = db.Statement.Schema.PrioritizedPrimaryField
		if n.pkField == nil || !n.pkField.HasDefaultValue || !n.pkField.Readable {
			return
		}
		n.pkFieldName = n.pkField.DBName
	}

	insertID, err := result.LastInsertId()
	if err != nil && !supportReturning {
		db.AddError(err)
	}
	if err != nil || !n.validID(insertID) {
		return
	}
	n.setDestIDs(db, insertID)
}

func (n rowNumbering) setDestIDs(db *ormy.DB, insertID int64) {
	switch values := db.Statement.Dest.(type) {
	case map[string]interface{}:
		values[n.pkFieldName] = n.idValue(insertID)
	case *map[string]interface{}:
		(*values)[n.pkFieldName] = n.idValue(insertID)
	case []map[string]interface{}:
		n.setMapIDs(values, insertID, db.RowsAffected)
	case *[]map[string]interface{}:
		n.setMapIDs(*values, insertID, db.RowsAffected)
	default:
		if n.pkField != nil {
			n.setStructIDs(db, insertID)
		}
	}
}

// validID reports whether id is a key and not the 0 or -1 of a database that has none to report.
func (n rowNumbering) validID(id int64) bool {
	return id > 0 || (id < 0 && holdsUint64(n.pkField))
}

// idValue returns the key to put in a map. LastInsertId has no unsigned form: an auto-increment above MaxInt64 in a
// BIGINT UNSIGNED column arrives negative with its bits intact. Fields that can hold a uint64 read it back
// (the unsigned field setter converts it); maps get it as a uint64. A batch can cross MaxInt64 partway.
func (n rowNumbering) idValue(id int64) interface{} {
	if id < 0 && holdsUint64(n.pkField) {
		return uint64(id) //nolint:gosec // G115: reading the int64 bits as uint64 is the point
	}
	return id
}

func (n rowNumbering) setMapIDs(mapValues []map[string]interface{}, insertID, rowsAffected int64) {
	numbered := 0
	for _, mapValue := range mapValues {
		if mapValue == nil || mapPKEmpty(mapValue, n.pkField, n.pkFieldName) {
			numbered++
		}
	}
	if n.unknown(numbered, len(mapValues), rowsAffected) {
		return
	}

	if n.reversed {
		insertID -= int64(numbered-1) * schema.DefaultAutoIncrementIncrement
	}

	for _, mapValue := range mapValues {
		if mapValue != nil {
			if !mapPKEmpty(mapValue, n.pkField, n.pkFieldName) {
				continue // the map brought its own key, the database did not number it
			}
			mapValue[n.pkFieldName] = n.idValue(insertID)
		}
		insertID += schema.DefaultAutoIncrementIncrement
	}
}

func (n rowNumbering) setStructIDs(db *ormy.DB, insertID int64) {
	switch db.Statement.ReflectValue.Kind() {
	case reflect.Slice, reflect.Array:
		numbered, rows := n.countRows(db)
		if n.unknown(numbered, rows, db.RowsAffected) {
			return
		}

		length, increment := db.Statement.ReflectValue.Len(), n.pkField.AutoIncrementIncrement
		if n.reversed {
			increment = -increment
		}
		for i := 0; i < length; i++ {
			rv := db.Statement.ReflectValue.Index(i)
			if n.reversed {
				rv = db.Statement.ReflectValue.Index(length - 1 - i)
			}
			if reflect.Indirect(rv).Kind() != reflect.Struct {
				break
			}
			if n.setStructID(db, rv, insertID) {
				insertID += increment
			}
		}
	case reflect.Struct:
		n.setStructID(db, db.Statement.ReflectValue, insertID)
	}
}

// countRows returns how many of the statement's records have no primary key yet, and how many there are.
func (n rowNumbering) countRows(db *ormy.DB) (numbered, rows int) {
	for i := 0; i < db.Statement.ReflectValue.Len(); i++ {
		rv := db.Statement.ReflectValue.Index(i)
		if reflect.Indirect(rv).Kind() != reflect.Struct {
			break
		}
		rows++
		if _, isZero := n.pkField.ValueOf(db.Statement.Context, rv); isZero {
			numbered++
		}
	}
	return numbered, rows
}

// setStructID sets the primary key of rv unless it brought its own, and reports whether it did.
func (n rowNumbering) setStructID(db *ormy.DB, rv reflect.Value, id int64) bool {
	_, isZero := n.pkField.ValueOf(db.Statement.Context, rv)
	if isZero {
		db.AddError(n.pkField.Set(db.Statement.Context, rv, id))
	}
	return isZero
}

// AfterCreate after create hooks
func AfterCreate(db *ormy.DB) {
	if db.Error == nil && db.Statement.Schema != nil && !db.Statement.SkipHooks && (db.Statement.Schema.AfterSave || db.Statement.Schema.AfterCreate) {
		callMethod(db, func(value interface{}, tx *ormy.DB) (called bool) {
			if db.Statement.Schema.AfterCreate {
				if i, ok := value.(AfterCreateInterface); ok {
					called = true
					db.AddError(i.AfterCreate(tx))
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

// ConvertToCreateValues convert to create values
func ConvertToCreateValues(stmt *ormy.Statement) (values clause.Values) {
	curTime := stmt.DB.NowFunc()

	switch value := stmt.Dest.(type) {
	case map[string]interface{}:
		values = ConvertMapToValuesForCreate(stmt, value)
	case *map[string]interface{}:
		values = ConvertMapToValuesForCreate(stmt, *value)
	case []map[string]interface{}:
		values = ConvertSliceOfMapToValuesForCreate(stmt, value)
	case *[]map[string]interface{}:
		values = ConvertSliceOfMapToValuesForCreate(stmt, *value)
	default:
		var ok bool
		if values, ok = convertStructsToValues(stmt, curTime); !ok {
			return values
		}
	}

	onConflict, _ := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
	if onConflict.UpdateAll && stmt.Schema != nil && len(values.Columns) >= 1 {
		stmt.AddClause(updateAllOnConflict(stmt, onConflict, values.Columns, curTime))
	}

	return values
}

// structConverter converts a statement's structs to the rows of an INSERT.
type structConverter struct {
	stmt            *ormy.Statement
	curTime         time.Time
	selectColumns   map[string]bool
	restricted      bool
	updateTrackTime bool
}

// convertStructsToValues returns false if the statement's slice can't be inserted.
func convertStructsToValues(stmt *ormy.Statement, curTime time.Time) (values clause.Values, ok bool) {
	c := structConverter{stmt: stmt, curTime: curTime}
	c.selectColumns, c.restricted = stmt.SelectAndOmitColumns(true, false)
	_, c.updateTrackTime = stmt.Get("gorm:update_track_time")
	stmt.Settings.Delete("gorm:update_track_time")

	values.Columns = c.columns()

	switch stmt.ReflectValue.Kind() {
	case reflect.Slice, reflect.Array:
		ok = c.addSlice(&values)
		return values, ok
	case reflect.Struct:
		c.addStruct(&values)
	default:
		stmt.AddError(ormy.ErrInvalidData)
	}
	return values, true
}

// columns returns the columns every row has. Those with a default set by the database are added if a row has a value.
func (c structConverter) columns() []clause.Column {
	columns := make([]clause.Column, 0, len(c.stmt.Schema.DBNames))
	for _, name := range c.stmt.Schema.DBNames {
		field := c.stmt.Schema.FieldsByDBName[name]
		if field.HasDefaultValue && field.DefaultValueInterface == nil {
			continue
		}
		_, named := c.selectColumns[name]
		tracksTime := !named && (field.AutoCreateTime > 0 || field.AutoUpdateTime > 0)
		if tracksTime || isSelected(c.selectColumns, c.restricted, name) {
			columns = append(columns, clause.Column{Name: name})
		}
	}
	return columns
}

func (c structConverter) addSlice(values *clause.Values) bool {
	stmt := c.stmt
	rValLen := stmt.ReflectValue.Len()
	if rValLen == 0 {
		stmt.AddError(ormy.ErrEmptySlice)
		return false
	}

	stmt.SQL.Grow(rValLen * 18)
	stmt.Vars = make([]interface{}, 0, rValLen*len(values.Columns))
	values.Values = make([][]interface{}, rValLen)

	defaultValueFieldsHavingValue := map[*schema.Field][]interface{}{}
	for i := 0; i < rValLen; i++ {
		rv := reflect.Indirect(stmt.ReflectValue.Index(i))
		if !rv.IsValid() {
			stmt.AddError(fmt.Errorf("slice data #%v is invalid: %w", i, ormy.ErrInvalidData))
			return false
		}

		values.Values[i] = c.row(values.Columns, rv)

		for _, field := range stmt.Schema.FieldsWithDefaultDBValue {
			if !isSelected(c.selectColumns, c.restricted, field.DBName) {
				continue
			}
			if rvOfvalue, isZero := field.ValueOf(stmt.Context, rv); !isZero {
				if len(defaultValueFieldsHavingValue[field]) == 0 {
					defaultValueFieldsHavingValue[field] = make([]interface{}, rValLen)
				}
				defaultValueFieldsHavingValue[field][i] = rvOfvalue
			}
		}
	}

	c.addDefaultDBValues(values, defaultValueFieldsHavingValue)
	return true
}

// addDefaultDBValues adds a column for each field that has a value in at least one row.
func (c structConverter) addDefaultDBValues(values *clause.Values, having map[*schema.Field][]interface{}) {
	for _, field := range c.stmt.Schema.FieldsWithDefaultDBValue {
		vs, ok := having[field]
		if !ok {
			continue
		}
		values.Columns = append(values.Columns, clause.Column{Name: field.DBName})
		for idx := range values.Values {
			if vs[idx] == nil {
				values.Values[idx] = append(values.Values[idx], c.stmt.DefaultValueOf(field))
			} else {
				values.Values[idx] = append(values.Values[idx], vs[idx])
			}
		}
	}
}

func (c structConverter) addStruct(values *clause.Values) {
	stmt := c.stmt
	values.Values = [][]interface{}{c.row(values.Columns, stmt.ReflectValue)}

	for _, field := range stmt.Schema.FieldsWithDefaultDBValue {
		if v, ok := c.selectColumns[field.DBName]; (ok && v) || (!ok && !c.restricted) && field.DefaultValueInterface == nil {
			if rvOfvalue, isZero := field.ValueOf(stmt.Context, stmt.ReflectValue); !isZero {
				values.Columns = append(values.Columns, clause.Column{Name: field.DBName})
				values.Values[0] = append(values.Values[0], rvOfvalue)
			}
		}
	}
}

// row returns rv's values for columns, after setting defaults and tracked times in rv.
func (c structConverter) row(columns []clause.Column, rv reflect.Value) []interface{} {
	row := make([]interface{}, len(columns))
	for idx, column := range columns {
		field := c.stmt.Schema.FieldsByDBName[column.Name]
		value, isZero := field.ValueOf(c.stmt.Context, rv)

		if isZero && field.DefaultValueInterface != nil {
			value = field.DefaultValueInterface
			c.stmt.AddError(field.Set(c.stmt.Context, rv, value))
		} else if c.setsCurrentTime(field, isZero) {
			c.stmt.AddError(field.Set(c.stmt.Context, rv, c.curTime))
			value, _ = field.ValueOf(c.stmt.Context, rv)
		}
		row[idx] = value
	}
	return row
}

func (c structConverter) setsCurrentTime(field *schema.Field, isZero bool) bool {
	if isZero {
		return field.AutoCreateTime > 0 || field.AutoUpdateTime > 0
	}
	return field.AutoUpdateTime > 0 && c.updateTrackTime
}

// updateAllOnConflict returns onConflict with an assignment for each of the inserted columns that UpdateAll updates.
func updateAllOnConflict(stmt *ormy.Statement, onConflict clause.OnConflict, inserted []clause.Column, curTime time.Time) clause.OnConflict {
	selectColumns, restricted := stmt.SelectAndOmitColumns(true, true)

	columns := make([]string, 0, len(inserted)-1)
	for _, column := range inserted {
		field := stmt.Schema.LookUpField(column.Name)
		if field == nil || !isSelected(selectColumns, restricted, field.DBName) || !updatedOnConflict(field) {
			continue
		}
		if field.AutoUpdateTime > 0 {
			onConflict.DoUpdates = append(onConflict.DoUpdates, clause.Assignment{
				Column: clause.Column{Name: field.DBName}, Value: autoUpdateTimeValue(field, curTime),
			})
		} else {
			columns = append(columns, column.Name)
		}
	}

	onConflict.DoUpdates = append(onConflict.DoUpdates, clause.AssignmentColumns(columns)...)
	if len(onConflict.DoUpdates) == 0 {
		onConflict.DoNothing = true
	}

	// use primary fields as default OnConflict columns
	if len(onConflict.Columns) == 0 {
		for _, field := range stmt.Schema.PrimaryFields {
			onConflict.Columns = append(onConflict.Columns, clause.Column{Name: field.DBName})
		}
	}
	return onConflict
}

// updatedOnConflict reports whether UpdateAll updates the field: not the primary key, a creation time, or a column
// whose default the database sets.
func updatedOnConflict(field *schema.Field) bool {
	if field.PrimaryKey || field.AutoCreateTime != 0 {
		return false
	}
	return !field.HasDefaultValue || field.DefaultValueInterface != nil || strings.EqualFold(field.DefaultValue, "NULL")
}

// mapPKEmpty reports whether the map leaves its primary key to the database, by column or field name.
func mapPKEmpty(mapValue map[string]interface{}, pkField *schema.Field, pkName string) bool {
	value, ok := mapValue[pkName]
	if !ok && pkField != nil {
		value, ok = mapValue[pkField.Name]
	}
	return !ok || value == nil || reflect.ValueOf(value).IsZero()
}

// holdsUint64 reports whether the field can hold every value of a BIGINT UNSIGNED column.
func holdsUint64(field *schema.Field) bool {
	if field == nil {
		return false
	}
	fieldType := field.FieldType
	for fieldType.Kind() == reflect.Pointer {
		fieldType = fieldType.Elem()
	}
	switch fieldType.Kind() {
	case reflect.Uint, reflect.Uint64:
		return fieldType.Bits() >= 64
	default:
		return false
	}
}
