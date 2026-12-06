package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
)

type ctxKey struct{}

// Middleware is just a function from Handler to Handler.
func logging(mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		_, route := mux.Handler(r) // ask the router; r.Pattern may be empty here
		fmt.Printf("  log: r.Pattern=%q mux.Handler=%q\n", r.Pattern, route)
	})
}

// withRequestID passes a copy of the request down, like most middleware.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, "req_1")))
	})
}

func main() {
	mux := http.NewServeMux()
	// Go 1.22 patterns: method and {wildcards} in the route itself.
	mux.HandleFunc("GET /payments/{id}", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "payment %s\n", r.PathValue("id"))
	})
	mux.HandleFunc("POST /payments", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, "created from %s\n", body)
	})

	// Try it: change this to logging(mux, mux) and r.Pattern fills in.
	h := logging(mux, withRequestID(mux))

	for _, req := range []struct{ method, path, body string }{
		{"GET", "/payments/pay_42", ""},
		{"POST", "/payments", `{"amount":"USD 10.50"}`},
		{"DELETE", "/payments/pay_42", ""}, // 405, with an Allow header
		{"GET", "/nope", ""},
	} {
		// httptest.NewRecorder calls the handler directly: no sockets, the
		// same code path a unit test uses.
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(req.method, req.path, strings.NewReader(req.body)))
		fmt.Printf("%s %s -> %d Allow=%q %s", req.method, req.path, rec.Code, rec.Header().Get("Allow"), rec.Body)
	}
}
