// Package csharp builds the static view of a C# code base: its functions, the
// calls between them, and the string constants route templates are built from.
//
// C# calls rarely name their target. `_books.Find(id)` goes through a field whose
// type is an interface, implemented by a class in another project and wired up by
// dependency injection. Matching on the method name alone would link unrelated
// code, so the package indexes every type first and resolves the receiver of each
// call. A call that cannot be resolved is left out rather than guessed.
package csharp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/csharp"
)

// Project is the cross-file index of a set of C# files.
type Project struct {
	Files []*File
	Types []*Type

	methods       []*Method
	typesByName   map[string][]*Type
	methodsByName map[string][]*Method
	extensions    map[string][]*Method
	byNode        map[nodeKey]*Method
	typeByNode    map[nodeKey]*Type
	globalUsings  []string
	registrations map[*Type][]*Type // service type -> implementations, from DI calls
	closures      map[*Type][]*Type
}

// File is one parsed source file.
type File struct {
	Path   string
	Source []byte
	Root   *sitter.Node

	usings  []string
	statics []string
	aliases map[string]string
	locals  map[string][]*local
	program *Type // holds top-level statements; nil when the file has none
}

// Text returns the source of a node.
func (f *File) Text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Content(f.Source)
}

// Scope is the lexical context a name is resolved in.
type Scope struct {
	File      *File
	Namespace string
	Type      *Type
}

// Decl is one declaration of a type; partial types have several.
type Decl struct {
	File *File
	Node *sitter.Node
}

// Type is a class, record, struct or interface declared in the project.
type Type struct {
	ID        string // Namespace.Outer.Name
	Name      string
	Namespace string
	Interface bool
	Outer     *Type
	Decls     []Decl

	params  []string // generic parameter names
	bases   []*typeRef
	members map[string]*typeRef
	consts  map[string]constant
	methods []*Method
}

// Methods returns the methods and constructors declared by the type itself.
func (t *Type) Methods() []*Method { return t.methods }

// HasModifier reports whether any declaration of the type carries the modifier.
func (t *Type) HasModifier(name string) bool {
	for _, d := range t.Decls {
		if hasModifier(d.File, d.Node, name) {
			return true
		}
	}
	return false
}

// Generic reports whether the type has type parameters.
func (t *Type) Generic() bool { return len(t.params) > 0 }

type param struct {
	name     string
	typ      *typeRef
	optional bool
	variadic bool
	receiver bool // the `this` parameter of an extension method
}

// Method is anything with a body that shows up as a function in the graph:
// methods, constructors, local functions, top-level statements and the lambdas
// passed to minimal-API route registrations.
type Method struct {
	ID   string
	Name string
	Type *Type
	File *File
	Node *sitter.Node

	StartLine int
	EndLine   int

	scope       Scope
	params      []param
	returns     *typeRef
	hasBody     bool
	generic     bool
	constructor bool
	local       bool
	depth       int
	baseID      string
}

// HasModifier reports whether the method is declared with the modifier.
func (m *Method) HasModifier(name string) bool { return hasModifier(m.File, m.Node, name) }

// Generic reports whether the method has type parameters.
func (m *Method) Generic() bool { return m.generic }

// Constructor reports whether the method is a constructor.
func (m *Method) Constructor() bool { return m.constructor }

// Scope is the context names inside the method are resolved in.
func (m *Method) Scope() Scope { return m.scope }

// SameSignature reports whether two methods have the same name and parameters,
// which is how an override is matched to what it overrides.
func (m *Method) SameSignature(o *Method) bool {
	return m.Name == o.Name && m.signature() == o.signature()
}

func (m *Method) signature() string {
	names := make([]string, len(m.params))
	for i, p := range m.params {
		names[i] = p.typ.String()
	}
	return "(" + strings.Join(names, ",") + ")"
}

