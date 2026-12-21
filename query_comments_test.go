package ormy

import (
	"strings"
	"testing"
)

func TestAppendCaller(t *testing.T) {
	const query = "SELECT 1"
	if got := appendCaller(query, ""); got != query {
		t.Fatalf("missing caller changed SQL to %q", got)
	}
	const want = "SELECT 1 /*caller='a%20b%2B%27%2A%2F%0Afile.go%3A42'*/"
	if got := appendCaller(query, "a b+'*/\nfile.go:42"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

type commentDialect struct {
	Dialector
	name string
}

func (d commentDialect) Name() string { return d.name }

func TestQueryCommentsDialectSyntax(t *testing.T) {
	for _, tc := range []struct {
		dialect, sql string
		tag          bool
	}{
		{"mysql", "SELECT 1 # existing", false},
		{"sqlserver", "dbo.get_users", false},
		{"sqlserver", "[my schema].[get users]", false},
		{"sqlserver", "dbo.[get users]", false},
		{"sqlserver", "SELECT [name] FROM #users", true},
		{"postgres", "SELECT data #>> '{name}' FROM users", true},
	} {
		stmt := &Statement{DB: &DB{Config: &Config{QueryComments: true, Dialector: commentDialect{name: tc.dialect}}}}
		stmt.SQL.WriteString(tc.sql)
		got := stmt.SQLForExecution()
		if tc.tag && !strings.HasPrefix(got, tc.sql+" /*caller='") || !tc.tag && got != tc.sql {
			t.Errorf("%s: unexpected SQL %q", tc.dialect, got)
		}
	}
}
