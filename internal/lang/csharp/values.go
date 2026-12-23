package csharp

import (
	"regexp"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// Attribute is one `[Name(args)]` on a type or method.
type Attribute struct {
	Name  string // without namespace and "Attribute" suffix
	Node  *sitter.Node
	Args  []*sitter.Node          // positional values
	Named map[string]*sitter.Node // `Name = value` and `name: value`
	Scope Scope
}

// Attributes returns the attributes of a type, over all its declarations.
func (t *Type) Attributes() []Attribute {
	var out []Attribute
	for _, d := range t.Decls {
		out = append(out, attributes(d.Node, Scope{File: d.File, Namespace: t.Namespace, Type: t})...)
	}
	return out
}

// Attributes returns the attributes of a method.
func (m *Method) Attributes() []Attribute { return attributes(m.Node, m.scope) }

func attributes(node *sitter.Node, scope Scope) []Attribute {
	f := scope.File
	var out []Attribute
	for _, list := range childrenOfType(node, "attribute_list") {
		for _, n := range childrenOfType(list, "attribute") {
			name := f.Text(n.ChildByFieldName("name"))
			name = name[strings.LastIndexAny(name, ".:")+1:]
			a := Attribute{Name: strings.TrimSuffix(name, "Attribute"), Node: n, Named: map[string]*sitter.Node{}, Scope: scope}
			if args := childOfType(n, "attribute_argument_list"); args != nil {
				for _, arg := range childrenOfType(args, "attribute_argument") {
					count := int(arg.NamedChildCount())
					if count == 0 {
						continue
					}
					value := arg.NamedChild(count - 1)
					switch {
					case count == 2: // name: value
						a.Named[f.Text(arg.NamedChild(0))] = value
					case value.Type() == "assignment_expression":
						a.Named[f.Text(value.ChildByFieldName("left"))] = value.ChildByFieldName("right")
					default:
						a.Args = append(a.Args, value)
					}
				}
			}
			out = append(out, a)
		}
	}
	return out
}

// Text evaluates a constant string expression: literals, concatenation,
// interpolation, nameof, and constants declared anywhere in the project. Parts
// that are only known at run time are rendered by unresolved.
func (p *Project) Text(n *sitter.Node, scope Scope, unresolved func(source string, line int) string) string {
	return p.text(n, scope, unresolved, 0)
}

func (p *Project) text(n *sitter.Node, scope Scope, unresolved func(string, int) string, depth int) string {
	if n == nil {
		return ""
	}
	f := scope.File
	if depth > maxDepth {
		return unresolved(f.Text(n), line(n))
	}
	switch n.Type() {
	case "string_literal":
		return unescape(strings.Trim(f.Text(n), `"`))
	case "verbatim_string_literal":
		return strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(f.Text(n), `@"`), `"`), `""`, `"`)
	case "raw_string_literal":
		return strings.TrimSpace(strings.Trim(f.Text(n), `"`))
	case "integer_literal":
		return f.Text(n)
	case "parenthesized_expression":
		return p.text(n.NamedChild(0), scope, unresolved, depth+1)
	case "binary_expression":
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if left != nil && right != nil && strings.TrimSpace(string(f.Source[left.EndByte():right.StartByte()])) == "+" {
			return p.text(left, scope, unresolved, depth+1) + p.text(right, scope, unresolved, depth+1)
		}
	case "interpolated_string_expression":
		var b strings.Builder
		for i := 0; i < int(n.NamedChildCount()); i++ {
			switch part := n.NamedChild(i); part.Type() {
			case "string_content":
				b.WriteString(braces.Replace(f.Text(part)))
			case "escape_sequence":
				b.WriteString(braces.Replace(unescape(f.Text(part))))
			case "interpolation":
				for j := 0; j < int(part.NamedChildCount()); j++ {
					if c := part.NamedChild(j); c.Type() != "interpolation_brace" {
						b.WriteString(p.text(c, scope, unresolved, depth+1))
						break
					}
				}
			}
		}
		return b.String()
	case "invocation_expression":
		if f.Text(n.ChildByFieldName("function")) == "nameof" {
			if args := argumentValues(n); len(args) == 1 {
				text := f.Text(args[0])
				return text[strings.LastIndex(text, ".")+1:]
			}
		}
	case "identifier":
		name := f.Text(n)
		if l := f.lookup(name, n.StartByte()); l != nil {
			if value := l.value(); value != nil {
				return p.text(value, l.scope, unresolved, depth+1)
			}
			break
		}
		for t := scope.Type; t != nil; t = t.Outer {
			if c, ok := p.constant(t, name); ok {
				return p.text(c.node, c.scope, unresolved, depth+1)
			}
		}
		for _, static := range f.statics {
			if c, ok := p.constant(p.resolve(&typeRef{name: static, scope: scope}), name); ok {
				return p.text(c.node, c.scope, unresolved, depth+1)
			}
		}
	case "member_access_expression":
		receiver, name := splitCall(n)
		if t := p.resolve(p.receiverType(receiver, scope, depth)); t != nil {
			if c, ok := p.constant(t, simpleName(f, name)); ok {
				return p.text(c.node, c.scope, unresolved, depth+1)
			}
		}
	}
	return unresolved(f.Text(n), line(n))
}

