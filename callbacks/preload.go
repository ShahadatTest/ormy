package callbacks

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/clause"
	"github.com/ormy-go/ormy/schema"
	"github.com/ormy-go/ormy/utils"
)

// parsePreloadMap extracts nested preloads. e.g.
//
//	// schema has a "k0" relation and a "k7.k8" embedded relation
//	parsePreloadMap(schema, map[string][]interface{}{
//		clause.Associations: {"arg1"},
//		"k1":                {"arg2"},
//		"k2.k3":             {"arg3"},
//		"k4.k5.k6":          {"arg4"},
//	})
//	// preloadMap is
//	map[string]map[string][]interface{}{
//		"k0": {},
//		"k7": {
//			"k8": {},
//		},
//		"k1": {},
//		"k2": {
//			"k3": {"arg3"},
//		},
//		"k4": {
//			"k5.k6": {"arg4"},
//		},
//	}
func parsePreloadMap(s *schema.Schema, preloads map[string][]interface{}) map[string]map[string][]interface{} {
	preloadMap := map[string]map[string][]interface{}{}
	setPreloadMap := func(name, value string, args []interface{}) {
		if _, ok := preloadMap[name]; !ok {
			preloadMap[name] = map[string][]interface{}{}
		}
		if value != "" {
			preloadMap[name][value] = args
		}
	}

	for name, args := range preloads {
		preloadFields := strings.Split(name, ".")
		value := strings.TrimPrefix(strings.TrimPrefix(name, preloadFields[0]), ".")
		if preloadFields[0] == clause.Associations {
			for _, relation := range s.Relationships.Relations {
				if relation.Schema == s {
					setPreloadMap(relation.Name, value, args)
				}
			}

			for embedded, embeddedRelations := range s.Relationships.EmbeddedRelations {
				for _, value := range embeddedValues(embeddedRelations) {
					setPreloadMap(embedded, value, args)
				}
			}
		} else {
			setPreloadMap(preloadFields[0], value, args)
		}
	}
	return preloadMap
}

func embeddedValues(embeddedRelations *schema.Relationships) []string {
	if embeddedRelations == nil {
		return nil
	}
	names := make([]string, 0, len(embeddedRelations.Relations)+len(embeddedRelations.EmbeddedRelations))
	for _, relation := range embeddedRelations.Relations {
		// skip first struct name
		names = append(names, strings.Join(relation.Field.EmbeddedBindNames[1:], "."))
	}
	for _, relations := range embeddedRelations.EmbeddedRelations {
		names = append(names, embeddedValues(relations)...)
	}
	return names
}

// preloadEntryPoint enters layer by layer. It will call real preload if it finds the right entry point.
// If the current relationship is embedded or joined, current query will be ignored.
//
//nolint:cyclop
func preloadEntryPoint(db *ormy.DB, joins []string, relationships *schema.Relationships, preloads map[string][]interface{}, associationsConds []interface{}) error {
	preloadMap := parsePreloadMap(db.Statement.Schema, preloads)

	// avoid random traversal of the map
	preloadNames := make([]string, 0, len(preloadMap))
	for key := range preloadMap {
		preloadNames = append(preloadNames, key)
	}
	sort.Strings(preloadNames)

	isJoined := func(name string) (joined bool, nestedJoins []string) {
		for _, join := range joins {
			if _, ok := relationships.Relations[join]; ok && name == join {
				joined = true
				continue
			}
			join0, join1, cut := strings.Cut(join, ".")
			if cut {
				if _, ok := relationships.Relations[join0]; ok && name == join0 {
					joined = true
					nestedJoins = append(nestedJoins, join1)
				}
			}
		}
		return joined, nestedJoins
	}

	for _, name := range preloadNames {
		if relations := relationships.EmbeddedRelations[name]; relations != nil {
			if err := preloadEntryPoint(db, joins, relations, preloadMap[name], associationsConds); err != nil {
				return err
			}
		} else if rel := relationships.Relations[name]; rel != nil {
			if joined, nestedJoins := isJoined(name); joined {
				switch rv := db.Statement.ReflectValue; rv.Kind() {
				case reflect.Slice, reflect.Array:
					if rv.Len() > 0 {
						reflectValue := rel.FieldSchema.MakeSlice().Elem()
						for i := 0; i < rv.Len(); i++ {
							frv := rel.Field.ReflectValueOf(db.Statement.Context, rv.Index(i))
							if frv.Kind() != reflect.Ptr {
								reflectValue = reflect.Append(reflectValue, frv.Addr())
							} else {
								if frv.IsNil() {
									continue
								}
								reflectValue = reflect.Append(reflectValue, frv)
							}
						}

						tx := preloadDB(db, reflectValue, reflectValue.Interface())
						if err := preloadEntryPoint(tx, nestedJoins, &tx.Statement.Schema.Relationships, preloadMap[name], associationsConds); err != nil {
							return err
						}
					}
				case reflect.Struct, reflect.Pointer:
					reflectValue := rel.Field.ReflectValueOf(db.Statement.Context, rv)
					tx := preloadDB(db, reflectValue, reflectValue.Interface())
					if err := preloadEntryPoint(tx, nestedJoins, &tx.Statement.Schema.Relationships, preloadMap[name], associationsConds); err != nil {
						return err
					}
				default:
					return ormy.ErrInvalidData
				}
			} else {
				tx := db.Table("").Session(&ormy.Session{Context: db.Statement.Context, SkipHooks: db.Statement.SkipHooks})
				tx.Statement.ReflectValue = db.Statement.ReflectValue
				tx.Statement.Unscoped = db.Statement.Unscoped
				if err := preload(tx, rel, append(preloads[name], associationsConds...), preloadMap[name]); err != nil {
					return err
				}
			}
		} else {
			return fmt.Errorf("%s: %w for schema %s", name, ormy.ErrUnsupportedRelation, db.Statement.Schema.Name)
		}
	}
	return nil
}

