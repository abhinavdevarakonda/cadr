package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/abhinavdevarakonda/cadr/internal/agents"
	"github.com/abhinavdevarakonda/cadr/internal/analyzer"
	"github.com/abhinavdevarakonda/cadr/internal/frameworks"
	"github.com/abhinavdevarakonda/cadr/internal/graph"
	_ "github.com/abhinavdevarakonda/cadr/internal/lang/c"
	_ "github.com/abhinavdevarakonda/cadr/internal/lang/golang"
	_ "github.com/abhinavdevarakonda/cadr/internal/lang/javascript"
	_ "github.com/abhinavdevarakonda/cadr/internal/lang/python"
	"github.com/abhinavdevarakonda/cadr/internal/server"
	"github.com/abhinavdevarakonda/cadr/internal/toolwrap"
	"github.com/abhinavdevarakonda/cadr/internal/tracer"
	"github.com/abhinavdevarakonda/cadr/internal/tui"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

var _ = agents.DetectLanguage // reference to avoid unused import

func main() {
	// Hidden -toolexec entry point: `cadr tool-wrap <tool> [args...]`. This must
	// run before flag stripping so wrapper arguments are never reinterpreted.
	if len(os.Args) > 1 && os.Args[1] == "tool-wrap" {
		os.Exit(toolwrap.Run(os.Args[2:]))
	}

	// Parse and strip global flags (-y, --yes, --tcp)
	var cleanArgs []string
	for i := 0; i < len(os.Args); i++ {
		arg := os.Args[i]
		if arg == "-y" || arg == "--yes" {
			analyzer.BypassPrompt = true
			continue
		}
		if arg == "--tcp" {
			os.Setenv("CADR_FORCE_TCP", "1")
			if i+1 < len(os.Args) && !strings.HasPrefix(os.Args[i+1], "-") {
				isPort := true
				for _, c := range os.Args[i+1] {
					if c < '0' || c > '9' {
						isPort = false
						break
					}
				}
				if isPort {
					os.Setenv("CADR_TCP_PORT", os.Args[i+1])
					i++
				}
			}
			continue
		}
		if strings.HasPrefix(arg, "--tcp=") {
			os.Setenv("CADR_FORCE_TCP", "1")
			port := strings.TrimPrefix(arg, "--tcp=")
			if port != "" {
				os.Setenv("CADR_TCP_PORT", port)
			}
			continue
		}
		cleanArgs = append(cleanArgs, arg)
	}
	os.Args = cleanArgs

	// cadr or cadr <path> → open TUI directly
	if len(os.Args) < 2 {
		startUnifiedTUI(".")
		return
	}

	command := os.Args[1]

	path := "."
	if len(os.Args) > 2 {
		path = os.Args[2]
	}

	// if the first arg looks like a path (not a known subcommand), open TUI on it
	knownCommands := map[string]bool{
		"analyze": true, "impact": true, "export": true,
		"serve": true, "mcp": true, "run": true, "rec": true,
		"api":     true,
		"trace":   true,
		"version": true, "--version": true, "-v": true,
		"tool-wrap": true,
	}
	if !knownCommands[command] {
		if _, err := os.Stat(command); err != nil {
			fmt.Fprintf(os.Stderr, "cadr: unknown command or path not found: %s\n", command)
			os.Exit(2)
		}
		result := analyzeOrExit(command)
		startUnifiedTUIAt(result.Graph, command)
		return
	}

	switch command {
	case "api":
		if len(os.Args) > 2 {
			sub := os.Args[2]
			if sub == "add" || sub == "list" || sub == "delete" || sub == "rm" {
				switch sub {
				case "add":
					runAPIAddCmd(os.Args[3:])
				case "list":
					runAPIListCmd(os.Args[3:])
				case "delete", "rm":
					runAPIDeleteCmd(os.Args[3:])
				}
				return
			}
		}

		globalMode := false
		targetPath := "."
		for i := 2; i < len(os.Args); i++ {
			arg := os.Args[i]
			if arg == "--global" || arg == "-g" {
				globalMode = true
			} else if !strings.HasPrefix(arg, "-") {
				targetPath = arg
			}
		}
		runAPICmd(targetPath, globalMode)

	case "analyze":
		result := analyzeOrExit(path)
		g := result.Graph

		var functionCount int
		var callEdgeCount int

		for _, n := range g.Nodes {
			if n.Type == graph.FunctionNode {
				functionCount++
			}
		}

		for _, e := range g.Edges {
			if e.Type == graph.CallsEdge {
				callEdgeCount++
			}
		}

		fmt.Println("cadr Analysis Summary")
		fmt.Println("------------------------")
		fmt.Printf("Functions: %d\n", functionCount)
		fmt.Printf("Call edges: %d\n", callEdgeCount)
		fmt.Printf("Total nodes: %d\n", len(g.Nodes))
		fmt.Printf("Total edges: %d\n", len(g.Edges))

	case "impact":
		if len(os.Args) < 3 {
			fmt.Println("usage: cadr impact [path] <symbol>")
			return
		}

		var path string
		var rawInput string

		if len(os.Args) == 3 {
			path = "."
			rawInput = os.Args[2]
		} else {
			path = os.Args[2]
			rawInput = os.Args[3]
		}

		result := analyzeOrExit(path)
		g := result.Graph

		resolvedId, err := resolveSymbol(g, rawInput)
		if err != nil {
			fmt.Println(err)
			return
		}

		impacted := analyzer.ImpactAnalysis(g, resolvedId)

		if len(impacted) == 0 {
			fmt.Println("no impacted functions.")
			return
		}

		fmt.Println("Impacted functions:")
		for _, fn := range impacted {
			fmt.Printf("  %s (line %d)\n", fn.ID, fn.Line)
		}

	case "export":
		result := analyzeOrExit(path)

		data, err := json.MarshalIndent(result.Graph, "", " ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "cadr: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(string(data))

	case "serve":
		result := analyzeOrExit(path)

		srv := server.New(result.Graph)
		if err := srv.Start("localhost:6433"); err != nil {
			fmt.Fprintf(os.Stderr, "cadr: %v\n", err)
			os.Exit(1)
		}

	case "mcp":
		// empty result so we can start the server immediately
		results := server.NewResultStore(&analyzer.Result{Root: path})
		mcpSrv := server.NewMCPServer(results)
		stdioSrv := mcpserver.NewStdioServer(mcpSrv)

		// run analysis in background so it doesn't block server startup
		go func() {
			fullResult, err := analyzer.Analyze(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "cadr: %v\n", err)
				results.Set(&analyzer.Result{Root: path, Graph: graph.New()})
				return
			}
			results.Set(&fullResult)
		}()

		if err := stdioSrv.Listen(context.Background(), os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "cadr: %v\n", err)
			os.Exit(1)
		}

	case "run":
		var langOverride string
		cmdIdx := 2
		if len(os.Args) >= 4 && (os.Args[2] == "-l" || os.Args[2] == "--lang" || os.Args[2] == "--language") {
			langOverride = os.Args[3]
			cmdIdx = 4
		}

		var cmdStr string
		if len(os.Args) > cmdIdx {
			cmdStr = strings.Join(os.Args[cmdIdx:], " ")
		} else {
			var cfgLang string
			cmdStr, cfgLang = loadDefaultRunCmd(".")
			if langOverride == "" {
				langOverride = cfgLang
			}
		}

		if cmdStr == "" {
			fmt.Println("Usage: cadr run [-l <language>] [<command>]")
			fmt.Println("Error: No command specified, and no 'run_cmd' found in cadr.yaml.")
			return
		}

		// We don't need a callback here because the tracer itself
		// (if it's our py_trace) will connect to the local socket
		// server started by 'cadr flow'.
		// Capture the child's stderr for crash records and forward them to a TUI
		// listening on the socket (`cadr .` in another terminal) — the TUI only
		// receives events otherwise, so it could never mark a failure.
		serverLog := startServerLog(cmdStr)
		if serverLog != nil {
			defer serverLog.Close()
		}
		diag := tracer.NewDiagnostics()
		sender := tracer.NewDiagSender(tracer.LoadConfig("."))
		defer sender.Close()
		inCrash := false
		lastSig := ""
		// A crash record grows as its stack arrives (message, then frames), so send
		// the whole current list whenever its shape changes; the TUI's handler is
		// idempotent.
		forward := func() {
			errs := diag.Errors()
			if len(errs) == 0 {
				return
			}
			sig := fmt.Sprintf("%d", len(errs))
			for _, e := range errs {
				sig += fmt.Sprintf("|%s|%s|%s:%d|%d", e.Kind, e.Message, e.Fn, e.Line, len(e.Frames))
			}
			if sig == lastSig {
				return
			}
			lastSig = sig
			sender.Send(errs)
		}
		onDiag := func(line string) {
			diag.Add(line)
			fmt.Fprintln(os.Stderr, line) // keep showing the app's own output
			if serverLog != nil {
				fmt.Fprintln(serverLog, line) // tee for the TUI's logs screen
			}
			if tracer.LooksLikeCrash(line) {
				inCrash = true
			}
			if inCrash {
				forward()
			}
		}
		if err := tracer.RunCommand(cmdStr, tracer.RunOptions{
			LangOverride: langOverride,
			OnEvent: func(e tracer.Event) {
				// Fallback: If socket fails, we still see something here
				fmt.Fprintf(os.Stderr, " [TRACE FALLBACK] %s\n", e.Name)
			},
			OnDiagnostic: onDiag,
			// Stdout is not a trace channel, but request logs from frameworks
			// like gin land here; tee them so the logs screen sees them too.
			OnStdout: func(line string) {
				if serverLog != nil {
					fmt.Fprintln(serverLog, line)
				}
			},
		}); err != nil {
			forward()
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}
		forward()

	case "rec":
		var langOverride string
		cmdIdx := 2
		if len(os.Args) >= 4 && (os.Args[2] == "-l" || os.Args[2] == "--lang" || os.Args[2] == "--language") {
			langOverride = os.Args[3]
			cmdIdx = 4
		}

		var cmdStr string
		if len(os.Args) > cmdIdx {
			cmdStr = strings.Join(os.Args[cmdIdx:], " ")
		} else {
			var cfgLang string
			cmdStr, cfgLang = loadDefaultRunCmd(".")
			if langOverride == "" {
				langOverride = cfgLang
			}
		}

		if cmdStr == "" {
			fmt.Println("Usage: cadr rec [-l <language>] [<command>]")
			fmt.Println("Error: No command specified, and no 'run_cmd' found in cadr.yaml.")
			return
		}

		lang := langOverride
		if lang == "" {
			lang = agents.DetectLanguage(cmdStr)
		}
		store := tracer.NewRunStore(".")
		rw, err := store.Create(cmdStr, lang, toolwrap.TraceModeFromEnv())
		if err != nil {
			fmt.Printf("Error creating run: %v\n", err)
			os.Exit(1)
		}
		// Finalize the run (write the manifest + summary) even when the user
		// interrupts a long-running server with Ctrl-C. Diagnostics must be
		// attached first, or the crash that was just logged is lost.
		diag := tracer.NewDiagnostics()
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		go func() {
			<-sigCh
			rw.SetDiagnostics(diag)
			_ = rw.Close(130)
			os.Exit(130)
		}()

		// Start listener so the agent can connect (UDS or TCP according to config)
		cfg := tracer.LoadConfig(".")
		var ln net.Listener
		if cfg.Protocol == "tcp" {
			ln, err = net.Listen("tcp", "localhost:"+cfg.Port)
		} else {
			_ = os.Remove(cfg.Socket)
			ln, err = net.Listen("unix", cfg.Socket)
			defer os.Remove(cfg.Socket)
		}
		if err != nil {
			fmt.Printf("Error starting listener: %v\n", err)
			os.Exit(1)
		}
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					scanner := bufio.NewScanner(c)
					scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
					for scanner.Scan() {
						_ = rw.WriteLine(scanner.Text())
					}
				}(conn)
			}
		}()

		fmt.Fprintf(os.Stderr, "Recording trace to .cadr/traces/runs/%s.jsonl...\n", rw.ID())
		runErr := tracer.RunCommand(cmdStr, tracer.RunOptions{
			LangOverride: langOverride,
			OnEvent:      func(tracer.Event) {},
			// Keep the CLI's old behaviour of showing the program's own output,
			// while also recording it for `cadr trace summary`.
			OnDiagnostic: func(line string) {
				diag.Add(line)
				fmt.Fprintln(os.Stderr, line)
			},
		})
		ln.Close()
		rw.SetDiagnostics(diag)

		exitCode := 0
		if runErr != nil {
			if ee, ok := runErr.(*exec.ExitError); ok {
				exitCode = ee.ExitCode()
			} else {
				exitCode = 1
			}
		}
		if err := rw.Close(exitCode); err != nil {
			fmt.Printf("Error finalizing run: %v\n", err)
		}
		fmt.Fprintf(os.Stderr, "Trace saved to .cadr/traces/runs/%s.jsonl\n", rw.ID())
		if runErr != nil {
			fmt.Printf("Error: %v\n", runErr)
			os.Exit(exitCode)
		}

	case "trace":
		runTraceCmd(os.Args[2:])

	case "version", "--version", "-v":
		fmt.Println("cadr version 0.4.0")

	default:
		fmt.Println("unknown command:", command)
	}
}

