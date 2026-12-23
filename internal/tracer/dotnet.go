package tracer

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/abhinavdevarakonda/cadr/internal/agents"
)

// The .NET hook is shipped as source and compiled on this machine before the
// first run. .NET refuses to start an app whose startup hook cannot be loaded, so
// anything uncertain here returns an error and the app runs without the hook.

const (
	hookAssembly       = "cadr_hook"
	oldestDotnet       = 8
	dotnetHookVariable = "DOTNET_STARTUP_HOOKS"
)

// prepareDotnetHook returns the folder holding a hook the app started by parts can
// load, compiling it when this is the first run for that .NET version.
func prepareDotnetHook(agent agents.Agent, parts []string, dir string, notify func(string)) (string, error) {
	framework, err := targetFramework(parts, dir)
	if err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	sources, err := agent.Files.ReadDir(".")
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	contents := map[string][]byte{hookAssembly + ".csproj": []byte(hookProject(framework))}
	for _, s := range sources {
		data, err := agent.Files.ReadFile(s.Name())
		if err != nil {
			return "", err
		}
		contents[s.Name()] = data
		hash.Write(data)
	}
	hash.Write(contents[hookAssembly+".csproj"])

	root := filepath.Join(home, ".cadr", "hooks", agent.Name)
	hookDir := filepath.Join(root, fmt.Sprintf("%x-%s", hash.Sum(nil)[:6], framework))
	target := filepath.Join(hookDir, hookAssembly+".dll")
	if _, err := os.Stat(target); err == nil {
		return hookDir, nil
	}

	notify("cadr: preparing the .NET hook (first run only)...")
	if err := os.MkdirAll(root, 0755); err != nil {
		return "", err
	}
	// Built aside and moved into place, so an interrupted build is never loaded.
	work, err := os.MkdirTemp(root, "build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	// Empty files stop MSBuild from picking up settings in a parent folder.
	for _, name := range []string{"Directory.Build.props", "Directory.Build.targets", "Directory.Packages.props"} {
		contents[name] = []byte("<Project />\n")
	}
	for name, data := range contents {
		if err := os.WriteFile(filepath.Join(work, name), data, 0644); err != nil {
			return "", err
		}
	}
	out := filepath.Join(work, "out")
	build := exec.Command(parts[0], "build", filepath.Join(work, hookAssembly+".csproj"),
		"--output", out, "--nologo", "-noAutoResponse", "-nodeReuse:false", "-verbosity:quiet")
	build.Dir = dir // the project's global.json picks the SDK, as it does for the app
	build.Env = withoutVariable(os.Environ(), dotnetHookVariable)
	if output, err := build.CombinedOutput(); err != nil {
		return "", fmt.Errorf("the hook did not compile: %s", firstError(string(output), err))
	}
	if err := os.MkdirAll(hookDir, 0755); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(out, hookAssembly+".dll"), target); err != nil {
		if _, statErr := os.Stat(target); statErr != nil { // else another cadr was faster
			return "", err
		}
	}
	return hookDir, nil
}

// hookProject needs no NuGet packages: the reference assemblies are the ones the
// app itself is compiled against.
func hookProject(framework string) string {
	return `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
    <AssemblyName>` + hookAssembly + `</AssemblyName>
    <Configuration>Release</Configuration>
    <DebugType>none</DebugType>
    <UseAppHost>false</UseAppHost>
    <UseSharedCompilation>false</UseSharedCompilation>
    <NuGetAudit>false</NuGetAudit>
  </PropertyGroup>
  <ItemGroup>
    <FrameworkReference Include="Microsoft.AspNetCore.App" />
  </ItemGroup>
</Project>
`
}

func firstError(output string, err error) string {
	for _, l := range strings.Split(output, "\n") {
		if strings.Contains(l, "error") {
			return strings.TrimSpace(l)
		}
	}
	return err.Error()
}

func withoutVariable(env []string, name string) []string {
	var out []string
	for _, e := range env {
		if key, _, _ := strings.Cut(e, "="); !strings.EqualFold(key, name) {
			out = append(out, e)
		}
	}
	return out
}