// accepts reports whether the method can be called with argc arguments. An
// extension method called on its receiver has one parameter filled already.
func (m *Method) accepts(argc int, onReceiver bool) bool {
	params := m.params
	if onReceiver && len(params) > 0 && params[0].receiver {
		params = params[1:]
	}
	required, limit := 0, len(params)
	for _, p := range params {
		if p.variadic {
			limit = 1 << 30
		} else if !p.optional {
			required++
		}
	}
	return argc >= required && argc <= limit
}

type constant struct {
	scope Scope
	node  *sitter.Node
}

type nodeKey struct {
	file       *File
	start, end uint32
	kind       string
}

func keyOf(f *File, n *sitter.Node) nodeKey {
	return nodeKey{f, n.StartByte(), n.EndByte(), n.Type()}
}

// Load parses the .cs files among files and indexes them. Files that cannot be
// read or parsed are skipped.
func Load(files []string) *Project {
	p := &Project{
		typesByName:   make(map[string][]*Type),
		methodsByName: make(map[string][]*Method),
		extensions:    make(map[string][]*Method),
		byNode:        make(map[nodeKey]*Method),
		typeByNode:    make(map[nodeKey]*Type),
		registrations: make(map[*Type][]*Type),
		closures:      make(map[*Type][]*Type),
	}

	parser := sitter.NewParser()
	defer parser.Close()
	parser.SetLanguage(csharp.GetLanguage())

	for _, path := range files {
		if !strings.EqualFold(filepath.Ext(path), ".cs") {
			continue
		}
		source, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		tree, err := parser.ParseCtx(context.Background(), nil, source)
		if err != nil || tree == nil {
			continue
		}
		f := &File{Path: path, Source: source, Root: tree.RootNode(), aliases: make(map[string]string), locals: make(map[string][]*local)}
		p.Files = append(p.Files, f)
		p.collectDeclarations(f, f.Root, "", nil)
		p.collectTopLevel(f)
	}

	p.assignIDs()
	for _, f := range p.Files {
		f.collectLocals(f.Root, p.fileScope(f), f.Root, f.Root, p)
	}
	p.collectRegistrations()
	return p
}

func (p *Project) fileScope(f *File) Scope { return Scope{File: f, Type: f.program} }

// collectDeclarations indexes the namespaces, usings and types below node.
func (p *Project) collectDeclarations(f *File, node *sitter.Node, namespace string, outer *Type) {
	for i := 0; i < int(node.NamedChildCount()); i++ {
		child := node.NamedChild(i)
		switch child.Type() {
		case "using_directive":
			p.collectUsing(f, child)
		case "file_scoped_namespace_declaration":
			// The types that follow are siblings of this node, not children.
			namespace = f.Text(child.ChildByFieldName("name"))
		case "namespace_declaration":
			if body := child.ChildByFieldName("body"); body != nil {
				p.collectDeclarations(f, body, join(namespace, f.Text(child.ChildByFieldName("name"))), outer)
			}
		case "class_declaration", "record_declaration", "struct_declaration", "record_struct_declaration", "interface_declaration":
			p.collectType(f, child, namespace, outer)
		case "preproc_if", "preproc_else", "preproc_elif", "preproc_region", "declaration":
			p.collectDeclarations(f, child, namespace, outer)
		}
	}
}

var usingPattern = regexp.MustCompile(`^(global\s+)?using\s+(static\s+)?(?:(\w+)\s*=\s*)?(?:global::)?([^;]+);`)

func (p *Project) collectUsing(f *File, node *sitter.Node) {
	m := usingPattern.FindStringSubmatch(f.Text(node))
	if m == nil {
		return
	}
	target := strings.TrimSpace(m[4])
	switch {
	case m[3] != "":
		f.aliases[m[3]] = target
	case m[2] != "":
		f.statics = append(f.statics, target)
	case m[1] != "":
		p.globalUsings = append(p.globalUsings, target)
	default:
		f.usings = append(f.usings, target)
	}
}

