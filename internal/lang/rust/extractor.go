package rust

import (
	"github.com/abhinavdevarakonda/cadr/internal/lang"
	"github.com/abhinavdevarakonda/cadr/internal/lang/treesitter"
	"github.com/abhinavdevarakonda/cadr/internal/types"
)

type RustLang struct{}

func init() {
	lang.Register(&RustLang{})
}

func (r *RustLang) Extensions() []string {
	return []string{".rs"}
}

func (r *RustLang) ExtractSymbols(files []string) ([]types.Symbol, error) {
	config := NewRustConfig()
	extractor := treesitter.NewBaseExtractor(config)
	return extractor.ExtractSymbols(files)
}

func (r *RustLang) ExtractFacts(files []string) ([]types.Fact, error) {
	config := NewRustConfig()
	extractor := treesitter.NewBaseExtractor(config)
	return extractor.ExtractFacts(files)
}
