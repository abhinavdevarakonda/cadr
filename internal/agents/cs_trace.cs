// cadr's runtime hook for ASP.NET Core. `cadr run "dotnet run"` compiles this file
// once per .NET version and loads it through DOTNET_STARTUP_HOOKS. It reports which
// endpoint handles each request, how long the request takes, and what it throws.
//
// It must never change or break the traced app: every entry point swallows its own
// errors, and events are sent from a background thread.
using System;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Reflection;
using System.Reflection.Metadata;
using System.Reflection.Metadata.Ecma335;
using System.Reflection.PortableExecutable;
using System.Runtime.CompilerServices;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Mvc.Controllers;
using Microsoft.AspNetCore.Routing;
using Microsoft.AspNetCore.Routing.Patterns;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;

internal static class StartupHook
{
    // `dotnet run` and `dotnet watch` start with the hook too, before the app does.
    static readonly string[] tools = { "dotnet", "dotnet-watch", "MSBuild", "csc", "vbc", "VBCSCompiler" };

    public static void Initialize()
    {
        try
        {
            if (tools.Contains(Assembly.GetEntryAssembly()?.GetName().Name)) return;
            ForgetHook();
            DiagnosticListener.AllListeners.Subscribe(new Cadr.Observer<DiagnosticListener>(Attach));
        }
        catch (Exception e) { Cadr.Log.Warn(e); }
    }

    // Programs the app starts may use another .NET version, which could not load us.
    static void ForgetHook()
    {
        const string name = "DOTNET_STARTUP_HOOKS";
        string self = typeof(StartupHook).Assembly.Location;
        var others = (Environment.GetEnvironmentVariable(name) ?? "").Split(Path.PathSeparator).Where(hook => hook != "" && hook != self);
        Environment.SetEnvironmentVariable(name, string.Join(Path.PathSeparator, others));
    }

    // The ASP.NET types are only touched from here on, once the app has loaded them.
    static void Attach(DiagnosticListener listener)
    {
        if (listener.Name == "Microsoft.Extensions.Hosting")
            listener.Subscribe(new Cadr.Observer<KeyValuePair<string, object>>(e => Cadr.Routes.HostBuilt(e.Value)), name => name == "HostBuilt");
        else if (listener.Name == "Microsoft.AspNetCore")
            listener.Subscribe(new Cadr.Observer<KeyValuePair<string, object>>(e => Cadr.Requests.On(e.Key, e.Value)), Cadr.Requests.Wants);
    }
}

namespace Cadr
{
    sealed class Observer<T> : IObserver<T>
    {
        readonly Action<T> next;
        public Observer(Action<T> next) { this.next = next; }
        public void OnCompleted() { }
        public void OnError(Exception error) { }
        public void OnNext(T value)
        {
            try { next(value); } catch (Exception e) { Log.Warn(e); }
        }
    }

    static class Log
    {
        static int warned;

        // One line is enough: the same problem would repeat on every request.
        public static void Warn(Exception e)
        {
            if (Interlocked.Exchange(ref warned, 1) == 0)
                Console.Error.WriteLine("cadr: the .NET hook had a problem: " + e.GetType().Name + ": " + e.Message);
        }
    }

    // --- Requests ---

    sealed class Request
    {
        public string Id;
        public readonly List<long> Open = new List<long>();
        public readonly List<Exception> Thrown = new List<Exception>();
        public bool Reported, Done;
    }

    static class Requests
    {
        const string Matched = "Microsoft.AspNetCore.Routing.EndpointMatched";
        const string Ended = "Microsoft.AspNetCore.Hosting.EndRequest";
        const string Unhandled = "Microsoft.AspNetCore.Hosting.UnhandledException";
        const string ShownOnPage = "Microsoft.AspNetCore.Diagnostics.UnhandledException";
        const string Handled = "Microsoft.AspNetCore.Diagnostics.HandledException";

        // HttpContext objects are reused, so an entry is removed when its request ends.
        static readonly ConditionalWeakTable<HttpContext, Request> active = new ConditionalWeakTable<HttpContext, Request>();
        static readonly AsyncLocal<Request> current = new AsyncLocal<Request>();
        static readonly ConcurrentDictionary<(Type, string), PropertyInfo> properties = new ConcurrentDictionary<(Type, string), PropertyInfo>();
        static long spans;

