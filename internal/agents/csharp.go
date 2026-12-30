package agents

import (
	"embed"
	"path/filepath"
)

//go:embed cs_trace.cs
var csharpFiles embed.FS

// The hook is C# source: the tracer compiles it into {hookDir} before the first
// run, so no binary has to be shipped.
func init() {
	Register("csharp", Agent{
		Name:         "csharp",
		Files:        csharpFiles,
		EnvVar:       "DOTNET_STARTUP_HOOKS",
		EnvValue:     "{hookDir}/cadr_hook.dll",
		EnvSeparator: string(filepath.ListSeparator),
	})
}
