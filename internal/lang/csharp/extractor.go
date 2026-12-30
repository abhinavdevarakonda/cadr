package csharp

import (
	"github.com/abhinavdevarakonda/cadr/internal/lang"
	"github.com/abhinavdevarakonda/cadr/internal/types"
)

type CSharpLang struct{}

func init() {
	lang.Register(&CSharpLang{})
}

func (c *CSharpLang) Extensions() []string {
	return []string{".cs"}
}

func (c *CSharpLang) ExtractSymbols(files []string) ([]types.Symbol, error) {
	var symbols []types.Symbol
	for _, m := range Load(files).Functions() {
		symbols = append(symbols, types.Symbol{
			ID:        m.ID,
			Name:      m.Name,
			Kind:      types.FunctionSymbol,
			Path:      m.File.Path,
			StartLine: m.StartLine,
			EndLine:   m.EndLine,
		})
	}
	return symbols, nil
}

// ExtractFacts reports the calls whose target is known. CalleeQualifier carries
// the full ID of the target, so the analyzer has nothing left to guess.
func (c *CSharpLang) ExtractFacts(files []string) ([]types.Fact, error) {
	p := Load(files)
	var facts []types.Fact
	p.eachCall(func(call *Call) {
		at := line(call.Node)
		if _, name := splitCall(call.Node.ChildByFieldName("function")); name != nil {
			at = line(name) // the last line of a chained call, not the first
		}
		for _, target := range p.Targets(call) {
			facts = append(facts, types.Fact{
				Path:            call.Scope.File.Path,
				Line:            at,
				StartLine:       at,
				EndLine:         at,
				CalleeName:      target.Name,
				CalleeQualifier: target.ID,
			})
		}
	})
	return facts, nil
}