        static Requests() { AppDomain.CurrentDomain.FirstChanceException += (_, e) => Remember(e.Exception); }

        public static bool Wants(string name) => name is Matched or Ended or Unhandled or ShownOnPage or Handled;

        public static void On(string name, object payload)
        {
            var context = payload as HttpContext ?? Get(payload, "httpContext") as HttpContext;
            if (context == null) return;
            if (name == Matched) { Start(context); return; }

            active.TryGetValue(context, out var request);
            if (Get(payload, "exception") is Exception e && (request == null || !request.Reported))
            {
                if (request != null) request.Reported = true;
                Sender.Add(new Event { Failures = new[] { e } });
            }
            if (name is Ended or Unhandled && request != null) End(context, request);
        }

        // An error page is served by matching a second endpoint for the same request;
        // it shows up inside the first one.
        static void Start(HttpContext context)
        {
            if (!active.TryGetValue(context, out var request))
            {
                request = new Request { Id = context.TraceIdentifier };
                active.AddOrUpdate(context, request);
            }
            current.Value = request;

            var handler = Handler.Of(context.GetEndpoint());
            if (handler == null) return;
            var args = new Dictionary<string, string>();
            foreach (var value in context.Request.RouteValues)
                if (value.Key is not ("controller" or "action" or "area" or "page")) args[value.Key] = Clip(value.Value?.ToString());

            long span = Interlocked.Increment(ref spans);
            request.Open.Add(span);
            Sender.Add(new Event { Handler = handler, Context = request.Id, Span = span, Args = args });
        }

        static void End(HttpContext context, Request request)
        {
            active.Remove(context);
            request.Done = true;
            for (int i = request.Open.Count - 1; i >= 0; i--)
                Sender.Add(new Event { Context = request.Id, Span = request.Open[i] });

            // An app that catches an exception and answers 500 itself raises no event.
            if (request.Reported || context.Response.StatusCode < 500) return;
            lock (request.Thrown)
                if (request.Thrown.Count > 0) Sender.Add(new Event { Failures = request.Thrown.ToArray() });
        }

        static void Remember(Exception e)
        {
            var request = current.Value;
            if (request == null || request.Done) return;
            lock (request.Thrown)
            {
                if (request.Thrown.Contains(e)) return;
                if (request.Thrown.Count == 16) request.Thrown.RemoveAt(0);
                request.Thrown.Add(e);
            }
        }

        static object Get(object payload, string name) =>
            payload == null ? null : properties.GetOrAdd((payload.GetType(), name), key => key.Item1.GetProperty(key.Item2))?.GetValue(payload);

        static string Clip(string s) => s == null || s.Length <= 120 ? s : s.Substring(0, 120) + "...";
    }

    // --- Failures ---

    static class Failures
    {
        // Written in the format of a .NET crash, which cadr reads from stderr. The app's
        // own log may go to stdout, a file, or nowhere.
        public static void Report(Exception[] candidates)
        {
            // With several to choose from, the last one that passed through project code.
            var e = candidates.Length == 1 ? candidates[0] : candidates.LastOrDefault(c => Frames(c).Count > 0);
            if (e == null) return;
            var text = new StringBuilder("Request exception. ").Append(Title(e));
            for (var inner = e.InnerException; inner != null; inner = inner.InnerException) text.Append(" ---> ").Append(Title(inner));
            text.AppendLine();
            foreach (var frame in Frames(e)) text.AppendLine(frame);
            Console.Error.Write(text.ToString());
        }

        static string Title(Exception e) => e.GetType().FullName + ": " + e.Message.Split('\n')[0].Trim();

        // The project's own frames, innermost first.
        public static List<string> Frames(Exception e)
        {
            var lines = new List<string>();
            if (e.InnerException != null) lines.AddRange(Frames(e.InnerException));
            foreach (var frame in new StackTrace(e, true).GetFrames())
            {
                string file = frame.GetFileName();
                if (Project.Contains(file) && frame.GetMethod() is MethodBase method)
                    lines.Add("   at " + Names.Of(method) + "() in " + file + ":line " + frame.GetFileLineNumber());
            }
            return lines;
        }
    }

    // --- Handlers ---

