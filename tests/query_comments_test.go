package tests_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/ormy-go/ormy"
	"github.com/ormy-go/ormy/utils/tests"
)

func TestQueryComments(t *testing.T) {
	pool, err := DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	rec := &wrapperConnPool{db: pool}
	db := DB.WithContext(t.Context())
	db.Statement.ConnPool = rec
	var n int
	if err := db.Raw("SELECT 1").Row().Scan(&n); err != nil {
		t.Fatal(err)
	}
	if len(rec.got) != 1 || rec.got[0] != "SELECT 1" {
		t.Fatalf("unexpected default SQL: %v", rec.got)
	}

	db.Config.QueryComments = true
	for _, query := range []string{"SELECT 1 /*hint*/", "SELECT 1 -- existing"} {
		if err := db.Raw(query).Row().Scan(&n); err != nil {
			t.Fatal(err)
		}
		if got := rec.got[len(rec.got)-1]; got != query {
			t.Fatalf("changed existing comment: %s", got)
		}
	}

	rec.got = nil
	_, _, line, _ := runtime.Caller(0)
	if err := db.Raw("SELECT 1").Row().Scan(&n); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(rec.got[0], fmt.Sprintf("query_comments_test.go%%3A%d'*/", line+1)) {
		t.Fatalf("wrong caller: %s", rec.got[0])
	}

	// A natural key exercises the SQL Server create path without OUTPUT.
	lang := tests.Language{Code: "qc70", Name: "query-comments"}
	if err := db.Create(&lang).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { DB.Delete(&lang) })

	user := tests.User{Name: "query-comments"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { DB.Unscoped().Delete(&user) })
	if err := db.Model(&user).Update("name", "updated").Error; err != nil {
		t.Fatal(err)
	}
	sub := db.Model(&tests.User{}).Select("id").Where("id = ?", user.ID)
	if err := db.Where("id IN (?)", sub).Find(&[]tests.User{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE users SET name = ? WHERE id = ?", "raw", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&user).Error; err != nil {
		t.Fatal(err)
	}
	if len(rec.got) < 7 {
		t.Fatalf("missing queries: %v", rec.got)
	}
	for _, query := range rec.got {
		if strings.Count(query, "/*caller='") != 1 || !strings.Contains(query, "query_comments_test.go%3A") {
			t.Errorf("expected one caller comment: %s", query)
		}
	}
}

func TestQueryCommentsPreparedStatements(t *testing.T) {
	pool, err := DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	prepared := ormy.NewPreparedStmtDB(pool, 10, 0)
	t.Cleanup(prepared.Close)
	var warnings []ormy.RepeatedQuery
	db := DB.WithContext(ormy.WithQueryCounterConfig(t.Context(), ormy.QueryCounterConfig{
		Threshold: 1,
		OnWarning: func(w ormy.RepeatedQuery) { warnings = append(warnings, w) },
	}))
	db.Config.QueryComments = true
	db.Statement.ConnPool = prepared
	for range 2 {
		if err := db.Raw("SELECT 1").Row().Scan(new(int)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Raw("SELECT 1").Row().Scan(new(int)); err != nil {
		t.Fatal(err)
	}
	if keys := prepared.Stmts.Keys(); len(keys) != 2 {
		t.Fatalf("expected one entry per call site, got %v", keys)
	}
	if len(warnings) != 1 || warnings[0].SQL != "SELECT 1" {
		t.Fatalf("unexpected repeated-query warnings: %v", warnings)
	}
}
