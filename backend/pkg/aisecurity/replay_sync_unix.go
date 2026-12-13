//go:build !windows

package aisecurity

import (
	"os"
	"path/filepath"
)

func publishReplayFile(from, to string, replace bool) error {
	var err error
	if replace {
		err = os.Rename(from, to)
	} else {
		err = os.Link(from, to)
	}
	if err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(to))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