func (p *Project) collectType(f *File, node *sitter.Node, namespace string, outer *Type) {
	name := f.Text(node.ChildByFieldName("name"))
	if name == "" {
		return
	}
	id := join(namespace, name)
	if outer != nil {
		id = outer.ID + "." + name
	}
	params := typeParameters(f, node)

	var t *Type
	if hasModifier(f, node, "partial") {
		for _, other := range p.typesByName[name] {
			if other.ID == id && len(other.params) == len(params) && other.HasModifier("partial") {
				t = other
			}
		}
	}
	if t == nil {
		t = &Type{
			ID: id, Name: name, Namespace: namespace, Outer: outer, params: params,
			Interface: node.Type() == "interface_declaration",
			members:   make(map[string]*typeRef),
			consts:    make(map[string]constant),
		}
		p.Types = append(p.Types, t)
		p.typesByName[name] = append(p.typesByName[name], t)
	}
	t.Decls = append(t.Decls, Decl{f, node})
	p.typeByNode[keyOf(f, node)] = t
	scope := Scope{File: f, Namespace: namespace, Type: t}

	for i := 0; i < int(node.NamedChildCount()); i++ {
		child := node.NamedChild(i)
		switch child.Type() {
		case "base_list":
			for j := 0; j < int(child.NamedChildCount()); j++ {
				base := child.NamedChild(j)
				if base.Type() == "primary_constructor_base_type" {
					base = base.NamedChild(0)
				}
				if ref := newTypeRef(base, scope); ref != nil {
					t.bases = append(t.bases, ref)
				}
			}
		case "parameter_list":
			// Primary constructor: parameters are visible in the whole type, and
			// become properties on records.
			for _, prm := range parameters(child, scope) {
				t.members[prm.name] = prm.typ
			}
		}
	}

	if body := node.ChildByFieldName("body"); body != nil {
		p.collectMembers(f, body, scope)
		p.collectDeclarations(f, body, namespace, t)
	}
}

func (p *Project) collectMembers(f *File, body *sitter.Node, scope Scope) {
	t := scope.Type
	for i := 0; i < int(body.NamedChildCount()); i++ {
		member := body.NamedChild(i)
		switch member.Type() {
		case "field_declaration":
			decl := childOfType(member, "variable_declaration")
			if decl == nil {
				continue
			}
			ref := newTypeRef(decl.ChildByFieldName("type"), scope)
			readable := hasModifier(f, member, "const") || hasModifier(f, member, "readonly")
			for _, v := range childrenOfType(decl, "variable_declarator") {
				name := f.Text(v.ChildByFieldName("name"))
				t.members[name] = ref
				if value := initializer(v); value != nil && readable {
					t.consts[name] = constant{scope, value}
				}
			}
		case "property_declaration":
			name := f.Text(member.ChildByFieldName("name"))
			t.members[name] = newTypeRef(member.ChildByFieldName("type"), scope)
			if value := member.ChildByFieldName("value"); value != nil && !strings.Contains(f.Text(member.ChildByFieldName("accessors")), "set") {
				if value.Type() == "arrow_expression_clause" {
					value = value.NamedChild(0)
				}
				if value != nil {
					t.consts[name] = constant{scope, value}
				}
			}
		case "method_declaration", "constructor_declaration":
			name := f.Text(member.ChildByFieldName("name"))
			m := p.addMethod(f, member, name, t.ID+"."+name, scope, 0)
			m.constructor = member.Type() == "constructor_declaration"
			m.returns = newTypeRef(member.ChildByFieldName("returns"), scope)
			t.methods = append(t.methods, m)
			if m.isExtension() {
				p.extensions[name] = append(p.extensions[name], m)
			}
			p.collectNested(f, member, m)
		case "preproc_if", "preproc_else", "preproc_elif", "preproc_region":
			p.collectMembers(f, member, scope)
		}
	}
}

