package frameworks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestAspNetRuntimeRoutes(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	home := write("Home.cs", `using Microsoft.AspNetCore.Mvc;
namespace App;
public class HomeController : Controller
{
    public string Show() => "";
    public string Show(int id) => "";
}`)
	api := write("Program.cs", `var app = WebApplication.Create();
app.MapGet("/fixed", () => 1);
app.MapGet(Config.Prefix() + "/books", () => 2);
app.Run();`)
	edited := write("Edited.cs", `class Edited { }`)
	files := []string{home, api, edited}

	routes, _ := json.Marshal([]map[string]any{
		{"methods": []string{}, "template": "Home/Show/{id?}", "handler": "App.HomeController.Show", "file": home, "line": 6},
		{"methods": []string{"GET"}, "template": "/fixed", "handler": "x", "file": api, "line": 2},
		{"methods": []string{"GET"}, "template": "/v1/books", "handler": "GET /v1/books", "file": api, "line": 3},
		{"methods": []string{"GET"}, "template": "/old", "handler": "Edited.Old", "file": edited, "line": 1},
		{"methods": []string{"GET"}, "template": "/deleted", "handler": "Deleted.Get", "file": filepath.Join(root, "Deleted.cs"), "line": 1},
	})
	write(".cadr/cache/aspnet_routes.App.json", string(routes))
	write(".cadr/cache/aspnet_routes.Broken.json", "{")
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	for _, f := range []string{home, api} {
		_ = os.Chtimes(f, past, past)
	}
	_ = os.Chtimes(edited, future, future)

	static := DetectAll(files)
	if len(static) != 2 || !strings.Contains(static[1].Path, "[") {
		t.Fatalf("static routes: %+v", static)
	}
	var got []string
	for _, ep := range AddAspNetRuntimeRoutes(static, root, files) {
		got = append(got, fmt.Sprintf("%s %s -> %s", ep.Method, ep.Path, ep.HandlerFunc))
		if strings.HasPrefix(ep.Path, "/Home") && (len(ep.PathParams) != 1 || !ep.PathParams[0].Optional) {
			t.Errorf("parameters: %+v", ep.PathParams)
		}
	}
	want := []string{"GET /fixed -> Program.Main.MapGet:2", "GET /v1/books -> Program.Main.MapGet:3"}
	for _, verb := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		want = append(want, verb+" /Home/Show/<id> -> App.HomeController.Show(int)")
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	if got := AddAspNetRuntimeRoutes(static, t.TempDir(), files); len(got) != len(static) {
		t.Errorf("without a cache: %+v", got)
	}
}
