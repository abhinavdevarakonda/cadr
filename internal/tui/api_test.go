package tui

import (
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/abhinavdevarakonda/cadr/internal/frameworks"
	tea "github.com/charmbracelet/bubbletea"
)

func runRequestSpec(t *testing.T, spec requestSpec) responseMsg {
	t.Helper()
	msg := sendRequest(spec)()
	rm, ok := msg.(responseMsg)
	if !ok {
		t.Fatalf("expected responseMsg, got %T", msg)
	}
	return rm
}

func TestParseHeaderLinesKeepsCommasInValues(t *testing.T) {
	headers := parseHeaderLines("Accept: text/html, application/json\nX-Trace: 1")

	if len(headers) != 2 {
		t.Fatalf("expected 2 headers, got %d: %+v", len(headers), headers)
	}
	if headers[0][0] != "Accept" || headers[0][1] != "text/html, application/json" {
		t.Errorf("Accept header was split: %+v", headers[0])
	}
	if headers[1][0] != "X-Trace" || headers[1][1] != "1" {
		t.Errorf("unexpected second header: %+v", headers[1])
	}
}

func TestParseHeaderLinesAcceptsCommaSeparatedHeaders(t *testing.T) {
	headers := parseHeaderLines("Accept: text/html, application/json, X-Trace: 1")

	if len(headers) != 2 {
		t.Fatalf("expected 2 headers, got %d: %+v", len(headers), headers)
	}
	if headers[0][1] != "text/html, application/json" {
		t.Errorf("value comma was not preserved: %+v", headers[0])
	}
	if headers[1][0] != "X-Trace" || headers[1][1] != "1" {
		t.Errorf("comma-separated header not parsed: %+v", headers[1])
	}
}

func TestSendRequestSetsJSONContentTypeByDefault(t *testing.T) {
	var gotContentType, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentType = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	rm := runRequestSpec(t, requestSpec{
		Method:   "POST",
		URL:      server.URL,
		BodyKind: BodyJSON,
		Body:     `{"a":1}`,
		Timeout:  time.Second,
	})
	if rm.err != nil {
		t.Fatalf("unexpected error: %v", rm.err)
	}
	if gotContentType != "application/json" {
		t.Errorf("expected application/json, got %q", gotContentType)
	}
	if gotBody != `{"a":1}` {
		t.Errorf("unexpected body %q", gotBody)
	}
}

func TestSendRequestKeepsUserContentType(t *testing.T) {
	var gotContentType string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentType = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	rm := runRequestSpec(t, requestSpec{
		Method:   "POST",
		URL:      server.URL,
		Headers:  "Content-Type: application/vnd.api+json",
		BodyKind: BodyJSON,
		Body:     `{"a":1}`,
		Timeout:  time.Second,
	})
	if rm.err != nil {
		t.Fatalf("unexpected error: %v", rm.err)
	}
	if gotContentType != "application/vnd.api+json" {
		t.Errorf("user Content-Type was overwritten: %q", gotContentType)
	}
}

func TestSendRequestEncodesFormBody(t *testing.T) {
	var gotContentType, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentType = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	rm := runRequestSpec(t, requestSpec{
		Method:   "POST",
		URL:      server.URL,
		BodyKind: BodyForm,
		Body:     "name=hello world\nage=42\n",
		Timeout:  time.Second,
	})
	if rm.err != nil {
		t.Fatalf("unexpected error: %v", rm.err)
	}
	if gotContentType != "application/x-www-form-urlencoded" {
		t.Errorf("unexpected Content-Type %q", gotContentType)
	}
	if gotBody != "age=42&name=hello+world" {
		t.Errorf("unexpected encoded body %q", gotBody)
	}
}

func TestSendRequestMultipartWithFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "photo.txt")
	if err := os.WriteFile(filePath, []byte("file-bytes"), 0644); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}

	var gotField, gotFile string
	var gotFileName string
	var hadMultipart bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("expected multipart body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hadMultipart = true
		gotField = r.FormValue("label")
		file, header, err := r.FormFile("photo")
		if err == nil {
			defer file.Close()
			data, _ := io.ReadAll(file)
			gotFile = string(data)
			gotFileName = header.Filename
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	rm := runRequestSpec(t, requestSpec{
		Method:    "POST",
		URL:       server.URL,
		BodyKind:  BodyMultipart,
		Body:      "label=avatar",
		FileField: "photo",
		FilePath:  filePath,
		Timeout:   time.Second,
	})
	if rm.err != nil {
		t.Fatalf("unexpected error: %v", rm.err)
	}
	if !hadMultipart {
		t.Fatal("server did not receive a multipart form")
	}
	if gotField != "avatar" {
		t.Errorf("expected text field label=avatar, got %q", gotField)
	}
	if gotFile != "file-bytes" {
		t.Errorf("expected file contents, got %q", gotFile)
	}
	if gotFileName != "photo.txt" {
		t.Errorf("expected filename photo.txt, got %q", gotFileName)
	}
}

func TestSendRequestMultipartFieldsOnly(t *testing.T) {
	var gotLabel string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("expected multipart body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotLabel = r.FormValue("label")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	rm := runRequestSpec(t, requestSpec{
		Method:   "POST",
		URL:      server.URL,
		BodyKind: BodyMultipart,
		Body:     "label=only-fields",
		Timeout:  time.Second,
	})
	if rm.err != nil {
		t.Fatalf("unexpected error: %v", rm.err)
	}
	if gotLabel != "only-fields" {
		t.Errorf("expected label=only-fields, got %q", gotLabel)
	}
}

func TestSendRequestMultipartFileErrors(t *testing.T) {
	rm := runRequestSpec(t, requestSpec{
		Method:    "POST",
		URL:       "http://127.0.0.1:1/upload",
		BodyKind:  BodyMultipart,
		FileField: "file",
		FilePath:  filepath.Join(t.TempDir(), "missing.bin"),
		Timeout:   time.Second,
	})
	if rm.err == nil {
		t.Fatal("expected an error for an unreadable file")
	}
	if !strings.Contains(rm.err.Error(), "cannot read") {
		t.Errorf("expected a readable file error, got %v", rm.err)
	}
}

func TestSendRequestMultipartRequiresFileField(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "data.bin")
	if err := os.WriteFile(filePath, []byte("x"), 0644); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}

	rm := runRequestSpec(t, requestSpec{
		Method:   "POST",
		URL:      "http://127.0.0.1:1/upload",
		BodyKind: BodyMultipart,
		FilePath: filePath,
		Timeout:  time.Second,
	})
	if rm.err == nil {
		t.Fatal("expected an error when the file field is blank")
	}
	if !strings.Contains(rm.err.Error(), "file field") {
		t.Errorf("expected a file field error, got %v", rm.err)
	}
}

func TestSendRequestTimeoutReportsAPITimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	rm := runRequestSpec(t, requestSpec{
		Method:  "GET",
		URL:     server.URL,
		Timeout: 30 * time.Millisecond,
	})
	if rm.err == nil {
		t.Fatal("expected a timeout error")
	}
	if !rm.timedOut {
		t.Errorf("expected timedOut to be set, got %v", rm.err)
	}

	model := APIModel{
		endpoints: []frameworks.Endpoint{{Method: "GET", Path: "/slow", Framework: "gin"}},
		filtered:  []frameworks.Endpoint{{Method: "GET", Path: "/slow", Framework: "gin"}},
		apiConfig: APIConfig{GinURL: server.URL, RequestTimeout: 30 * time.Millisecond},
	}
	updated, _ := model.Update(rm)
	got, ok := updated.(APIModel)
	if !ok {
		t.Fatalf("expected APIModel, got %T", updated)
	}
	if got.statusCode != 0 {
		t.Errorf("network failure must not fake an HTTP status, got %d", got.statusCode)
	}
	if !strings.Contains(got.responseErr, "api_timeout") {
		t.Errorf("expected timeout message to name api_timeout, got %q", got.responseErr)
	}
}

func TestNetworkErrorDoesNotFakeStatus(t *testing.T) {
	rm := runRequestSpec(t, requestSpec{
		Method:  "GET",
		URL:     "http://127.0.0.1:1/nothing-listens-here",
		Timeout: 200 * time.Millisecond,
	})
	if rm.err == nil {
		t.Fatal("expected a connection error")
	}

	model := APIModel{
		endpoints: []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		filtered:  []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		apiConfig: APIConfig{GinURL: "http://127.0.0.1:1"},
	}
	updated, _ := model.Update(rm)
	got := updated.(APIModel)
	if got.statusCode != 0 {
		t.Errorf("expected status 0 on a connection error, got %d", got.statusCode)
	}
	if got.responseErr == "" {
		t.Error("expected an error state to be set")
	}
}