    static class Project
    {
        static readonly string root = Path.GetFullPath(Environment.GetEnvironmentVariable("CADR_ROOT") ?? Directory.GetCurrentDirectory());
        static readonly string prefix = Path.EndsInDirectorySeparator(root) ? root : root + Path.DirectorySeparatorChar;
        static readonly StringComparison comparison = OperatingSystem.IsLinux() ? StringComparison.Ordinal : StringComparison.OrdinalIgnoreCase;

        public static bool Contains(string file) => !string.IsNullOrEmpty(file) && file.StartsWith(prefix, comparison);
        public static string Cache(string name) => Path.Combine(root, ".cadr", "cache", name);
    }

    // The project function behind an endpoint.
    sealed class Handler
    {
        public string Name, File;
        public int Line;

        static readonly ConditionalWeakTable<Endpoint, Handler> known = new ConditionalWeakTable<Endpoint, Handler>();
        static readonly Handler none = new Handler();

        // Null when the endpoint is not implemented in the project (Swagger, health checks).
        public static Handler Of(Endpoint endpoint)
        {
            if (endpoint == null) return null;
            var handler = known.GetValue(endpoint, Find);
            return handler == none ? null : handler;
        }

        static Handler Find(Endpoint endpoint)
        {
            var method = endpoint.Metadata.GetMetadata<ControllerActionDescriptor>()?.MethodInfo
                ?? endpoint.Metadata.GetMetadata<MethodInfo>()
                ?? endpoint.RequestDelegate?.Method;
            if (method == null) return none;
            var (file, line) = Symbols.Locate(method);
            if (!Project.Contains(file)) return none;
            string name = Names.IsLambda(method) ? Label(endpoint) ?? Names.Of(method) : Names.Of(method);
            return new Handler { Name = name, File = file, Line = line };
        }

        // A lambda has no name of its own: "GET /books/{id}".
        static string Label(Endpoint endpoint)
        {
            string label = endpoint.DisplayName;
            return label != null && label.StartsWith("HTTP: ", StringComparison.Ordinal) ? label.Substring(6) : label;
        }
    }

    // Turns compiler-generated names back into the ones in the source.
    static class Names
    {
        static readonly Regex stateMachine = new Regex(@"^<(.+)>d(__\d+.*)?$"), local = new Regex(@"^<.+>g__(.+?)\|"), nested = new Regex(@"^<+(\w+)>");

        public static bool IsLambda(MethodBase method) => method.Name.Contains(">b__");

        public static string Of(MethodBase method)
        {
            string name = method.Name;
            var type = method.DeclaringType;
            while (type != null && type.Name.StartsWith("<", StringComparison.Ordinal))
            {
                var match = stateMachine.Match(type.Name);
                if (match.Success) name = match.Groups[1].Value;
                type = type.DeclaringType;
            }
            if (local.Match(name) is { Success: true } function) name = function.Groups[1].Value;
            else if (nested.Match(name) is { Success: true } outer) name = outer.Groups[1].Value;
            if (type == null) return name;
            if (name is ".ctor" or ".cctor") name = Regex.Replace(type.Name, "`.*", "");
            string full = (type.IsGenericType ? type.GetGenericTypeDefinition() : type).FullName ?? type.Name;
            return Regex.Replace(full, @"`\d+", "").Replace('+', '.') + "." + name;
        }
    }

    // Reads source positions from the app's debug symbols.
    static class Symbols
    {
        static readonly ConcurrentDictionary<Assembly, MetadataReader> readers = new ConcurrentDictionary<Assembly, MetadataReader>();

        public static (string, int) Locate(MethodInfo method)
        {
            if (method.GetCustomAttribute<StateMachineAttribute>() is { } attribute)
                method = attribute.StateMachineType.GetMethod("MoveNext", BindingFlags.Instance | BindingFlags.NonPublic | BindingFlags.Public) ?? method;
            var reader = readers.GetOrAdd(method.Module.Assembly, Open);
            if (reader == null) return (null, 0);
            var handle = MetadataTokens.MethodDebugInformationHandle(method.MetadataToken & 0xFFFFFF);
            foreach (var point in reader.GetMethodDebugInformation(handle).GetSequencePoints())
                if (!point.IsHidden) return (reader.GetString(reader.GetDocument(point.Document).Name), point.StartLine);
            return (null, 0);
        }

