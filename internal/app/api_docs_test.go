package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

type docsMedia struct {
	Schema   *huma.Schema             `json:"schema"`
	Examples map[string]*huma.Example `json:"examples"`
}
type docsResponse struct {
	Description string               `json:"description"`
	Content     map[string]docsMedia `json:"content"`
}
type docsOperation struct {
	OperationID string   `json:"operationId"`
	Tags        []string `json:"tags"`
	RequestBody struct {
		Content map[string]docsMedia `json:"content"`
	} `json:"requestBody"`
	Responses map[string]docsResponse `json:"responses"`
}
type publishedDocs struct {
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Paths      map[string]map[string]docsOperation `json:"paths"`
	Components struct {
		Schemas map[string]*huma.Schema `json:"schemas"`
	} `json:"components"`
}

func loadPublishedDocs(t *testing.T, s *Server) (publishedDocs, huma.Registry) {
	t.Helper()
	w := request(t, s, "GET", "/openapi.json", nil, nil, "")
	doc := decode[publishedDocs](t, w)
	r := huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
	for name, schema := range doc.Components.Schemas {
		r.Map()[name] = schema
	}
	return doc, r
}

func validateDocumentedBody(t *testing.T, r huma.Registry, media docsMedia, body any, mode huma.ValidateMode) {
	t.Helper()
	if media.Schema == nil {
		t.Fatal("missing documented schema")
	}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err = json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	result := &huma.ValidateResult{}
	huma.Validate(r, media.Schema, huma.NewPathBuffer(nil, 0), mode, value, result)
	if len(result.Errors) > 0 {
		t.Fatalf("body does not match %s: %v\n%s", media.Schema.Ref, result.Errors, data)
	}
}

