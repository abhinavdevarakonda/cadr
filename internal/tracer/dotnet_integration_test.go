package tracer

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const dotnetApp = `
var builder = WebApplication.CreateBuilder(args);
builder.Logging.ClearProviders();
var app = builder.Build();
app.Urls.Add("http://127.0.0.1:0");
app.MapGet("/ok/{id:int}", Handlers.Ok);
app.MapGet("/lambda", () => "x");
app.MapGet("/fail", Handlers.Fail);
app.MapGet("/caught", Handlers.Caught);
await app.StartAsync();
using var client = new HttpClient { BaseAddress = new Uri(app.Urls.First()) };
foreach (var path in new[] { "/ok/7?token=secret", "/lambda", "/fail", "/caught", "/missing" })
    Console.WriteLine(path + " " + (int)(await client.GetAsync(path)).StatusCode);
await app.StopAsync();
Console.WriteLine("hook variable: [" + Environment.GetEnvironmentVariable("DOTNET_STARTUP_HOOKS") + "]");

static class Handlers
{
    public static async Task<string> Ok(int id) { await Task.Delay(20); return "ok " + id; }
    public static async Task<string> Fail()
    {
        await Task.Yield();
        throw new InvalidOperationException("broken");
    }
    public static IResult Caught()
    {
        try { return Results.Ok(int.Parse("nope")); }
        catch (FormatException) { return Results.StatusCode(500); }
    }
}
`

// Runs a real app: the hook is compiled, loaded, and reports requests, failures and
// routes. The app calls its own endpoints and stops.
func TestDotnetRunIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a .NET app")
	}
	version, err := exec.Command("dotnet", "--version").Output()
	if err != nil {
		t.Skip("the .NET SDK is not installed")
	}
	framework := "net" + strings.SplitN(string(version), ".", 2)[0] + ".0"

	root := t.TempDir()
	write := func(name, body string) {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("App/App.csproj", `<Project Sdk="Microsoft.NET.Sdk.Web"><PropertyGroup><TargetFramework>`+framework+
		`</TargetFramework><ImplicitUsings>enable</ImplicitUsings></PropertyGroup></Project>`)
	write("App/Program.cs", dotnetApp)

	// A home folder of its own, but the user's package cache.
	home, _ := os.UserHomeDir()
	if os.Getenv("NUGET_PACKAGES") == "" {
		t.Setenv("NUGET_PACKAGES", filepath.Join(home, ".nuget", "packages"))
	}
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DOTNET_NOLOGO", "1")
	t.Setenv("CADR_LOCAL_ONLY", "")
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(free.Addr().(*net.TCPAddr).Port)
	free.Close()
	t.Setenv("CADR_FORCE_TCP", "1")
	t.Setenv("CADR_TCP_PORT", port)
	t.Chdir(root)

	run := func(command string) (events []Event, stdout, stderr []string) {
		t.Helper()
		var mu sync.Mutex
		ln, err := StartListener(".", func(e Event) { mu.Lock(); events = append(events, e); mu.Unlock() })
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		started := time.Now()
		err = RunCommand(command, RunOptions{
			OnStdout:     func(l string) { mu.Lock(); stdout = append(stdout, l); mu.Unlock() },
			OnDiagnostic: func(l string) { mu.Lock(); stderr = append(stderr, l); mu.Unlock() },
		})
		t.Logf("%s: %.1fs", command, time.Since(started).Seconds())
		time.Sleep(200 * time.Millisecond) // the last events may still be on their way
		mu.Lock()
		defer mu.Unlock()
		out := strings.Join(stdout, "\n")
		if err != nil || !strings.Contains(out, "/ok/7?token=secret 200") || !strings.Contains(out, "/caught 500") || !strings.Contains(out, "hook variable: []") {
			t.Fatalf("the app did not run normally: %v\n%s\n%s", err, out, strings.Join(stderr, "\n"))
		}
		return events, stdout, stderr
	}
	check := func(events []Event, stderr []string) {
		t.Helper()
		var entered []string
		open := map[int64]Event{}
		for _, e := range events {
			if e.Ev == EvEnter {
				open[e.Span] = e
				entered = append(entered, e.Name)
				if e.Lang != "csharp" || !strings.HasSuffix(filepath.ToSlash(e.File), "App/Program.cs") || e.Line == 0 {
					t.Errorf("incomplete event: %+v", e)
				}
				if e.Name == "Handlers.Ok" && (len(e.Args) != 1 || e.Args["id"] != "7") {
					t.Errorf("arguments: %v", e.Args)
				}
				continue
			}
			if e.TS < open[e.Span].TS || open[e.Span].Name == "Handlers.Ok" && e.TS-open[e.Span].TS < int64(15*time.Millisecond) {
				t.Errorf("wrong duration for %s", open[e.Span].Name)
			}
			delete(open, e.Span)
		}
		if got := strings.Join(entered, ", "); got != "Handlers.Ok, GET /lambda, Handlers.Fail, Handlers.Caught" || len(open) != 0 {
			t.Errorf("entered: %s; never ended: %d", got, len(open))
		}
		errs := ParseStderr(stderr)
		if len(errs) != 2 || errs[0].Fn != "Handlers.Fail" || !strings.Contains(errs[0].Message, "broken") || errs[1].Fn != "Handlers.Caught" {
			t.Errorf("failures: %+v", errs)
		}
	}
	built := func(stderr []string) bool { return strings.Contains(strings.Join(stderr, "\n"), "first run only") }

	events, _, stderr := run("dotnet run --project App")
	check(events, stderr)
	if !built(stderr) {
		t.Error("the first run did not announce the build")
	}
	data, err := os.ReadFile(filepath.Join(".cadr", "cache", "aspnet_routes.App.json"))
	if err != nil || strings.Count(string(data), `"template"`) != 4 {
		t.Errorf("routes: %v\n%s", err, data)
	}

	dll := filepath.ToSlash(filepath.Join("App", "bin", "Debug", framework, "App.dll"))
	events, _, stderr = run("dotnet " + dll)
	check(events, stderr)
	if built(stderr) {
		t.Error("the second run compiled the hook again")
	}

	// Without a place for the hook, the app still has to run.
	hooks := filepath.Join(home, ".cadr", "hooks", "csharp")
	if err := os.RemoveAll(hooks); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooks, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if events, _, stderr = run("dotnet " + dll); len(events) != 0 || !strings.Contains(strings.Join(stderr, "\n"), "running without tracing") {
		t.Errorf("events: %v\n%s", events, strings.Join(stderr, "\n"))
	}
}
