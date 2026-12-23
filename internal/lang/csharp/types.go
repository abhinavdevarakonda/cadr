package csharp

import (
	"path/filepath"
	"regexp"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// typeRef is a type as written in the source, with the scope needed to look it
// up. A reference that resolves to no project type names a framework type.
type typeRef struct {
	name  string // may be qualified: A.B.Foo; "[]" for arrays
	args  []*typeRef
	arity int
	scope Scope
}

// opaque is the type of a value that came out of a framework call. Framework
// code cannot return project types unless they were passed in as type arguments,
// so members reached through it are framework members too.
var opaque = &typeRef{name: "?"}

func (r *typeRef) String() string {
	if r == nil {
		return "?"
	}
	if r.name == "[]" && len(r.args) == 1 {
		return r.args[0].String() + "[]"
	}
	if len(r.args) == 0 {
		return r.name
	}
	args := make([]string, len(r.args))
	for i, a := range r.args {
		args[i] = a.String()
	}
	return r.name + "<" + strings.Join(args, ",") + ">"
}

// simple is the unqualified name.
func (r *typeRef) simple() string { return r.name[strings.LastIndex(r.name, ".")+1:] }

// newTypeRef reads a type node. It returns nil for `var` and for shapes that do
// not name a type.
func newTypeRef(node *sitter.Node, scope Scope) *typeRef {
	if node == nil {
		return nil
	}
	f := scope.File
	switch node.Type() {
	case "identifier", "predefined_type":
		return &typeRef{name: f.Text(node), scope: scope}
	case "nullable_type", "ref_type", "scoped_type":
		return newTypeRef(node.ChildByFieldName("type"), scope)
	case "array_type":
		return &typeRef{name: "[]", args: []*typeRef{newTypeRef(node.ChildByFieldName("type"), scope)}, arity: 1, scope: scope}
	case "generic_name":
		ref := &typeRef{name: f.Text(node.NamedChild(0)), scope: scope}
		if list := childOfType(node, "type_argument_list"); list != nil {
			for i := 0; i < int(list.NamedChildCount()); i++ {
				ref.args = append(ref.args, newTypeRef(list.NamedChild(i), scope))
			}
			// An open generic, `IRepo<>`, has commas but no arguments.
			ref.arity = len(ref.args)
			if ref.arity == 0 {
				ref.arity = strings.Count(f.Text(list), ",") + 1
			}
		}
		return ref
	case "qualified_name":
		ref := newTypeRef(node.ChildByFieldName("name"), scope)
		if ref != nil {
			ref.name = f.Text(node.ChildByFieldName("qualifier")) + "." + ref.name
		}
		return ref
	case "alias_qualified_name":
		return newTypeRef(node.ChildByFieldName("name"), scope)
	}
	return nil
}

// resolve finds the project type a reference names, or nil for framework types.
func (p *Project) resolve(ref *typeRef) *Type {
	if ref == nil || ref == opaque || ref.scope.File == nil {
		return nil
	}
	name := strings.TrimPrefix(ref.name, "global::")
	arity := ref.arity
	first, rest, qualified := strings.Cut(name, ".")
	if target, ok := ref.scope.File.aliases[first]; ok {
		if m := aliasPattern.FindStringSubmatch(target); m != nil && !qualified && m[2] != "" {
			arity = strings.Count(m[2], ",") + 1
			target = m[1]
		}
		name = target
		if qualified {
			name += "." + rest
		}
	}

	var best *Type
	bestRank := 0
	for _, t := range p.typesByName[name[strings.LastIndex(name, ".")+1:]] {
		if len(t.params) != arity {
			continue
		}
		rank := p.visibility(t, name, ref.scope)
		// The same full name in two projects: take the nearer one on disk.
		if rank > bestRank || rank > 0 && rank == bestRank && closer(ref.scope.File, t, best) {
			best, bestRank = t, rank
		}
	}
	return best
}

var aliasPattern = regexp.MustCompile(`^([\w.]+)(<.*>)?$`)

// visibility ranks how directly name reaches t from scope; 0 means it does not.
// Requiring this keeps a project's own `Task` or `File` class from capturing
// every use of the framework type with that name.
func (p *Project) visibility(t *Type, name string, scope Scope) int {
	if strings.Contains(name, ".") {
		if t.ID == name {
			return 5
		}
		for ns := scope.Namespace; ns != ""; ns = parentName(ns) {
			if t.ID == ns+"."+name {
				return 4
			}
		}
		if t.Outer != nil && strings.HasSuffix(t.ID, "."+name) {
			outer := &typeRef{name: name[:strings.LastIndex(name, ".")], scope: scope}
			if p.resolve(outer) == t.Outer {
				return 3
			}
		}
		return 0
	}
	if t.Outer != nil {
		for owner := scope.Type; owner != nil; owner = owner.Outer {
			for _, c := range p.closure(owner) {
				if c == t.Outer {
					return 5
				}
			}
		}
		return 0
	}
	if t.Namespace == scope.Namespace {
		return 4
	}
	if t.Namespace == "" || strings.HasPrefix(scope.Namespace, t.Namespace+".") {
		return 3
	}
	for _, list := range [][]string{scope.File.usings, p.globalUsings} {
		for _, using := range list {
			if using == t.Namespace {
				return 2
			}
			for ns := scope.Namespace; ns != ""; ns = parentName(ns) {
				if ns+"."+using == t.Namespace {
					return 2
				}
			}
		}
	}
	return 0
}

func parentName(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[:i]
	}
	return ""
}

