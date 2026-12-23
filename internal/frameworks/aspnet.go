package frameworks

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/abhinavdevarakonda/cadr/internal/lang/csharp"
	sitter "github.com/smacker/go-tree-sitter"
)

// DetectAspNetEndpoints finds the routes of ASP.NET Core projects: controllers
// with attribute routing, and minimal APIs (`app.MapGet(...)`).
func DetectAspNetEndpoints(files []string) ([]Endpoint, error) {
	var sources []string
	for _, file := range files {
		if strings.EqualFold(filepath.Ext(file), ".cs") {
			sources = append(sources, file)
		}
	}
	if !projectMentions(sources, "AspNetCore", "ControllerBase", "[ApiController", "WebApplication", "IEndpointRouteBuilder", "RouteGroupBuilder") {
		return nil, nil
	}

	d := &aspNetDetector{project: csharp.Load(sources)}
	d.controllers()
	d.minimalAPIs()
	return d.endpoints, nil
}

type aspNetDetector struct {
	project   *csharp.Project
	endpoints []Endpoint
}

func (d *aspNetDetector) add(method, template, handler, file string, line int) {
	path, params := aspNetPath(template)
	for _, verb := range expandRouteMethods(method) {
		d.endpoints = append(d.endpoints, Endpoint{
			Method:      verb,
			Path:        path,
			HandlerFunc: handler,
			File:        file,
			Line:        line,
			Framework:   "aspnet",
			PathParams:  params,
		})
	}
}

func (d *aspNetDetector) text(n *sitter.Node, scope csharp.Scope) string {
	return d.project.Text(n, scope, placeholderToken)
}

// --- Controllers ---

// aspNetRoute is a route attribute after evaluation. template is only meaningful
// when set: `[HttpGet]` has verbs but no template of its own.
type aspNetRoute struct {
	template string
	set      bool
	silent   bool // no template, name or order: only contributes its verbs
	verbs    []string
	isVerb   bool
	line     int
}

var aspNetVerbs = map[string]string{
	"HttpGet": "GET", "HttpPost": "POST", "HttpPut": "PUT", "HttpDelete": "DELETE",
	"HttpPatch": "PATCH", "HttpHead": "HEAD", "HttpOptions": "OPTIONS",
}

func (d *aspNetDetector) routes(attributes []csharp.Attribute) []aspNetRoute {
	var out []aspNetRoute
	for _, a := range attributes {
		r := aspNetRoute{line: int(a.Node.StartPoint().Row) + 1}
		var template *sitter.Node
		switch verb := aspNetVerbs[a.Name]; {
		case verb != "":
			r.verbs, r.isVerb = []string{verb}, true
			if len(a.Args) > 0 {
				template = a.Args[0]
			}
		case a.Name == "Route":
			if len(a.Args) > 0 {
				template = a.Args[0]
			}
		case a.Name == "AcceptVerbs":
			r.isVerb = true
			for _, arg := range a.Args {
				r.verbs = append(r.verbs, strings.ToUpper(d.text(arg, a.Scope)))
			}
			template = a.Named["Route"]
		default:
			continue
		}
		if template == nil {
			template = a.Named["template"]
		}
		if template != nil && template.Type() != "null_literal" {
			r.template, r.set = d.text(template, a.Scope), true
		}
		r.silent = !r.set && a.Named["Name"] == nil && a.Named["Order"] == nil
		out = append(out, r)
	}
	return out
}

// aspNetSelector is one way to reach an action: a template and its verbs.
type aspNetSelector struct {
	template string
	set      bool
	verbs    []string
	line     int
}

// aspNetSelectors combines the route attributes of an action the way ASP.NET
// Core does (DefaultApplicationModelProvider.CreateSelectors): `[HttpGet]`
// without a template adds its verb to every `[Route]` on the action, while
// `[HttpGet("x")]` is a route of its own.
func aspNetSelectors(routes []aspNetRoute) []aspNetSelector {
	var providers []aspNetRoute
	silent := false
	for _, r := range routes {
		if r.silent {
			silent = true
		} else {
			providers = append(providers, r)
		}
	}
	for _, r := range providers {
		if !r.isVerb {
			silent = false
		}
	}

	build := func(route *aspNetRoute) aspNetSelector {
		s := aspNetSelector{}
		if route != nil {
			s.template, s.set, s.line = route.template, route.set, route.line
			s.verbs = append(s.verbs, route.verbs...)
		}
		for _, r := range routes {
			if r.silent && !(route != nil && route.isVerb) {
				s.verbs = append(s.verbs, r.verbs...)
				if s.line == 0 {
					s.line = r.line
				}
			}
		}
		return s
	}

	var out []aspNetSelector
	for i := range providers {
		out = append(out, build(&providers[i]))
	}
	if silent || len(providers) == 0 {
		out = append(out, build(nil))
	}
	return out
}