        static MetadataReader Open(Assembly assembly)
        {
            if (assembly.IsDynamic || string.IsNullOrEmpty(assembly.Location)) return null;
            using var image = new PEReader(new MemoryStream(File.ReadAllBytes(assembly.Location)));
            return image.TryOpenAssociatedPortablePdb(assembly.Location, path => File.Exists(path) ? new MemoryStream(File.ReadAllBytes(path)) : null, out var symbols, out _)
                ? symbols.GetMetadataReader() : null;
        }
    }

    // --- Routes ---

    static class Routes
    {
        public static void HostBuilt(object host)
        {
            var services = ((IHost)host).Services;
            if (services.GetService<EndpointDataSource>() == null) return; // not a web app
            Sender.Start();
            services.GetRequiredService<IHostApplicationLifetime>().ApplicationStarted.Register(() =>
            {
                try { Save(services.GetRequiredService<EndpointDataSource>()); } catch (Exception e) { Log.Warn(e); }
            });
        }

        // cadr reads this file for routes that cannot be worked out from the source.
        static void Save(EndpointDataSource source)
        {
            var routes = new List<object>();
            foreach (var endpoint in source.Endpoints.OfType<RouteEndpoint>())
            {
                if (endpoint.Metadata.GetMetadata<ISuppressMatchingMetadata>()?.SuppressMatching == true) continue;
                if (Handler.Of(endpoint) is not { } handler) continue;
                routes.Add(new
                {
                    methods = endpoint.Metadata.GetMetadata<IHttpMethodMetadata>()?.HttpMethods ?? Array.Empty<string>(),
                    template = Template(endpoint.RoutePattern),
                    handler = handler.Name,
                    file = handler.File,
                    line = handler.Line,
                });
            }
            string path = Project.Cache("aspnet_routes." + Assembly.GetEntryAssembly()?.GetName().Name + ".json");
            Directory.CreateDirectory(Path.GetDirectoryName(path));
            File.WriteAllText(path + ".tmp", JsonSerializer.Serialize(routes, new JsonSerializerOptions { WriteIndented = true, TypeInfoResolver = new System.Text.Json.Serialization.Metadata.DefaultJsonTypeInfoResolver() }));
            File.Move(path + ".tmp", path, true);
        }

        // `{controller=Home}/{action=Index}/{id?}` stands for one route per action; fill
        // in the values that select this one.
        static string Template(RoutePattern pattern)
        {
            string Fixed(string name) => pattern.RequiredValues.TryGetValue(name, out var value) ? value as string : null;
            if (pattern.RawText != null && !pattern.Parameters.Any(p => !string.IsNullOrEmpty(Fixed(p.Name)))) return pattern.RawText;
            return string.Join("/", pattern.PathSegments.Select(segment => string.Concat(segment.Parts.Select(part => part switch
            {
                RoutePatternLiteralPart literal => literal.Content.Replace("{", "{{").Replace("}", "}}"),
                RoutePatternSeparatorPart separator => separator.Content,
                RoutePatternParameterPart p when !string.IsNullOrEmpty(Fixed(p.Name)) => Fixed(p.Name),
                RoutePatternParameterPart p => "{" + (p.IsCatchAll ? "**" : "") + p.Name + string.Concat(p.ParameterPolicies.Select(c => ":" + c.Content))
                    + (p.IsOptional ? "?" : p.Default != null ? "=" + p.Default : "") + "}",
                _ => "",
            }))));
        }
    }

    // --- Transport ---

    // Without a handler, the event ends the span. Failures are written to stderr: the
    // sender thread does it because reading the debug symbols takes a while.
    sealed class Event
    {
        public Handler Handler;
        public string Context;
        public long Span, Sequence, Time;
        public Dictionary<string, string> Args;
        public Exception[] Failures;
    }

    static class Sender
    {
        static readonly BlockingCollection<Event> queue = new BlockingCollection<Event>(10000);
        static readonly bool localOnly = Environment.GetEnvironmentVariable("CADR_LOCAL_ONLY") == "1";
        static readonly long start = Stopwatch.GetTimestamp();
        static readonly Thread thread = new Thread(Run) { IsBackground = true, Name = "cadr" };
        static int started;
        static long sequence;

        public static void Start()
        {
            if (Interlocked.Exchange(ref started, 1) == 1) return;
            thread.Start();
            AppDomain.CurrentDomain.ProcessExit += (_, _) => Finish();
            AppDomain.CurrentDomain.UnhandledException += (_, _) => Finish();
        }

        static void Finish()
        {
            queue.CompleteAdding();
            thread.Join(1000);
        }