func (m *Method) isExtension() bool { return len(m.params) > 0 && m.params[0].receiver }

func (p *Project) addMethod(f *File, node *sitter.Node, name, id string, scope Scope, depth int) *Method {
	m := &Method{
		Name: name, Type: scope.Type, File: f, Node: node, scope: scope, depth: depth, baseID: id,
		StartLine: line(node), EndLine: int(node.EndPoint().Row) + 1,
		hasBody: node.ChildByFieldName("body") != nil,
		generic: len(typeParameters(f, node)) > 0,
		params:  parameters(node.ChildByFieldName("parameters"), scope),
	}
	p.methods = append(p.methods, m)
	p.methodsByName[name] = append(p.methodsByName[name], m)
	p.byNode[keyOf(f, node)] = m
	return m
}

// collectTopLevel turns the top-level statements of a file into Program.Main.
func (p *Project) collectTopLevel(f *File) {
	statements := childrenOfType(f.Root, "global_statement")
	if len(statements) == 0 {
		return
	}
	f.program = &Type{ID: "Program", Name: "Program", members: map[string]*typeRef{}, consts: map[string]constant{}}
	scope := p.fileScope(f)
	main := p.addMethod(f, statements[0], "Main", "Program.Main", scope, 0)
	main.hasBody = true
	main.EndLine = int(statements[len(statements)-1].EndPoint().Row) + 1
	for _, s := range statements {
		p.collectNested(f, s, main)
	}
}

// collectNested indexes local functions and route handler lambdas below node.
func (p *Project) collectNested(f *File, node *sitter.Node, parent *Method) {
	for i := 0; i < int(node.NamedChildCount()); i++ {
		child := node.NamedChild(i)
		owner := parent
		switch {
		case child.Type() == "local_function_statement":
			name := f.Text(child.ChildByFieldName("name"))
			prefix := parent.baseID
			if parent.Node.Type() == "global_statement" {
				prefix = "Program"
			}
			owner = p.addMethod(f, child, name, prefix+"."+name, parent.scope, parent.depth+1)
			owner.local = true
			owner.returns = newTypeRef(child.ChildByFieldName("type"), parent.scope)
		case node.Type() == "argument" && isLambda(child):
			if verb := routeCallOf(f, node); verb != "" {
				name := fmt.Sprintf("%s:%d", verb, line(child))
				owner = p.addMethod(f, child, name, parent.baseID+"."+name, parent.scope, parent.depth+1)
				owner.local = true
			}
		}
		p.collectNested(f, child, owner)
	}
}

// RouteCalls are the minimal-API methods that register a handler for a route.
var RouteCalls = map[string]bool{
	"MapGet": true, "MapPost": true, "MapPut": true, "MapDelete": true,
	"MapPatch": true, "MapMethods": true, "Map": true,
}

// routeCallOf names the route registration an argument belongs to, or "".
func routeCallOf(f *File, argument *sitter.Node) string {
	list := argument.Parent()
	if list == nil || list.Type() != "argument_list" || list.NamedChildCount() < 2 {
		return ""
	}
	call := list.Parent()
	if call == nil || call.Type() != "invocation_expression" {
		return ""
	}
	_, name := splitCall(call.ChildByFieldName("function"))
	if text := simpleName(f, name); RouteCalls[text] {
		return text
	}
	return ""
}

func isLambda(n *sitter.Node) bool {
	return n.Type() == "lambda_expression" || n.Type() == "anonymous_method_expression"
}