func TestPublishedDocsGroupsSchemasAndExamples(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	doc, r := loadPublishedDocs(t, s)
	if len(doc.Tags) != 3 {
		t.Fatalf("want three endpoint groups, got %v", doc.Tags)
	}
	for i, want := range []string{"Notification Ticks", "Decision Ticks", "Progress Ticks"} {
		if doc.Tags[i].Name != want {
			t.Errorf("group %d=%s, want %s", i, doc.Tags[i].Name, want)
		}
	}
	for path, methods := range doc.Paths {
		group, requestName, responseName := "Progress Ticks", "ProgressTickRequest", "ProgressTickResponse"
		if path == "/api/v1/notify" {
			group, requestName, responseName = "Notification Ticks", "NotificationTickRequest", "NotificationTickResponse"
		}
		if strings.HasPrefix(path, "/api/v1/decid") || strings.HasPrefix(path, "/api/v1/decisions") {
			group, requestName, responseName = "Decision Ticks", "DecisionTickRequest", "DecisionTickResponse"
		}
		for method, op := range methods {
			t.Run(op.OperationID, func(t *testing.T) {
				if len(op.Tags) != 1 || op.Tags[0] != group {
					t.Errorf("wrong endpoint group: %v", op.Tags)
				}
				if method == "post" || method == "put" {
					m := op.RequestBody.Content["application/json"]
					if m.Schema == nil || m.Schema.Ref != "#/components/schemas/"+requestName || len(m.Examples) == 0 {
						t.Fatalf("missing named request schema/examples: %+v", m)
					}
					for name, example := range m.Examples {
						t.Run(name, func(t *testing.T) { validateDocumentedBody(t, r, m, example.Value, huma.ModeWriteToServer) })
					}
				}
				successes := 0
				failures := 0
				for status, response := range op.Responses {
					if status == "default" {
						t.Error("generic default hides explicit error responses")
						continue
					}
					isSuccess := strings.HasPrefix(status, "2")
					mime, name := "application/problem+json", "ErrorResponse"
					if isSuccess {
						mime, name = "application/json", responseName
						successes++
					} else {
						failures++
					}
					m := response.Content[mime]
					if m.Schema == nil || m.Schema.Ref != "#/components/schemas/"+name || len(m.Examples) == 0 || response.Description == "" {
						t.Errorf("%s: missing named schema, explanation or examples", status)
						continue
					}
					for exampleName, example := range m.Examples {
						t.Run(status+"/"+exampleName, func(t *testing.T) { validateDocumentedBody(t, r, m, example.Value, huma.ModeReadFromServer) })
					}
				}
				if successes == 0 || failures < 3 {
					t.Errorf("success/error coverage: %d/%d", successes, failures)
				}
				if path == "/api/v1/notify" && op.Responses["201"].Description == "" {
					t.Error("missing creation response")
				}
				if op.OperationID == "update-progress" || op.OperationID == "create-decision" {
					for _, status := range []string{"200", "201", "409"} {
						if op.Responses[status].Description == "" {
							t.Errorf("missing %s response", status)
						}
					}
				}
			})
		}
	}
	for _, name := range []string{"NotificationTickRequest", "ProgressTickRequest", "DecisionTickRequest", "ProgressChildRequest", "NotificationTickResponse", "ProgressTickResponse", "DecisionTickResponse", "ProgressTickDetailsResponse", "DecisionTickDetailsResponse", "DecisionOption", "DecisionAuditEventResponse", "ErrorResponse"} {
		schema := doc.Components.Schemas[name]
		if schema == nil || schema.Description == "" {
			t.Errorf("schema %s missing or unexplained", name)
			continue
		}
		for field, property := range schema.Properties {
			if property.Description == "" {
				t.Errorf("%s.%s needs a description", name, field)
			}
		}
	}
	for name, detail := range map[string]string{"NotificationTickResponse": "", "ProgressTickResponse": "progress", "DecisionTickResponse": "decision"} {
		schema := doc.Components.Schemas[name]
		if schema == nil {
			continue
		}
		for _, other := range []string{"progress", "decision"} {
			if other != detail && schema.Properties[other] != nil {
				t.Errorf("%s includes unrelated %s", name, other)
			}
		}
		if detail != "" {
			found := false
			for _, required := range schema.Required {
				found = found || required == detail
			}
			if !found {
				t.Errorf("%s does not require %s", name, detail)
			}
		}
	}
}

func requestExample(t *testing.T, op docsOperation, name string) any {
	t.Helper()
	example := op.RequestBody.Content["application/json"].Examples[name]
	if example == nil {
		t.Fatalf("missing %s example for %s", name, op.OperationID)
	}
	return example.Value
}