func resolveSymbol(g *graph.Graph, input string) (string, error) {
	if _, exists := g.Nodes[input]; exists {
		return input, nil
	}

	var matches []string

	for id, node := range g.Nodes {
		if node.Type != graph.FunctionNode {
			continue
		}

		if node.Name == input {
			matches = append(matches, id)
		}
	}

	if len(matches) == 1 {
		return matches[0], nil
	}

	if len(matches) > 1 {
		return "", fmt.Errorf(
			"ambiguous symbol %q. Possible matches:\n %s",
			input,
			strings.Join(matches, "\n  "),
		)
	}

	return "", fmt.Errorf("symbol %q not found", input)
}

// analyzeOrExit runs the analyzer for a CLI command and exits with the CLI
// error contract (message on stderr, exit 2) if the path cannot be read.
func analyzeOrExit(root string) analyzer.Result {
	result, err := analyzer.Analyze(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cadr: %v\n", err)
		os.Exit(2)
	}
	return result
}

func loadDefaultRunCmd(root string) (string, string) {
	cfgPath := filepath.Join(root, ".cadr", "config.yaml")
	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		cfgPath = filepath.Join(root, "cadr.yaml")
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return "", ""
	}

	var runCmd, runLang string
	lines := strings.Split(string(data), "\n")
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		parts := strings.SplitN(trimmed, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])

		if key == "run_cmd" {
			runCmd = val
		} else if key == "run_lang" {
			runLang = val
		}
	}
	return runCmd, runLang
}

