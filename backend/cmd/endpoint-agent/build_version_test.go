//go:build windows || darwin || linux

package main

import (
	jsonv2 "encoding/json/v2"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"os"
	"regexp"
	"runtime"
	"testing"
)

func TestEndpointBuildAndBrowser(t *testing.T) {
	version := endpointBuildVersion()
	if !regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,7}$`).MatchString(version) {
		t.Fatalf("unsupported endpoint build format (%s)", runtime.GOOS)
	}
	path := os.Getenv("SCARLET_DLP_TEST_REPORT")
	if path == "" {
		return
	}
	data, e := os.ReadFile(path)
	var trial store.BrowserTrial
	if e != nil || len(data) > 3072 || jsonv2.Unmarshal(data, &trial, jsonv2.RejectUnknownMembers(true)) != nil ||
		!trial.MatchesRelease() || trial.DeviceRef != os.Getenv("SCARLET_DLP_TEST_DEVICE_REF") ||
		trial.OS != runtime.GOOS || trial.OSVersion != version {
		t.Fatal("managed-form runner, registration and native endpoint build must agree")
	}
}
