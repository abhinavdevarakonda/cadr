package tracer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTargetFramework(t *testing.T) {
	project := func(framework string) string {
		return `<Project Sdk="Microsoft.NET.Sdk.Web"><PropertyGroup><TargetFramework>` + framework + `</TargetFramework></PropertyGroup></Project>`
	}
	root := t.TempDir()
	for path, body := range map[string]string{
		"Api/Api.csproj":                    project("net10.0"),
		"Win/Win.csproj":                    project(" net9.0-windows "),
		"Old/Old.csproj":                    project("net48"),
		"Six/Six.csproj":                    project("net6.0"),
		"Two/A.csproj":                      project("net8.0"),
		"Two/B.csproj":                      project("net8.0"),
		"out/Api.runtimeconfig.json":        `{"runtimeOptions":{"tfm":"net8.0"}}`,
		"out/Standalone.runtimeconfig.json": `{"runtimeOptions":{}}`,
	} {
		path = filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		dir  string
		args []string
		want string // "" = must be refused
	}{
		{"Api", []string{"run"}, "net10.0"},
		{"", []string{"run", "--project", "Api"}, "net10.0"},
		{"", []string{"run", "--project=Api/Api.csproj", "-c", "Release"}, "net10.0"},
		{"", []string{"watch", "--project", "Api", "run"}, "net10.0"},
		{"", []string{"--project", "Api", "run"}, "net10.0"},
		{"Win", []string{"run"}, "net9.0"},
		{"Api", []string{"run", "-f", "net8.0"}, "net8.0"},
		{"Api", []string{"run", "--", "-f", "net8.0"}, "net10.0"},
		{"", []string{"out/Api.dll", "--project", "Six"}, "net8.0"},
		{"", []string{"out/Standalone.dll"}, ""},
		{"", []string{"out/Missing.dll"}, ""},
		{"Old", []string{"run"}, ""},
		{"Six", []string{"run"}, ""},
		{"Two", []string{"run"}, ""},
		{"", []string{"run"}, ""},
		{"Api", []string{"test"}, ""},
		{"Api", nil, ""},
	} {
		got, err := targetFramework(append([]string{"dotnet"}, tc.args...), filepath.Join(root, tc.dir))
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("in %q, dotnet %v: got %q, %v; want %q", tc.dir, tc.args, got, err, tc.want)
		}
	}
}

func TestWithoutVariable(t *testing.T) {
	got := withoutVariable([]string{"A=1", "dotnet_startup_hooks=x", "DOTNET_STARTUP_HOOKS_X=2"}, dotnetHookVariable)
	if len(got) != 2 || got[0] != "A=1" || got[1] != "DOTNET_STARTUP_HOOKS_X=2" {
		t.Errorf("got %v", got)
	}
}
