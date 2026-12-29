// Only compiled in the contract coverage overlay. Never collect URLs, headers, or bodies.
package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

type measuredRoute struct {
	File   string
	Line   int
	Ingest bool
	Hits   int
	Status map[string]int
}

var routeLock sync.Mutex
var observedRoutes = map[string]*measuredRoute{}

// Classify the actual service router without authenticating a node or
// invoking any registered handler. Some task renewals have workspace paths.
func usesIngest(pattern string) bool {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		return false
	}
	req := httptest.NewRequest(method, strings.NewReplacer("{slug}", "pilot", "{task}", strings.Repeat("a", 32)).Replace(path), nil)
	req.Header.Set("Authorization", "Bearer sgw_"+strings.Repeat("a", 43))
	allowed := false
	IngestOnly(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { allowed = true })).ServeHTTP(httptest.NewRecorder(), req)
	return allowed
}

// Keep actual loopback HTTP clients in the same accounting as recorder
// fixtures. Only the first final response is authoritative. Interim headers
// must not replace it, and a body with no explicit status implies 200.
type contractResponse struct {
	http.ResponseWriter
	code int
}

func (w *contractResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *contractResponse) WriteHeader(code int) {
	w.ResponseWriter.WriteHeader(code)
	if w.code == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.code = code
	}
}

func (w *contractResponse) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if w.code == 0 && err == nil {
		w.code = http.StatusOK
	}
	return n, err
}

//go:noinline
func measuredHandle(mux *http.ServeMux, pattern string, handler http.HandlerFunc) {
	_, file, line, _ := runtime.Caller(1)
	routeLock.Lock()
	if _, ok := observedRoutes[pattern]; !ok {
		observedRoutes[pattern] = &measuredRoute{File: filepath.Base(file), Line: line, Ingest: usesIngest(pattern), Status: map[string]int{}}
	}
	routeLock.Unlock()
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		var code int
		if v, ok := w.(*httptest.ResponseRecorder); ok {
			handler(v, r)
			code = v.Code
		} else {
			capture := &contractResponse{ResponseWriter: w}
			handler(capture, r)
			code = capture.code
		}
		status := strconv.Itoa(code)
		routeLock.Lock()
		defer routeLock.Unlock()
		obs := observedRoutes[pattern]
		obs.Hits++
		obs.Status[status]++
	})
}
