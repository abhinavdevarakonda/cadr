package csharp_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/abhinavdevarakonda/cadr/internal/analyzer"
	"github.com/abhinavdevarakonda/cadr/internal/graph"
	_ "github.com/abhinavdevarakonda/cadr/internal/lang/csharp"
)

// analyze runs the real analyzer over a project given as path -> source.
func analyze(t *testing.T, files map[string]string) *graph.Graph {
	t.Helper()
	root := t.TempDir()
	for name, source := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := analyzer.Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	return result.Graph
}

func functions(g *graph.Graph) []string {
	var ids []string
	for id, n := range g.Nodes {
		if n.Type == graph.FunctionNode {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func callees(g *graph.Graph, id string) string {
	seen := map[string]bool{}
	var out []string
	for _, to := range g.AdjOut[id] {
		if !seen[to] {
			seen[to] = true
			out = append(out, to)
		}
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func wantFunctions(t *testing.T, g *graph.Graph, want ...string) {
	t.Helper()
	sort.Strings(want)
	if got := functions(g); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("functions:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func wantCalls(t *testing.T, g *graph.Graph, from string, to ...string) {
	t.Helper()
	if n := g.Nodes[from]; n == nil {
		t.Errorf("no function %s; have %v", from, functions(g))
		return
	}
	sort.Strings(to)
	if got := callees(g, from); got != strings.Join(to, " ") {
		t.Errorf("%s calls [%s], want [%s]", from, got, strings.Join(to, " "))
	}
}

func TestFunctionIDs(t *testing.T) {
	g := analyze(t, map[string]string{"Shop/Cart.cs": `
namespace Shop.Orders
{
    public interface ICart { int Total(); }
    public abstract class Base { public abstract void Close(); }
    public class Cart : Base, ICart
    {
        public Cart() { }
        public int Total() => Sum(1);
        private int Sum(int a) => a;
        private int Sum(string a, List<int> b) { return 0; }
        public override void Close() {
            int Twice(int x) => x * 2;
            Twice(1);
        }
        class Line { void Print() { } }
    }
}`})
	wantFunctions(t, g,
		"Shop.Orders.Cart.Cart",
		"Shop.Orders.Cart.Total",
		"Shop.Orders.Cart.Sum(int)",
		"Shop.Orders.Cart.Sum(string,List<int>)",
		"Shop.Orders.Cart.Close",
		"Shop.Orders.Cart.Close.Twice",
		"Shop.Orders.Cart.Line.Print",
	)
	wantCalls(t, g, "Shop.Orders.Cart.Total", "Shop.Orders.Cart.Sum(int)")
	wantCalls(t, g, "Shop.Orders.Cart.Close", "Shop.Orders.Cart.Close.Twice")
}

// Every web project has a Program; neither may replace the other in the graph.
func TestTopLevelStatementsInTwoProjects(t *testing.T) {
	source := `
var app = WebApplication.Create();
app.MapGet("/", () => Render());
app.Run();
static string Render() => "ok";
`
	g := analyze(t, map[string]string{"Admin/Program.cs": source, "Store/Program.cs": source})
	wantFunctions(t, g,
		"Program.Main@Admin/Program.cs", "Program.Main.MapGet:3@Admin/Program.cs", "Program.Render@Admin/Program.cs",
		"Program.Main@Store/Program.cs", "Program.Main.MapGet:3@Store/Program.cs", "Program.Render@Store/Program.cs",
	)
	wantCalls(t, g, "Program.Main.MapGet:3@Store/Program.cs", "Program.Render@Store/Program.cs")
	wantCalls(t, g, "Program.Main@Store/Program.cs")
}

const contracts = `
namespace Shop.Contracts;
public interface IPricing { decimal Price(int id); Task<Quote> QuoteAsync(int id); }
public interface IStock { bool Has(int id); }
public class Quote { public void Accept() { } }
`

// The implementation's name does not follow from the interface's, it lives in
// another project, and a second class implements the interface too.
func TestInjectedInterfaceResolvesToRegisteredImplementation(t *testing.T) {
	g := analyze(t, map[string]string{
		"Contracts/All.cs": contracts,
		"Core/Pricing.cs": `
using Shop.Contracts;
namespace Shop.Core
{
    public class PriceBook : IPricing
    {
        public decimal Price(int id) => 1;
        public Task<Quote> QuoteAsync(int id) => null;
    }
    public class FakePricing : IPricing
    {
        public decimal Price(int id) => 0;
        public Task<Quote> QuoteAsync(int id) => null;
    }
    public class Shelf : IStock { public bool Has(int id) => true; }
    public class Cellar : IStock { public bool Has(int id) => false; }
}`,
		"Api/Startup.cs": `
using Shop.Contracts; using Shop.Core;
namespace Shop.Api;
public class Startup { public void Configure(IServiceCollection services) { services.AddScoped<IPricing, PriceBook>(); } }`,
		"Api/Controller.cs": `
using Shop.Contracts;
namespace Shop.Api;
public class OrdersController : ControllerBase
{
    private readonly IPricing _pricing;
    private readonly ILogger<OrdersController> _logger;
    public OrdersController(IPricing pricing, ILogger<OrdersController> logger) { _pricing = pricing; _logger = logger; }
    public IActionResult Get(int id, [FromServices] IStock stock)
    {
        _logger.LogInformation("get");
        if (!stock.Has(id)) return NotFound();
        return Ok(_pricing?.Price(id));
    }
    public async Task Accept(int id)
    {
        var quote = await _pricing.QuoteAsync(id);
        quote.Accept();
        (await this._pricing.QuoteAsync(id)).Accept();
    }
}
public class RecordsController(IPricing pricing) { public decimal Get() => pricing.Price(1); }`,
	})
	// IStock is not registered, so both implementations are possible.
	wantCalls(t, g, "Shop.Api.OrdersController.Get", "Shop.Core.PriceBook.Price", "Shop.Core.Shelf.Has", "Shop.Core.Cellar.Has")
	wantCalls(t, g, "Shop.Api.OrdersController.Accept", "Shop.Core.PriceBook.QuoteAsync", "Shop.Contracts.Quote.Accept")
	wantCalls(t, g, "Shop.Api.RecordsController.Get", "Shop.Core.PriceBook.Price")
}

func TestRegistrationForms(t *testing.T) {
	g := analyze(t, map[string]string{"a.cs": `
namespace App;
public interface IRepo<T> { T Find(int id); }
public class Repo<T> : IRepo<T> { public T Find(int id) => default; }
public class OldRepo<T> : IRepo<T> { public T Find(int id) => default; }
public interface IClock { long Now(); }
public class Clock : IClock { public long Now() => 1; }
public class TestClock : IClock { public long Now() => 2; }
public class User { public void Greet() { } }
class Setup { void Run(IServiceCollection s) {
    s.AddScoped(typeof(IRepo<>), typeof(Repo<>));
    s.AddSingleton<IClock>(sp => new Clock());
} }
class Use(IRepo<User> users, IClock clock, IServiceProvider sp) {
    void Go() { clock.Now(); var u = users.Find(1); u.Greet(); }
    void Locate() { sp.GetRequiredService<IClock>().Now(); }
}`})
	wantCalls(t, g, "App.Use.Go", "App.Clock.Now", "App.Repo.Find", "App.User.Greet")
	wantCalls(t, g, "App.Use.Locate", "App.Clock.Now")
}

func TestReceivers(t *testing.T) {
	g := analyze(t, map[string]string{"a.cs": `
using static App.MathUtil;
using Alias = App.Tools.Hammer;
namespace App
{
    public static class MathUtil { public static int Half(int a) => a / 2; }
    public static class Text { public static string Shout(this string s, bool loud = true) => s; }
    public abstract class Shape { public abstract void Draw(); public void Hide() { } public virtual void Move() { } }
    public class Circle : Shape
    {
        public Circle(int r) { }
        public Circle(string s) : this(1) { }
        public override void Draw() { }
        public override void Move() { base.Move(); }
        public Circle Grow() => this;
    }
    public class Square : Shape { public override void Draw() { Hide(); } }
    public class Uses
    {
        private List<Circle> _circles = new();
        private static Uses Current { get; } = new Uses();
        void Statics() { Half(2); MathUtil.Half(3); App.MathUtil.Half(4); "a".Shout(); }
        void Locals(object o)
        {
            var c = new Circle(1);
            c.Grow().Grow().Move();
            foreach (var each in _circles) each.Draw();
            if (o is Square sq) sq.Draw();
            (o as Square)?.Hide();
            if (c.Grow() is { } grown) grown.Move();
        }
        void Abstracts(Shape s) { s.Draw(); }
        void Indexed(Dictionary<string, Circle> map, Circle[] all) { _circles[0].Move(); map["a"].Move(); all[0].Move(); }
        void Shadow() { { Circle x = new("a"); x.Move(); } { var x = new Square(); x.Hide(); } }
        void Aliased() { new Alias().Hit(); Current.Aliased(); }
    }
}
namespace App.Tools { public class Hammer { public void Hit() { } } }`})
	wantCalls(t, g, "App.Uses.Statics", "App.MathUtil.Half", "App.Text.Shout")
	wantCalls(t, g, "App.Uses.Locals", "App.Circle.Circle(int)", "App.Circle.Grow", "App.Circle.Move", "App.Circle.Draw", "App.Square.Draw", "App.Shape.Hide")
	wantCalls(t, g, "App.Uses.Abstracts", "App.Circle.Draw", "App.Square.Draw")
	wantCalls(t, g, "App.Uses.Indexed", "App.Circle.Move")
	wantCalls(t, g, "App.Uses.Shadow", "App.Circle.Circle(string)", "App.Circle.Move", "App.Shape.Hide")
	wantCalls(t, g, "App.Uses.Aliased", "App.Tools.Hammer.Hit", "App.Uses.Aliased")
	wantCalls(t, g, "App.Circle.Circle(string)", "App.Circle.Circle(int)")
	wantCalls(t, g, "App.Circle.Move", "App.Shape.Move")
	wantCalls(t, g, "App.Square.Draw", "App.Shape.Hide")
}

// Framework calls that happen to share a name with project methods must not be
// linked, nor calls on values whose type is unknown and could be several things.
func TestNoGuessedCalls(t *testing.T) {
	g := analyze(t, map[string]string{"a.cs": `
using System.Collections.Generic;
namespace App
{
    public class Basket { public void Add(int a) { } public void Weigh() { } public override string ToString() => ""; public void Mark(int a) { } }
    public class Crate { public void Weigh() { } }
    public class Uses : ControllerBase
    {
        void Framework(List<int> list, ILogger log) { list.Add(1); log.Mark(1); Console.Add(2); HttpContext.Items.Mark(3); Mark(4); }
        void Unknown() { dynamic d = Make(); var x = Lib.Load<int>(); x.Weigh(); x.ToString(); x.Weigh(1); }
        void Unique() { var x = Lib.Load<int>(); x.Mark(1); }
    }
    public class Hidden { void Go() { File.Shred(); } }
}
namespace Other { public class File { public static void Shred() { } } }`})
	wantCalls(t, g, "App.Uses.Framework")
	wantCalls(t, g, "App.Uses.Unknown")
	wantCalls(t, g, "App.Uses.Unique", "App.Basket.Mark")
	wantCalls(t, g, "App.Hidden.Go")
}

func TestExtensionOnFrameworkValue(t *testing.T) {
	g := analyze(t, map[string]string{
		"Program.cs": `
var builder = WebApplication.CreateBuilder(args);
builder.Services.AddLogging().AddShop();
builder.Services.Add(1);
`,
		"Shop.cs": `
public static class ShopSetup
{
    public static IServiceCollection AddShop(this IServiceCollection services) => services;
    public static void Add(this Basket b, int item) { }
}
public class Basket { }`,
	})
	wantCalls(t, g, "Program.Main", "ShopSetup.AddShop")
}

func TestPartialAndSameNamedTypes(t *testing.T) {
	g := analyze(t, map[string]string{
		"One/A.cs": `namespace App; public partial class Job { public void Start() { Work(); } }`,
		"One/B.cs": `namespace App; public partial class Job { void Work() { } }`,
		"One/S.cs": `namespace Web; public class Startup { public void Go() { Init(); } void Init() { } }`,
		"Two/S.cs": `namespace Web; public class Startup { public void Go() { Init(); } void Init() { } }`,
	})
	wantCalls(t, g, "App.Job.Start", "App.Job.Work")
	wantCalls(t, g, "Web.Startup.Go@One/S.cs", "Web.Startup.Init@One/S.cs")
	wantCalls(t, g, "Web.Startup.Go@Two/S.cs", "Web.Startup.Init@Two/S.cs")
}

// Newer syntax the 2024 grammar only partly knows must not hide what follows it.
func TestModernSyntaxDoesNotHideCode(t *testing.T) {
	g := analyze(t, map[string]string{"a.cs": "\ufeff" + `
namespace App;
public class Modern
{
    private int[] _seed = [1, 2, .. Rest()];
    required public string Name { get; init; }
    void A() { List<int> xs = [1, 2]; string s = """a "quoted" b"""; After(); }
    void After() { }
}`})
	wantCalls(t, g, "App.Modern.A", "App.Modern.After")
}

// Items keep their type through inherited generics and LINQ chains, so methods
// with the same name on other classes are not confused.
func TestGenericsAndSequences(t *testing.T) {
	g := analyze(t, map[string]string{"a.cs": `
namespace App;
public class Book { public string Label() => ""; }
public class Disc { public string Label() => ""; }
public abstract class Repo<T> { protected List<T> Items = new(); public T Find(int id) => Items.First(); public T Current { get; set; } }
public class Books : Repo<Book> { public void Show() { base.Find(1).Label(); Items[0].Label(); } }
public class Uses(Books books, List<Disc> discs, DbSet<Book> set, IOptions<Disc> options)
{
    void Inherited() { books.Find(1).Label(); }
    void Property() { books.Current?.Label(); }
    void Linq() { discs.Where(d => d.Label() != "").OrderBy(d => 1).Select(x => x.Label()).ToList(); }
    void Each() { foreach (var b in set.AsNoTracking().Where(b => true)) b.Label(); }
    async Task Async() { var one = await set.Include(b => b).FirstOrDefaultAsync(b => true).ConfigureAwait(false); one.Label(); }
    void Options() { options.Value.Label(); }
    void Unknown(Func<Disc, Book> f) { discs.Select(f).First().Label(); }
}`})
	for from, to := range map[string]string{
		"App.Books.Show": "App.Book.Label", "App.Uses.Property": "App.Book.Label", "App.Uses.Linq": "App.Disc.Label",
		"App.Uses.Each": "App.Book.Label", "App.Uses.Async": "App.Book.Label", "App.Uses.Options": "App.Disc.Label",
	} {
		if from == "App.Books.Show" {
			wantCalls(t, g, from, to, "App.Repo.Find")
			continue
		}
		wantCalls(t, g, from, to)
	}
	wantCalls(t, g, "App.Uses.Inherited", "App.Repo.Find", "App.Book.Label")
	wantCalls(t, g, "App.Uses.Unknown")
}
