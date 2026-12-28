//go:build ignore

// 找出所有直接碰用户表的代码和数据库脚本，输出：种类、文件、函数、内容指纹。
// 用法：go run tools/partner/user_scan.go <backend 目录>
// 认得：写在字面里的 users；Ent 的 User 客户端和所有指向用户表的关系；ent/user 字段和 predicate.User；同一个包里用到上面这些常量的函数。
// 认不出：运行时拼出来的表名，跨包传来的语句，只负责转发查询的上层函数。这些靠 Review 和按站隔离的测试。
package main

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	sqlUsers       = regexp.MustCompile(`(?is)(\b(from|join|update|into|table|using|only)\s+(only\s+)?(public\.)?"?users"?\b|,\s*(public\.)?"?users"?\s+(as\s+)?[a-z]\w*\b)`)
	migrationUsers = regexp.MustCompile(`(?i)\b(\w+_)?users(_\w+)?\b`) // 提到用户表、它的索引或约束就算，宁可多报
	schemaEdges    = regexp.MustCompile(`edge\.(?:To|From)\(\s*"(\w+)",\s*User\.Type\b`)
	entEdges       = map[string]bool{} // 指向用户表的关系名，从 ent/schema 读出来，去掉下划线
	entCalls       = map[string]bool{}
)

func init() {
	for _, name := range strings.Fields("Query Get GetX Create CreateBulk MapCreateBulk Update UpdateOne UpdateOneID Delete DeleteOne DeleteOneID") {
		entCalls[name] = true
	}
}

func fingerprint(text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%x", sum[:6])
}

func kinds(node ast.Node, packages map[string]string, shared map[string]bool) []string {
	found, usesShared := map[string]bool{}, false
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			usesShared = usesShared || shared[x.Name]
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if text, err := strconv.Unquote(x.Value); err == nil && sqlUsers.MatchString(text) {
					found["sql"] = true
				}
			}
		case *ast.CallExpr:
			call, ok := x.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			// h.Admin.User.Create 这类是后台处理器，不是数据库客户端。
			if inner, ok := call.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "User" && entCalls[call.Sel.Name] && !isAdminHandler(inner.X) {
				found["ent"] = true
			}
			if isUserEdge(call.Sel.Name) {
				found["ent"] = true
			}
		case *ast.SelectorExpr:
			ident, ok := x.X.(*ast.Ident)
			// 只按名字认。局部变量和包重名时会多报一条，人工标一次就行；要去掉它就可能漏报，不值得。
			if ok && (packages[ident.Name] == "user" || packages[ident.Name] == "predicate" && x.Sel.Name == "User") {
				found["ent"] = true
			}
		}
		return true
	})
	if len(found) == 0 && usesShared {
		found["ref"] = true
	}
	var list []string
	for kind := range found {
		list = append(list, kind)
	}
	sort.Strings(list)
	return list
}

// isUserEdge 认得 Ent 按关系名生成的方法：QueryX、WithX、HasX、HasXWith、ByX、ByXField、ByXCount。
func isUserEdge(method string) bool {
	for _, prefix := range []string{"Query", "With", "Has", "By"} {
		if name, ok := strings.CutPrefix(method, prefix); ok {
			for _, suffix := range []string{"", "With", "Field", "Count"} {
				if entEdges[strings.ToLower(strings.TrimSuffix(name, suffix))] {
					return true
				}
			}
		}
	}
	return false
}

func loadEdges(dir string) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	for _, path := range files {
		text, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for _, match := range schemaEdges.FindAllStringSubmatch(string(text), -1) {
			entEdges[strings.ReplaceAll(strings.ToLower(match[1]), "_", "")] = true
		}
	}
	if err == nil && len(entEdges) == 0 {
		err = fmt.Errorf("%s 里没有找到指向用户表的关系", dir)
	}
	return err
}

func isAdminHandler(x ast.Expr) bool {
	selector, ok := x.(*ast.SelectorExpr)
	return ok && selector.Sel.Name == "Admin"
}

func declName(decl ast.Decl) string {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil || len(d.Recv.List) == 0 {
			return d.Name.Name
		}
		receiver := d.Recv.List[0].Type
		if star, ok := receiver.(*ast.StarExpr); ok {
			receiver = star.X
		}
		if ident, ok := receiver.(*ast.Ident); ok {
			return ident.Name + "." + d.Name.Name
		}
		return d.Name.Name
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			if value, ok := spec.(*ast.ValueSpec); ok && len(value.Names) > 0 {
				return "(常量或变量) " + value.Names[0].Name
			}
		}
	}
	return "(其他)"
}

type item struct {
	file     string
	decl     ast.Decl
	packages map[string]string // 文件里用的名字 → 真正的包，导入时改了名也认得
}

// scanPackage 一次看完同一个包的文件：查用户表的语句可能写成共用常量，用到它的函数也要列出来。
func scanPackage(root string, names []string) ([]string, error) {
	set := token.NewFileSet()
	var items []item
	for _, name := range names {
		file, err := parser.ParseFile(set, filepath.Join(root, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		packages := map[string]string{}
		for _, imported := range file.Imports {
			path, _ := strconv.Unquote(imported.Path.Value)
			for _, target := range []string{"user", "predicate"} {
				if !strings.HasSuffix(path, "/ent/"+target) {
					continue
				}
				if imported.Name != nil {
					packages[imported.Name.Name] = target
				} else {
					packages[target] = target
				}
			}
		}
		for _, decl := range file.Decls {
			items = append(items, item{name, decl, packages})
		}
	}
	shared := map[string]bool{}
	for again := true; again; { // 常量还可能由别的常量拼成，找到没有新增为止
		again = false
		for _, it := range items {
			group, ok := it.decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range group.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok || len(kinds(value, it.packages, shared)) == 0 {
					continue
				}
				for _, ident := range value.Names {
					if ident.Name != "_" && !shared[ident.Name] {
						shared[ident.Name], again = true, true
					}
				}
			}
		}
	}
	var lines []string
	for _, it := range items {
		list := kinds(it.decl, it.packages, shared)
		if len(list) == 0 {
			continue
		}
		var text strings.Builder
		if err := printer.Fprint(&text, set, it.decl); err != nil {
			return nil, err
		}
		lines = append(lines, strings.Join([]string{strings.Join(list, "+"), it.file, declName(it.decl), fingerprint(text.String())}, "\t"))
	}
	return lines, nil
}

func main() {
	root := os.Args[1]
	if err := loadEdges(filepath.Join(root, "ent", "schema")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var lines []string
	goFiles := map[string][]string{}
	for _, dir := range []string{"cmd", "internal", "migrations"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			name, _ := filepath.Rel(root, path)
			name = filepath.ToSlash(name)
			if dir == "migrations" {
				if !strings.HasSuffix(name, ".sql") {
					return nil
				}
				text, err := os.ReadFile(path)
				if err == nil && migrationUsers.Match(text) {
					lines = append(lines, strings.Join([]string{"migration", name, "-", fingerprint(string(text))}, "\t"))
				}
				return err
			}
			if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
				goFiles[filepath.Dir(name)] = append(goFiles[filepath.Dir(name)], name)
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	for _, names := range goFiles {
		found, err := scanPackage(root, names)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		lines = append(lines, found...)
	}
	sort.Strings(lines)
	fmt.Println(strings.Join(lines, "\n"))
}
