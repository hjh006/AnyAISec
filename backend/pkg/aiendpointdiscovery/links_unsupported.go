//go:build !unix && !windows

package aiendpointdiscovery

import "os"

func singleLink(_ *os.File) bool { return false }
