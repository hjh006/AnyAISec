//go:build darwin || linux

package main

import (
	"regexp"

	"golang.org/x/sys/unix"
)

var releaseBuild = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,7}`)

func endpointBuildVersion() string {
	var info unix.Utsname
	if unix.Uname(&info) != nil {
		return ""
	}
	return releaseBuild.FindString(unix.ByteSliceToString(info.Release[:]))
}