        // Never waits. When the queue is full the event is lost, and cadr notices the
        // gap in the sequence numbers.
        public static void Add(Event e)
        {
            Start();
            e.Time = Stopwatch.GetElapsedTime(start).Ticks * 100;
            if (e.Failures == null) e.Sequence = Interlocked.Increment(ref sequence);
            try { queue.TryAdd(e); } catch (InvalidOperationException) { }
        }

        // Events wait here until cadr is listening. Failures only go to stderr, so
        // neither a missing cadr nor a slow connection attempt holds them up.
        static void Run()
        {
            Socket socket = null;
            Task<Socket> connecting = null;
            var waiting = new Queue<Event>();
            while (true)
            {
                try
                {
                    if (socket != null && socket.Poll(0, SelectMode.SelectRead) && socket.Available == 0) throw new IOException("closed");
                    if (!localOnly && socket == null)
                    {
                        connecting ??= Task.Run(ConnectWhenReady);
                        if (connecting.IsCompleted)
                        {
                            socket = connecting.Result;
                            connecting = null;
                            if (socket != null) Console.Error.WriteLine("cadr: Connected to monitor.");
                        }
                    }
                    for (; waiting.Count > 0 && (localOnly || socket != null); waiting.Dequeue()) Send(socket, waiting.Peek());
                }
                catch (Exception) { socket?.Dispose(); socket = null; continue; }

                if (!queue.TryTake(out var next, socket == null && !localOnly ? 100 : 1000))
                {
                    if (queue.IsCompleted) return;
                    continue;
                }
                if (next.Failures == null)
                {
                    waiting.Enqueue(next);
                    if (waiting.Count > 10000) waiting.Dequeue();
                    continue;
                }
                try { Failures.Report(next.Failures); } catch (Exception e) { Log.Warn(e); }
            }
        }

        // Null when cadr is not listening; the caller then tries again.
        static async Task<Socket> ConnectWhenReady()
        {
            try { return Connect(); }
            catch (Exception) { await Task.Delay(1000); return null; }
        }

        static void Send(Socket socket, Event e)
        {
            byte[] line = Json(e);
            if (socket == null) { Console.Error.Write(Encoding.UTF8.GetString(line)); return; }
            for (int sent = 0; sent < line.Length;) sent += socket.Send(line, sent, line.Length - sent, SocketFlags.None);
        }

        static Socket Connect()
        {
            string path = Environment.GetEnvironmentVariable("CADR_SOCKET");
            if (!string.IsNullOrEmpty(path)) return Connect(new UnixDomainSocketEndPoint(path), ProtocolType.Unspecified);
            if (!int.TryParse(Environment.GetEnvironmentVariable("CADR_TCP"), out int port)) port = 9876;
            // Not "localhost": Windows would spend two seconds on IPv6 first.
            try { return Connect(new IPEndPoint(IPAddress.Loopback, port), ProtocolType.Tcp); }
            catch (SocketException) { return Connect(new IPEndPoint(IPAddress.IPv6Loopback, port), ProtocolType.Tcp); }
        }

        static Socket Connect(EndPoint target, ProtocolType protocol)
        {
            var socket = new Socket(target.AddressFamily, SocketType.Stream, protocol);
            try { socket.Connect(target); return socket; }
            catch { socket.Dispose(); throw; }
        }

        static byte[] Json(Event e)
        {
            using var buffer = new MemoryStream();
            using (var json = new Utf8JsonWriter(buffer))
            {
                json.WriteStartObject();
                json.WriteString("lang", "csharp");
                json.WriteString("ev", e.Handler == null ? "exit" : "enter");
                if (e.Handler != null)
                {
                    json.WriteString("fn", e.Handler.Name);
                    json.WriteString("file", e.Handler.File);
                    json.WriteNumber("line", e.Handler.Line);
                    json.WriteStartObject("args");
                    foreach (var arg in e.Args) json.WriteString(arg.Key, arg.Value);
                    json.WriteEndObject();
                }
                json.WriteString("ctx", e.Context);
                json.WriteNumber("span", e.Span);
                json.WriteNumber("seq", e.Sequence);
                json.WriteNumber("pid", Environment.ProcessId);
                json.WriteNumber("ts", e.Time);
                json.WriteEndObject();
            }
            buffer.WriteByte((byte)'\n');
            return buffer.ToArray();
        }
    }
}
