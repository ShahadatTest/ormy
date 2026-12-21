package a

import (
	"context"
	"fmt"

	"github.com/ormy-go/ormy"
	"gorm.io/gorm"
)

const (
	table = "users"
	query = "SELECT * FROM " + table
)

type user struct{ Name string }

type repo struct{ *ormy.DB }

type sqlText string

func constant(db *ormy.DB, name string) {
	db.Raw("SELECT * FROM users WHERE name = ?", name)
	db.Raw(query+" WHERE name = ?", name)
	db.Where(user{Name: name}).Where(map[string]interface{}{"name": name})
	db.Where("name = ?", name).Order("name " + "DESC")
	db.Where("name = ?", fmt.Sprintf("%s!", name))
	db.First(&user{}, "name = ?", name)
	db.First(&user{}, 1)
	db.Preload(name)
	db.Update(name, 1)
}

func reported(db *ormy.DB, name, dir string) {
	db.Raw(fmt.Sprintf("SELECT * FROM users WHERE name = '%s'", name)) // want `SQL passed to Raw is not a constant string`
	db.Exec("DELETE FROM users WHERE name = '" + name + "'")           // want `SQL passed to Exec`
	db.Order("created_at " + dir)                                      // want `SQL passed to Order`
	db.Where(name).                                                    // want `SQL passed to Where`
										Order(dir) // want `SQL passed to Order`
	db.First(&user{}, name)               // want `SQL passed to First`
	db.Preload("Orders", "state = "+name) // want `SQL passed to Preload`
	db.Where(sqlText(name))               // want `SQL passed to Where`
	repo{db}.Where("name = " + name)      // want `SQL passed to Where`
	db.Where("a = ?", ormy.Expr(name))    // want `SQL passed to Expr`
	(&gorm.DB{}).Where("name = '" + name) // want `SQL passed to Where`
}

func generics(ctx context.Context, db *ormy.DB, name string) {
	ormy.G[user](db).Exec(ctx, "DELETE FROM users WHERE name = ?", name)
	ormy.G[user](db).First(ctx)
	ormy.G[user](db).Exec(ctx, "DELETE FROM "+name)     // want `SQL passed to Exec`
	ormy.G[user](db).Where("name = " + name).First(ctx) // want `SQL passed to Where`
	ormy.G[user](db).Count(ctx, name)                   // want `SQL passed to Count`
}

func ignored(db *ormy.DB, column string) {
	db.Order(column) //ormyvet:ignore column comes from an allowlist
	db.Order(column) // want `SQL passed to Order`

	//ormyvet:ignore
	db.Order(column)
	db.Order(column) // want `SQL passed to Order`

	//ormyvet:ignored is not the directive
	db.Order(column) // want `SQL passed to Order`
}

type other struct{}

func (other) Where(query string) {}

func unrelated(name string) {
	other{}.Where(name)
}
