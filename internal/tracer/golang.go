package tracer

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/abhinavdevarakonda/cadr/internal/agents"
	"github.com/abhinavdevarakonda/cadr/internal/toolwrap"
)

// goTraceVerbs are the go subcommands that actually execute the compiled
// program and are therefore worth instrumenting in v1.
var goTraceVerbs = map[string]bool{"run": true, "test": true}

// goVerbList is the set of known go subcommands, used to locate the verb when
// global flags precede it.
var goVerbList = map[string]bool{
	"build": true, "run": true, "test": true, "install": true, "list": true,
	"vet": true, "generate": true, "work": true, "clean": true, "env": true,
	"bug": true, "doc": true, "fmt": true, "fix": true, "get": true,
	"mod": true, "telemetry": true, "tool": true, "version": true,
}

func runGoCmd(fullCmd string, opts RunOptions) error {
	parts := agents.SplitCommand(fullCmd)
	if len(parts) == 0 {
		return fmt.Errorf("empty command")
	}

	env := os.Environ()
	if goVerbNeedsTrace(parts) {
		if bad := goInstrumentUnsupported(parts); bad != "" {
			// The pre-built runtime import fragment does not match the
			// instrumented standard library, so tracing is skipped rather than
			// failing the user's build.
			fmt.Fprintf(os.Stderr, "cadr: go tracing disabled for %s builds\n", bad)
		} else if supported, reason := toolwrap.OverlaySupported(".", parts); !supported {
			// -modfile cannot be used here (workspace mode / vendoring), so use
			// the legacy per-package -toolexec path.
			fmt.Fprintf(os.Stderr, "cadr: go tracing using -toolexec (%s)\n", reason)
			if goEnv, ok := toolwrap.PrepareEnv("."); ok {
				env = goEnv
				parts = injectToolexec(parts)
			}
		} else if ob, ok := toolwrap.PrepareOverlay("."); ok {
			// Preferred: one shared runtime module via -overlay, so span/seq are
			// process-global and cross-package order is exact.
			env = ob.Env
			parts = injectBuildFlags(parts, ob.OverlayPath, ob.ModFile)
		} else if goEnv, ok := toolwrap.PrepareEnv("."); ok {
			// Fallback: per-package runtime via -toolexec.
			env = goEnv
			parts = injectToolexec(parts)
		}
	}

	if opts.LocalOnly {
		env = append(env, "CADR_LOCAL_ONLY=1")
	}

	cfg := LoadConfig(".")
	if cfg.Protocol == "tcp" {
		env = append(env, "CADR_TCP="+cfg.Port)
	} else {
		env = append(env, "CADR_SOCKET="+cfg.Socket)
	}

	cmd := exec.Command(parts[0], parts[1:]...)
	cmd.Env = env
	cmd.Stdin = os.Stdin
	waitStdout, err := pipeStdout(cmd, opts)
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	scanner := bufio.NewScanner(stderr)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if e, ok := ParseEventLine([]byte(line)); ok {
			if opts.OnEvent != nil {
				opts.OnEvent(e)
			}
			continue
		}
		// Not a trace event: app output, a log line or a panic.
		if opts.OnDiagnostic != nil {
			opts.OnDiagnostic(line)
			continue
		}
		fmt.Fprintln(os.Stderr, line)
	}

	waitErr := cmd.Wait()
	waitStdout()
	return waitErr
}

// goInstrumentUnsupportedFlags are build modes whose standard library differs
// from the fragment built by toolwrap.PrepareEnv, so -toolexec injection is
// skipped to avoid a link-time fingerprint mismatch.
var goInstrumentUnsupportedFlags = []string{"-race", "-msan", "-asan"}

func goInstrumentUnsupported(parts []string) string {
	for _, a := range parts {
		for _, f := range goInstrumentUnsupportedFlags {
			if a == f || strings.HasPrefix(a, f+"=") {
				return f
			}
		}
	}
	return ""
}

// goVerbNeedsTrace reports whether the command is a go invocation that will
// execute user code under the injected toolchain.
func goVerbNeedsTrace(parts []string) bool {
	if len(parts) < 2 {
		return false
	}
	for i := 1; i < len(parts); i++ {
		if goVerbList[parts[i]] {
			return goTraceVerbs[parts[i]]
		}
	}
	return false
}

// injectBuildFlags inserts -overlay and -modfile after the go verb unless the
// user already supplied them.
func injectBuildFlags(parts []string, overlay, modfile string) []string {
	verbIdx := -1
	for i := 1; i < len(parts); i++ {
		if goVerbList[parts[i]] {
			verbIdx = i
			break
		}
	}
	if verbIdx == -1 {
		return parts
	}
	hasOverlay, hasModfile := false, false
	for _, a := range parts {
		if a == "-overlay" || strings.HasPrefix(a, "-overlay=") {
			hasOverlay = true
		}
		if a == "-modfile" || strings.HasPrefix(a, "-modfile=") {
			hasModfile = true
		}
	}
	var flags []string
	if !hasOverlay {
		flags = append(flags, "-overlay="+overlay)
	}
	if !hasModfile {
		flags = append(flags, "-modfile="+modfile)
	}
	if len(flags) == 0 {
		return parts
	}
	out := make([]string, 0, len(parts)+len(flags))
	out = append(out, parts[:verbIdx+1]...)
	out = append(out, flags...)
	out = append(out, parts[verbIdx+1:]...)
	return out
}

// injectToolexec inserts -toolexec after the go verb unless the user already
// supplied one.
func injectToolexec(parts []string) []string {
	verbIdx := -1
	for i := 1; i < len(parts); i++ {
		if goVerbList[parts[i]] {
			verbIdx = i
			break
		}
	}
	if verbIdx == -1 {
		return parts
	}
	for _, a := range parts {
		if a == "-toolexec" || strings.HasPrefix(a, "-toolexec=") {
			return parts
		}
	}

	exe, err := os.Executable()
	if err != nil || exe == "" {
		exe = os.Args[0]
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}

	out := make([]string, 0, len(parts)+1)
	out = append(out, parts[:verbIdx+1]...)
	out = append(out, "-toolexec="+toolwrap.ToolexecValue(exe))
	out = append(out, parts[verbIdx+1:]...)
	return out
}
