package tracer

import (
	"strings"
	"testing"
)

// What .NET prints when an app dies, and what cadr's hook prints for a request.
func TestParseStderrDotnet(t *testing.T) {
	errs := ParseStderr(strings.Split(`info: Microsoft.Hosting.Lifetime[14]
   at first glance this is a log line
Request exception. System.InvalidOperationException: could not load ---> System.FormatException: bad input
   at Shop.Worker.Parse() in C:\my apps\Shop\Worker.cs:line 35
   at Shop.FailController.Wrapped() in C:\my apps\Shop\Fail.cs:line 16
Now listening on: http://localhost:5000
   at Shop.Unrelated.Line() in C:\my apps\Shop\Other.cs:line 1
Unhandled exception. System.AggregateException: One or more errors occurred. (boom)
 ---> System.ArgumentException: boom
   at System.Number.Parse(String s)
   at Some.Library.Call[T](T value) in /_/src/Library/Call.cs:line 9
   at Shop.Program.<>c.<Main>b__0_1(Int32 id) in /home/me/Shop/Program.cs:line 12
   --- End of inner exception stack trace ---
   at Shop.Repo`+"`1"+`.Load[TKey](TKey key) in /home/me/Shop/Repo.cs:line 7
   at Shop.Program.Main(String[] args)`, "\n"))
	if len(errs) != 2 {
		t.Fatalf("got %d errors: %+v", len(errs), errs)
	}

	request := errs[0]
	if request.Kind != ErrException || request.Fn != "Shop.Worker.Parse" || request.File != `C:\my apps\Shop\Worker.cs` || request.Line != 35 {
		t.Errorf("request failure points at %+v", request)
	}
	if !strings.HasPrefix(request.Message, "System.InvalidOperationException: could not load") || len(request.Frames) != 2 {
		t.Errorf("request failure: %+v", request)
	}

	crash := errs[1]
	if len(crash.Frames) != 2 || crash.Line != 12 || crash.Fn != "" {
		t.Errorf("crash: %+v", crash)
	}
	Localize(errs, []StaticFunc{
		{ID: "Shop.Program.Main", File: "Shop/Program.cs", Line: 5, EndLine: 20},
		{ID: "Shop.Program.Main.MapGet:12", File: "Shop/Program.cs", Line: 12, EndLine: 13},
	})
	if errs[1].Fn != "Shop.Program.Main.MapGet:12" {
		t.Errorf("lambda localized to %q", errs[1].Fn)
	}
	for _, l := range []string{"Unhandled exception. System.Exception: x", "Request exception. System.Exception: x"} {
		if !LooksLikeCrash(l) {
			t.Errorf("%q not recognised", l)
		}
	}
	if LooksLikeCrash("      An unhandled exception has occurred while executing the request.") {
		t.Error("a log line was taken for a crash")
	}
}

// A runtime may report a line inside the function instead of its first one.
func TestGraphJoinByRange(t *testing.T) {
	s := &Summary{Functions: []FnStat{{Fn: "Shop.A.Get", File: "/app/A.cs", Line: 12}, {Fn: "gone", File: "/app/A.cs", Line: 90}}}
	s.AddGraphAnomalies([]StaticFunc{{ID: "Shop.A.Get(int)", File: "A.cs", Line: 10, EndLine: 14}}, 10)
	if len(s.Anomalies) != 1 || s.Anomalies[0].Detail != "gone" {
		t.Errorf("anomalies: %+v", s.Anomalies)
	}
}