func TestSubstitutePathParamsKeepsNonPlaceholders(t *testing.T) {
	path := "/users/<int:user_id>/files/:name"
	params := []frameworks.PathParam{{Name: "user_id", Type: "int"}, {Name: "name", Type: "string"}}

	got := substitutePathParams(path, params, []string{"7", "report"})
	if got != "/users/7/files/report" {
		t.Fatalf("unexpected substitution: %q", got)
	}

	got = substitutePathParams(path, params, []string{"", ""})
	if got != path {
		t.Fatalf("blank values should leave the path alone, got %q", got)
	}
}

func TestSubstituteOptionalPathParams(t *testing.T) {
	optional := func(name, typ string) frameworks.PathParam {
		return frameworks.PathParam{Name: name, Type: typ, Optional: true}
	}
	for _, tc := range []struct {
		path   string
		params []frameworks.PathParam
		values []string
		want   string
	}{
		{"/books/<int:page>", []frameworks.PathParam{optional("page", "int")}, []string{""}, "/books"},
		{"/books/<int:page>", []frameworks.PathParam{optional("page", "int")}, []string{"3"}, "/books/3"},
		{"/<page>", []frameworks.PathParam{optional("page", "string")}, nil, "/"},
		{"/f/<name>.<ext>", []frameworks.PathParam{{Name: "name", Type: "string"}, optional("ext", "string")}, []string{"a", ""}, "/f/a"},
	} {
		if got := substitutePathParams(tc.path, tc.params, tc.values); got != tc.want {
			t.Errorf("%s with %v = %q, want %q", tc.path, tc.values, got, tc.want)
		}
	}
}

// One parameter's name can be the start of another's.
func TestSubstitutePathParamsWithSharedPrefix(t *testing.T) {
	params := []frameworks.PathParam{{Name: "id", Type: "int"}, {Name: "idx", Type: "guid"}}
	if got := substitutePathParams("/a/<int:id>/<guid:idx>", params, []string{"1", ""}); got != "/a/1/<guid:idx>" {
		t.Errorf("typed: %q", got)
	}
	if got := substitutePathParams("/a/:id/:idx", params, []string{"1", "2"}); got != "/a/1/2" {
		t.Errorf("colon: %q", got)
	}
}

func TestResolveTargetURLNode(t *testing.T) {
	model := APIModel{apiConfig: APIConfig{
		DefaultURL: "http://localhost:5000",
		NodeURL:    "http://localhost:3001",
	}}

	got := model.resolveTargetURL(frameworks.Endpoint{Framework: "node"})
	if got != "http://localhost:3001" {
		t.Fatalf("expected node_api_url, got %q", got)
	}
}

func TestMethodSupportsBody(t *testing.T) {
	cases := map[string]bool{
		"GET":     false,
		"HEAD":    false,
		"POST":    true,
		"PUT":     true,
		"PATCH":   true,
		"DELETE":  true,
		"OPTIONS": true,
	}
	for method, want := range cases {
		model := APIModel{
			filtered: []frameworks.Endpoint{{Method: method, Path: "/x"}},
		}
		if got := model.methodSupportsBody(); got != want {
			t.Errorf("%s: expected %v, got %v", method, want, got)
		}
	}
}

func TestBodyKindCycle(t *testing.T) {
	model := APIModel{
		filtered: []frameworks.Endpoint{{Method: "POST", Path: "/x"}},
		bodyKind: BodyJSON,
	}

	got := []BodyKind{}
	for i := 0; i < 4; i++ {
		model.cycleBodyKind()
		got = append(got, model.bodyKind.normalized())
	}

	want := []BodyKind{BodyForm, BodyMultipart, BodyRaw, BodyJSON}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("cycle %d: expected %s, got %s (all: %+v)", i, want[i], got[i], got)
		}
	}
}

func TestFocusInputWalksMultipartRows(t *testing.T) {
	model := APIModel{
		filtered:   []frameworks.Endpoint{{Method: "POST", Path: "/users/<int:id>", PathParams: []frameworks.PathParam{{Name: "id", Type: "int"}}}},
		pathInputs: nil,
	}
	model.initForm()
	model.bodyKind = BodyMultipart

	// 1 path param + query + headers + body + file field + file path
	if got := model.fieldCount(); got != 6 {
		t.Fatalf("expected 6 focusable fields, got %d", got)
	}
	if model.fileFieldIdx() != 4 || model.filePathIdx() != 5 {
		t.Fatalf("unexpected file indices: %d %d", model.fileFieldIdx(), model.filePathIdx())
	}

	model.focusInput(-1)
	if model.focusIdx != 5 {
		t.Errorf("backwards navigation should wrap to the last field, got %d", model.focusIdx)
	}
	model.focusInput(6)
	if model.focusIdx != 0 {
		t.Errorf("forward navigation should wrap to the first field, got %d", model.focusIdx)
	}

	model.bodyKind = BodyJSON
	if got := model.fieldCount(); got != 4 {
		t.Errorf("expected 4 fields in json mode, got %d", got)
	}
	if model.fileFieldIdx() != -1 || model.filePathIdx() != -1 {
		t.Errorf("file rows must not exist outside multipart mode")
	}
}

