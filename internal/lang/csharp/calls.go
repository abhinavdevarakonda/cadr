package csharp

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// Call is one invocation together with the scope it is made in.
type Call struct {
	Scope Scope
	Node  *sitter.Node // invocation or object creation
}

// eachCall visits every invocation and object creation in the project.
func (p *Project) eachCall(visit func(*Call)) {
	for _, f := range p.Files {
		p.eachCallBelow(f.Root, p.fileScope(f), visit)
	}
}

func (p *Project) eachCallBelow(node *sitter.Node, scope Scope, visit func(*Call)) {
	switch node.Type() {
	case "class_declaration", "record_declaration", "struct_declaration", "record_struct_declaration", "interface_declaration":
		if t := p.typeByNode[keyOf(scope.File, node)]; t != nil {
			scope = Scope{File: scope.File, Namespace: t.Namespace, Type: t}
		}
	case "invocation_expression", "object_creation_expression", "implicit_object_creation_expression", "constructor_initializer":
		visit(&Call{scope, node})
	}
	for i := 0; i < int(node.NamedChildCount()); i++ {
		p.eachCallBelow(node.NamedChild(i), scope, visit)
	}
}

// EachInvocation visits every method invocation in the project.
func (p *Project) EachInvocation(visit func(*Call)) {
	p.eachCall(func(c *Call) {
		if c.Node.Type() == "invocation_expression" {
			visit(c)
		}
	})
}

// Name is the name of the invoked method.
func (c *Call) Name() string {
	_, name := splitCall(c.Node.ChildByFieldName("function"))
	return simpleName(c.Scope.File, name)
}

// Receiver is the expression the method is invoked on, or nil.
func (c *Call) Receiver() *sitter.Node {
	receiver, _ := splitCall(c.Node.ChildByFieldName("function"))
	return receiver
}

// Args returns the argument values in order.
func (c *Call) Args() []*sitter.Node { return argumentValues(c.Node) }

// Targets returns the project functions a call can reach.
func (p *Project) Targets(c *Call) []*Method { return p.targets(c.Node, c.Scope, 0, false) }

// splitCall separates `receiver.Name` and `receiver?.Name`; a bare name has no
// receiver.
func splitCall(fn *sitter.Node) (receiver, name *sitter.Node) {
	if fn == nil {
		return nil, nil
	}
	switch fn.Type() {
	case "identifier", "generic_name":
		return nil, fn
	case "member_access_expression":
		return fn.ChildByFieldName("expression"), fn.ChildByFieldName("name")
	case "conditional_access_expression":
		if binding := childOfType(fn, "member_binding_expression"); binding != nil {
			return fn.ChildByFieldName("condition"), binding.ChildByFieldName("name")
		}
	}
	return nil, nil
}

func simpleName(f *File, name *sitter.Node) string {
	if name == nil {
		return ""
	}
	if name.Type() == "generic_name" {
		name = name.NamedChild(0)
	}
	return f.Text(name)
}

func argumentValues(call *sitter.Node) []*sitter.Node {
	list := call.ChildByFieldName("arguments")
	if list == nil {
		list = childOfType(call, "argument_list")
	}
	if list == nil {
		return nil
	}
	var out []*sitter.Node
	for _, a := range childrenOfType(list, "argument") {
		if n := int(a.NamedChildCount()); n > 0 {
			out = append(out, a.NamedChild(n-1))
		}
	}
	return out
}

func (p *Project) receiverType(receiver *sitter.Node, scope Scope, depth int) *typeRef {
	if receiver == nil {
		return nil
	}
	switch scope.File.Text(receiver) {
	case "this":
		return selfRef(scope)
	case "base":
		if scope.Type != nil {
			for _, ref := range scope.Type.bases {
				if t := p.resolve(ref); t != nil && !t.Interface {
					return ref
				}
			}
		}
		return opaque
	}
	return p.typeOf(receiver, scope, depth+1)
}