func (d *aspNetDetector) controllers() {
	for _, t := range d.project.Types {
		if !d.isController(t) {
			continue
		}
		name := strings.TrimSuffix(t.Name, "Controller")
		area := ""
		chain := append([]*csharp.Type{t}, d.project.Bases(t)...)

		// The nearest class that has route attributes provides them.
		var prefixes []aspNetRoute
		for _, c := range chain {
			if prefixes = d.routes(c.Attributes()); len(prefixes) > 0 {
				break
			}
		}
		for i := len(chain) - 1; i >= 0; i-- {
			for _, a := range chain[i].Attributes() {
				if a.Name == "Area" && len(a.Args) > 0 {
					area = d.text(a.Args[0], a.Scope)
				}
			}
		}

		for _, m := range d.actions(chain) {
			d.action(m, chain, prefixes, name, area)
		}
	}
}

// isController follows ControllerFeatureProvider: a public, concrete, top-level
// class that is named like a controller or derives from one.
func (d *aspNetDetector) isController(t *csharp.Type) bool {
	if t.Interface || t.Outer != nil || t.Generic() || !t.HasModifier("public") || t.HasModifier("abstract") || t.HasModifier("static") {
		return false
	}
	marked := strings.HasSuffix(t.Name, "Controller")
	for _, c := range append([]*csharp.Type{t}, d.project.Bases(t)...) {
		for _, a := range c.Attributes() {
			switch a.Name {
			case "NonController":
				return false
			case "ApiController", "Controller":
				marked = true
			}
		}
	}
	for _, base := range d.project.ExternalBases(t) {
		if base == "ControllerBase" || base == "Controller" {
			marked = true
		}
	}
	return marked
}

// actions lists the action methods of a controller, including those inherited
// from project base classes, without the ones that are overridden.
func (d *aspNetDetector) actions(chain []*csharp.Type) []*csharp.Method {
	var out []*csharp.Method
	for _, c := range chain {
		if c.Interface {
			continue
		}
	methods:
		for _, m := range c.Methods() {
			if m.Constructor() || m.Generic() || !m.HasModifier("public") || m.HasModifier("static") || m.HasModifier("abstract") {
				continue
			}
			for _, known := range out {
				if known.SameSignature(m) {
					continue methods
				}
			}
			out = append(out, m)
		}
	}
	return out
}

func (d *aspNetDetector) action(m *csharp.Method, chain []*csharp.Type, prefixes []aspNetRoute, controller, area string) {
	// Attributes of an override add to those of the method it overrides, except
	// that the nearest method with routes provides all of them.
	declarations := []*csharp.Method{m}
	if m.HasModifier("override") {
		for _, c := range chain {
			for _, base := range c.Methods() {
				if base != m && base.SameSignature(m) {
					declarations = append(declarations, base)
				}
			}
		}
	}

	name := strings.TrimSuffix(m.Name, "Async")
	if name == "" {
		name = m.Name
	}
	var routes []aspNetRoute
	renamed := false
	for _, decl := range declarations {
		attributes := decl.Attributes()
		if len(routes) == 0 {
			routes = d.routes(attributes)
		}
		for _, a := range attributes {
			switch {
			case a.Name == "NonAction":
				return
			case a.Name == "ActionName" && len(a.Args) > 0 && !renamed:
				name, renamed = d.text(a.Args[0], a.Scope), true
			}
		}
	}

	if len(prefixes) == 0 {
		prefixes = []aspNetRoute{{}}
	}
	seen := make(map[string]bool)
	for _, s := range aspNetSelectors(routes) {
		for _, prefix := range prefixes {
			if !prefix.set && !s.set {
				continue // conventional routing, which depends on run-time set-up
			}
			template := replaceRouteTokens(combineTemplates(prefix.template, s.template), controller, name, area)
			verbs := append(append([]string{}, s.verbs...), prefix.verbs...)
			if len(verbs) == 0 {
				verbs = []string{"ANY"}
			}
			line := s.line
			if line == 0 {
				line = m.StartLine
			}
			for _, verb := range verbs {
				if key := verb + " " + template; !seen[key] {
					seen[key] = true
					d.add(verb, template, m.ID, m.File.Path, line)
				}
			}
		}
	}
}

// combineTemplates joins a controller and an action template. A leading `/` or
// `~/` makes the action template absolute.
func combineTemplates(prefix, template string) string {
	if strings.HasPrefix(template, "/") || strings.HasPrefix(template, "~/") {
		return strings.TrimPrefix(template, "~")
	}
	prefix = strings.TrimPrefix(prefix, "~")
	if template == "" {
		return prefix
	}
	return strings.TrimSuffix(prefix, "/") + "/" + template
}

