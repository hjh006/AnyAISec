package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	traffic, _ := NewTraffic(nil, "", strings.Repeat("c", 40))
	_ = NewWithTraffic(nil, "http://127.0.0.1", false, nil, nil, traffic)
	save := func(name string) {
		routeLock.Lock()
		defer routeLock.Unlock()
		raw, e := json.MarshalIndent(observedRoutes, "", "  ")
		if e != nil {
			panic(e)
		}
		if e = os.WriteFile(os.Getenv("PLUME_CONTRACT_DIR")+"/"+name+".json", raw, 0600); e != nil {
			panic(e)
		}
	}

	closeProfiles := openProfiles()
	code := m.Run()
	closeProfiles()
	save("tested")
	os.Exit(code)
}

// Use the actual net/http server implementation for informational responses.
func TestContractResponseCodes(t *testing.T) {
	for _, code := range []int{http.StatusCreated, http.StatusNoContent, http.StatusForbidden, http.StatusConflict, http.StatusServiceUnavailable} {
		recorded := make(chan int, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c := &contractResponse{ResponseWriter: w}
			c.WriteHeader(http.StatusEarlyHints)
			c.WriteHeader(code)
			recorded <- c.code
		}))
		response, err := server.Client().Get(server.URL)
		server.Close()
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		got := <-recorded
		if got != code || response.StatusCode != code {
			t.Fatal("mismatched final status", code, got, response.StatusCode)
		}
	}
	recorder := httptest.NewRecorder()
	c := &contractResponse{ResponseWriter: recorder}
	if _, e := c.Write([]byte("ok")); e != nil {
		t.Fatal(e)
	}
	c.WriteHeader(http.StatusBadRequest)
	if c.code != http.StatusOK || c.code != recorder.Code || c.Unwrap() != recorder {
		t.Fatal("later header replaced implicit status")
	}
}