// targets resolves a call. declared also accepts interface and abstract methods,
// which have no body and so are not in the graph but do have a return type.
func (p *Project) targets(n *sitter.Node, scope Scope, depth int, declared bool) []*Method {
	if depth > maxDepth {
		return nil
	}
	args := argumentValues(n)
	switch n.Type() {
	case "object_creation_expression":
		return p.constructors(p.resolve(newTypeRef(n.ChildByFieldName("type"), scope)), args, scope, depth)
	case "implicit_object_creation_expression":
		// `Foo x = new();` takes its type from the declaration.
		if v := n.Parent(); v != nil && v.Type() == "variable_declarator" {
			return p.constructors(p.resolve(newTypeRef(v.Parent().ChildByFieldName("type"), scope)), args, scope, depth)
		}
		return nil
	case "constructor_initializer":
		target := scope.Type
		if strings.HasPrefix(strings.TrimLeft(scope.File.Text(n), ": \t\r\n"), "base") {
			target = p.baseClass(scope.Type)
		}
		return p.constructors(target, args, scope, depth)
	}

	receiver, nameNode := splitCall(n.ChildByFieldName("function"))
	name := simpleName(scope.File, nameNode)
	if name == "" {
		return nil
	}
	if receiver == nil {
		return p.unqualified(name, n, args, scope, depth, declared)
	}
	if scope.File.Text(receiver) == "base" {
		base := p.baseClass(scope.Type)
		return p.bodies(base, p.findMethod(base, name, args, scope, depth), args, scope, depth, declared)
	}

	ref := p.receiverType(receiver, scope, depth)
	if ref == nil {
		return p.onlyCandidate(name, args)
	}
	if t := p.resolve(ref); t != nil {
		if found := p.bodies(t, p.findMethod(t, name, args, scope, depth), args, scope, depth, declared); found != nil {
			return found
		}
	}
	return p.extension(name, ref, args)
}

// unqualified resolves `Name(...)`: a local function, a method of the enclosing
// types, or one imported with `using static`.
func (p *Project) unqualified(name string, n *sitter.Node, args []*sitter.Node, scope Scope, depth int, declared bool) []*Method {
	if m := p.localFunction(scope.File, name, n.StartByte()); m != nil {
		return []*Method{m}
	}
	for t := scope.Type; t != nil; t = t.Outer {
		if m := p.findMethod(t, name, args, scope, depth); m != nil {
			return p.bodies(t, m, args, scope, depth, declared)
		}
	}
	for _, static := range scope.File.statics {
		if m := p.findMethod(p.resolve(&typeRef{name: static, scope: scope}), name, args, scope, depth); m != nil {
			return []*Method{m}
		}
	}
	return nil
}

func (p *Project) localFunction(f *File, name string, pos uint32) *Method {
	var best *Method
	for _, m := range p.methodsByName[name] {
		if !m.local || m.File != f {
			continue
		}
		block := m.Node.Parent()
		if block != nil && block.Type() == "global_statement" {
			block = f.Root
		}
		if block == nil || pos < block.StartByte() || pos >= block.EndByte() {
			continue
		}
		if best == nil || m.depth > best.depth {
			best = m
		}
	}
	return best
}

// baseClass is the nearest project type a class extends, skipping interfaces.
func (p *Project) baseClass(t *Type) *Type {
	if t == nil {
		return nil
	}
	for _, ref := range t.bases {
		if base := p.resolve(ref); base != nil && !base.Interface {
			return base
		}
	}
	return nil
}

func (p *Project) findMethod(t *Type, name string, args []*sitter.Node, scope Scope, depth int) *Method {
	var declaration *Method
	for _, c := range p.closure(t) {
		var fits []*Method
		for _, m := range c.methods {
			if m.Name == name && !m.constructor && m.accepts(len(args), false) {
				fits = append(fits, m)
			}
		}
		if m := p.bestOverload(fits, args, scope, depth); m != nil {
			if m.hasBody {
				return m
			}
			if declaration == nil {
				declaration = m
			}
		}
	}
	return declaration
}

func (p *Project) constructors(t *Type, args []*sitter.Node, scope Scope, depth int) []*Method {
	if t == nil {
		return nil
	}
	var fits []*Method
	for _, m := range t.methods {
		if m.constructor && !m.HasModifier("static") && m.accepts(len(args), false) {
			fits = append(fits, m)
		}
	}
	if m := p.bestOverload(fits, args, scope, depth); m != nil {
		return []*Method{m}
	}
	return nil
}

// bestOverload picks the overload whose parameter types match the arguments.
func (p *Project) bestOverload(fits []*Method, args []*sitter.Node, scope Scope, depth int) *Method {
	if len(fits) < 2 {
		if len(fits) == 0 {
			return nil
		}
		return fits[0]
	}
	types := make([]*typeRef, len(args))
	for i, a := range args {
		types[i] = p.typeOf(a, scope, depth+1)
	}
	var best *Method
	bestScore := 0
	for _, m := range fits {
		score := 0
		if len(m.params) == len(args) {
			score++
		}
		for i, typ := range types {
			if i >= len(m.params) || typ == nil || typ == opaque || m.params[i].typ == nil {
				continue
			}
			want := m.params[i].typ
			switch {
			case want.String() == typ.String():
				score += 4
			case p.assignable(p.resolve(typ), p.resolve(want)):
				score += 3
			default:
				score -= 2
			}
		}
		if best == nil || score > bestScore {
			best, bestScore = m, score
		}
	}
	return best
}

func (p *Project) assignable(from, to *Type) bool {
	if from == nil || to == nil {
		return false
	}
	for _, t := range p.closure(from) {
		if t == to {
			return true
		}
	}
	return false
}