func preloadDB(db *ormy.DB, reflectValue reflect.Value, dest interface{}) *ormy.DB {
	tx := db.Session(&ormy.Session{Context: db.Statement.Context, NewDB: true, SkipHooks: db.Statement.SkipHooks, Initialized: true})
	db.Statement.Settings.Range(func(k, v interface{}) bool {
		tx.Statement.Settings.Store(k, v)
		return true
	})

	if err := tx.Statement.Parse(dest); err != nil {
		tx.AddError(err)
		return tx
	}
	tx.Statement.ReflectValue = reflectValue
	tx.Statement.Unscoped = db.Statement.Unscoped
	return tx
}

func preload(tx *ormy.DB, rel *schema.Relationship, conds []interface{}, preloads map[string][]interface{}) error {
	var (
		reflectValue = tx.Statement.ReflectValue
		keys         *preloadKeys
		err          error
	)

	if rel.JoinTable != nil {
		tx, keys, err = joinTablePreloadKeys(tx, rel, reflectValue)
	} else {
		tx, keys = relationPreloadKeys(tx, rel, reflectValue)
	}
	if keys == nil || err != nil {
		return err
	}

	// nested preload
	for p, pvs := range preloads {
		tx = tx.Preload(p, pvs...)
	}

	reflectResults := rel.FieldSchema.MakeSlice().Elem()
	if tx, err = findPreloaded(tx, keys, conds, reflectResults); err != nil {
		return err
	}

	clearRelation(tx, rel, reflectValue)
	return assignPreloaded(tx, rel, keys, reflectResults)
}

// preloadKeys tells which related records to load, and which of the loaded records they belong to.
type preloadKeys struct {
	columns     []string // of the related table
	fields      []*schema.Field
	values      [][]interface{}
	identityMap map[string][]reflect.Value
}

// relationPreloadKeys returns nil keys if there is nothing to load.
func relationPreloadKeys(tx *ormy.DB, rel *schema.Relationship, reflectValue reflect.Value) (*ormy.DB, *preloadKeys) {
	var (
		keys          preloadKeys
		foreignFields []*schema.Field
	)

	for _, ref := range rel.References {
		switch {
		case ref.OwnPrimaryKey:
			keys.columns = append(keys.columns, ref.ForeignKey.DBName)
			keys.fields = append(keys.fields, ref.ForeignKey)
			foreignFields = append(foreignFields, ref.PrimaryKey)
		case ref.PrimaryValue != "":
			tx = tx.Where(clause.Eq{Column: ref.ForeignKey.DBName, Value: ref.PrimaryValue})
		default:
			keys.columns = append(keys.columns, ref.PrimaryKey.DBName)
			keys.fields = append(keys.fields, ref.PrimaryKey)
			foreignFields = append(foreignFields, ref.ForeignKey)
		}
	}

	keys.identityMap, keys.values = schema.GetIdentityFieldValuesMap(tx.Statement.Context, reflectValue, foreignFields)
	if len(keys.values) == 0 {
		return tx, nil
	}
	return tx, &keys
}

