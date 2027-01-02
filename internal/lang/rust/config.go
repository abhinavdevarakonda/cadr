package rust

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/abhinavdevarakonda/cadr/internal/lang/universal"
	"github.com/abhinavdevarakonda/cadr/internal/types"
	sitter "github.com/smacker/go-tree-sitter"
	tree_sitter_rust "github.com/smacker/go-tree-sitter/rust"
)

type RustConfig struct{}

func NewRustConfig() *RustConfig {
	return &RustConfig{}
}

func (c *RustConfig) Grammar() *sitter.Language {
	return tree_sitter_rust.GetLanguage()
}

// SymbolQuery and FactQuery return the embedded queries/rust.scm. There is no
// inline fallback copy: the embedded file is the single source, and a missing
// file makes BaseExtractor fail the query compile instead of drifting.
func (c *RustConfig) SymbolQuery() string {
	query, err := universal.LoadSymbolQuery("rust")
	if err != nil {
		return ""
	}
	return query
}

func (c *RustConfig) FactQuery() string {
	query, err := universal.LoadFactQuery("rust")
	if err != nil {
		return ""
	}
	return query
}

func (c *RustConfig) NodeToSymbol(node *sitter.Node, source []byte, path string) (*types.Symbol, error) {
	if node.Type() != "function_item" {
		return nil, nil
	}

	nameNode := node.ChildByFieldName("name")
	if nameNode == nil {
		return nil, fmt.Errorf("rust: function name not found")
	}

	funcName := nameNode.Content(source)
	module := moduleFromPath(path)
	owner := enclosingImplType(node, source)

	var id string
	if owner != "" {
		id = fmt.Sprintf("%s.%s.%s", module, owner, funcName)
	} else {
		id = fmt.Sprintf("%s.%s", module, funcName)
	}

	return &types.Symbol{
		ID:        id,
		Name:      funcName,
		Kind:      types.FunctionSymbol,
		Path:      path,
		StartLine: int(node.StartPoint().Row) + 1,
		EndLine:   int(node.EndPoint().Row) + 1,
	}, nil
}

func (c *RustConfig) NodeToFact(node *sitter.Node, source []byte, path string) (*types.Fact, error) {
	if node.Type() != "call_expression" {
		return nil, nil
	}

	funcNode := node.ChildByFieldName("function")
	if funcNode == nil {
		return nil, fmt.Errorf("rust: call has no function child")
	}

	calleeName, calleeQualifier := describeCallee(funcNode, source)
	if calleeName == "" {
		// Calls on receivers we cannot name (indexing, closures, ...) are not
		// facts; the analyzer links what it can by name.
		return nil, nil
	}

	return &types.Fact{
		Path:            path,
		Line:            int(node.StartPoint().Row) + 1,
		StartLine:       int(node.StartPoint().Row) + 1,
		EndLine:         int(node.EndPoint().Row) + 1,
		CalleeName:      calleeName,
		CalleeQualifier: calleeQualifier,
	}, nil
}

// describeCallee reduces a call target to the callee name and a qualifier the
// analyzer can match against dotted symbol IDs (`module.Type.method`).
// Instance-method receivers are intentionally left unqualified: `v.method()`
// has no type at this level, so the analyzer's name fallback decides.
func describeCallee(node *sitter.Node, source []byte) (name, qualifier string) {
	if node == nil {
		return "", ""
	}
	switch node.Type() {
	case "identifier":
		return node.Content(source), ""
	case "generic_function":
		return describeCallee(node.ChildByFieldName("function"), source)
	case "field_expression":
		field := node.ChildByFieldName("field")
		if field == nil {
			return "", ""
		}
		return field.Content(source), ""
	case "scoped_identifier":
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			return "", ""
		}
		return nameNode.Content(source), lastPathSegment(node.ChildByFieldName("path"), source)
	}
	return "", ""
}

// lastPathSegment returns the segment just before a path call's name:
// `Foo::new` -> Foo, `crate::a::b::f` -> b. The final segment is the callee.
func lastPathSegment(pathNode *sitter.Node, source []byte) string {
	if pathNode == nil {
		return ""
	}
	text := strings.TrimSpace(pathNode.Content(source))
	if i := strings.Index(text, "<"); i >= 0 {
		text = text[:i]
	}
	parts := strings.Split(text, "::")
	last := strings.TrimSpace(parts[len(parts)-1])
	return strings.TrimSpace(last)
}

// enclosingImplType returns the type an impl method belongs to, or "" for a
// free function. `impl Trait for Foo` reports Foo: the type field is the
// implementing type.
func enclosingImplType(node *sitter.Node, source []byte) string {
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		if parent.Type() == "impl_item" {
			return typeName(parent.ChildByFieldName("type"), source)
		}
	}
	return ""
}

// typeName reduces an impl type node to its bare identifier: Foo, Foo<T>,
// crate::a::Foo, and &Foo all report their type name.
func typeName(node *sitter.Node, source []byte) string {
	if node == nil {
		return ""
	}
	switch node.Type() {
	case "type_identifier", "identifier":
		return node.Content(source)
	case "generic_type":
		return typeName(node.ChildByFieldName("type"), source)
	case "scoped_type_identifier", "scoped_identifier":
		return typeName(node.ChildByFieldName("name"), source)
	}
	for i := 0; i < int(node.NamedChildCount()); i++ {
		if name := typeName(node.NamedChild(i), source); name != "" {
			return name
		}
	}
	return ""
}

func moduleFromPath(path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)
	if name == "" {
		return "module"
	}
	return name
}