func TestSavedBodyModeIsRestored(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	cache := APICache{
		endpointKey("POST", "/upload"): {
			BodyKind:  BodyMultipart,
			Body:      "label=avatar",
			FileField: "photo",
			FilePath:  "./photo.png",
		},
	}
	saveCache(cache)

	model := APIModel{
		endpoints: []frameworks.Endpoint{{Method: "POST", Path: "/upload", Framework: "gin"}},
		filtered:  []frameworks.Endpoint{{Method: "POST", Path: "/upload", Framework: "gin"}},
		apiConfig: APIConfig{GinURL: "http://localhost:8080"},
		width:     120,
	}
	model.refreshCaches()
	model.initForm()

	if model.bodyKind != BodyMultipart {
		t.Fatalf("expected multipart to be restored, got %q", model.bodyKind)
	}
	if model.fileFieldInput.Value() != "photo" {
		t.Errorf("expected file field photo, got %q", model.fileFieldInput.Value())
	}
	if model.filePathInput.Value() != "./photo.png" {
		t.Errorf("expected file path ./photo.png, got %q", model.filePathInput.Value())
	}
	if model.bodyInput.Value() != "label=avatar" {
		t.Errorf("expected saved fields, got %q", model.bodyInput.Value())
	}
}

func TestLegacyCacheWithoutBodyKindDefaultsToJSON(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.MkdirAll(filepath.Join(".cadr", "cache"), 0755); err != nil {
		t.Fatalf("failed to create cache dir: %v", err)
	}
	legacy := `{"GET:/items":{"path_params":[],"query_params":"","headers":"","body":"","hit_count":1,"last_called":""}}`
	if err := os.WriteFile(filepath.Join(".cadr", "cache", "api_cache.json"), []byte(legacy), 0644); err != nil {
		t.Fatalf("failed to write legacy cache: %v", err)
	}

	model := APIModel{
		endpoints: []frameworks.Endpoint{{Method: "POST", Path: "/items", Framework: "gin"}},
		filtered:  []frameworks.Endpoint{{Method: "POST", Path: "/items", Framework: "gin"}},
		width:     120,
	}
	model.refreshCaches()
	model.initForm()

	if model.bodyKind != BodyJSON {
		t.Fatalf("expected json default for old caches, got %q", model.bodyKind)
	}
}

func TestGetAndHeadHideBodyRow(t *testing.T) {
	model := APIModel{
		filtered: []frameworks.Endpoint{{Method: "GET", Path: "/x"}},
	}
	model.initForm()

	if model.bodyFieldIdx() != -1 {
		t.Errorf("GET must not expose a body row")
	}
	if got := model.fieldCount(); got != 2 {
		t.Errorf("expected query+headers only, got %d fields", got)
	}
}

func TestMultipartBoundaryIsContentType(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "data.txt")
	if err := os.WriteFile(filePath, []byte("abc"), 0644); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}

	reader, contentType, err := buildRequestBody(requestSpec{
		BodyKind:  BodyMultipart,
		Body:      "a=1",
		FileField: "file",
		FilePath:  filePath,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(contentType, "multipart/form-data; boundary=") {
		t.Fatalf("unexpected Content-Type %q", contentType)
	}

	// The body must round-trip through a multipart reader.
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("failed to read body: %v", err)
	}
	mr := multipart.NewReader(strings.NewReader(string(data)), strings.TrimPrefix(contentType, "multipart/form-data; boundary="))
	if _, err := mr.ReadForm(1 << 20); err != nil {
		t.Fatalf("body was not valid multipart: %v", err)
	}
}

func TestBKeyCyclesBodyModeInForm(t *testing.T) {
	model := APIModel{
		filtered: []frameworks.Endpoint{{Method: "POST", Path: "/upload", Framework: "gin"}},
		width:    120,
		height:   40,
	}
	model.screen = FormScreen
	model.initForm()

	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	got := updated.(APIModel)
	if got.bodyKind != BodyForm {
		t.Fatalf("expected b to move json → form, got %q", got.bodyKind)
	}
}