var routeToken = regexp.MustCompile(`(?i)\[\[|\]\]|\[(controller|action|area)\]`)

// replaceRouteTokens fills in [controller], [action] and [area]. It has to run
// before the path is shown: cadr uses the same brackets for unresolved parts.
func replaceRouteTokens(template, controller, action, area string) string {
	return routeToken.ReplaceAllStringFunc(template, func(token string) string {
		switch strings.ToLower(token) {
		case "[[":
			return "["
		case "]]":
			return "]"
		case "[controller]":
			return controller
		case "[action]":
			return action
		}
		if area == "" {
			return token
		}
		return area
	})
}

// --- Minimal APIs ---

func (d *aspNetDetector) minimalAPIs() {
	var registrations []*csharp.Call
	sites := make(map[*csharp.Method][]*csharp.Call)
	d.project.EachInvocation(func(c *csharp.Call) {
		if csharp.RouteCalls[c.Name()] && len(c.Args()) >= 2 && c.Receiver() != nil {
			registrations = append(registrations, c)
			return
		}
		for _, target := range d.project.Targets(c) {
			sites[target] = append(sites[target], c)
		}
	})

	for _, c := range registrations {
		if d.project.Declared(c.Receiver(), c.Scope) {
			continue // a project class that happens to have a MapGet method
		}
		args := c.Args()
		file := c.Scope.File
		handler := args[len(args)-1]
		var verbs []string
		switch name := c.Name(); name {
		case "MapMethods":
			if len(args) < 3 {
				continue
			}
			handler = args[2]
			verbs = d.verbList(args[1], c.Scope)
		case "Map":
			// `app.Map("/x", branch => ...)` without a route handler branches the
			// middleware pipeline; it has no fixed set of endpoints.
			if branchesPipeline(file, handler) {
				continue
			}
			verbs = []string{"ANY"}
		default:
			handler = args[1]
			verbs = []string{strings.ToUpper(strings.TrimPrefix(name, "Map"))}
		}

		handlerID := strings.TrimSpace(strings.SplitN(file.Text(handler), "\n", 2)[0])
		if m := d.project.FunctionAt(file, handler); m != nil {
			handlerID = m.ID
		} else if m := d.project.MethodGroup(handler, c.Scope); m != nil {
			handlerID = m.ID
		}

		template := d.text(args[0], c.Scope)
		seen := make(map[string]bool)
		for _, prefix := range d.prefixes(c.Receiver(), c.Scope, sites, 0) {
			if seen[prefix] {
				continue
			}
			seen[prefix] = true
			for _, verb := range verbs {
				d.add(verb, combineGroup(prefix, template), handlerID, file.Path, int(args[0].StartPoint().Row)+1)
			}
		}
	}
}

func branchesPipeline(f *csharp.File, handler *sitter.Node) bool {
	if handler.Type() != "lambda_expression" {
		return false
	}
	params := handler.ChildByFieldName("parameters")
	body := f.Text(handler.ChildByFieldName("body"))
	if params == nil || params.Type() != "implicit_parameter" {
		return strings.Contains(f.Text(params), "IApplicationBuilder")
	}
	name := regexp.QuoteMeta(f.Text(params))
	return regexp.MustCompile(`\b` + name + `\s*\.\s*(Use|Run|Map)`).MatchString(body)
}

// verbList reads `new[] { "GET", "PUT" }` or `["GET", HttpMethods.Put]`.
func (d *aspNetDetector) verbList(n *sitter.Node, scope csharp.Scope) []string {
	if n.Type() == "identifier" {
		if value, inner := d.project.Initializer(n, scope); value != nil {
			n, scope = value, inner
		}
	}
	var verbs []string
	nodeWalk(n, func(c *sitter.Node) {
		text := ""
		switch c.Type() {
		case "string_literal":
			text = d.text(c, scope)
		case "member_access_expression":
			text = strings.TrimPrefix(scope.File.Text(c), "HttpMethods.")
		}
		if verb := strings.ToUpper(text); ginSupportedMethods[verb] != "" {
			verbs = append(verbs, verb)
		}
	})
	return verbs
}