// assignIDs gives every function a unique graph ID. The graph is keyed by ID, so
// overloads, and the Program class that every web project has, would otherwise
// replace one another. The plain name is kept whenever it is unambiguous.
func (p *Project) assignIDs() {
	groups := make(map[string][]*Method)
	for _, m := range p.methods {
		if m.hasBody {
			m.ID = m.baseID
			groups[m.ID] = append(groups[m.ID], m)
		}
	}
	regroup := func(suffix func(*Method) string) {
		next := make(map[string][]*Method)
		for _, group := range groups {
			// A suffix every member shares would not tell them apart.
			distinct := make(map[string]bool)
			for _, m := range group {
				distinct[suffix(m)] = true
			}
			for _, m := range group {
				if len(distinct) > 1 {
					m.ID += suffix(m)
				}
				next[m.ID] = append(next[m.ID], m)
			}
		}
		groups = next
	}
	regroup((*Method).signature)
	regroup(func(m *Method) string {
		return "@" + filepath.Base(filepath.Dir(m.File.Path)) + "/" + filepath.Base(m.File.Path)
	})
	regroup(func(m *Method) string { return fmt.Sprintf(":%d", m.StartLine) })
}

// Functions returns every function with a body, innermost first within a file, so
// that the first one spanning a line is the one that contains it.
func (p *Project) Functions() []*Method {
	var out []*Method
	for _, m := range p.methods {
		if m.hasBody {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if sa, sb := a.EndLine-a.StartLine, b.EndLine-b.StartLine; sa != sb {
			return sa < sb
		}
		return a.depth > b.depth
	})
	return out
}

// FunctionAt returns the function declared by exactly this node.
func (p *Project) FunctionAt(f *File, n *sitter.Node) *Method { return p.byNode[keyOf(f, n)] }

func parameters(list *sitter.Node, scope Scope) []param {
	if list == nil {
		return nil
	}
	f := scope.File
	if list.Type() == "implicit_parameter" {
		return []param{{name: f.Text(list)}}
	}
	var out []param
	for _, node := range childrenOfType(list, "parameter") {
		text := f.Text(node)
		p := param{
			name:     f.Text(node.ChildByFieldName("name")),
			typ:      newTypeRef(node.ChildByFieldName("type"), scope),
			receiver: hasModifier(f, node, "this"),
			variadic: hasModifier(f, node, "params"),
		}
		if name := node.ChildByFieldName("name"); name != nil {
			p.optional = strings.Contains(text[name.EndByte()-node.StartByte():], "=")
		}
		out = append(out, p)
	}
	// The grammar puts `params T[] rest` directly in the list, without a node.
	if name := list.ChildByFieldName("name"); name != nil {
		out = append(out, param{name: f.Text(name), typ: newTypeRef(list.ChildByFieldName("type"), scope), variadic: true})
	}
	return out
}

func typeParameters(f *File, node *sitter.Node) []string {
	list := childOfType(node, "type_parameter_list")
	if list == nil {
		return nil
	}
	var names []string
	for _, t := range childrenOfType(list, "type_parameter") {
		names = append(names, f.Text(t.ChildByFieldName("name")))
	}
	return names
}

func hasModifier(f *File, node *sitter.Node, name string) bool {
	for _, m := range childrenOfType(node, "modifier") {
		if f.Text(m) == name {
			return true
		}
	}
	return false
}

// initializer returns the value of a variable declarator.
func initializer(declarator *sitter.Node) *sitter.Node {
	n := int(declarator.NamedChildCount())
	if n < 2 {
		return nil
	}
	return declarator.NamedChild(n - 1)
}

func childOfType(node *sitter.Node, kind string) *sitter.Node {
	for i := 0; i < int(node.NamedChildCount()); i++ {
		if c := node.NamedChild(i); c.Type() == kind {
			return c
		}
	}
	return nil
}

func childrenOfType(node *sitter.Node, kind string) []*sitter.Node {
	var out []*sitter.Node
	for i := 0; i < int(node.NamedChildCount()); i++ {
		if c := node.NamedChild(i); c.Type() == kind {
			out = append(out, c)
		}
	}
	return out
}

func line(n *sitter.Node) int { return int(n.StartPoint().Row) + 1 }

func join(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}
