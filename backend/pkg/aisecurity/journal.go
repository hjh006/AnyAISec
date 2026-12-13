package aisecurity

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"syscall"
)

var errPrivateAuditFile = errors.New("private audit file unavailable")

func privateAuditFile(info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 && info.Mode().Perm()&0200 != 0
}

// AppendAudit records the projected result durably at the configured private
// file. A process must reopen the audit after its target is rotated.
func AppendAudit(path string) (func(AuditRecord) error, func() error, error) {
	// O_EXCL prevents a missing-file decision from following a symbolic link
	// or silently creating its destination. Existing targets must be regular.
	flags := os.O_APPEND | os.O_WRONLY | syscall.O_NONBLOCK
	f, err := os.OpenFile(path, flags|os.O_CREATE|os.O_EXCL, 0600)
	var expected os.FileInfo
	if errors.Is(err, os.ErrExist) {
		expected, err = os.Lstat(path)
		if err != nil || !privateAuditFile(expected) {
			return nil, nil, errPrivateAuditFile
		}
		f, err = os.OpenFile(path, flags, 0)
	}
	if err != nil {
		return nil, nil, errPrivateAuditFile
	}
	current := func() bool {
		opened, e := f.Stat()
		if e != nil || !privateAuditFile(opened) || expected != nil && !os.SameFile(expected, opened) {
			return false
		}
		named, e := os.Lstat(path)
		return e == nil && privateAuditFile(named) && os.SameFile(opened, named)
	}
	if !current() {
		f.Close()
		return nil, nil, errPrivateAuditFile
	}

	var mu sync.Mutex
	return func(a AuditRecord) error {
			result, err := ProjectResult(a)
			if err != nil {
				return err
			}
			raw, err := json.Marshal(ResultEnvelope{Version: 1, Result: result})
			if err != nil {
				return err
			}
			raw = append(raw, '\n')
			mu.Lock()
			defer mu.Unlock()
			if !current() {
				return errPrivateAuditFile
			}
			n, err := f.Write(raw)
			if err != nil || n != len(raw) || f.Sync() != nil {
				return errPrivateAuditFile
			}
			return nil
		}, func() error {
			mu.Lock()
			defer mu.Unlock()
			if f.Close() != nil {
				return errPrivateAuditFile
			}
			return nil
		}, nil
}
