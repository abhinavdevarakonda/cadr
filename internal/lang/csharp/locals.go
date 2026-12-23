package csharp

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// local is a parameter or local variable and the source range it is visible in.
// Its type is either declared or taken from the expression it is set from.
type local struct {
	start, end uint32
	pos        uint32
	typ        *typeRef
	init       *sitter.Node // `x = init`
	element    bool         // `foreach (var x in init)`
	scope      Scope
}

// value is the expression a plain `x = init` declaration assigns.
func (l *local) value() *sitter.Node {
	if l.element {
		return nil
	}
	return l.init
}

// lookup returns the innermost variable called name that is visible at pos.
func (f *File) lookup(name string, pos uint32) *local {
	var best *local
	for _, l := range f.locals[name] {
		if pos < l.start || pos >= l.end || l.pos > pos {
			continue
		}
		if best == nil || l.end-l.start < best.end-best.start || l.end-l.start == best.end-best.start && l.pos > best.pos {
			best = l
		}
	}
	return best
}

// collectLocals records every variable below node. function and block are the
// nodes that parameters and variables declared here are visible in.
func (f *File) collectLocals(node *sitter.Node, scope Scope, function, block *sitter.Node, p *Project) {
	add := func(name *sitter.Node, within *sitter.Node, l local) {
		if name == nil {
			return
		}
		l.start, l.end, l.pos, l.scope = within.StartByte(), within.EndByte(), name.StartByte(), scope
		f.locals[f.Text(name)] = append(f.locals[f.Text(name)], &l)
	}

	switch node.Type() {
	case "class_declaration", "record_declaration", "struct_declaration", "record_struct_declaration", "interface_declaration":
		if t := p.typeByNode[keyOf(f, node)]; t != nil {
			scope = Scope{File: f, Namespace: t.Namespace, Type: t}
		}
		function, block = node, node
	case "method_declaration", "constructor_declaration", "local_function_statement", "lambda_expression",
		"anonymous_method_expression", "operator_declaration", "indexer_declaration":
		function, block = node, node
	case "block", "switch_section", "switch_expression_arm", "for_statement", "using_statement", "catch_clause", "accessor_declaration":
		block = node
	case "foreach_statement":
		block = node
		l := local{typ: newTypeRef(node.ChildByFieldName("type"), scope)}
		if l.typ == nil {
			l.init, l.element = node.ChildByFieldName("right"), true
		}
		if left := node.ChildByFieldName("left"); left != nil && left.Type() == "identifier" {
			add(left, block, l)
		}
	case "parameter":
		add(node.ChildByFieldName("name"), function, local{typ: newTypeRef(node.ChildByFieldName("type"), scope)})
	case "parameter_list":
		// `params T[] rest` has no node of its own.
		add(node.ChildByFieldName("name"), function, local{typ: newTypeRef(node.ChildByFieldName("type"), scope)})
	case "implicit_parameter":
		add(node, function, local{})
	case "field_declaration", "event_field_declaration":
		// Members, not locals; their initialisers may still declare lambdas.
		if decl := childOfType(node, "variable_declaration"); decl != nil {
			for _, v := range childrenOfType(decl, "variable_declarator") {
				if value := initializer(v); value != nil {
					f.collectLocals(value, scope, function, block, p)
				}
			}
		}
		return
	case "variable_declaration":
		typ := newTypeRef(node.ChildByFieldName("type"), scope)
		for _, v := range childrenOfType(node, "variable_declarator") {
			l := local{typ: typ, init: initializer(v)}
			add(v.ChildByFieldName("name"), block, l)
		}
	case "declaration_pattern", "declaration_expression", "recursive_pattern", "catch_declaration":
		add(node.ChildByFieldName("name"), block, local{typ: newTypeRef(node.ChildByFieldName("type"), scope)})
	case "tuple_pattern":
		for i := 0; i < int(node.NamedChildCount()); i++ {
			if c := node.NamedChild(i); c.Type() == "identifier" {
				add(c, block, local{})
			}
		}
	}

	for i := 0; i < int(node.NamedChildCount()); i++ {
		f.collectLocals(node.NamedChild(i), scope, function, block, p)
	}
}

const maxDepth = 24

