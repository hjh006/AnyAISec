//go:build windows

package main

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func endpointBuildVersion() string {
	v := windows.RtlGetVersion()
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}
