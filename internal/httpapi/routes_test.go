package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// The server has a route for everything openapi.yaml promises, so the two can't
// drift apart without a test saying so.
func TestEveryOperationHasARoute(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	c, err := loadContract()
	if err != nil {
		t.Fatal(err)
	}

	// The catch-all is the only one that answers 404 with "not_found". The handler
	// is called directly, so that redirects are not followed.
	unrouted := func(method, path string) bool {
		req := httptest.NewRequest(method, path, strings.NewReader(""))
		answer := httptest.NewRecorder()
		a.handler.ServeHTTP(answer, req)
		return answer.Code == http.StatusNotFound && strings.Contains(answer.Body.String(), `"code":"not_found"`)
	}
	if !unrouted("GET", "/api/v1/no-such-thing") || !unrouted("PUT", "/api/v1/clubs") {
		t.Fatal("the test can't tell a missing route")
	}

	parameter := regexp.MustCompile(`\{[^}]+\}`)
	operations := 0
	for path, item := range c.doc.Paths.Map() {
		for method, op := range item.Operations() {
			operations++
			url := "/api/v1" + parameter.ReplaceAllStringFunc(path, func(string) string { return uuid.NewString() })
			if unrouted(method, url) {
				t.Errorf("%s: no route for %s %s", op.OperationID, method, path)
			}
		}
	}
	if operations < 23 {
		t.Errorf("only %d operations found in openapi.yaml", operations)
	}
}