func closer(f *File, a, b *Type) bool {
	return b != nil && sharedPath(f.Path, a) > sharedPath(f.Path, b)
}

func sharedPath(path string, t *Type) int {
	if len(t.Decls) == 0 {
		return 0
	}
	a := strings.Split(filepath.ToSlash(path), "/")
	b := strings.Split(filepath.ToSlash(t.Decls[0].File.Path), "/")
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// closure returns a type followed by everything it derives from, nearest first.
func (p *Project) closure(t *Type) []*Type {
	if t == nil {
		return nil
	}
	if done, ok := p.closures[t]; ok {
		return done
	}
	p.closures[t] = []*Type{t} // breaks cycles while bases are resolved
	out := []*Type{t}
	seen := map[*Type]bool{t: true}
	for i := 0; i < len(out); i++ {
		for _, ref := range out[i].bases {
			if base := p.resolve(ref); base != nil && !seen[base] {
				seen[base] = true
				out = append(out, base)
			}
		}
	}
	p.closures[t] = out
	return out
}

// Bases returns the project types t derives from, nearest first.
func (p *Project) Bases(t *Type) []*Type { return p.closure(t)[1:] }

// ExternalBases returns the names of the framework types t derives from, itself
// or through its project base types.
func (p *Project) ExternalBases(t *Type) []string {
	var out []string
	for _, c := range p.closure(t) {
		for _, ref := range c.bases {
			if p.resolve(ref) == nil {
				out = append(out, ref.simple())
			}
		}
	}
	return out
}

// derived returns the classes that implement or extend t.
func (p *Project) derived(t *Type) []*Type {
	var out []*Type
	for _, c := range p.Types {
		if c == t || c.Interface {
			continue
		}
		for _, base := range p.closure(c)[1:] {
			if base == t {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

// implementations returns the classes a value of type t can be. The container
// registrations decide when there are any; otherwise every derived class counts.
func (p *Project) implementations(t *Type) []*Type {
	if registered := p.registrations[t]; len(registered) > 0 {
		return registered
	}
	return p.derived(t)
}

// member finds a field or property on t or its bases. Generic arguments of the
// receiver replace the type parameters of the class that declares it.
func (p *Project) member(t *Type, name string, receiver *typeRef) *typeRef {
	for _, c := range p.closure(t) {
		if ref, ok := c.members[name]; ok {
			if ref == nil {
				return nil
			}
			return substitute(ref, c, p.viewAs(receiver, c))
		}
	}
	return nil
}

// viewAs is the reference to base as seen from a value of type ref: for
// `class Books : Repo<Book>`, a Books is a Repo<Book>.
func (p *Project) viewAs(ref *typeRef, base *Type) *typeRef {
	queue := []*typeRef{ref}
	for i := 0; i < len(queue) && i < 64; i++ {
		t := p.resolve(queue[i])
		if t == nil || t == base {
			if t != nil {
				return queue[i]
			}
			continue
		}
		for _, b := range t.bases {
			queue = append(queue, substitute(b, t, queue[i]))
		}
	}
	return nil
}

func (p *Project) hasMember(t *Type, name string) bool {
	for _, c := range p.closure(t) {
		if _, ok := c.members[name]; ok {
			return true
		}
	}
	return false
}

func substitute(ref *typeRef, t *Type, receiver *typeRef) *typeRef {
	if ref == nil || receiver == nil || t == nil || len(t.params) == 0 || len(receiver.args) != len(t.params) {
		return ref
	}
	for i, name := range t.params {
		if ref.name == name {
			return receiver.args[i]
		}
	}
	if len(ref.args) == 0 {
		return ref
	}
	out := *ref
	out.args = make([]*typeRef, len(ref.args))
	for i, a := range ref.args {
		out.args[i] = substitute(a, t, receiver)
	}
	return &out
}

var registrationName = regexp.MustCompile(`^(Try)?Add(Keyed)?(Scoped|Singleton|Transient|HttpClient)$`)

// collectRegistrations reads the dependency injection set-up:
//
//	services.AddScoped<IBooks, Books>();
//	services.AddScoped(typeof(IRepo<>), typeof(Repo<>));
//	services.AddSingleton<IClock>(sp => new Clock());
func (p *Project) collectRegistrations() {
	p.eachCall(func(c *Call) {
		_, name := splitCall(c.Node.ChildByFieldName("function"))
		if name == nil || !registrationName.MatchString(simpleName(c.Scope.File, name)) {
			return
		}
		refs := []*typeRef{}
		if name.Type() == "generic_name" {
			refs = append(refs, newTypeRef(name, c.Scope).args...)
		}
		args := c.Node.ChildByFieldName("arguments")
		walk(args, func(n *sitter.Node) bool {
			if len(refs) >= 2 {
				return false
			}
			switch n.Type() {
			case "typeof_expression", "object_creation_expression":
				refs = append(refs, newTypeRef(n.ChildByFieldName("type"), c.Scope))
				return false
			}
			return true
		})
		if len(refs) < 2 {
			return
		}
		service, impl := p.resolve(refs[0]), p.resolve(refs[1])
		if service == nil || impl == nil || service == impl {
			return
		}
		for _, known := range p.registrations[service] {
			if known == impl {
				return
			}
		}
		p.registrations[service] = append(p.registrations[service], impl)
	})
}

func walk(node *sitter.Node, visit func(*sitter.Node) bool) {
	if node == nil || !visit(node) {
		return
	}
	for i := 0; i < int(node.NamedChildCount()); i++ {
		walk(node.NamedChild(i), visit)
	}
}