func TestPublishedRequestExamplesWorkAgainstServer(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	doc, r := loadPublishedDocs(t, s)
	_, key := contractTicker(t, s, entities.TickerTypes())
	call := func(method, path, route, status string, body any) map[string]any {
		t.Helper()
		w := request(t, s, method, path, body, nil, key)
		code, err := strconv.Atoi(status)
		if err != nil || w.Code != code {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		value := decode[map[string]any](t, w)
		validateDocumentedBody(t, r, doc.Paths[route][strings.ToLower(method)].Responses[status].Content["application/json"], value, huma.ModeReadFromServer)
		return value
	}
	notify := doc.Paths["/api/v1/notify"]["post"]
	call("POST", "/api/v1/notify", "/api/v1/notify", "201", requestExample(t, notify, "notification"))
	progress := doc.Paths["/api/v1/progress/{external_id}"]["put"]
	for _, step := range []struct{ name, id, status string }{
		{"create-percentage", "backup", "201"}, {"update-percentage", "backup", "200"}, {"complete", "backup", "200"},
		{"create-raw", "export", "201"}, {"update-raw", "export", "200"},
		{"create-children", "pipeline", "201"}, {"update-child", "pipeline.upload", "200"},
	} {
		call("PUT", "/api/v1/progress/"+step.id, "/api/v1/progress/{external_id}", step.status, requestExample(t, progress, step.name))
	}
	call("GET", "/api/v1/progress/pipeline", "/api/v1/progress/{external_id}", "200", nil)
	decide := doc.Paths["/api/v1/decide"]["post"]
	body := requestExample(t, decide, "deadline")
	decision := call("POST", "/api/v1/decide", "/api/v1/decide", "201", body)
	call("POST", "/api/v1/decide", "/api/v1/decide", "200", body)
	id := decision["id"].(string)
	call("GET", "/api/v1/decisions/"+id, "/api/v1/decisions/{id}", "200", nil)
	call("DELETE", "/api/v1/decisions/"+id, "/api/v1/decisions/{id}", "200", nil)

	// Execute the documented await body unchanged, then resolve through the dashboard.
	awaitBody := requestExample(t, decide, "await")
	data, err := json.Marshal(awaitBody)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/decide?await=true", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	ctx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { s.Handler().ServeHTTP(w, req); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	var awaitID string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_ = s.store.DB().QueryRow("SELECT tick_id FROM decisions WHERE request_id=?", awaitBody.(map[string]any)["request_id"]).Scan(&awaitID)
		if awaitID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if awaitID == "" {
		t.Fatal("await example was not persisted")
	}
	response := request(t, s, "POST", "/api/v1/decisions/"+awaitID+"/respond", map[string]string{"option_id": "deploy"}, login(t, s), "")
	if response.Code != 200 {
		t.Fatalf("resolve await: %d %s", response.Code, response.Body.String())
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("await example did not resolve")
	}
	if w.Code != 201 {
		t.Fatalf("await: %d %s", w.Code, w.Body.String())
	}
	validateDocumentedBody(t, r, decide.Responses["201"].Content["application/json"], decode[map[string]any](t, w), huma.ModeReadFromServer)
}

func TestPublishedErrorExamplesMatchServer(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	doc, registry := loadPublishedDocs(t, s)
	_, key := contractTicker(t, s, entities.TickerTypes())
	_, restricted := contractTicker(t, s, []string{"progress"})
	progressRoute := "/api/v1/progress/{external_id}"
	decisionRoute := "/api/v1/decisions/{id}"
	contractCall(t, s, "PUT", "/api/v1/progress/backup", map[string]any{"title": "Backup", "sequence": 1, "progress_type": "percentage"}, key, 201)
	decisionBody := requestExample(t, doc.Paths["/api/v1/decide"]["post"], "deadline").(map[string]any)
	decision := contractCall(t, s, "POST", "/api/v1/decide", decisionBody, key, 201)
	id := decision["id"].(string)
	contractCall(t, s, "DELETE", "/api/v1/decisions/"+id, nil, key, 200)
	changed := make(map[string]any)
	for field, value := range decisionBody {
		changed[field] = value
	}
	changed["title"] = "Changed request content"
	invalidDecision := map[string]any{"title": "Deploy?", "request_id": "invalid-priority", "priority": "invalid", "options": []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}}, "deadline_at": "2099-01-01T12:02:00Z"}
	check := func(method, route string, code int, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("%s %s: expected %d, got %d %s", method, route, code, w.Code, w.Body.String())
		}
		media := doc.Paths[route][strings.ToLower(method)].Responses[strconv.Itoa(code)].Content["application/problem+json"]
		actual := decode[map[string]any](t, w)
		validateDocumentedBody(t, registry, media, actual, huma.ModeReadFromServer)
		if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/problem+json") {
			t.Errorf("wrong error content type: %s", w.Header().Get("Content-Type"))
		}
		example := media.Examples["error"]
		if example == nil {
			t.Fatal("missing error example")
		}
		for field, expected := range example.Value.(map[string]any) {
			if !reflect.DeepEqual(actual[field], expected) {
				t.Errorf("%d example %s=%v, server=%v", code, field, expected, actual[field])
			}
		}
	}
	for _, tc := range []struct {
		method, route, path string
		body                any
		token               string
		code                int
	}{
		{"POST", "/api/v1/notify", "/api/v1/notify", map[string]any{"title": "Test"}, "", 401},
		{"POST", "/api/v1/notify", "/api/v1/notify", map[string]any{"title": "Test"}, restricted, 403},
		{"POST", "/api/v1/notify", "/api/v1/notify", map[string]any{"title": "Test", "priority": "invalid"}, key, 400},
		{"PUT", progressRoute, "/api/v1/progress/new", map[string]any{"title": "Test", "sequence": 1, "progress_type": "percentage", "priority": "invalid"}, key, 400},
		{"POST", "/api/v1/decide", "/api/v1/decide", invalidDecision, key, 400},
		{"GET", progressRoute, "/api/v1/progress/missing", nil, key, 404},
		{"GET", decisionRoute, "/api/v1/decisions/missing", nil, key, 404},
		{"DELETE", decisionRoute, "/api/v1/decisions/missing", nil, key, 404},
		{"PUT", progressRoute, "/api/v1/progress/backup", map[string]any{"sequence": 1, "percentage": 99}, key, 409},
		{"POST", "/api/v1/decide", "/api/v1/decide", changed, key, 409},
		{"DELETE", decisionRoute, "/api/v1/decisions/" + id, nil, key, 409},
		{"POST", "/api/v1/notify", "/api/v1/notify", map[string]any{}, key, 422},
		{"PUT", progressRoute, "/api/v1/progress/missing", map[string]any{}, key, 422},
		{"POST", "/api/v1/decide", "/api/v1/decide", map[string]any{"title": "Test", "request_id": "no-options"}, key, 422},
		{"POST", "/api/v1/notify", "/api/v1/notify", map[string]any{"title": "Test", "message": strings.Repeat("x", 1024*1024)}, key, 413},
	} {
		t.Run(tc.method+tc.path+strconv.Itoa(tc.code), func(t *testing.T) {
			check(tc.method, tc.route, tc.code, request(t, s, tc.method, tc.path, tc.body, nil, tc.token))
		})
	}
	req := httptest.NewRequest("POST", "/api/v1/notify", timeoutExampleReader{})
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	check("POST", "/api/v1/notify", 408, w)
	awaitBody := requestExample(t, doc.Paths["/api/v1/decide"]["post"], "await")
	s.BeginShutdown()
	check("POST", "/api/v1/decide", http.StatusServiceUnavailable, request(t, s, "POST", "/api/v1/decide?await=true", awaitBody, nil, key))
	if err := s.store.DB().Close(); err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/v1/notify", 500, request(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Test"}, nil, key))
}

