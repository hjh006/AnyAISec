package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestProxyShutdownDrainsObservationsFromFinishingHandlers(t *testing.T) {
	var accepted atomic.Int64
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var events []observationEvent
		if err := json.NewDecoder(r.Body).Decode(&events); err != nil {
			t.Error(err)
		}
		accepted.Add(int64(len(events)))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"accepted":%d}`, len(events))
	}))
	defer platform.Close()
	observer := newObserver(platform.URL, "fixture-token", []byte("32-byte-synthetic-privacy-key-for-test"))
	defer observer.client.CloseIdleConnections()
	started := make(chan struct{})
	release, finish := context.WithCancel(t.Context())
	defer finish()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release.Done()
		for range maxBatchSize + 1 {
			observer.enqueue(observationEvent{Method: "GET", Route: "/fixture", Status: 204, ObservedAt: time.Now().UTC()})
		}
		w.WriteHeader(204)
	})}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	closed := make(chan struct{})
	go func() {
		done <- serveWithObserver(ctx, server, func() error {
			defer close(closed)
			return server.Serve(listener)
		}, observer, 3*time.Second)
	}()
	clientDone := make(chan int, 1)
	go func() {
		client := http.Client{Timeout: 5 * time.Second}
		r, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			clientDone <- 0
			return
		}
		r.Body.Close()
		clientDone <- r.StatusCode
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request never started")
	}
	stop()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("listener did not close")
	}
	finish()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if status := <-clientDone; status != 204 || accepted.Load() != maxBatchSize+1 {
		t.Fatalf("response=%d acknowledged=%d", status, accepted.Load())
	}
}