// targetFramework finds the .NET version ("net8.0") of the app a command starts.
// A hook built for a newer version than the app's could not be loaded by it.
func targetFramework(parts []string, dir string) (string, error) {
	framework, err := findFramework(parts, dir)
	if err != nil {
		return "", err
	}
	m := frameworkName.FindStringSubmatch(framework)
	if m == nil {
		return "", fmt.Errorf("cannot trace %q apps", framework)
	}
	if major, _ := strconv.Atoi(m[2]); major < oldestDotnet {
		return "", fmt.Errorf("tracing needs .NET %d or newer, this app uses %s", oldestDotnet, m[1])
	}
	return m[1], nil
}

var (
	// net10.0-windows is net10.0 plus Windows APIs; net48 and netstandard2.0 do not match.
	frameworkName    = regexp.MustCompile(`^(net(\d+)\.\d+)(?:-.*)?$`)
	projectFramework = regexp.MustCompile(`<TargetFramework>\s*([^<$\s]+)\s*</TargetFramework>`)
)

func findFramework(parts []string, dir string) (string, error) {
	var command, project, framework string
	args := parts[1:]
	for i := 0; i < len(args) && args[i] != "--"; i++ {
		name, value, joined := strings.Cut(args[i], "=")
		takesValue := name == "--project" || name == "-f" || name == "--framework"
		if takesValue && !joined && i+1 < len(args) {
			i++
			value = args[i]
		}
		switch {
		case name == "--project":
			project = value
		case takesValue:
			framework = value
		case command == "" && !strings.HasPrefix(args[i], "-"):
			command = args[i]
			if strings.EqualFold(filepath.Ext(command), ".dll") {
				return builtFramework(inDir(dir, command))
			}
		}
	}
	switch command {
	case "run":
	case "watch":
		// It replaces DOTNET_STARTUP_HOOKS with its own, and overriding that would
		// break hot reload.
		return "", errors.New("`dotnet watch` leaves no room for the hook, use `dotnet run` instead")
	default:
		return "", errors.New("only `dotnet run` and `dotnet <app>.dll` can be traced")
	}
	if framework != "" {
		return framework, nil
	}

	path, err := projectFile(inDir(dir, project))
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if found := projectFramework.FindAllStringSubmatch(string(data), -1); len(found) == 1 {
		return found[0][1], nil
	}
	// Set in Directory.Build.props or computed: ask MSBuild.
	ask := exec.Command(parts[0], "msbuild", path, "-getProperty:TargetFramework", "-nologo", "-nodeReuse:false")
	ask.Dir = dir
	ask.Env = withoutVariable(os.Environ(), dotnetHookVariable)
	output, err := ask.Output()
	if answer := strings.TrimSpace(string(output)); err == nil && answer != "" {
		return answer, nil
	}
	return "", fmt.Errorf("cannot tell which .NET version %s uses", filepath.Base(path))
}

func inDir(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// projectFile finds the project `dotnet run` would use: the path itself, or the
// only project in a folder.
func projectFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return path, nil
	}
	found, _ := filepath.Glob(filepath.Join(path, "*.*proj"))
	if len(found) != 1 {
		return "", fmt.Errorf("found %d projects in %s; choose one with --project", len(found), path)
	}
	return found[0], nil
}

// builtFramework reads the version of a compiled app from the settings next to it.
func builtFramework(dll string) (string, error) {
	path := strings.TrimSuffix(dll, filepath.Ext(dll)) + ".runtimeconfig.json"
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var config struct {
		RuntimeOptions struct {
			TFM string `json:"tfm"`
		} `json:"runtimeOptions"`
	}
	if err := json.Unmarshal(data, &config); err != nil || config.RuntimeOptions.TFM == "" {
		return "", fmt.Errorf("no .NET version in %s", filepath.Base(path))
	}
	return config.RuntimeOptions.TFM, nil
}
