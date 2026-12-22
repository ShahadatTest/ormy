<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo/ormy-horizontal-dark.svg">
    <img alt="ormy" src="assets/logo/ormy-horizontal.svg" width="360">
  </picture>
</p>

ormy is a maintained fork of [gorm](https://github.com/go-gorm/gorm), the ORM library for Go. Code written for gorm works with ormy after you change the import paths, unless it uses a gorm plugin that has no ormy version (see [Moving from gorm](#moving-from-gorm)).

[![ci](https://github.com/ormy-go/ormy/actions/workflows/ci.yml/badge.svg)](https://github.com/ormy-go/ormy/actions/workflows/ci.yml)
[![Go reference](https://pkg.go.dev/badge/github.com/ormy-go/ormy.svg)](https://pkg.go.dev/github.com/ormy-go/ormy)
[![MIT license](https://img.shields.io/badge/license-MIT-brightgreen.svg)](LICENSE)

## Status

ormy is new. The first release is v0.1.0, and before 1.0 a minor release may still change the API. It needs Go 1.25 or newer.

```sh
go get github.com/ormy-go/ormy github.com/ormy-go/postgres
```

Drivers: [postgres](https://github.com/ormy-go/postgres), [mysql](https://github.com/ormy-go/mysql), [sqlite](https://github.com/ormy-go/sqlite) and [sqlserver](https://github.com/ormy-go/sqlserver). CI runs every change against all four databases, and each driver's CI runs ormy's test suite too.

## Why a fork

As of December 1, 2026, gorm had [128 open pull requests](https://github.com/go-gorm/gorm/pulls), and no change to library code had been merged since June 22. Many of those pull requests fix real bugs and come with tests. ormy merges fixes like these and keeps CI green on every database. The bugs it inherited are listed in [#41](https://github.com/ormy-go/ormy/issues/41), worst first.

## Moving from gorm

ormy keeps gorm's API, `gorm:"..."` struct tags, interfaces and setting keys. Import the root package under the name `gorm` and the rest of your code compiles unchanged:

```sh
find . -name '*.go' -exec sed -E -i '' \
  -e 's#"gorm.io/gorm"#gorm "github.com/ormy-go/ormy"#' \
  -e 's#"gorm.io/gorm/#"github.com/ormy-go/ormy/#' \
  -e 's#"gorm.io/driver/#"github.com/ormy-go/#' \
  -e 's#"gorm.io/plugin/(dbresolver|soft_delete)"#"github.com/ormy-go/\1"#' \
  -e 's#"gorm.io/(datatypes|gen|hints)(["/])#"github.com/ormy-go/\1\2#' {} +
gofmt -w .
go mod tidy
```

On Linux, drop the `''` after `-i`. Run your tests before you deploy: a few fixes change behavior that code might rely on.

gorm's plugins import gorm.io/gorm themselves, so they need an ormy version. These have one: [dbresolver](https://github.com/ormy-go/dbresolver), [soft_delete](https://github.com/ormy-go/soft_delete), [gen](https://github.com/ormy-go/gen), [datatypes](https://github.com/ormy-go/datatypes) and [hints](https://github.com/ormy-go/hints). Run gen again after you move, so that the generated code imports ormy. If your code uses another plugin, stay on gorm for now or [open an issue](https://github.com/ormy-go/ormy/issues).

## Features

* Full-featured ORM
* Associations (has one, has many, belongs to, many to many, polymorphism, single-table inheritance)
* Hooks (before/after create/save/update/delete/find)
* Eager loading with `Preload` and `Joins`
* Transactions, nested transactions, save points, rollback to a save point
* Context, prepared statement mode, dry run mode
* Batch insert, `FindInBatches`, find to map
* SQL builder, upsert, locking, optimizer/index/comment hints, named arguments, SQL expressions in search, update and create
* Composite primary keys
* Auto migrations
* Logger
* Extendable plugin API
* Every feature comes with tests

## Documentation

The API is gorm's, so the guides at [gorm.io](https://gorm.io) apply once you change the import paths.

For development or tests, pass `ormy.WithQueryCounter(ctx)` to `db.WithContext`.
The logger warns once when the same query shape runs for the eleventh time
within that context. Different values for SQL placeholders share a count.
Use `ormy.WithQueryCounterConfig` to set a different threshold or record warnings
in a test.

### Finding a query's caller

Set `QueryComments: true` in `ormy.Config` to append a [sqlcommenter](https://google.github.io/sqlcommenter/spec/)
comment such as `/*caller='app%2Fusers.go%3A42'*/` to SQL sent to the database.
The URL-encoded value is the source path and line reported by the logger.
The option defaults to off because database logs may expose full build paths.
With `PrepareStmt`, identical SQL from different call sites uses separate cache entries.

Dry runs, query counts and the application logger still use the original SQL.
Statements containing `/*`, `--` or (on MySQL) `#` are left alone, even inside string literals.
SQL Server procedure names are passed through unchanged so the driver can bind arguments.
PostgreSQL and MySQL group these queries across callers. Aggregated statistics
can show a single example or omit the comment, so use individual query logs for attribution.

### Catching SQL injection

`ormyvet` reports SQL that isn't a constant string in calls such as `Raw`, `Where`, `Order` and `First`. It checks code that uses ormy or gorm:

```sh
go install github.com/ormy-go/ormy/cmd/ormyvet@latest
go vet -vettool=$(which ormyvet) ./...
```

```go
db.Raw("SELECT * FROM users WHERE name = ?", name) // fine
db.Raw("SELECT * FROM users WHERE name = '" + name + "'") // reported
db.First(&user, id) // reported when id is a string: it runs as SQL unless it is a number
db.Order(column) //ormyvet:ignore column comes from an allowlist
```

The comment goes on the line of the SQL argument, or alone on the line above it. `ormyvet` looks at arguments of a string type only: it doesn't see SQL inside a `[]string`, an `interface{}` variable or a `clause.Expr{SQL: ...}` literal.

## Contributing

Issues and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to run the tests and open a pull request, and [SECURITY.md](SECURITY.md) how to report a vulnerability privately. Issues labeled [good first issue](https://github.com/ormy-go/ormy/labels/good%20first%20issue) are a good place to start.

## License

Released under the [MIT License](LICENSE). The original gorm code is © Jinzhu, 2013 onward.

The ormy gopher is based on the Go gopher by Renee French, licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/); see [assets/logo](assets/logo).
