package tui

import (
	"testing"

	"github.com/abhinavdevarakonda/cadr/internal/graph"
	"github.com/abhinavdevarakonda/cadr/internal/tracer"
)

// Overloads share a name and lambdas have none, so .NET events are matched by the
// line they report, which lies inside the function.
func TestDotnetEventsMatchByLine(t *testing.T) {
	g := graph.New()
	for _, n := range []*graph.Node{
		{ID: "Shop.Books.Get()", Name: "Get", Line: 5, EndLine: 7},
		{ID: "Shop.Books.Get(int)", Name: "Get", Line: 9, EndLine: 12},
		{ID: "Program.Main.MapGet:20", Name: "MapGet:20", Line: 20, EndLine: 22},
	} {
		n.Type, n.Path = graph.FunctionNode, "Books.cs"
		g.Nodes[n.ID] = n
	}
	m := NewModel(g, ".")
	for i, line := range []int{11, 11, 21} {
		m.applyTraceEvent(tracer.Event{Lang: "csharp", Ev: "enter", Name: "Shop.Books.Get", File: "/app/Books.cs", Line: line, Span: int64(i + 1)})
	}
	if m.hitCounts["Shop.Books.Get(int)"] != 2 || m.hitCounts["Shop.Books.Get()"] != 0 || m.hitCounts["Program.Main.MapGet:20"] != 1 {
		t.Errorf("hits: %v", m.hitCounts)
	}
	if m.history[2].Name != "Program.Main.MapGet:20" {
		t.Errorf("lambda shown as %q", m.history[2].Name)
	}
}
