package ormy

import (
	"net/url"
	"strings"

	"github.com/ormy-go/ormy/utils"
)

// SQLForExecution returns the SQL to pass to the connection pool. Adding the
// comment here keeps subqueries and repeated-query counting independent of it.
func (stmt *Statement) SQLForExecution() string {
	query := stmt.SQL.String()
	if !stmt.QueryComments || query == "" || strings.Contains(query, "/*") || strings.Contains(query, "--") {
		return query
	}
	switch stmt.Name() {
	case "mysql":
		if strings.Contains(query, "#") {
			return query
		}
	case "sqlserver":
		// go-mssqldb treats bare procedure names as RPC calls. A comment
		// turns them into SQL text and changes how parameters are sent.
		if i := strings.IndexAny(query, "[ \t\r\n;("); i < 0 || query[i] == '[' {
			return query
		}
	}
	return appendCaller(query, utils.FileWithLineNum())
}

func appendCaller(query, caller string) string {
	if caller == "" {
		return query
	}
	// sqlcommenter uses percent encoding for spaces as well as delimiters.
	encoded := strings.ReplaceAll(url.QueryEscape(caller), "+", "%20")
	return query + " /*caller='" + encoded + "'*/"
}
