//go:build !windows

package classificationml

import (
	"os"
	"path/filepath"
)

func publishPointer(from, dir, name string) error {
	to := filepath.Join(dir, name)

	if err := os.Rename(from, to); err != nil {
		return err
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