// startUnifiedTUI analyzes root and opens the unified shell (screens: 1 main,
// 2 api, 3 logs) landing on the main screen.
func startUnifiedTUI(path string) {
	result := analyzeOrExit(path)
	startUnifiedTUIAt(result.Graph, path)
}

// startUnifiedTUIAt is startUnifiedTUI with a pre-built graph.
func startUnifiedTUIAt(g *graph.Graph, path string) {
	cfg := loadAPIConfig(path)
	if err := tui.StartUnified(g, path, loadEndpointsForTUI(path), cfg, tui.ScreenMain); err != nil {
		fmt.Fprintf(os.Stderr, "cadr: %v\n", err)
		os.Exit(1)
	}
}

// loadEndpointsForTUI gathers endpoints for the API screen: the dynamic cache
// first (written when the app last ran under tracing), falling back to a
// static framework scan of the source tree.
func loadEndpointsForTUI(root string) []frameworks.Endpoint {
	if endpoints, err := loadDynamicEndpoints(root); err == nil && len(endpoints) > 0 {
		return endpoints
	}
	scan, err := analyzer.Scan(root)
	if err != nil {
		return nil
	}
	return frameworks.DetectAll(scan.Files)
}

// startServerLog truncates the shared server log the unified TUI's logs screen
// tails, writing the run command as the first line. Returning nil (e.g. when
// .cadr cannot be created) just disables the tee.
func startServerLog(cmd string) *os.File {
	p := filepath.Join(".cadr", "cache", "server.log")
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return nil
	}
	f, err := os.Create(p)
	if err != nil {
		return nil
	}
	fmt.Fprintf(f, "$ cadr run %s\n", cmd)
	return f
}
