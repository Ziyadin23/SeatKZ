package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	legacyrouter "github.com/getkin/kin-openapi/routers/legacy"
)

type contract struct {
	doc    *openapi3.T
	router routers.Router
}

var loadContract = sync.OnceValues(func() (contract, error) {
	openapi3.DefineStringFormatValidator("uuid",
		openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForUUIDOfRFC9562))
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		return contract{}, err
	}
	forbidUnlistedFields(doc)
	router, err := legacyrouter.NewRouter(doc)
	return contract{doc, router}, err
})

// forbidUnlistedFields makes a response with a field that the document doesn't
// name fail. OpenAPI allows extra fields by default, which would let a misspelled
// or leaked field pass.
func forbidUnlistedFields(doc *openapi3.T) {
	seen := map[*openapi3.Schema]bool{}
	var visit func(*openapi3.SchemaRef)
	visit = func(ref *openapi3.SchemaRef) {
		if ref == nil || ref.Value == nil || seen[ref.Value] {
			return
		}
		s := ref.Value
		seen[s] = true
		if len(s.Properties) > 0 && s.AdditionalProperties.Has == nil && s.AdditionalProperties.Schema == nil {
			s.AdditionalProperties.Has = new(false)
		}
		for _, p := range s.Properties {
			visit(p)
		}
		for _, part := range s.AllOf {
			visit(part)
		}
		visit(s.Items)
	}
	for _, s := range doc.Components.Schemas {
		visit(s)
	}
	for _, path := range doc.Paths.Map() {
		for _, op := range path.Operations() {
			for _, response := range op.Responses.Map() {
				for _, media := range response.Value.Content {
					visit(media.Schema)
				}
			}
		}
	}
}

// Some refusals can answer any request, so the document doesn't list them under
// each operation: a request from another website, an address where there is
// nothing, and a database that took too long.
var anywhere = map[int]string{
	http.StatusForbidden:          "forbidden",
	http.StatusNotFound:           "not_found",
	http.StatusServiceUnavailable: "busy",
}

// conforms reports how a response breaks the document, or nil if it doesn't.
func conforms(method, path string, status int, header http.Header, body []byte) error {
	c, err := loadContract()
	if err != nil {
		return fmt.Errorf("load openapi.yaml: %w", err)
	}
	request := &http.Request{Method: method, URL: &url.URL{Path: path}, Header: http.Header{}}
	route, params, findErr := c.router.FindRoute(request)

	if findErr != nil || route.Operation.Responses.Status(status) == nil {
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		var value any
		if json.Unmarshal(body, &e) != nil || json.Unmarshal(body, &value) != nil ||
			anywhere[status] == "" || e.Error.Code != anywhere[status] {
			return fmt.Errorf("status %d is not in the document (route: %v)", status, findErr)
		}
		return c.doc.Components.Schemas["Error"].Value.VisitJSON(value)
	}

	if declared := route.Operation.Responses.Status(status).Value; len(declared.Content) == 0 && len(body) > 0 {
		return fmt.Errorf("status %d should have no body, got %s", status, body)
	}
	return openapi3filter.ValidateResponse(context.Background(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request: request, PathParams: params, Route: route,
		},
		Status:  status,
		Header:  header,
		Body:    io.NopCloser(bytes.NewReader(body)),
		Options: &openapi3filter.Options{IncludeResponseStatus: true},
	})
}

// A check that can't fail proves nothing.
func TestTheContractCheckCatchesMistakes(t *testing.T) {
	t.Parallel()
	const event = "/api/v1/events/9f1c1c1e-5b1a-4a8e-9a2d-000000000001"
	json := http.Header{"Content-Type": {"application/json"}}
	good := `{"id":"9f1c1c1e-5b1a-4a8e-9a2d-000000000002","eventId":"9f1c1c1e-5b1a-4a8e-9a2d-000000000001",
		"status":"confirmed","waitlistPosition":null,"ticketCode":null,
		"registeredAt":"2026-12-23T10:00:00Z","checkedInAt":null}`
	if err := conforms("POST", event+"/registration", 201, json, []byte(good)); err != nil {
		t.Fatalf("a correct answer was refused: %v", err)
	}
	replace := func(old, new string) []byte { return bytes.Replace([]byte(good), []byte(old), []byte(new), 1) }
	for name, test := range map[string]struct {
		method, path string
		status       int
		body         []byte
	}{
		"a missing field":          {"POST", event + "/registration", 201, replace(`"ticketCode":null,`, ``)},
		"an extra field":           {"POST", event + "/registration", 201, replace(`{`, `{"ticket_code":null,`)},
		"a wrong value":            {"POST", event + "/registration", 201, replace(`confirmed`, `seated`)},
		"an id that is no UUID":    {"POST", event + "/registration", 201, replace(`-000000000002`, ``)},
		"a time that is no time":   {"POST", event + "/registration", 201, replace(`T10:00:00Z`, ``)},
		"a status not in the list": {"POST", event + "/registration", 202, []byte(good)},
		"a body on 204":            {"DELETE", event + "/registration", 204, []byte(good)},
		"403 with another code":    {"POST", event + "/registration", 403, []byte(`{"error":{"code":"nope","message":"x"}}`)},
	} {
		if err := conforms(test.method, test.path, test.status, json, test.body); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
