package frameworks

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAspNetURL(t *testing.T) {
	profile := func(name, command, url string) string {
		return `"` + name + `": { "commandName": "` + command + `", "applicationUrl": "` + url + `" }`
	}
	settings := func(profiles string) string { return `{ "profiles": { ` + profiles + ` } }` }

	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"none": {nil, ""},
		"http preferred, mark, comments and trailing commas": {map[string]string{
			"Api": "\xef\xbb\xbf{ // dev\n \"iisSettings\": { \"iisExpress\": { \"applicationUrl\": \"http://localhost:1\" } }, /* x */ \"profiles\": { " +
				profile("https", "Project", "https://localhost:7200;http://localhost:5107") + ", } }",
		}, "http://localhost:5107"},
		"iis profile ignored": {map[string]string{"Api": settings(profile("IIS", "IISExpress", "http://localhost:9"))}, ""},
		"https only":          {map[string]string{"src/Api": settings(profile("a", "Project", "https://localhost:7001/"))}, "https://localhost:7001"},
		"any host":            {map[string]string{".": settings(profile("a", "Project", "http://*:8080"))}, "http://localhost:8080"},
		"projects disagree": {map[string]string{
			"A": settings(profile("a", "Project", "http://localhost:1")), "B": settings(profile("b", "Project", "http://localhost:2")),
		}, ""},
		"project without url": {map[string]string{
			"A": settings(profile("a", "Project", "http://localhost:1")), "Worker": settings(profile("w", "Project", "")),
		}, "http://localhost:1"},
		"broken": {map[string]string{"A": "{ nope"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for dir, body := range tc.files {
				dir = filepath.Join(root, filepath.FromSlash(dir), "Properties")
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "launchSettings.json"), []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if got := AspNetURL(root); got != tc.want {
				t.Errorf("AspNetURL = %q, want %q", got, tc.want)
			}
		})
	}
}
