package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var verb = regexp.MustCompile(`%[a-z]`)

func TestLanguagesMatch(t *testing.T) {
	for k, text := range es {
		other, ok := en[k]
		if !ok {
			t.Errorf("%s is not in English", k)
		}
		if text == "" || other == "" {
			t.Errorf("%s is empty", k)
		}
		if a, b := verb.FindAllString(text, -1), verb.FindAllString(other, -1); !slices.Equal(a, b) {
			t.Errorf("%s has arguments %v in Spanish and %v in English", k, a, b)
		}
	}
	for k := range en {
		if _, ok := es[k]; !ok {
			t.Errorf("%s is not in Spanish", k)
		}
	}
}

// TestKeysUsed reads the source of the interface: every key passed to T or t, or written in
// a value of type i18n.Key, must exist, and every key of the catalogue must be used.
func TestKeysUsed(t *testing.T) {
	files, err := filepath.Glob("../ui/*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no source files", err)
	}
	used := map[Key]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		// Any literal that is a key counts as used; those that must be keys are checked.
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if k, ok := literal(n); ok && es[k] != "" {
					used[k] = true
				}
			case *ast.CallExpr:
				if f, ok := n.Fun.(*ast.SelectorExpr); ok && (f.Sel.Name == "T" || f.Sel.Name == "t") && len(n.Args) > 0 {
					check(t, fset, n.Args[0])
				}
			case *ast.CompositeLit:
				if m, ok := n.Type.(*ast.MapType); ok && isKey(m.Value) {
					for _, e := range n.Elts {
						check(t, fset, e.(*ast.KeyValueExpr).Value)
					}
				}
			}
			return true
		})
	}
	for k := range es {
		if !used[k] {
			t.Errorf("%s is never used", k)
		}
	}
}

func literal(e ast.Expr) (Key, bool) {
	b, ok := e.(*ast.BasicLit)
	if !ok || b.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(b.Value)
	return Key(s), err == nil
}

func isKey(e ast.Expr) bool {
	s, ok := e.(*ast.SelectorExpr)
	return ok && s.Sel.Name == "Key"
}

func check(t *testing.T, fset *token.FileSet, e ast.Expr) {
	if k, ok := literal(e); ok && es[k] == "" {
		t.Errorf("%s: unknown key %q", fset.Position(e.Pos()), k)
	}
}

func TestResolve(t *testing.T) {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"} {
		t.Setenv(name, "")
	}
	for _, c := range []struct {
		setting, lang, list string
		want                Lang
	}{
		{"es", "en_US.UTF-8", "", Spanish},
		{"en", "es_ES.UTF-8", "", English},
		{"", "es_ES.UTF-8", "", Spanish},
		{"", "es", "", Spanish},
		{"", "fr_FR.UTF-8", "", English},
		{"", "fr_FR.UTF-8", "fr:es", Spanish},
		{"", "C.UTF-8", "es", English},
		{"", "", "", English},
		{"xx", "es_ES", "", Spanish},
	} {
		os.Setenv("LANG", c.lang)
		os.Setenv("LANGUAGE", c.list)
		if got := Resolve(c.setting); got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}

func TestT(t *testing.T) {
	if got := Spanish.T("model.download", "600 MB"); got != "Descargar 600 MB" {
		t.Error(got)
	}
	if got := English.T("no.such_key"); got != "no.such_key" {
		t.Error(got)
	}
}
