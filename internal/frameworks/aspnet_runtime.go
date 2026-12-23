package frameworks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/abhinavdevarakonda/cadr/internal/lang/csharp"
)

// aspNetRuntimeRoute is a route as ASP.NET Core itself registered it, saved by the
// runtime hook (internal/agents/cs_trace.cs).
type aspNetRuntimeRoute struct {
	Methods  []string `json:"methods"`
	Template string   `json:"template"`
	Handler  string   `json:"handler"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
}

var (
	pathParameter  = regexp.MustCompile(`<[^>]*>`)
	unresolvedPart = regexp.MustCompile(`\\\[[^\]]*\\\]`)
)

// AddAspNetRuntimeRoutes adds the routes the source alone does not reveal, such as
// conventional ones, from the last run of each app under root. Routes found in the
// source always win, and a route is ignored once its source file has changed.
func AddAspNetRuntimeRoutes(endpoints []Endpoint, root string, files []string) []Endpoint {
	caches, _ := filepath.Glob(filepath.Join(root, ".cadr", "cache", "aspnet_routes.*.json"))
	if len(caches) == 0 {
		return endpoints
	}

	key := func(method, path string) string { return method + " " + pathParameter.ReplaceAllString(path, "<>") }
	known := make(map[string]bool)
	for _, ep := range endpoints {
		known[key(ep.Method, ep.Path)] = true
	}
	scanned := make(map[string]string) // absolute path -> path as scanned
	for _, file := range files {
		if filepath.Ext(file) != ".cs" {
			continue
		}
		if abs, err := filepath.Abs(file); err == nil {
			scanned[abs] = file
		}
	}

	var added []Endpoint
	for _, cache := range caches {
		info, err := os.Stat(cache)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(cache)
		if err != nil {
			continue
		}
		var routes []aspNetRuntimeRoute
		if json.Unmarshal(data, &routes) != nil {
			continue
		}
		for _, r := range routes {
			file, ok := scanned[filepath.Clean(r.File)]
			if !ok || changedSince(file, info.ModTime()) {
				continue
			}
			path, params := aspNetPath(r.Template)
			methods := r.Methods
			if len(methods) == 0 {
				methods = []string{"ANY"}
			}
			for _, method := range methods {
				for _, verb := range expandRouteMethods(method) {
					if known[key(verb, path)] {
						continue
					}
					known[key(verb, path)] = true
					added = append(added, Endpoint{
						Method: verb, Path: path, HandlerFunc: r.Handler, File: file, Line: r.Line,
						Framework: "aspnet", PathParams: params,
					})
				}
			}
		}
	}
	if len(added) == 0 {
		return endpoints
	}

	// Handlers get the name they have in the call graph.
	var sources []string
	for _, file := range scanned {
		sources = append(sources, file)
	}
	project := csharp.Load(sources)
	for i := range added {
		if m := project.FunctionContaining(added[i].File, added[i].Line); m != nil {
			added[i].HandlerFunc = m.ID
		}
	}

	// `/[prefix]/books` is replaced by the real `/v1/books`.
	var out []Endpoint
	for _, ep := range endpoints {
		if ep.Framework != "aspnet" || !coveredBy(ep, added) {
			out = append(out, ep)
		}
	}
	return append(out, added...)
}

func changedSince(file string, saved time.Time) bool {
	info, err := os.Stat(file)
	return err != nil || info.ModTime().After(saved)
}

// coveredBy reports whether one of the real routes fills in the unresolved parts of
// ep's path for the same handler.
func coveredBy(ep Endpoint, real []Endpoint) bool {
	pattern := regexp.QuoteMeta(pathParameter.ReplaceAllString(ep.Path, "<>"))
	open := unresolvedPart.ReplaceAllString(pattern, ".*")
	if open == pattern {
		return false
	}
	match := regexp.MustCompile("^" + open + "$")
	for _, r := range real {
		if r.Method == ep.Method && r.HandlerFunc == ep.HandlerFunc && match.MatchString(pathParameter.ReplaceAllString(r.Path, "<>")) {
			return true
		}
	}
	return false
}
