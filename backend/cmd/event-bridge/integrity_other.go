//go:build !unix

package main

import "os"

const integrityOpenFlags = os.O_RDONLY
