// Package gorm has the signatures the analyzer looks at.
package gorm

type DB struct{}

func (db *DB) Where(query interface{}, args ...interface{}) *DB { return db }
