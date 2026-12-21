// Command ormyvet reports SQL built from non-constant strings in calls to ormy and gorm.
//
//	go install github.com/ormy-go/ormy/cmd/ormyvet@latest
//	go vet -vettool=$(which ormyvet) ./...
package main

import "golang.org/x/tools/go/analysis/unitchecker"

func main() { unitchecker.Main(Analyzer) }