func (p *Project) constant(t *Type, name string) (constant, bool) {
	for _, c := range p.closure(t) {
		if value, ok := c.consts[name]; ok {
			return value, true
		}
	}
	return constant{}, false
}

var braces = strings.NewReplacer("{{", "{", "}}", "}")

var escapes = regexp.MustCompile(`\\(.)`)

// unescape handles the escapes that occur in route templates.
func unescape(s string) string { return escapes.ReplaceAllString(s, "$1") }

// Initializer returns the expression a local variable is set from and the scope
// it was written in, or nil if name is not such a variable.
func (p *Project) Initializer(n *sitter.Node, scope Scope) (*sitter.Node, Scope) {
	if l := scope.File.lookup(scope.File.Text(n), n.StartByte()); l != nil {
		return l.value(), l.scope
	}
	return nil, scope
}

// Parameter returns the position of the parameter called name in m, or -1.
func (m *Method) Parameter(name string) int {
	for i, p := range m.params {
		if p.name == name {
			return i
		}
	}
	return -1
}

// Argument returns what a call to m passes for one of its parameters, or nil.
func (p *Project) Argument(c *Call, m *Method, parameter string) *sitter.Node {
	index := m.Parameter(parameter)
	receiver := c.Receiver()
	if m.isExtension() && receiver != nil && p.resolve(p.receiverType(receiver, c.Scope, 0)) != m.Type {
		// `builder.MapBooks()` rather than `BookRoutes.MapBooks(builder)`.
		if index == 0 {
			return receiver
		}
		index--
	}
	list := c.Node.ChildByFieldName("arguments")
	if list == nil || index < 0 {
		return nil
	}
	arguments := childrenOfType(list, "argument")
	for _, a := range arguments {
		if name := a.ChildByFieldName("name"); name != nil && c.Scope.File.Text(name) == parameter {
			return a.NamedChild(int(a.NamedChildCount()) - 1)
		}
	}
	if index >= len(arguments) || arguments[index].NamedChildCount() == 0 {
		return nil
	}
	return arguments[index].NamedChild(int(arguments[index].NamedChildCount()) - 1)
}

// FunctionContaining returns the innermost function around a source line.
func (p *Project) FunctionContaining(path string, line int) *Method {
	var found *Method
	for _, m := range p.Functions() {
		if m.File.Path == path && m.StartLine <= line && line <= m.EndLine && (found == nil || m.StartLine > found.StartLine) {
			found = m
		}
	}
	return found
}

// EnclosingFunction returns the innermost function around a node.
func (p *Project) EnclosingFunction(f *File, n *sitter.Node) *Method {
	for ; n != nil; n = n.Parent() {
		if m := p.byNode[keyOf(f, n)]; m != nil {
			return m
		}
	}
	return nil
}

// Declared reports whether a value of the expression's type is declared in the
// project, as opposed to being a framework or unknown value.
func (p *Project) Declared(n *sitter.Node, scope Scope) bool {
	return p.resolve(p.receiverType(n, scope, 0)) != nil
}
