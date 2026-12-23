package analyzer

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/abhinavdevarakonda/cadr/internal/graph"
	"github.com/abhinavdevarakonda/cadr/internal/lang"
	"github.com/abhinavdevarakonda/cadr/internal/types"
	ignore "github.com/sabhiram/go-gitignore"
)

var ErrScanLimitExceeded = errors.New("cadr: aborted scanning — scanned more than 50,000 source files. Please configure ignores in .cadr/ignore or .gitignore")

var BypassPrompt = false

type Result struct {
	Root  string
	Graph *graph.Graph
}

type ScanResult struct {
	Root        string
	Files       []string
	Directories []string
}

// Analyze scans root and builds its static graph. A missing or unreadable
// path is reported as an error instead of panicking; the scan-limit and
// too-many-files paths keep returning an empty graph with a nil error because
// they are expected, recoverable outcomes rather than bugs in user input.
func Analyze(root string) (Result, error) {
	scan, err := Scan(root)
	if err != nil {
		if errors.Is(err, ErrScanLimitExceeded) {
			fmt.Fprintln(os.Stderr, err.Error())
			return Result{Root: root, Graph: graph.New()}, nil
		}
		return Result{Root: root, Graph: graph.New()}, fmt.Errorf("failed to scan %q: %w", root, err)
	}

	langs := lang.All()

	var totalSrc int
	for _, l := range langs {
		totalSrc += len(filterByExtension(scan.Files, l.Extensions()))
	}
	if totalSrc > 50000 {
		fmt.Fprintf(os.Stderr, "cadr: skipping analysis — %d source files is too many (limit: 50000). Set up a .gitignore or use a project-specific directory.\n", totalSrc)
		return Result{Root: root, Graph: graph.New()}, nil
	}
	if totalSrc > 5000 {
		fmt.Fprintf(os.Stderr, "cadr: warning — analyzing %d source files, this may use a lot of memory\n", totalSrc)
		if !hasYesFlag() {
			if !promptYesNo("Do you want to proceed?") {
				fmt.Fprintln(os.Stderr, "cadr: aborted analysis.")
				os.Exit(0)
			}
		}
	}

	var symbols []types.Symbol
	var facts []types.Fact

	for _, l := range langs {
		files := filterByExtension(scan.Files, l.Extensions())

		extractedSymbols, _ := l.ExtractSymbols(files)
		extractedFacts, _ := l.ExtractFacts(files)

		symbols = append(symbols, extractedSymbols...)
		facts = append(facts, extractedFacts...)
	}

	// fmt.Println("total symbols:", len(symbols), "total facts:", len(facts))
	res := Build(scan, symbols, facts)
	res.Root = root
	return res, nil
}

