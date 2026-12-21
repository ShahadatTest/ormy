package callbacks

import (
	"database/sql"
	"reflect"
	"sort"
	"time"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/clause"
	"github.com/ormy-go/ormy/schema"
)

// ConvertMapToValuesForCreate convert map to values
func ConvertMapToValuesForCreate(stmt *ormy.Statement, mapValue map[string]interface{}) (values clause.Values) {
	values.Columns = make([]clause.Column, 0, len(mapValue))
	selectColumns, restricted := stmt.SelectAndOmitColumns(true, false)

	keys := make([]string, 0, len(mapValue))
	for k := range mapValue {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		value := mapValue[k]
		if stmt.Schema != nil {
			if field := stmt.Schema.LookUpField(k); field != nil {
				k = field.DBName
			}
		}

		if v, ok := selectColumns[k]; (ok && v) || (!ok && !restricted) {
			values.Columns = append(values.Columns, clause.Column{Name: k})
			if len(values.Values) == 0 {
				values.Values = [][]interface{}{{}}
			}

			values.Values[0] = append(values.Values[0], value)
		}
	}
	return
}

// ConvertSliceOfMapToValuesForCreate convert slice of map to values
func ConvertSliceOfMapToValuesForCreate(stmt *ormy.Statement, mapValues []map[string]interface{}) (values clause.Values) {
	// when the length of mapValues is zero,return directly here
	// no need to call stmt.SelectAndOmitColumns method
	if len(mapValues) == 0 {
		stmt.AddError(ormy.ErrEmptySlice)
		return
	}

	columns, result := collectMapColumns(stmt, mapValues)

	values.Values = make([][]interface{}, len(mapValues))
	values.Columns = make([]clause.Column, len(columns))
	for idx, column := range columns {
		values.Columns[idx] = clause.Column{Name: column}

		for i, v := range result[column] {
			if len(values.Values[i]) == 0 {
				values.Values[i] = make([]interface{}, len(columns))
			}

			values.Values[i][idx] = v
		}
	}
	return
}

// collectMapColumns returns the sorted names of the selected columns in mapValues, and the value of each map by column.
func collectMapColumns(stmt *ormy.Statement, mapValues []map[string]interface{}) (columns []string, result map[string][]interface{}) {
	selectColumns, restricted := stmt.SelectAndOmitColumns(true, false)
	columns = make([]string, 0, len(mapValues))
	result = make(map[string][]interface{}, len(mapValues))

	for idx, mapValue := range mapValues {
		for k, v := range mapValue {
			if stmt.Schema != nil {
				if field := stmt.Schema.LookUpField(k); field != nil {
					k = field.DBName
				}
			}

			if _, ok := result[k]; !ok {
				if !isSelected(selectColumns, restricted, k) {
					continue
				}
				result[k] = make([]interface{}, len(mapValues))
				columns = append(columns, k)
			}

			result[k][idx] = v
		}
	}

	sort.Strings(columns)
	return columns, result
}

// isSelected reports whether Select and Omit, as read by SelectAndOmitColumns, leave the column in.
func isSelected(selectColumns map[string]bool, restricted bool, name string) bool {
	v, ok := selectColumns[name]
	return (ok && v) || (!ok && !restricted)
}

// autoUpdateTimeValue returns now in the unit of an auto update time field.
func autoUpdateTimeValue(field *schema.Field, now time.Time) interface{} {
	switch field.AutoUpdateTime {
	case schema.UnixNanosecond:
		return now.UnixNano()
	case schema.UnixMillisecond:
		return now.UnixMilli()
	case schema.UnixSecond:
		return now.Unix()
	default:
		return now
	}
}

func hasReturning(tx *ormy.DB, supportReturning bool) (bool, ormy.ScanMode) {
	if supportReturning {
		if c, ok := tx.Statement.Clauses["RETURNING"]; ok {
			returning, _ := c.Expression.(clause.Returning)
			if len(returning.Columns) == 0 || (len(returning.Columns) == 1 && returning.Columns[0].Name == "*") {
				return true, 0
			}
			return true, ormy.ScanUpdate
		}
	}
	return false, 0
}

// queryReturning runs the statement as a query and lets scan read the rows it returns.
func queryReturning(db *ormy.DB, scan func(rows *sql.Rows)) {
	rows, err := db.Statement.ConnPool.QueryContext(db.Statement.Context, db.Statement.SQLForExecution(), db.Statement.Vars...)
	if db.AddError(err) != nil {
		return
	}
	defer func() {
		db.AddError(rows.Close())
	}()

	scan(rows)

	if db.Statement.Result != nil {
		db.Statement.Result.RowsAffected = db.RowsAffected
	}
}

func checkMissingWhereConditions(db *ormy.DB) {
	if !db.AllowGlobalUpdate && db.Error == nil {
		where, withCondition := db.Statement.Clauses["WHERE"]
		if withCondition {
			if _, withSoftDelete := db.Statement.Clauses["soft_delete_enabled"]; withSoftDelete {
				whereClause, _ := where.Expression.(clause.Where)
				withCondition = len(whereClause.Exprs) > 1
			}
		}
		if !withCondition {
			db.AddError(ormy.ErrMissingWhereClause)
		}
		return
	}
}

type visitMap = map[reflect.Value]bool

// Check if circular values, return true if loaded
func loadOrStoreVisitMap(visitMap *visitMap, v reflect.Value) (loaded bool) {
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}

	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		loaded = true
		for i := 0; i < v.Len(); i++ {
			if !loadOrStoreVisitMap(visitMap, v.Index(i)) {
				loaded = false
			}
		}
	case reflect.Struct, reflect.Interface:
		if v.CanAddr() {
			p := v.Addr()
			if _, ok := (*visitMap)[p]; ok {
				return true
			}
			(*visitMap)[p] = true
		}
	}

	return
}