func TestFormViewShowsMultipartRows(t *testing.T) {
	model := APIModel{
		filtered: []frameworks.Endpoint{{Method: "POST", Path: "/upload", Framework: "gin"}},
		width:    120,
		height:   40,
	}
	model.screen = FormScreen
	model.initForm()
	model.bodyKind = BodyMultipart

	view := model.View()
	for _, want := range []string{"Body (multipart)", "File field:", "File path"} {
		if !strings.Contains(view, want) {
			t.Errorf("multipart form view is missing %q", want)
		}
	}
}

func TestFormViewHidesBodyForGET(t *testing.T) {
	model := APIModel{
		filtered: []frameworks.Endpoint{{Method: "GET", Path: "/items", Framework: "gin"}},
		width:    120,
		height:   40,
	}
	model.screen = FormScreen
	model.initForm()

	view := model.View()
	if strings.Contains(view, "Body (") {
		t.Errorf("GET form view must not render a body section:\n%s", view)
	}
	if !strings.Contains(view, "Headers:") {
		t.Error("GET form view should still render the headers field")
	}
}

func TestResponseViewRendersErrorState(t *testing.T) {
	model := APIModel{
		endpoints: []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		filtered:  []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		apiConfig: APIConfig{GinURL: "http://localhost:8080"},
		width:     120,
		height:    40,
	}
	model.responseErr = "timed out after 10s — raise api_timeout in .cadr/config.yaml"

	view := model.View()
	if !strings.Contains(view, "request failed") {
		t.Errorf("error state did not render:\n%s", view)
	}
	if !strings.Contains(view, "api_timeout") {
		t.Errorf("error state lost the api_timeout hint:\n%s", view)
	}
}

