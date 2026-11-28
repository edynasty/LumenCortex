// Read only the named Go files. The caller intersects these declarations with
// go test -list; this tool does not decide build constraints or test signatures.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

func main() {
	if len(os.Args) < 3 || os.Args[1] != "--" {
		fmt.Fprintln(os.Stderr, "usage: go run test-names.go -- file_test.go ...")
		os.Exit(2)
	}
	for _, path := range os.Args[2:] { // go run passes the -- separator through
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name == "TestMain" {
				continue
			}
			suffix, ok := strings.CutPrefix(fn.Name.Name, "Test")
			if r, _ := utf8.DecodeRuneInString(suffix); ok && !unicode.IsLower(r) {
				fmt.Println(fn.Name.Name)
			}
		}
	}
}