// typeOf infers the type of an expression. nil means it could not be told, which
// is different from a framework type: see typeRef.
func (p *Project) typeOf(n *sitter.Node, scope Scope, depth int) *typeRef {
	if n == nil || depth > maxDepth {
		return nil
	}
	f := scope.File
	switch n.Type() {
	case "this", "this_expression":
		return selfRef(scope)
	case "identifier":
		return p.typeOfName(n, scope, depth)
	case "generic_name", "predefined_type", "alias_qualified_name", "qualified_name":
		return newTypeRef(n, scope)
	case "parenthesized_expression", "postfix_unary_expression", "checked_expression":
		return p.typeOf(n.NamedChild(0), scope, depth+1)
	case "object_creation_expression", "cast_expression":
		return newTypeRef(n.ChildByFieldName("type"), scope)
	case "as_expression":
		return newTypeRef(n.ChildByFieldName("right"), scope)
	case "string_literal", "verbatim_string_literal", "raw_string_literal", "interpolated_string_expression":
		return &typeRef{name: "string", scope: scope}
	case "integer_literal":
		return &typeRef{name: "int", scope: scope}
	case "boolean_literal":
		return &typeRef{name: "bool", scope: scope}
	case "real_literal", "character_literal", "typeof_expression":
		return opaque
	case "binary_expression":
		if strings.Contains(f.Text(n), "??") {
			return p.typeOf(n.ChildByFieldName("left"), scope, depth+1)
		}
		return opaque
	case "conditional_expression":
		return p.typeOf(n.ChildByFieldName("consequence"), scope, depth+1)
	case "await_expression":
		ref := p.typeOf(n.NamedChild(0), scope, depth+1)
		if ref != nil && (ref.simple() == "Task" || ref.simple() == "ValueTask") {
			if len(ref.args) == 1 {
				return ref.args[0]
			}
			return opaque
		}
		return ref
	case "element_access_expression":
		return elementOf(p.typeOf(n.ChildByFieldName("expression"), scope, depth+1))
	case "member_access_expression", "conditional_access_expression":
		return p.typeOfMember(n, scope, depth)
	case "invocation_expression":
		return p.typeOfCall(n, scope, depth)
	}
	return nil
}

func selfRef(scope Scope) *typeRef {
	if scope.Type == nil {
		return nil
	}
	return &typeRef{name: scope.Type.ID, arity: len(scope.Type.params), scope: scope}
}

func (p *Project) typeOfName(n *sitter.Node, scope Scope, depth int) *typeRef {
	f, name := scope.File, scope.File.Text(n)
	if l := f.lookup(name, n.StartByte()); l != nil {
		if l.typ != nil || l.init == nil {
			return l.typ
		}
		ref := p.typeOf(l.init, l.scope, depth+1)
		if l.element {
			ref = elementOf(ref)
		}
		return ref
	}
	for t := scope.Type; t != nil; t = t.Outer {
		if p.hasMember(t, name) {
			return p.member(t, name, nil)
		}
	}
	ref := &typeRef{name: name, scope: scope}
	if p.resolve(ref) != nil {
		return ref
	}
	// Not declared in the project: a framework type (Console) or a member
	// inherited from a framework base class (HttpContext).
	if name != "" && strings.ToUpper(name[:1]) == name[:1] {
		return ref
	}
	return nil
}

func (p *Project) typeOfMember(n *sitter.Node, scope Scope, depth int) *typeRef {
	receiver, nameNode := splitCall(n)
	name := simpleName(scope.File, nameNode)
	base := p.receiverType(receiver, scope, depth)
	if base == nil {
		return nil
	}
	if t := p.resolve(base); t != nil {
		if ref := p.member(t, name, base); ref != nil {
			return ref
		}
		nested := &typeRef{name: t.ID + "." + name, scope: scope}
		if p.resolve(nested) != nil {
			return nested
		}
		return nil
	}
	if text := scope.File.Text(n); base != opaque && n.Type() == "member_access_expression" {
		if ref := (&typeRef{name: text, scope: scope}); p.resolve(ref) != nil {
			return ref
		}
	}
	// IOptions<T>.Value, Task<T>.Result, Lazy<T>.Value, T?.Value.
	if (name == "Value" || name == "Result" || name == "CurrentValue") && len(base.args) == 1 {
		return base.args[0]
	}
	return throughFramework(base)
}

// throughFramework is the type of something obtained from a framework value.
func throughFramework(ref *typeRef) *typeRef {
	if ref == nil || len(ref.args) > 0 {
		return nil
	}
	return opaque
}

func (p *Project) typeOfCall(n *sitter.Node, scope Scope, depth int) *typeRef {
	receiver, nameNode := splitCall(n.ChildByFieldName("function"))
	base := p.receiverType(receiver, scope, depth)
	if targets := p.targets(n, scope, depth+1, true); len(targets) > 0 {
		m := targets[0]
		if m.generic {
			return nil
		}
		return substitute(m.returns, m.Type, base)
	}
	if nameNode == nil {
		return nil
	}
	if nameNode.Type() == "generic_name" {
		ref := newTypeRef(nameNode, scope)
		if len(ref.args) == 1 && strings.HasPrefix(ref.name, "Get") && strings.Contains(ref.name, "Service") {
			return ref.args[0]
		}
		return nil
	}
	if receiver == nil {
		return opaque
	}
	return throughFramework(base)
}

// elementOf is the type of one item of a collection.
func elementOf(ref *typeRef) *typeRef {
	switch {
	case ref == nil:
		return nil
	case len(ref.args) == 1:
		return ref.args[0]
	case len(ref.args) == 2 && strings.Contains(ref.name, "Dictionary"):
		return ref.args[1]
	}
	return throughFramework(ref)
}