// bodies replaces an interface or abstract method, called on a value of type t,
// with the methods that run.
func (p *Project) bodies(t *Type, m *Method, args []*sitter.Node, scope Scope, depth int, declared bool) []*Method {
	if m == nil {
		return nil
	}
	if m.hasBody && !m.Type.Interface || declared {
		return []*Method{m}
	}
	var out []*Method
	seen := make(map[*Method]bool)
	for _, impl := range p.implementations(t) {
		found := p.findMethod(impl, m.Name, args, scope, depth)
		if found != nil && found.hasBody && !seen[found] {
			seen[found] = true
			out = append(out, found)
		}
	}
	if len(out) == 0 && m.hasBody {
		return []*Method{m} // default interface method nobody overrides
	}
	return out
}

// extension finds a project extension method for a receiver.
func (p *Project) extension(name string, receiver *typeRef, args []*sitter.Node) []*Method {
	t := p.resolve(receiver)
	for _, m := range p.extensions[name] {
		if !m.hasBody || !m.accepts(len(args), true) {
			continue
		}
		this := m.params[0].typ
		if this == nil {
			continue
		}
		target := p.resolve(this)
		switch {
		case target != nil && p.assignable(t, target),
			target == nil && this.simple() == receiver.simple(),
			// `builder.Services.AddShop()`: some framework type, not known which.
			target == nil && receiver == opaque && !commonNames[name],
			target == nil && isBroad(this, m):
			return []*Method{m}
		}
	}
	return nil
}

// isBroad reports whether a framework `this` type is an interface, object or a
// type parameter, which receivers with another name can still convert to.
func isBroad(ref *typeRef, m *Method) bool {
	name := ref.simple()
	return name == "object" || len(name) > 1 && name[0] == 'I' && name[1] >= 'A' && name[1] <= 'Z' ||
		m.generic && len(ref.args) == 0 && strings.HasPrefix(name, "T")
}

// onlyCandidate handles a receiver whose type is not known. The call is linked
// only if the project has a single method it could be, and never for names that
// framework types commonly have.
func (p *Project) onlyCandidate(name string, args []*sitter.Node) []*Method {
	if commonNames[name] {
		return nil
	}
	var only *Method
	for _, m := range p.methodsByName[name] {
		if !m.hasBody || m.local || m.constructor || !m.accepts(len(args), m.isExtension()) {
			continue
		}
		if only != nil {
			return nil
		}
		only = m
	}
	if only == nil {
		return nil
	}
	return []*Method{only}
}

var commonNames = func() map[string]bool {
	names := make(map[string]bool)
	for _, n := range strings.Fields(`
		Add AddRange All Any Append Average Cast Clear Clone Close CompareTo Concat Contains ContainsKey
		Convert Copy CopyTo Count Create Delete Dispose DisposeAsync Distinct Equals Except Execute
		ExecuteAsync Exists Find First FirstOrDefault Format Get GetAsync GetEnumerator GetHashCode
		GetString GetType GetValue GroupBy Insert Invoke Join Last LastOrDefault Log Max Min MoveNext Next
		Open OpenAsync OrderBy OrderByDescending Parse Peek Pop Post PostAsync Publish Push Put Query
		QueryAsync Read ReadAsync Remove RemoveAll Replace Reset Reverse Run RunAsync Save SaveAsync
		SaveChanges SaveChangesAsync Select SelectMany Send SendAsync Set Single SingleOrDefault Skip Sort
		Split Start StartAsync StartsWith Stop StopAsync Substring Sum Take ToArray ToDictionary ToList
		ToListAsync ToLower ToString ToUpper Trim TryGetValue TryParse Union Update Validate Where Write
		WriteAsync WriteLine Zip`) {
		names[n] = true
	}
	return names
}()

// MethodGroup resolves a method passed by name, as in `MapGet("/", ListBooks)`.
func (p *Project) MethodGroup(n *sitter.Node, scope Scope) *Method {
	receiver, nameNode := splitCall(n)
	name := simpleName(scope.File, nameNode)
	if name == "" {
		return nil
	}
	pick := func(t *Type) *Method {
		for _, c := range p.closure(t) {
			for _, m := range c.methods {
				if m.Name == name && m.hasBody {
					return m
				}
			}
		}
		return nil
	}
	if receiver != nil {
		return pick(p.resolve(p.receiverType(receiver, scope, 0)))
	}
	if m := p.localFunction(scope.File, name, n.StartByte()); m != nil {
		return m
	}
	for t := scope.Type; t != nil; t = t.Outer {
		if m := pick(t); m != nil {
			return m
		}
	}
	for _, static := range scope.File.statics {
		if m := pick(p.resolve(&typeRef{name: static, scope: scope})); m != nil {
			return m
		}
	}
	return nil
}