// joinTablePreloadKeys reads the join table to find the keys. It returns nil keys if there is nothing to load.
func joinTablePreloadKeys(tx *ormy.DB, rel *schema.Relationship, reflectValue reflect.Value) (*ormy.DB, *preloadKeys, error) {
	var (
		keys                 preloadKeys
		foreignFields        []*schema.Field
		joinForeignFields    = make([]*schema.Field, 0, len(rel.References))
		joinRelForeignFields = make([]*schema.Field, 0, len(rel.References))
		joinForeignKeys      = make([]string, 0, len(rel.References))
	)

	for _, ref := range rel.References {
		switch {
		case ref.OwnPrimaryKey:
			joinForeignKeys = append(joinForeignKeys, ref.ForeignKey.DBName)
			joinForeignFields = append(joinForeignFields, ref.ForeignKey)
			foreignFields = append(foreignFields, ref.PrimaryKey)
		case ref.PrimaryValue != "":
			tx = tx.Where(clause.Eq{Column: ref.ForeignKey.DBName, Value: ref.PrimaryValue})
		default:
			joinRelForeignFields = append(joinRelForeignFields, ref.ForeignKey)
			keys.columns = append(keys.columns, ref.PrimaryKey.DBName)
			keys.fields = append(keys.fields, ref.PrimaryKey)
		}
	}

	joinIdentityMap, joinForeignValues := schema.GetIdentityFieldValuesMap(tx.Statement.Context, reflectValue, foreignFields)
	if len(joinForeignValues) == 0 {
		return tx, nil, nil
	}

	joinResults := rel.JoinTable.MakeSlice().Elem()
	column, values := schema.ToQueryValues(clause.CurrentTable, joinForeignKeys, joinForeignValues)
	if err := tx.Where(clause.IN{Column: column, Values: values}).Find(joinResults.Addr().Interface()).Error; err != nil {
		return tx, nil, err
	}

	// convert join identity map to relation identity map
	keys.identityMap = map[string][]reflect.Value{}
	for i := 0; i < joinResults.Len(); i++ {
		joinIndexValue := joinResults.Index(i)
		if results, ok := joinIdentityMap[fieldsKey(tx, joinForeignFields, joinIndexValue)]; ok {
			joinKey := fieldsKey(tx, joinRelForeignFields, joinIndexValue)
			keys.identityMap[joinKey] = append(keys.identityMap[joinKey], results...)
		}
	}

	_, keys.values = schema.GetIdentityFieldValuesMap(tx.Statement.Context, joinResults, joinRelForeignFields)
	return tx, &keys, nil
}

// fieldsKey returns the identity map key of record for its values in fields.
func fieldsKey(tx *ormy.DB, fields []*schema.Field, record reflect.Value) string {
	values := make([]interface{}, len(fields))
	for idx, field := range fields {
		values[idx], _ = field.ValueOf(tx.Statement.Context, record)
	}
	return utils.ToStringKey(values...)
}

// findPreloaded loads the related records with the given keys into reflectResults.
func findPreloaded(tx *ormy.DB, keys *preloadKeys, conds []interface{}, reflectResults reflect.Value) (*ormy.DB, error) {
	column, values := schema.ToQueryValues(clause.CurrentTable, keys.columns, keys.values)
	if len(values) == 0 {
		return tx, nil
	}

	tx = tx.Model(reflectResults.Addr().Interface()).Where(clause.IN{Column: column, Values: values})

	var inlineConds []interface{}
	for _, cond := range conds {
		if fc, ok := cond.(func(*ormy.DB) *ormy.DB); ok {
			tx = fc(tx)
		} else {
			inlineConds = append(inlineConds, cond)
		}
	}

	if len(inlineConds) > 0 {
		tx = tx.Where(inlineConds[0], inlineConds[1:]...)
	}

	return tx, tx.Find(reflectResults.Addr().Interface()).Error
}

// clearRelation cleans up old values before preloading
func clearRelation(tx *ormy.DB, rel *schema.Relationship, reflectValue reflect.Value) {
	clearRecord := func(record reflect.Value) {
		var empty reflect.Value
		switch rel.Type {
		case schema.HasMany, schema.Many2Many:
			empty = reflect.MakeSlice(rel.Field.IndirectFieldType, 0, 10)
		default:
			empty = reflect.New(rel.Field.FieldType)
		}
		tx.AddError(rel.Field.Set(tx.Statement.Context, record, empty.Interface()))
	}

	switch reflectValue.Kind() {
	case reflect.Struct:
		clearRecord(reflectValue)
	case reflect.Slice, reflect.Array:
		for i := 0; i < reflectValue.Len(); i++ {
			clearRecord(reflectValue.Index(i))
		}
	}
}

// assignPreloaded sets the related records in the records they belong to.
func assignPreloaded(tx *ormy.DB, rel *schema.Relationship, keys *preloadKeys, reflectResults reflect.Value) error {
	for i := 0; i < reflectResults.Len(); i++ {
		elem := reflectResults.Index(i)
		datas, ok := keys.identityMap[fieldsKey(tx, keys.fields, elem)]
		if !ok {
			return fmt.Errorf("failed to assign association %#v, make sure foreign fields exists", elem.Interface())
		}

		for _, data := range datas {
			assignRelated(tx, rel, data, elem)
		}
	}

	return tx.Error
}

// assignRelated sets elem as the relation of data, or adds it to a relation that holds a slice.
func assignRelated(tx *ormy.DB, rel *schema.Relationship, data, elem reflect.Value) {
	reflectFieldValue := rel.Field.ReflectValueOf(tx.Statement.Context, data)
	if reflectFieldValue.Kind() == reflect.Pointer && reflectFieldValue.IsNil() {
		reflectFieldValue.Set(reflect.New(rel.Field.FieldType.Elem()))
	}

	reflectFieldValue = reflect.Indirect(reflectFieldValue)
	switch reflectFieldValue.Kind() {
	case reflect.Struct:
		tx.AddError(rel.Field.Set(tx.Statement.Context, data, elem.Interface()))
	case reflect.Slice, reflect.Array:
		if reflectFieldValue.Type().Elem().Kind() != reflect.Pointer {
			elem = elem.Elem()
		}
		tx.AddError(rel.Field.Set(tx.Statement.Context, data, reflect.Append(reflectFieldValue, elem).Interface()))
	}
}
