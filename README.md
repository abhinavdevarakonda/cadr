<p align="center">
  <img src="./assets/cadr-logo.png" width="200" alt="cadr" />
</p>

<p align="center">
  <b>The cadastre for your codebase.</b><br>
  <i>100% local. Real-time. No cloud.</i>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Local-100%25-green?style=flat-square" alt="100% Local" />
  <img src="https://img.shields.io/badge/Privacy-No%20Cloud-black?style=flat-square" alt="No Cloud" />
  <img src="https://img.shields.io/badge/Analysis-Dynamic%20+%20Static-blue?style=flat-square" alt="Analysis" />
</p>

<hr />

<p align="center">
  <img src="./assets/cadr-demo.gif" width="850" alt="cadr demo" />
</p>

cadr displays a real-time map of your codebase's execution flow directly in the terminal. Explore complex architectures, follow execution paths during runtime, evaluate caller/callee dependencies, and execute API requests without manual logging or cloud APM agents.

---

## Table of Contents

- [Overview](#overview)
- [Installation](#installation)
- [Quick Start](#quick-start)
- [Unified Shell](#unified-shell)
- [Command Cheat Sheet](#command-cheat-sheet)
- [TUI Controls & Navigation](#tui-controls--navigation)
- [Language Support](#language-support)
- [Configuration](#configuration)
- [cadr api (API Explorer)](#cadr-api-api-explorer)
- [cadr MCP Server (AI Agents)](#cadr-mcp-server-ai-agents)
- [Known Limitations](#known-limitations)
- [Documentation](#documentation)
- [Contributing](#contributing)
- [License](#license)

---

## Overview

cadr combines three systems into one terminal workspace:

1. **Static Analysis Engine (Tree-sitter):** Parses your codebase into an in-memory directed graph of files, directories, functions, and endpoints. Resolves callers and callees without having to compile.
2. **Dynamic Tracing Engine:** Injects zero-dependency runtime probes into the codebase, capturing function entries and exits along with their durations over local IPC (UDS) sockets.
    *(Python/Go: entries, exits, durations; JavaScript: entries only; .NET: one entry and exit per request)*
3. **Interactive TUI:** A dual-pane terminal interface that maps live runtime events onto the static codebase tree, rendering traffic heatmaps, chronological function calls, and dependency trees.

Failures are surfaced in place: a crash (panic, uncaught Python or .NET exception, a panic recovered by `net/http`, or a failed ASP.NET Core request) is captured from the run's stderr, attributed to the function that owns the failing source line, and marked with a red `✗` in both panes — the row that failed and the function that is currently broken. The `cadr trace` subcommands report the same errors (`cadr trace summary`, `trace verify`) and the MCP trace tools include an `errors:` section and a `structuredContent` envelope.

---

## Installation

### Pre-built Binary (Linux / macOS)
Download the latest pre-compiled binary for your architecture from [GitHub Releases](https://github.com/abhinavdevarakonda/cadr/releases).

### Go Install
```bash
go install github.com/abhinavdevarakonda/cadr/cmd/cadr@latest
```

<details>
<summary><b>Build from Source (Linux / macOS)</b></summary>

Requires Go 1.26+ and a C compiler (`gcc` or `clang`) for Tree-sitter CGO bindings:

```bash
git clone https://github.com/abhinavdevarakonda/cadr.git
cd cadr
go build -o cadr ./cmd/cadr
sudo mv cadr /usr/local/bin/
```
</details>

<details>
<summary><b>Windows Setup</b></summary>

**WSL (Recommended):**
Follow the Linux installation steps inside your WSL terminal.

**Native PowerShell:**
1. Install a C compiler (e.g., `scoop install gcc` or `choco install mingw`).
2. Run `go install github.com/abhinavdevarakonda/cadr/cmd/cadr@latest`.
3. For the cleanest rendering, run cadr inside *Windows Terminal*.
</details>

---

## Quick Start

### 1. Launch the Live TUI
In your repository root:
```bash
cadr . 
```
The structure panel renders your codebase tree; the content panel shows live events (Preview / Impact / Flow). The same page also holds the endpoint panel, and `3` opens the server logs — see [Unified Shell](#unified-shell).

### 2. Run and Trace an Application
In a separate terminal (or background process):
```bash
cadr run "python app.py"
# or
cadr run "go run ."
# or
cadr run "node server.js"
# or
cadr run "dotnet run --project src/Api"
```
cadr injects runtime environment hooks, executes the target command, and streams function call events directly to the active TUI.

### 3. Record Traces for Offline Inspection
```bash
cadr rec "pytest"
# or
cadr rec "go test ./..."
```
Runs the command and saves structured trace events to `.cadr/traces/` for querying via `cadr trace` or MCP tools.

---

## Unified Shell

`cadr .` starts one process with one paneled workbench page. The numbers in the panel borders are the keys that focus them. Everything stays live in parallel: trace events keep landing, and a request sent from the endpoint panel updates the Flow view in the background.

| Panel / page | Key | Content |
| :--- | :--- | :--- |
| `cadr` | — | Identity row: `project · section state · ● live` |
| `[1]-Structure` | `1` | Codebase tree (impact / flow markers) |
| `[2]-Endpoints` | `2` | Endpoint list (one line per route, a second faint line only when that route has hits), or `Request Builder` on the form screen |
| `[0]-Preview` | `0` | Content panel of the focused section: Preview / Impact / Flow, or Response / Call Graph |
| `[3]-Logs` | `3` | Tail of `.cadr/cache/server.log`, written by `cadr run` |

Notes:

1. `1` focuses the structure panel, `2` focuses the endpoints panel, `0` focuses the content panel, `3` opens the logs page. `0`, `1` and `2` never reflow the layout — only the accent border moves. While the TUI is in search or form editing, the digits are typed as text.
2. The identity row starts with the project directory name, then the focused section's state: `myproj · 210 fn ● live · go, js, py` on `1`, `myproj · 9 ep ● live · http://localhost:8080` on `2`, `myproj · ● live · cadr run "go run ."` on the logs page. Languages are file extensions. The row is clipped from the right: languages/URL first, then the project name; the counts and the live dot never drop.
3. The live dot means a traced app is connected to the listener (`cadr run`, `cadr rec`): `● live` while it runs, `○ offline` after it exits. Standalone `cadr api` has no listener, so it shows no dot.
4. `?` shows the full keybinding overlay.
5. On the logs page, `j` / `k` scroll, `h` / `l` (or Left/Right) scroll sideways, and `G` re-pins to the bottom. New lines are followed live. Mouse wheel scrolls vertically in every panel and horizontally in logs; on the structure tree and endpoint list the wheel moves the window without moving the highlight, and click focuses a panel and selects the clicked tree, Flow, Impact, endpoint, or call-graph row in place.
6. The standalone `cadr api` command still works. It renders the same panels without the numbers (there is no other panel to focus).

### cadr run --tui

By default `cadr run` is plain: the app runs in your terminal and streams events to a TUI in another terminal or pane. `--tui` runs both in one terminal:

```bash
cadr run --tui "go run ."
```

1. The unified TUI opens first, the app starts a moment later, and Flow events arrive live in the content panel.
2. The app's stdout and stderr are tee'd to `.cadr/cache/server.log`, which the logs page (`3`) tails.
3. `q` closes the TUI without stopping the app. Raw terminal output resumes and `cadr run` keeps running; `Ctrl+c` reaches the app as SIGINT after the TUI is closed.
4. Without a real TTY (piped output, CI), cadr prints a note and falls back to plain mode.

---

## Command Cheat Sheet

```text
cadr .                  Start the live TUI dashboard in the current directory (panels: 1 structure, 2 endpoints; 3 opens logs)
cadr run "<cmd>"        Execute and live-stream traces to the cadr TUI
cadr run --tui "<cmd>"  Run the app and the TUI in one terminal
cadr rec "<cmd>"        Execute and record trace session to .cadr/traces/
cadr api                Launch the terminal API Explorer
cadr api add <METHOD> <URL> --name <NAME>  Register an external (global) endpoint
cadr api list [--local] Register codebase (--local) and global endpoints
cadr api delete <NAME>  Delete a registered global endpoint
cadr analyze [path]     Print static graph counts (functions, call edges, nodes, edges)
cadr impact <symbol>    Print the functions impacted by changing a symbol
cadr export             Print the whole static graph as JSON
cadr mcp                Start the Model Context Protocol (MCP) server over stdio
cadr trace list         List all recorded trace runs
cadr trace summary      Display function execution metrics (count, total, self time)
cadr trace tree         Print the call tree (--ctx <id>, --fn <name>); unscoped lists contexts
cadr trace diff         Compare execution differences between two runs
cadr trace verify       validate a run's internal stream invariants (--graph also joins against the static graph).
cadr trace clear        Delete recorded trace runs
cadr serve .            Start the local web graph visualizer (localhost:6433)
cadr version            Print the version
```

`cadr run` / `cadr rec` accept `-l <lang>` to force the language. The `--tcp[=port]` flag forces tracer transport over TCP from any command (see [Configuration](#configuration)).

---

## TUI Controls & Navigation

cadr uses standard Vim keybindings for navigation (`j/k` up and down, `h/l` expand and collapse, `/` fuzzy search).

Core controls:
- `Tab` / `t`: Cycle the right pane between **Preview** (source of the selection), **Impact** (callers), and **Flow** (chronological events).
- `Space`: In Impact, toggle callers and callees. In Flow, pause or resume real-time trace streaming.
- `f`: Toggle Follow Live (keeps the tree focused on active functions or lets you browse freely).
- `Enter`: Open the selected file, directory, or function directly in your `$EDITOR` at that exact line.
- `H` / `L`: In Flow, step backward and forward through the execution history.
- `m`: In Flow, mark or unmark the selected row with a `⚑` flag.
- `[` / `]`: In Flow, jump to the previous / next marked row. `M` clears all marks.
- `c`: Collapse all folders to the root. Press again to restore previous expansion state.
- `a`: Acknowledge file changes in the diff view.
- `?`: Show the in-app keybinding overlay.

<details>
<summary><b>Complete Keybindings Table</b></summary>

| Key | Context | Action |
| :--- | :--- | :--- |
| `j` / `k` | Tree / Lists | Move selection down / up |
| `ctrl+j` / `ctrl+k` | Tree / Lists | Jump 5 items down / up |
| `g` / `G` | Tree / Lists | Go to top (`g g`) / bottom |
| `h` / `l` | Left Pane | Collapse folder / expand folder |
| `i` | Global | Switch focus between Left (Structure) and Right (Inspection) panes |
| `Enter` | Selection | Open file or function in `$EDITOR`; in Flow, open the call site at that line |
| `Tab` / `t` | Right Pane | Cycle view: Preview -> Impact -> Flow |
| `Space` | Impact | Toggle callers / callees |
| `Space` | Flow | Pause / resume live trace stream |
| `n` | After search | Jump to the next match (tree item in the left pane, flow entry in Flow) |
| `f` | Global | Toggle auto-follow for active execution nodes |
| `c` | Left Pane | Toggle collapse all / restore folder expansion |
| `H` / `L` | Flow | Step backward / forward through execution playhead |
| `m` | Flow | Mark / unmark the selected row (`⚑`) |
| `[` / `]` | Flow | Jump to the previous / next marked row |
| `M` | Flow | Clear all marks |
| `a` | Diffs | Acknowledge selected file diff |
| `A` | Diffs | Acknowledge all file diffs |
| `/` | Global | Fuzzy search symbols and files |
| `0` | Unified Shell | Focus the content panel of the focused section (no layout reflow) |
| `1` / `2` | Unified Shell | Focus the structure / endpoints panel (no layout reflow) |
| `3` | Unified Shell | Open the server logs page |
| `?` | Global | Show / hide keybinding overlay |
| `q` / `Ctrl+c` | Global | Exit cadr |

</details>

---

## Language Support

- **Python**
  - Static Graph: Definitions, calls, classes, and decorators.
  - Dynamic Tracing: Function entry and exit, execution durations, formal argument capture via `sys.settrace`.
  - Frameworks: FastAPI and Flask route and parameter extraction.
- **Go**
  - Static Graph: Functions, struct methods, interfaces, and cross-package calls.
  - Dynamic Tracing: Process-wide tracking via `-overlay` / `-toolexec` compiler toolchain interception.
  - Frameworks: Gin (`gin-gonic/gin`) route groups, parameters, and handler mapping.
- **JavaScript / TypeScript**
  - Static Graph: Function declarations, arrow functions, class methods (`.ts`/`.tsx` parsed with the TypeScript grammars).
  - Dynamic Tracing: entry-only call events via NODE_OPTIONS (regex source instrumentation; no durations/call tree yet).
  - Frameworks: Express, Fastify, and Koa-router routes — verbs, `app.all`, `app.use`/`fastify.register` prefixes, array paths, and const/concat paths. NestJS is not yet supported.
- **C# / .NET**
  - Static Graph: Methods, constructors, local functions, top-level `Program.cs` code, and minimal-API lambdas. Calls on an interface lead to its implementation, using dependency-injection registrations and base lists.
  - Dynamic Tracing: Requests to ASP.NET Core apps on .NET 8 or newer, with the endpoint's handler, route values, duration, and failures. Functions called inside a request are not traced yet. Start the app with `dotnet run` or `dotnet App.dll`; the first run takes 5-10 seconds longer, because cadr compiles its hook with your .NET SDK into `~/.cadr/hooks`.
  - Frameworks: ASP.NET Core controllers with attribute routing, and minimal APIs including `MapGroup`. Conventional routes appear after a `cadr run`.
- **C**
  - Static Graph: Functions, declarations, and call references (`.c` and `.h`; C++ files are not scanned).
  - Dynamic Tracing: In roadmap (`-finstrument-functions`).
- **Rust**
  - Static Graph: Free functions and methods in `impl` blocks, including trait impls and generic impls. Calls are matched for direct, method, path (`Type::new`, `module::func`), and turbofish forms.
  - Dynamic Tracing: Not supported yet.
  - Frameworks: Not supported yet.

---

## Configuration

cadr reads `.cadr/config.yaml` in the project root and falls back to `cadr.yaml`. Flat `key: value` lines, `#` comments, no nesting.

```yaml
# .cadr/config.yaml
run_cmd:         python app.py    # default command for `cadr run` / `cadr rec`
run_lang:        python           # default language; `cadr run -l go` wins
protocol:        uds              # uds | tcp (tcp in Docker / remote containers)
port:            9876             # TCP port when protocol is tcp
socket:                           # UDS path override; empty resolves automatically

flask_api_url:   http://localhost:5000
fastapi_api_url: http://localhost:8081
gin_api_url:     http://localhost:8080   # follows the PORT env var when unset
node_api_url:    http://localhost:3000
aspnet_api_url:  http://localhost:5000   # read from launchSettings.json when unset
api_url:                                  # when set, overrides all five above
api_timeout:     10s                      # also accepts 30 or 30000ms
```

| Key | Used by | Default |
| :--- | :--- | :--- |
| `run_cmd` | `cadr run`, `cadr rec` | none; needed when no command is passed on the CLI |
| `run_lang` | `cadr run`, `cadr rec` | auto-detected |
| `protocol` | tracer transport | `uds`; Windows uses `tcp` |
| `port` / `tcp_port` | tracer transport (`tcp`) | `9876` |
| `socket` / `uds_path` | tracer transport (`uds`) | auto-resolved |
| `flask_api_url` / `fastapi_api_url` / `gin_api_url` / `node_api_url` / `aspnet_api_url` | `cadr api` base URLs | `5000` / `8081` / `8080` / `3000` / `launchSettings.json`, then `5000` |
| `api_url` | `cadr api` base URL | none; overrides all framework URLs |
| `api_timeout` | `cadr api` requests | `10s` |

Common uses:

1. `run_cmd`: type `cadr run` without spelling out the full command every time. `cadr rec` uses it too.
2. API URLs: when the framework defaults are wrong, set that framework's URL, or set `api_url` once for all of them.

Environment override: `CADR_FORCE_TCP=1` forces the `tcp` transport (useful where flags cannot be passed); `CADR_TCP_PORT` sets the port.

---

## cadr api (API Explorer)

<p align="center">
  <img src="assets/cadr-api-demo.gif" alt="cadr api explorer demo" />
</p>

`cadr api` provides a terminal-native API client that inspects your codebase to discover routes, maps underlying handler functions, and executes HTTP requests.

Launch with:
```bash
cadr api
```

Key features:
- **Automatic Route Discovery:** Statically scans Gin, FastAPI, Flask, ASP.NET Core, and JavaScript/TypeScript backends (Express, Fastify, Koa-router) without running the server.
- **Path and Query Parameter Handling:** Automatically substitutes path parameters (`:id`, `{user_id}`, `<int:id>`) from inputs.
- **Cross-File Path Constants:** Route paths built from imported constants (`require`/`import`, Go package constants, Python `from x import Y`, `os.getenv` defaults, template/f-strings) resolve to the real prefix; anything still unresolved becomes a `[NAME]` field you fill in once.
- **Request Body Modes:** `b` cycles JSON → form-urlencoded → multipart file upload → raw, so upload and form endpoints work without leaving the TUI.
- **Persistent Input Caching:** Headers, parameters, body mode, and request body payloads are saved per-endpoint in `.cadr/cache/api_cache.json`.
- **Base URLs and Timeout:** Read from `.cadr/config.yaml` (falling back to `cadr.yaml`) — see [Configuration](#configuration). The gin default follows the `PORT` env var, the ASP.NET Core one `launchSettings.json`.
- **Side-by-Side Call Graph:** Inspect the exact backend function call tree alongside the raw HTTP response.
- **Send and Copy:** `Ctrl+s` sends the request. `y` copies the response payload to your system clipboard. `Ctrl+e` opens the body field in your `$EDITOR`.
- **Global (External) Endpoints:** Register URLs outside your project with `cadr api add <METHOD> <URL> --name <NAME>`; list with `cadr api list`, delete with `cadr api delete <NAME>`. They show up in their own section in the TUI: `[` jumps to the codebase list, `]` to the global list.

For full details, see the [API Explorer Guide](docs/api-explorer.md).

---

## cadr MCP Server (AI Agents)

cadr runs as a Model Context Protocol (MCP) server, giving AI coding assistants (Claude Desktop, Cursor, Antigravity, Windsurf) direct access to static graph queries and dynamic execution traces.

Add cadr to your client configuration (e.g. `claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "cadr": {
      "command": "cadr",
      "args": ["mcp"]
    }
  }
}
```

Core tools exposed to AI agents:
- `find_symbol`: Resolve functions and methods into qualified graph identifiers.
- `impact_analysis`: Calculate transitive blast radius (all callers affected by a change).
- `trace_calls`: Map the complete downstream call tree of a function.
- `get_node_source`: Read exact function source boundaries without reading entire files.
- `get_last_trace`: Read the most recent recorded run. Record runs with `cadr rec "<command>"`.

For the full 16-tool reference and agent prompts, see the [MCP Server Guide](docs/mcp.md).

---

## Known Limitations

- **JavaScript coverage**: regex-based CJS instrumentation; ESM, eval/new Function, and expression-body arrows
   are not traced; no exit events/durations.
- **C# static graph**: property and accessor bodies are not graph functions. Calls inside LINQ query syntax (`from x in ...`), or on
   the parameter of a lambda stored in a delegate variable, may be missing; when a receiver's type is unknown, cadr leaves the call out rather than guess.
   When several functions share one source line, their calls are credited to the first of them.
- **.NET tracing**: a request lasts from the moment its route is matched until the response is complete, so it includes filters and middleware
   after routing. `dotnet watch` runs untraced (it needs the startup hook for itself), and so does `dotnet test`. Only route values are recorded, never query strings, headers, or bodies.
- **Rust static graph**: trait method declarations without a body and closures are not graph functions, and macro invocations (`println!`, `vec!`, …) are not calls. A call on an instance receiver (`value.method()`) has no known type at this level, so it falls back to name matching against functions of the same name, preferring the same directory; calls with no candidate are left out. Module prefixes come from the file name, so `src/a/mod.rs` and `src/b/mod.rs` would share a prefix. Live tracing and API framework detection are not supported yet.
- **Go Standalone Binaries:** `cadr run` instruments execution verbs (`go run`, `go test`). Standalone `go build` invocations are deliberately uninstrumented so production release binaries remain untouched.
- **Error attribution:** only failures that `cadr` can see on stderr are recorded — uncaught panics/exceptions, panics recovered by `net/http`, and exceptions behind a failed (5xx) ASP.NET Core request. Any other application that handles an error and keeps running leaves no crash record; the raw stderr tail is still kept in `.cadr/traces/runs/<id>.stderr.log`. Frames outside the project, or at module level, are not attributed to a function.
- **Docker and Remote Containers:** When running target applications inside containers or remote environments, run with `--tcp` (or set `protocol: tcp` in config) instead of Unix Domain Sockets so the tracer can route events over network interfaces.

---

## Documentation

- [CLI Trace Reference](docs/trace-cli.md) — Subcommands, queries, diffing, and JSON schemas.
- [MCP Server Guide](docs/mcp.md) — AI agent configuration, tool definitions, and prompts.
- [API Explorer Guide](docs/api-explorer.md) — Framework route extraction, parameters, and controls.
- [Contributing Guide](CONTRIBUTING.md) — Architecture, subsystem responsibilities, and extension recipes.

---

## Contributing

Contributions are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) for details on codebase structure, development setup, and pull request guidelines.

---

## License

MIT License. See [LICENSE](LICENSE) for details.
