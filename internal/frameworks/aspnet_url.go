package frameworks

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// AspNetURL returns the address `dotnet run` serves the project on, read from
// Properties/launchSettings.json at or up to three directories below root. It
// returns "" when there is none, or when several web projects disagree.
func AspNetURL(root string) string {
	found := ""
	for _, dir := range []string{"", "*", "*/*", "*/*/*"} {
		files, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(dir), "Properties", "launchSettings.json"))
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			url := launchURL(data)
			if url == "" || url == found {
				continue
			}
			if found != "" {
				return ""
			}
			found = url
		}
	}
	return found
}

// launchURL picks the address from the profiles `dotnet run` can use. Plain HTTP
// is preferred: it needs no trusted development certificate.
func launchURL(data []byte) string {
	var settings struct {
		Profiles map[string]struct {
			CommandName    string `json:"commandName"`
			ApplicationURL string `json:"applicationUrl"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(plainJSON(data), &settings); err != nil {
		return ""
	}
	var names []string
	for name, profile := range settings.Profiles {
		if profile.CommandName == "Project" {
			names = append(names, name)
		}
	}
	sort.Strings(names) // "http" before "https"

	secure := ""
	for _, name := range names {
		for _, url := range strings.Split(settings.Profiles[name].ApplicationURL, ";") {
			url = anyHost.ReplaceAllString(strings.TrimRight(strings.TrimSpace(url), "/"), "${1}localhost")
			if strings.HasPrefix(url, "http://") {
				return url
			}
			if secure == "" && strings.HasPrefix(url, "https://") {
				secure = url
			}
		}
	}
	return secure
}

var (
	anyHost       = regexp.MustCompile(`^(https?://)(\+|\*|0\.0\.0\.0|\[::\])`)
	trailingComma = regexp.MustCompile(`,(\s*[}\]])`)
)

// plainJSON removes what .NET accepts in its settings files but encoding/json
// does not: a byte-order mark, comments and trailing commas.
func plainJSON(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	out := make([]byte, 0, len(data))
	inString := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case inString && c == '\\' && i+1 < len(data):
			out = append(out, c, data[i+1])
			i++
			continue
		case c == '"':
			inString = !inString
		case !inString && bytes.HasPrefix(data[i:], []byte("//")):
			for i < len(data) && data[i] != '\n' {
				i++
			}
			continue
		case !inString && bytes.HasPrefix(data[i:], []byte("/*")):
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			i += end + 3
			continue
		}
		out = append(out, c)
	}
	return trailingComma.ReplaceAll(out, []byte("$1"))
}
