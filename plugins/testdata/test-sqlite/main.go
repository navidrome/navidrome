// Test SQLite plugin for Navidrome plugin system integration tests.
// Build with: tinygo build -o ../test-sqlite.wasm -target wasip1 -buildmode=c-shared .
package main

import (
	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

type testSQLiteInput struct {
	Operation  string   `json:"operation"` // "exec", "query" or "migrate"
	Query      string   `json:"query"`
	Args       []any    `json:"args"`
	Migrations []string `json:"migrations"`
}

type testSQLiteOutput struct {
	RowsAffected int64    `json:"rowsAffected,omitempty"`
	LastInsertID int64    `json:"lastInsertId,omitempty"`
	Columns      []string `json:"columns,omitempty"`
	Rows         [][]any  `json:"rows,omitempty"`
	Error        string   `json:"error,omitempty"`
}

//go:wasmexport nd_test_sqlite
func ndTestSQLite() int32 {
	var input testSQLiteInput
	var out testSQLiteOutput
	err := pdk.InputJSON(&input)
	if err == nil {
		switch input.Operation {
		case "exec":
			out.RowsAffected, out.LastInsertID, err = host.SQLiteExec(input.Query, input.Args)
		case "query":
			out.Columns, out.Rows, err = host.SQLiteQuery(input.Query, input.Args)
		case "migrate":
			err = host.SQLiteMigrate(input.Migrations)
		default:
			out.Error = "unknown operation: " + input.Operation
		}
	}
	if err != nil {
		out.Error = err.Error()
	}
	_ = pdk.OutputJSON(out)
	return 0
}

func main() {}
