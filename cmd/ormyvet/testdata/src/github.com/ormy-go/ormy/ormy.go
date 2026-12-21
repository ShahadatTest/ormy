// Package ormy has the signatures the analyzer looks at.
package ormy

import "context"

type DB struct{}

type Expression struct{}

func Expr(expr string, args ...interface{}) Expression { return Expression{} }

func (db *DB) Raw(sql string, values ...interface{}) *DB        { return db }
func (db *DB) Exec(sql string, values ...interface{}) *DB       { return db }
func (db *DB) Where(query interface{}, args ...interface{}) *DB { return db }
func (db *DB) Order(value interface{}) *DB                      { return db }
func (db *DB) First(dest interface{}, conds ...interface{}) *DB { return db }
func (db *DB) Preload(query string, args ...interface{}) *DB    { return db }
func (db *DB) Count(count *int64) *DB                           { return db }
func (db *DB) Update(column string, value interface{}) *DB      { return db }

type Interface[T any] interface {
	Exec(ctx context.Context, sql string, values ...interface{}) error
	Where(query interface{}, args ...interface{}) Interface[T]
	Count(ctx context.Context, column string) (int64, error)
	First(ctx context.Context) (T, error)
}

func G[T any](db *DB) Interface[T] { return nil }