type timeoutExampleReader struct{}

func (timeoutExampleReader) Read([]byte) (int, error) { return 0, context.DeadlineExceeded }

func TestPublishedOriginErrorExamplesMatchServer(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	doc, registry := loadPublishedDocs(t, s)
	for route, methods := range doc.Paths {
		for method, op := range methods {
			if method == "get" {
				continue
			}
			t.Run(op.OperationID, func(t *testing.T) {
				media := op.Responses["403"].Content["text/plain"]
				if media.Schema == nil || media.Examples["origin-not-allowed"] == nil {
					t.Fatal("browser Origin rejection is undocumented")
				}
				path := strings.ReplaceAll(strings.ReplaceAll(route, "{id}", "example"), "{external_id}", "example")
				req := httptest.NewRequest(strings.ToUpper(method), path, nil)
				req.Header.Set("Origin", "https://other.example")
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, req)
				if w.Code != 403 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
					t.Fatalf("Origin rejection: %d %s", w.Code, w.Body.String())
				}
				if w.Body.String() != media.Examples["origin-not-allowed"].Value {
					t.Errorf("Origin rejection differs from example: %q", w.Body.String())
				}
				validateDocumentedBody(t, registry, media, w.Body.String(), huma.ModeReadFromServer)
			})
		}
	}
}