// prefixes returns the group prefixes a route builder expression can have. There
// are several when it is a parameter of a method that is called more than once.
func (d *aspNetDetector) prefixes(n *sitter.Node, scope csharp.Scope, sites map[*csharp.Method][]*csharp.Call, depth int) []string {
	root := []string{""}
	if n == nil || depth > 16 {
		return root
	}
	switch n.Type() {
	case "parenthesized_expression", "cast_expression", "postfix_unary_expression":
		return d.prefixes(n.NamedChild(int(n.NamedChildCount())-1), scope, sites, depth+1)
	case "invocation_expression":
		c := &csharp.Call{Scope: scope, Node: n}
		parents := d.prefixes(c.Receiver(), scope, sites, depth+1)
		if args := c.Args(); c.Name() == "MapGroup" && len(args) > 0 {
			template := d.text(args[0], scope)
			out := make([]string, len(parents))
			for i, parent := range parents {
				out[i] = combineGroup(parent, template)
			}
			return out
		}
		return parents // WithTags, RequireAuthorization, ... return the builder
	case "identifier":
		if value, inner := d.project.Initializer(n, scope); value != nil {
			return d.prefixes(value, inner, sites, depth+1)
		}
		m := d.project.EnclosingFunction(scope.File, n)
		for m != nil && m.Parameter(scope.File.Text(n)) < 0 {
			m = d.project.EnclosingFunction(m.File, m.Node.Parent())
		}
		if m == nil {
			return root
		}
		var out []string
		for _, site := range sites[m] {
			if arg := d.project.Argument(site, m, scope.File.Text(n)); arg != nil {
				out = append(out, d.prefixes(arg, site.Scope, sites, depth+1)...)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return root
}

func combineGroup(prefix, template string) string {
	if prefix == "" {
		return template
	}
	return strings.TrimSuffix(prefix, "/") + "/" + strings.TrimPrefix(template, "/")
}

// --- Route templates ---

// aspNetTypes maps route constraints to the parameter type shown to the user.
// Constraints that only narrow a string (alpha, min, regex, ...) are left out.
var aspNetTypes = map[string]string{
	"int": "int", "long": "long", "guid": "guid", "bool": "bool", "datetime": "datetime",
	"decimal": "decimal", "double": "double", "float": "float",
	"min": "int", "max": "int", "range": "int", "file": "path", "nonfile": "path",
}

// aspNetPath rewrites a route template into cadr's form:
//
//	api/books/{id:int}   -> /api/books/<int:id>
//	files/{**path}       -> /files/<path:path>
//	books/{page?}        -> /books/<page>, with page marked optional
func aspNetPath(template string) (string, []PathParam) {
	var b strings.Builder
	var params []PathParam
	for i := 0; i < len(template); i++ {
		c := template[i]
		if (c == '{' || c == '}') && i+1 < len(template) && template[i+1] == c {
			b.WriteByte(c)
			i++
			continue
		}
		if c != '{' {
			b.WriteByte(c)
			continue
		}
		end := parameterEnd(template, i+1)
		if end < 0 {
			b.WriteString(template[i:])
			break
		}
		p := aspNetParam(template[i+1 : end])
		params = append(params, p)
		if p.Type == "string" {
			b.WriteString("<" + p.Name + ">")
		} else {
			b.WriteString("<" + p.Type + ":" + p.Name + ">")
		}
		i = end
	}

	path := "/" + strings.Trim(b.String(), "/")
	return path, mergePathParams(params, unresolvedParams(path))
}

// parameterEnd finds the `}` closing a parameter that starts at from. Constraints
// may contain doubled braces: {code:regex(^\\d{{4}}$)}.
func parameterEnd(template string, from int) int {
	for i := from; i < len(template); i++ {
		if c := template[i]; c == '{' || c == '}' {
			if i+1 < len(template) && template[i+1] == c {
				i++
			} else if c == '}' {
				return i
			}
		}
	}
	return -1
}

func aspNetParam(text string) PathParam {
	p := PathParam{Type: "string"}
	if strings.HasPrefix(text, "*") {
		text, p.Type = strings.TrimLeft(text, "*"), "path"
	}
	end := strings.IndexAny(text, ":=?")
	if end < 0 {
		p.Name = text
		return p
	}
	p.Name = text[:end]

	// What follows is `:constraint(args):constraint=default` or a trailing `?`.
	rest, inParens, start := text[end:], 0, 0
	constraint := func(to int) {
		if name, _, _ := strings.Cut(strings.TrimPrefix(rest[start:to], ":"), "("); aspNetTypes[strings.ToLower(name)] != "" && p.Type == "string" {
			p.Type = aspNetTypes[strings.ToLower(name)]
		}
		start = to
	}
	for i := 0; i < len(rest); i++ {
		switch c := rest[i]; {
		case c == '(':
			inParens++
		case c == ')':
			inParens--
		case inParens > 0:
		case c == ':':
			constraint(i)
		case c == '=':
			constraint(i)
			p.Optional = true
			return p
		case c == '?' && i == len(rest)-1:
			constraint(i)
			p.Optional = true
			return p
		}
	}
	constraint(len(rest))
	return p
}