func TestFormSendUsesSelectedBodyModeAndPersistsIt(t *testing.T) {
	t.Chdir(t.TempDir())

	filePath := filepath.Join(t.TempDir(), "avatar.txt")
	if err := os.WriteFile(filePath, []byte("avatar-bytes"), 0644); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}

	var gotLabel, gotFile, gotTrace string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTrace = r.Header.Get("X-Trace")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("expected multipart body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotLabel = r.FormValue("label")
		if file, _, err := r.FormFile("photo"); err == nil {
			defer file.Close()
			data, _ := io.ReadAll(file)
			gotFile = string(data)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	ep := frameworks.Endpoint{Method: "POST", Path: "/upload", Framework: "gin"}
	model := APIModel{
		endpoints: []frameworks.Endpoint{ep},
		filtered:  []frameworks.Endpoint{ep},
		apiConfig: APIConfig{GinURL: server.URL, RequestTimeout: 2 * time.Second},
		width:     120,
		height:    40,
	}
	model.refreshCaches()
	model.screen = FormScreen
	model.initForm()

	model.bodyKind = BodyMultipart
	model.bodyInput.SetValue("label=avatar")
	model.fileFieldInput.SetValue("photo")
	model.filePathInput.SetValue(filePath)
	model.headerInput.SetValue("X-Trace: 1")

	updated, cmd := model.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	got := updated.(APIModel)
	if cmd == nil {
		t.Fatal("ctrl+s did not return a request command")
	}

	msg := cmd()
	rm, ok := msg.(responseMsg)
	if !ok {
		t.Fatalf("expected responseMsg, got %T", msg)
	}
	if rm.err != nil {
		t.Fatalf("request failed: %v", rm.err)
	}
	if rm.statusCode != http.StatusCreated {
		t.Errorf("expected 201, got %d", rm.statusCode)
	}
	if gotLabel != "avatar" || gotFile != "avatar-bytes" {
		t.Errorf("multipart body lost data: label=%q file=%q", gotLabel, gotFile)
	}
	if gotTrace != "1" {
		t.Errorf("header field was not sent: X-Trace=%q", gotTrace)
	}

	saved := got.cache[endpointKey("POST", "/upload")]
	if saved.BodyKind != BodyMultipart {
		t.Errorf("expected the body mode to be persisted, got %q", saved.BodyKind)
	}
	if saved.FileField != "photo" || saved.FilePath != filePath {
		t.Errorf("expected multipart file fields to be persisted, got %+v", saved)
	}
	if saved.HitCount != 1 {
		t.Errorf("expected hit count 1, got %d", saved.HitCount)
	}
}

func TestSubstituteUnresolvedPathParams(t *testing.T) {
	params := []frameworks.PathParam{{Name: "API_PREFIX", Type: frameworks.UnresolvedPathParamType}}

	if got := substitutePathParams("/[API_PREFIX]/books", params, []string{"/api/v1"}); got != "/api/v1/books" {
		t.Errorf("expected a single slash at the boundary, got %q", got)
	}
	if got := substitutePathParams("/[API_PREFIX]/books", params, []string{"api/v1"}); got != "/api/v1/books" {
		t.Errorf("expected the leading slash to be kept, got %q", got)
	}
	if got := substitutePathParams("/[API_PREFIX]/books", params, []string{""}); got != "/[API_PREFIX]/books" {
		t.Errorf("expected the token to stay untouched when blank, got %q", got)
	}
}

func TestInitFormMarksUnresolvedParams(t *testing.T) {
	ep := frameworks.Endpoint{
		Method: "GET",
		Path:   "/[API_PREFIX]/books",
		PathParams: []frameworks.PathParam{
			{Name: "API_PREFIX", Type: frameworks.UnresolvedPathParamType},
			{Name: "id", Type: "string"},
		},
	}
	model := APIModel{
		endpoints:     []frameworks.Endpoint{ep},
		filtered:      []frameworks.Endpoint{ep},
		cache:         APICache{},
		externalCache: map[string]SavedRequest{},
	}
	model.initForm()

	if len(model.pathInputs) != 2 {
		t.Fatalf("expected 2 path inputs, got %d", len(model.pathInputs))
	}
	if got := model.pathInputs[0].Placeholder; got != "unresolved in source — e.g. /api/v1" {
		t.Errorf("unexpected unresolved placeholder %q", got)
	}
	if got := model.pathInputs[1].Placeholder; got != "type: string" {
		t.Errorf("unexpected resolved placeholder %q", got)
	}
}

// The split chrome spends five rows on furniture and the two columns plus the
// divider fill the terminal exactly — nothing may overflow either way.
func TestAPIViewFitsTerminal(t *testing.T) {
	for _, size := range [][2]int{{40, 12}, {80, 24}, {120, 40}, {160, 30}} {
		model := APIModel{
			endpoints: []frameworks.Endpoint{{Method: "GET", Path: "/api/v1/books", Framework: "gin"}},
			filtered:  []frameworks.Endpoint{{Method: "GET", Path: "/api/v1/books", Framework: "gin"}},
			apiConfig: APIConfig{GinURL: "http://localhost:8080"},
			width:     size[0],
			height:    size[1],
		}
		rows := strings.Split(model.View(), "\n")
		if len(rows) != size[1] {
			t.Fatalf("%dx%d: view has %d rows", size[0], size[1], len(rows))
		}
		for i, row := range rows {
			if w := lipglossWidth(row); w > size[0] {
				t.Fatalf("%dx%d: row %d is %d cells: %q", size[0], size[1], i, w, row)
			}
		}
	}
}

// Each tile announces itself once, in its border, and nowhere in the body.
func TestAPIViewPanelTitles(t *testing.T) {
	model := APIModel{
		endpoints: []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		filtered:  []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		apiConfig: APIConfig{GinURL: "http://localhost:8080"},
		width:     120,
		height:    30,
	}
	view := model.View()
	for _, glyph := range []string{"╭", "╮", "╰", "╯"} {
		if strings.Contains(view, glyph) {
			t.Fatalf("panel corners must be square, found %q", glyph)
		}
	}
	rows := strings.Split(view, "\n")
	// The content tile spans the full height, so its border shares row 0 with
	// the identity panel; the left tile starts under the identity panel.
	if !strings.Contains(rows[0], "Response") {
		t.Fatalf("content tile title missing from row 0: %q", rows[0])
	}
	titles := rows[3]
	if !strings.Contains(titles, "Endpoints") {
		t.Fatalf("left tile title missing from its border row: %q", titles)
	}
	if !strings.Contains(titles, "┌") || !strings.Contains(titles, "┐") {
		t.Fatalf("title row is not a border: %q", titles)
	}
	if strings.Count(view, "\nResponse\n") > 0 {
		t.Fatal("the response title must live in the border, not in the pane body")
	}
}

// Standalone `cadr api` speaks the panel grammar but carries no panel numbers:
// there is no other panel to focus.
func TestAPIStandaloneHasNoPanelNumbers(t *testing.T) {
	model := APIModel{
		endpoints: []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		filtered:  []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		apiConfig: APIConfig{GinURL: "http://localhost:8080"},
		width:     120,
		height:    30,
	}
	view := stripAnsi(model.View())
	if strings.Contains(view, "[1]-") || strings.Contains(view, "[2]-") || strings.Contains(view, "[0]-") {
		t.Fatalf("standalone api must not carry panel numbers:\n%s", view)
	}
	for _, want := range []string{"┌cadr api", "┌Endpoints", "┌Response"} {
		if !strings.Contains(view, want) {
			t.Fatalf("standalone api missing %q:\n%s", want, view)
		}
	}
	lines := strings.Split(view, "\n")
	if len(lines) != 30 {
		t.Fatalf("standalone api has %d rows, want 30", len(lines))
	}
	for i, line := range lines {
		if w := lipglossWidth(line); w != 120 {
			t.Fatalf("row %d width = %d, want 120", i, w)
		}
	}
}

// Scrolling with j must reach the last response line: the scroll limit is
// derived from the same row budget the View renders with (apiLayout).
func TestAPIResponseScrollReachesLastLine(t *testing.T) {
	var body []string
	for i := 1; i <= 60; i++ {
		body = append(body, "line-"+strconv.Itoa(i))
	}
	model := APIModel{
		endpoints:    []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		filtered:     []frameworks.Endpoint{{Method: "GET", Path: "/x", Framework: "gin"}},
		apiConfig:    APIConfig{GinURL: "http://localhost:8080"},
		width:        100,
		height:       24,
		screen:       FormScreen,
		focusRight:   true,
		rightTab:     TabResponse,
		statusCode:   200,
		latency:      time.Millisecond,
		responseBody: strings.Join(body, "\n"),
	}
	// The last line is not visible before scrolling.
	if strings.Contains(model.View(), "line-60") {
		t.Fatal("the whole body cannot fit in a 24 row terminal")
	}
	for i := 0; i < 200; i++ {
		res, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
		model = res.(APIModel)
	}
	view := model.View()
	if !strings.Contains(view, "line-60") {
		t.Fatalf("j must reach the last response line:\n%s", view)
	}
	if rows := strings.Split(view, "\n"); len(rows) != 24 {
		t.Fatalf("scrolled view has %d rows, want 24", len(rows))
	}
	// k walks back toward the top.
	for i := 0; i < 200; i++ {
		res, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
		model = res.(APIModel)
	}
	if !strings.Contains(model.View(), "Status:") {
		t.Fatal("k must return to the top of the response")
	}
}

// The endpoint list trades vertical space back: one line per route, methods in
// a fixed column so paths line up, and no rules between entries.
func TestEndpointListOneLinePerEndpoint(t *testing.T) {
	eps := []frameworks.Endpoint{
		{Method: "GET", Path: "/api/v1/alpha", Framework: "gin"},
		{Method: "POST", Path: "/api/v1/beta", Framework: "gin"},
		{Method: "DELETE", Path: "/api/v1/gamma", Framework: "gin"},
		{Method: "GET", Path: "/api/v1/delta", Framework: "gin"},
	}
	m := APIModel{endpoints: eps, filtered: eps, apiConfig: APIConfig{GinURL: "http://localhost:8080"}}
	rows := strings.Split(stripAnsi(m.leftListView(8, 40)), "\n")
	if len(rows) != 8 {
		t.Fatalf("list height = %d, want 8", len(rows))
	}
	if !strings.Contains(rows[0], "Local Endpoints") {
		t.Fatalf("header missing from row 0: %q", rows[0])
	}
	if !strings.Contains(rows[1], "GET") || !strings.Contains(rows[1], "/api/v1/alpha") {
		t.Fatalf("first route missing from row 1: %q", rows[1])
	}
	if !strings.Contains(rows[2], "POST") || !strings.Contains(rows[2], "/api/v1/beta") {
		t.Fatalf("second route missing from row 2: %q", rows[2])
	}

	// Paths start in the same cell on every row, whatever the verb length.
	want := strings.Index(rows[1], "/api/v1/")
	if want < 0 {
		t.Fatalf("no path column in %q", rows[1])
	}
	for _, row := range rows[1:5] {
		if !strings.Contains(row, "/api/v1/") {
			t.Fatalf("row is not an endpoint entry: %q", row)
		}
		if got := strings.Index(row, "/api/v1/"); got != want {
			t.Fatalf("path column drifted to %d (want %d): %q", got, want, row)
		}
		if strings.Contains(row, "─") {
			t.Fatalf("no separators between entries: %q", row)
		}
	}
	for i, row := range rows {
		if w := lipglossWidth(row); w > 40 {
			t.Fatalf("row %d is %d cells, want <= 40: %q", i, w, row)
		}
	}
}

// Only an endpoint that has been called grows a second (faint) stats line.
func TestEndpointListStatsLineOnlyForCalledRoutes(t *testing.T) {
	eps := []frameworks.Endpoint{
		{Method: "GET", Path: "/a", Framework: "gin"},
		{Method: "POST", Path: "/b", Framework: "gin"},
	}
	lastCalled := time.Now().Add(-5 * time.Minute).Format(time.RFC3339)
	m := APIModel{
		endpoints: eps,
		filtered:  eps,
		apiConfig: APIConfig{GinURL: "http://localhost:8080"},
		cache: APICache{
			endpointKey("POST", "/b"): {HitCount: 3, LastCalled: lastCalled},
		},
	}
	rows := strings.Split(stripAnsi(m.leftListView(6, 40)), "\n")
	if !strings.Contains(rows[1], "GET") || !strings.Contains(rows[1], "/a") {
		t.Fatalf("first route should be one line: %q", rows[1])
	}
	if !strings.Contains(rows[2], "POST") || !strings.Contains(rows[2], "/b") {
		t.Fatalf("second route missing: %q", rows[2])
	}
	if !strings.Contains(rows[3], "• 3 hits") || !strings.Contains(rows[3], "5m ago") {
		t.Fatalf("called route should carry its stats line: %q", rows[3])
	}
	if strings.TrimSpace(rows[4]) != "" {
		t.Fatalf("uncalled routes must not reserve a stats line: %q", rows[4])
	}
}

// The cursor never leaves the visible window, even with mixed 1/2-row entries.
func TestEndpointListKeepsSelectionVisible(t *testing.T) {
	m := APIModel{apiConfig: APIConfig{GinURL: "http://localhost:8080"}}
	m.cache = APICache{}
	for i := 0; i < 20; i++ {
		path := fmt.Sprintf("/api/v1/route-%02d", i)
		m.endpoints = append(m.endpoints, frameworks.Endpoint{Method: "GET", Path: path, Framework: "gin"})
		if i%3 == 0 {
			m.cache[endpointKey("GET", path)] = SavedRequest{HitCount: 1, LastCalled: time.Now().Format(time.RFC3339)}
		}
	}
	m.filtered = m.endpoints
	m.selectedIdx = 10
	m.ensureEndpointVisible(6)

	view := stripAnsi(m.leftListView(6, 40))
	rows := strings.Split(view, "\n")
	if len(rows) != 6 {
		t.Fatalf("list height = %d, want 6", len(rows))
	}
	if !strings.Contains(view, "/api/v1/route-10") {
		t.Fatalf("selected route must stay visible:\n%s", view)
	}
	for i, row := range rows {
		if w := lipglossWidth(row); w > 40 {
			t.Fatalf("row %d is %d cells, want <= 40: %q", i, w, row)
		}
	}
}

// Long paths clip inside the tile instead of pushing the border out.
func TestEndpointListClipsLongPaths(t *testing.T) {
	m := APIModel{
		endpoints: []frameworks.Endpoint{{Method: "GET", Path: "/" + strings.Repeat("very-long-segment/", 8), Framework: "gin"}},
		filtered:  []frameworks.Endpoint{{Method: "GET", Path: "/" + strings.Repeat("very-long-segment/", 8), Framework: "gin"}},
	}
	rows := strings.Split(stripAnsi(m.leftListView(4, 24)), "\n")
	for i, row := range rows {
		if w := lipglossWidth(row); w > 24 {
			t.Fatalf("row %d is %d cells, want <= 24: %q", i, w, row)
		}
	}
	if !strings.Contains(rows[1], "…") {
		t.Fatalf("a clipped path should end in an ellipsis: %q", rows[1])
	}
}

// The global section shares the row shape: path when present, handler name
// otherwise.
func TestEndpointListGlobalRowsUsePathOrHandler(t *testing.T) {
	ext := []frameworks.Endpoint{
		{Method: "GET", Path: "http://x/users", Framework: "external"},
		{Method: "GET", HandlerFunc: "fetchOrders", Framework: "external"},
	}
	m := APIModel{activeSection: 1, externalEndpoints: ext, filteredExternal: ext}
	rows := strings.Split(stripAnsi(m.leftListView(5, 50)), "\n")
	if !strings.Contains(rows[0], "Global Endpoints") {
		t.Fatalf("global header missing: %q", rows[0])
	}
	if !strings.Contains(rows[1], "http://x/users") {
		t.Fatalf("external path missing: %q", rows[1])
	}
	if !strings.Contains(rows[2], "fetchOrders") {
		t.Fatalf("handler name should stand in for a missing path: %q", rows[2])
	}
}
