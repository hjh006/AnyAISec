//go:build !windows && !darwin && !linux

package main

// Do not infer an OS release from the Go runtime or agent version.
func endpointBuildVersion() string { return "" }