func Scan(root string) (*ScanResult, error) {
	res := &ScanResult{Root: root}

	var ign *ignore.GitIgnore
	ignPath := filepath.Join(root, ".gitignore")
	if _, err := os.Stat(ignPath); err == nil {
		ign, _ = ignore.CompileIgnoreFile(ignPath)
	}

	var cadrIgn *ignore.GitIgnore
	cadrIgnPath := filepath.Join(root, ".cadr", "ignore")
	if _, err := os.Stat(cadrIgnPath); err == nil {
		cadrIgn, _ = ignore.CompileIgnoreFile(cadrIgnPath)
	}

	langs := lang.All()
	extsMap := make(map[string]bool)
	for _, l := range langs {
		for _, ext := range l.Extensions() {
			extsMap[ext] = true
		}
	}

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsPermission(err) || strings.Contains(err.Error(), "permission") || strings.Contains(err.Error(), "not permitted") {
				if info != nil && info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			return err
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		if (ign != nil && ign.MatchesPath(rel)) || (cadrIgn != nil && cadrIgn.MatchesPath(rel)) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if info.IsDir() {
			name := info.Name()
			if name == ".git" || name == "node_modules" || name == "bower_components" || name == "vendor" ||
				name == "venv" || name == ".venv" || name == "env" || name == ".env" || name == "virtualenv" ||
				name == "__pycache__" || name == ".tox" || name == ".pytest_cache" || name == ".mypy_cache" ||
				name == "dist" || name == "build" || name == "out" || name == "target" || name == "bin" || name == "obj" ||
				name == ".next" || name == ".nuxt" || name == ".svelte-kit" || name == ".docusaurus" || name == ".vuepress" ||
				name == ".cache" || name == "tmp" || name == "temp" || name == ".temp" ||
				name == "coverage" || name == ".nyc_output" ||
				name == ".svn" || name == ".hg" || name == ".vs" ||
				name == ".idea" || name == ".vscode" || name == ".settings" || name == ".project" {
				return filepath.SkipDir
			}
			return nil
		}

		base := filepath.Base(path)
		// Skip hidden metadata files (except common configs like .env)
		if strings.HasPrefix(base, ".") && base != ".env" && base != ".env.example" && base != ".gitignore" {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if isBinaryExt(ext) {
			return nil
		}

		res.Files = append(res.Files, path)
		if len(res.Files) > 50000 {
			return ErrScanLimitExceeded
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	// Populate res.Directories dynamically based on the parent paths of res.Files
	dirsMap := make(map[string]bool)
	for _, file := range res.Files {
		dir := filepath.Dir(file)
		for dir != root && dir != "." && dir != "/" && dir != "" {
			if dirsMap[dir] {
				break
			}
			dirsMap[dir] = true
			dir = filepath.Dir(dir)
		}
	}
	for dir := range dirsMap {
		res.Directories = append(res.Directories, dir)
	}

	return res, nil
}

func Build(scan *ScanResult, symbols []types.Symbol, facts []types.Fact) Result {
	g := graph.New()

	// all paths inside the graph must be relative to project root
	normalize := func(p string) string {
		rel, err := filepath.Rel(scan.Root, p)
		if err != nil {
			return p
		}
		if rel == "" {
			return "."
		}
		return rel
	}

	// directories
	for _, dir := range scan.Directories {
		d := normalize(dir)

		g.AddNode(&graph.Node{
			ID:   d,
			Type: graph.DirectoryNode,
			Name: filepath.Base(d),
			Path: d,
		})

		if d != "." {
			g.AddEdge(filepath.Dir(d), d, graph.ContainsEdge, 0)
		}
	}

	// files
	for _, file := range scan.Files {
		f := normalize(file)

		g.AddNode(&graph.Node{
			ID:   f,
			Type: graph.FileNode,
			Name: filepath.Base(f),
			Path: f,
		})

		g.AddEdge(filepath.Dir(f), f, graph.ContainsEdge, 0)
	}

	// functions (symbols)
	for _, sym := range symbols {
		p := normalize(sym.Path)

		g.AddNode(&graph.Node{
			ID:      sym.ID,
			Type:    graph.FunctionNode,
			Name:    sym.Name,
			Path:    p,
			Line:    sym.StartLine,
			EndLine: sym.EndLine,
		})

		g.AddEdge(p, sym.ID, graph.ContainsEdge, 0)
	}

	symbolsByFile := make(map[string][]types.Symbol)
	symbolsByName := make(map[string][]types.Symbol)
	for _, sym := range symbols {
		symbolsByFile[sym.Path] = append(symbolsByFile[sym.Path], sym)
		symbolsByName[sym.Name] = append(symbolsByName[sym.Name], sym)
	}

	for _, fact := range facts {
		caller := findCaller(fact, symbolsByFile)
		callee := findCallee(fact, symbolsByName)
		if caller != "" && callee != "" {
			g.AddEdge(caller, callee, graph.CallsEdge, fact.Line)
		}
	}

	g.BuildIndex()

	return Result{Graph: g}
}

func findCaller(f types.Fact, symbolsByFile map[string][]types.Symbol) string {
	for _, sym := range symbolsByFile[f.Path] {
		if f.StartLine >= sym.StartLine && f.EndLine <= sym.EndLine {
			return sym.ID
		}
	}
	return ""
}

func findCallee(f types.Fact, symbolsByName map[string][]types.Symbol) string {
	var candidates []types.Symbol

	for _, sym := range symbolsByName[f.CalleeName] {
		// An extractor that resolved the call itself passes the exact ID.
		if sym.ID == f.CalleeQualifier {
			return sym.ID
		}
		if f.CalleeQualifier != "" && strings.Contains(sym.ID, f.CalleeQualifier) {
			candidates = append(candidates, sym)
		}
	}

	// If no qualified match was found (e.g. method called on an instance variable like 's.Start()'),
	// fall back to candidates matching the callee name
	if len(candidates) == 0 {
		candidates = append(candidates, symbolsByName[f.CalleeName]...)
	}

	if len(candidates) == 0 {
		return ""
	}

	// if only one candidate, return it
	if len(candidates) == 1 {
		return candidates[0].ID
	}

	// prefer symbols from same package/dir as caller
	// handles same package calls better
	callerDir := filepath.Dir(f.Path)
	for _, sym := range candidates {
		if filepath.Dir(sym.Path) == callerDir {
			return sym.ID
		}
	}

	// fallback, return first match
	return candidates[0].ID
}

func filterByExtension(files []string, exts []string) []string {
	var out []string
	for _, f := range files {
		for _, e := range exts {
			if strings.HasSuffix(f, e) {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

func hasYesFlag() bool {
	if BypassPrompt {
		return true
	}
	for _, arg := range os.Args {
		if arg == "-y" || arg == "--yes" {
			return true
		}
	}
	return false
}

// Confirm asks a yes/no question, honoring the global -y/--yes flag.
func Confirm(message string) bool {
	if hasYesFlag() {
		return true
	}
	return promptYesNo(message)
}

func promptYesNo(message string) bool {
	fmt.Fprintf(os.Stderr, "%s [y/N]: ", message)
	reader := bufio.NewReader(os.Stdin)
	text, err := reader.ReadString('\n')
	if err != nil {
		return false
	}
	text = strings.TrimSpace(strings.ToLower(text))
	return text == "y" || text == "yes"
}

func isBinaryExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".ico", ".webp", ".pdf",
		".zip", ".tar", ".gz", ".tgz", ".rar", ".7z",
		".pyc", ".pyo", ".o", ".a", ".so", ".dylib", ".dll", ".exe",
		".bin", ".class", ".wasm", ".db", ".sqlite", ".sqlite3",
		".woff", ".woff2", ".ttf", ".eot", ".mp4", ".mp3", ".mov", ".avi":
		return true
	}
	return false
}
