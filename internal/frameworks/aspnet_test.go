package frameworks

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// aspNetRoutes detects the routes of a project given as path -> source and
// renders them as "VERB path -> handler".
func aspNetRoutes(t *testing.T, files map[string]string) ([]string, []Endpoint) {
	t.Helper()
	root := t.TempDir()
	var paths []string
	for name, source := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	sort.Strings(paths)
	endpoints, err := DetectAspNetEndpoints(paths)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ep := range endpoints {
		if ep.Framework != "aspnet" || ep.File == "" || ep.Line == 0 {
			t.Errorf("incomplete endpoint: %+v", ep)
		}
		out = append(out, fmt.Sprintf("%s %s -> %s", ep.Method, ep.Path, ep.HandlerFunc))
	}
	sort.Strings(out)
	return out, endpoints
}

func wantRoutes(t *testing.T, files map[string]string, want ...string) []Endpoint {
	t.Helper()
	got, endpoints := aspNetRoutes(t, files)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("routes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	return endpoints
}

func TestAspNetControllerRoutes(t *testing.T) {
	endpoints := wantRoutes(t, map[string]string{"BooksController.cs": `
using Microsoft.AspNetCore.Mvc;
namespace Library
{
    [Route("api/[controller]")]
    [ApiController]
    public class BooksController : ControllerBase
    {
        [HttpGet] public IActionResult Get() => Ok();
        [HttpGet("{id:int}")] public IActionResult Get(int id) => Ok();
        [HttpPost("[action]")] public Task<IActionResult> ImportAsync() => null;
        [HttpDelete("~/admin/{id}")] public void Purge(string id) { }
        [HttpPut("/shelf/{id?}")] public void Shelve(int? id) { }
        [HttpGet, Route("recent"), Route("latest")] public void Recent() { }
        [HttpGet("a"), HttpPost("b")] public void Both() { }
        [AcceptVerbs("GET", "patch", Route = "multi")] public void Multi() { }
        [Route("any")] public void Any() { }
        [NonAction] public void Helper() { }
        [HttpGet("x"), ActionName("renamed")] public void Named() { }
        [HttpGet("tok/[action]"), ActionName("renamed")] public void Token() { }
        [HttpGet("static")] public static void Static() { }
        [HttpGet("private")] private void Private() { }
    }
}`},
		"GET /api/Books -> Library.BooksController.Get()",
		"GET /api/Books/<int:id> -> Library.BooksController.Get(int)",
		"POST /api/Books/Import -> Library.BooksController.ImportAsync",
		"DELETE /admin/<id> -> Library.BooksController.Purge",
		"PUT /shelf/<id> -> Library.BooksController.Shelve",
		"GET /api/Books/recent -> Library.BooksController.Recent",
		"GET /api/Books/latest -> Library.BooksController.Recent",
		"GET /api/Books/a -> Library.BooksController.Both",
		"POST /api/Books/b -> Library.BooksController.Both",
		"GET /api/Books/multi -> Library.BooksController.Multi",
		"PATCH /api/Books/multi -> Library.BooksController.Multi",
		"GET /api/Books/any -> Library.BooksController.Any",
		"POST /api/Books/any -> Library.BooksController.Any",
		"PUT /api/Books/any -> Library.BooksController.Any",
		"PATCH /api/Books/any -> Library.BooksController.Any",
		"DELETE /api/Books/any -> Library.BooksController.Any",
		"GET /api/Books/x -> Library.BooksController.Named",
		"GET /api/Books/tok/renamed -> Library.BooksController.Token",
	)
	for _, ep := range endpoints {
		if ep.Path == "/shelf/<id>" && (len(ep.PathParams) != 1 || !ep.PathParams[0].Optional) {
			t.Errorf("optional parameter not marked: %+v", ep.PathParams)
		}
		if ep.Path == "/api/Books/<int:id>" && ep.PathParams[0].Optional {
			t.Errorf("required parameter marked optional: %+v", ep.PathParams)
		}
	}
}

func TestAspNetControllerDiscovery(t *testing.T) {
	const action = ` { [HttpGet("x")] public void X() { } }`
	wantRoutes(t, map[string]string{"a.cs": `
using Microsoft.AspNetCore.Mvc;
namespace App;
[Route("base/[controller]")] public abstract class ApiBase : ControllerBase
{
    [HttpGet("ping")] public string Ping() => "";
    [HttpGet("over")] public virtual string Over() => "";
}
public class OrdersController : ApiBase { [HttpGet] public void List() { } public override string Over() => "2"; }
[Route("own"), Area("Back")] public class Stock : ApiBase { [HttpPost("[area]/[controller]")] public void Add() { } }
[Route("a"), Route("b")] public class TwoController` + action + `
[Route("i")] internal class InternalController : ControllerBase` + action + `
[Route("n"), NonController] public class NotController : ControllerBase` + action + `
[Route("s")] public class Service` + action + `
[Route("g")] public class GenericController<T> : ControllerBase` + action + `
public class ViewsController : Controller { public void Index() { } [HttpGet] public void Bare() { } }`},
		"GET /base/Orders -> App.OrdersController.List",
		"GET /base/Orders/ping -> App.ApiBase.Ping",
		"GET /base/Orders/over -> App.OrdersController.Over",
		"POST /own/Back/Stock -> App.Stock.Add",
		"GET /own/ping -> App.ApiBase.Ping",
		"GET /own/over -> App.ApiBase.Over",
		"GET /a/x -> App.TwoController.X",
		"GET /b/x -> App.TwoController.X",
	)
}

func TestAspNetRouteConstants(t *testing.T) {
	endpoints := wantRoutes(t, map[string]string{
		"Shared/Routes.cs": `
namespace Shared;
public static class Routes
{
    public const string Root = "api/v2";
    public static class Users { public const string Base = Root + "/users"; public const string ById = "{id:guid}"; }
}`,
		"Api/UsersController.cs": `
using Microsoft.AspNetCore.Mvc; using Shared;
namespace Api;
[Route(Routes.Users.Base)]
public class UsersController : ControllerBase
{
    private const string Local = "me";
    [HttpGet(Routes.Users.ById)] public void Get(Guid id) { }
    [HttpGet(Local)] public void Me() { }
    [HttpGet($"{Local}/{{tab}}")] public void Tab(string tab) { }
    [HttpGet(nameof(Export))] public void Export() { }
    [HttpGet(External.Path + "/x")] public void Unknown() { }
}`},
		"GET /api/v2/users/<guid:id> -> Api.UsersController.Get",
		"GET /api/v2/users/me -> Api.UsersController.Me",
		"GET /api/v2/users/me/<tab> -> Api.UsersController.Tab",
		"GET /api/v2/users/Export -> Api.UsersController.Export",
		"GET /api/v2/users/[External.Path]/x -> Api.UsersController.Unknown",
	)
	for _, ep := range endpoints {
		if strings.Contains(ep.Path, "[") && (len(ep.PathParams) != 1 || ep.PathParams[0].Type != UnresolvedPathParamType) {
			t.Errorf("unresolved part is not fillable: %+v", ep.PathParams)
		}
	}
}

func TestAspNetMinimalAPIs(t *testing.T) {
	wantRoutes(t, map[string]string{
		"Program.cs": `
using Shop;
var app = WebApplication.CreateBuilder(args).Build();
const string Health = "/health";
app.MapGet(Health, () => "ok").WithName("health");
var api = app.MapGroup("/api").RequireAuthorization();
var v1 = api.MapGroup("v1");
v1.MapPost("/orders/{id:int}", async (int id) => await Task.FromResult(id));
v1.MapMethods("/bulk", new[] { "PUT", "PATCH" }, Bulk);
app.MapGroup("/books").WithTags("books").MapBooks();
v1.MapGroup("/books").MapBooks();
OrderRoutes.Register("ignored", app.MapGroup("/reg"));
app.Map("/any", () => 1);
app.Map("/branch", b => b.Run(ctx => ctx.Response.WriteAsync("x")));
var own = new Mapper();
own.MapGet("/not/a/route", 1);
app.Run();
static void Bulk() { }
`,
		"Routes.cs": `
namespace Shop;
public static class BookRoutes
{
    public static RouteGroupBuilder MapBooks(this RouteGroupBuilder group)
    {
        group.MapGet("/", ListBooks);
        var one = group.MapGroup("/{id}");
        one.MapDelete("", (string id) => { });
        return group;
    }
    static void ListBooks() { }
}
public static class OrderRoutes
{
    public static void Register(string name, IEndpointRouteBuilder routes) { routes.MapGet("/list", BookRoutes.MapBooks); }
}
public class Mapper { public void MapGet(string a, int b) { } }`},
		"GET /health -> Program.Main.MapGet:5",
		"POST /api/v1/orders/<int:id> -> Program.Main.MapPost:8",
		"PUT /api/v1/bulk -> Program.Bulk",
		"PATCH /api/v1/bulk -> Program.Bulk",
		"GET /books -> Shop.BookRoutes.ListBooks",
		"GET /api/v1/books -> Shop.BookRoutes.ListBooks",
		"DELETE /books/<id> -> Shop.BookRoutes.MapBooks.MapDelete:9",
		"DELETE /api/v1/books/<id> -> Shop.BookRoutes.MapBooks.MapDelete:9",
		"GET /reg/list -> Shop.BookRoutes.MapBooks",
		"GET /any -> Program.Main.Map:13", "POST /any -> Program.Main.Map:13", "PUT /any -> Program.Main.Map:13",
		"PATCH /any -> Program.Main.Map:13", "DELETE /any -> Program.Main.Map:13",
	)
}

func TestAspNetPath(t *testing.T) {
	for _, tc := range []struct{ template, path, params string }{
		{"api/books/{id:int}", "/api/books/<int:id>", "[{id int false}]"},
		{"{id:int:min(1)}", "/<int:id>", "[{id int false}]"},
		{"{id:int?}", "/<int:id>", "[{id int true}]"},
		{"{page=1}", "/<page>", "[{page string true}]"},
		{"{page:int=1}", "/<int:page>", "[{page int true}]"},
		{"files/{**path}", "/files/<path:path>", "[{path path false}]"},
		{`{code:regex(^\d{{4}}:x?$)}/z`, "/<code>/z", "[{code string false}]"},
		{"{name}.{ext?}", "/<name>.<ext>", "[{name string false} {ext string true}]"},
		{"{slug:alpha:length(3)}", "/<slug>", "[{slug string false}]"},
		{"", "/", "[]"},
		{"/v1/", "/v1", "[]"},
	} {
		path, params := aspNetPath(tc.template)
		if path != tc.path || fmt.Sprint(params) != tc.params {
			t.Errorf("%q = %s %v, want %s %s", tc.template, path, params, tc.path, tc.params)
		}
	}
}

func TestAspNetIgnoresOtherProjects(t *testing.T) {
	wantRoutes(t, map[string]string{"a.cs": `class A { void Go(Map m) { m.MapGet("/x", 1); } }`})
}
