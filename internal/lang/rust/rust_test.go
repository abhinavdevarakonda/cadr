package rust_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/abhinavdevarakonda/cadr/internal/analyzer"
	"github.com/abhinavdevarakonda/cadr/internal/graph"
	"github.com/abhinavdevarakonda/cadr/internal/lang/rust"
)

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, source := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// analyze runs the real analyzer over a project given as path -> source.
func analyze(t *testing.T, files map[string]string) *graph.Graph {
	t.Helper()
	result, err := analyzer.Analyze(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}
	return result.Graph
}

func functions(g *graph.Graph) []string {
	var ids []string
	for id, n := range g.Nodes {
		if n.Type == graph.FunctionNode {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func wantFunctions(t *testing.T, g *graph.Graph, want ...string) {
	t.Helper()
	sort.Strings(want)
	if got := functions(g); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("functions:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func callees(g *graph.Graph, id string) []string {
	seen := map[string]bool{}
	var out []string
	for _, to := range g.AdjOut[id] {
		if !seen[to] {
			seen[to] = true
			out = append(out, to)
		}
	}
	sort.Strings(out)
	return out
}

func wantCalls(t *testing.T, g *graph.Graph, from string, to ...string) {
	t.Helper()
	if g.Nodes[from] == nil {
		t.Errorf("no function %s; have %v", from, functions(g))
		return
	}
	sort.Strings(to)
	if got := callees(g, from); strings.Join(got, " ") != strings.Join(to, " ") {
		t.Errorf("%s calls [%s], want [%s]", from, strings.Join(got, " "), strings.Join(to, " "))
	}
}

func TestSymbolIDs(t *testing.T) {
	g := analyze(t, map[string]string{"src/counter.rs": `
fn add(a: i32, b: i32) -> i32 { a + b }

struct Counter { n: i32 }

impl Counter {
    fn new() -> Counter { Counter { n: 0 } }
    fn inc(&mut self) { self.n += 1; }
}

impl std::fmt::Display for Counter {
    fn fmt(&self, f: &mut std::fmt::Formatter) -> std::fmt::Result {
        write!(f, "{}", self.n)
    }
}

impl<T> Box<T> {
    fn push(&mut self, v: T) {}
}
`})
	wantFunctions(t, g,
		"counter.add",
		"counter.Counter.new",
		"counter.Counter.inc",
		"counter.Counter.fmt",
		"counter.Box.push",
	)
}

func TestModuleFromFileName(t *testing.T) {
	g := analyze(t, map[string]string{"src/http/client.rs": `
pub fn send() {}
`})
	wantFunctions(t, g, "client.send")
}

func TestFacts(t *testing.T) {
	root := writeFiles(t, map[string]string{"src/main.rs": `fn add(a: i32, b: i32) -> i32 { a + b }
fn foo<T>() {}

fn main() {
    add(1, 2);
    Counter::new();
    helper::do_it();
    foo::<u32>();
    println!("hi");
    let c = crate::counter::Counter::new();
    c.inc();
}
`})
	path := filepath.Join(root, "src", "main.rs")
	facts, err := (&rust.RustLang{}).ExtractFacts([]string{path})
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, f := range facts {
		got = append(got, fmt.Sprintf("%s|%s|%d", f.CalleeName, f.CalleeQualifier, f.Line))
	}
	want := []string{
		"add||5",
		"new|Counter|6",
		"do_it|helper|7",
		"foo||8",
		"new|Counter|10",
		"inc||11",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("facts:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCallGraph(t *testing.T) {
	g := analyze(t, map[string]string{
		"src/lib.rs": `fn caller() {
    worker::run();
}

fn local() { caller(); }
`,
		"src/worker.rs": `pub fn run() {}
`,
		"src/counter.rs": `pub struct Counter;

impl Counter {
    pub fn new() -> Counter { Counter }
}
`,
		"src/build.rs": `fn build() {
    let c = Counter::new();
    worker::run();
}
`,
	})
	wantCalls(t, g, "lib.caller", "worker.run")
	wantCalls(t, g, "lib.local", "lib.caller")
	wantCalls(t, g, "build.build", "counter.Counter.new", "worker.run")
}

func TestCallEdgeLine(t *testing.T) {
	g := analyze(t, map[string]string{
		"src/a.rs": `fn caller() {
    helper();
}

fn helper() {}
`,
	})
	for _, e := range g.Edges {
		if e.Type == graph.CallsEdge && e.From == "a.caller" && e.To == "a.helper" {
			if e.Line != 2 {
				t.Errorf("call line = %d, want 2", e.Line)
			}
			return
		}
	}
	t.Fatalf("no calls edge a.caller -> a.helper; edges = %+v", g.Edges)
}
