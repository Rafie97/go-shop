// Package testhttp holds helpers for tests that call HTTP handlers directly.
package testhttp

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// Strict wraps a handler so a test fails when a header is set after the
// response has started. A browser never receives such a header, but
// httptest.ResponseRecorder.Header still shows it, which hides the bug.
func Strict(t testing.TB, next http.Handler) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		rec, ok := w.(*httptest.ResponseRecorder)
		if !ok {
			return
		}
		sent := rec.Result().Header
		for name, values := range rec.Header() {
			if !reflect.DeepEqual(values, sent[name]) {
				t.Errorf("%s %s: header %s = %q was set after the response started; the browser got %q",
					r.Method, r.URL.Path, name, values, sent[name])
			}
		}
	})
}
