//go:build darwin && !ios

package aiendpointdiscovery

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWorkBuddyRunningBundleResponse(t *testing.T) {
	const field = `"CFBundleIdentifier"="com.tencent.workbuddy.mac"`
	for _, tt := range []struct {
		data    string
		pid     int32
		invalid bool
	}{
		{"", 0, false}, {"\n", 0, false},
		{`"pid"=123` + "\n" + field + "\n", 123, false},
		{field + "\n" + `"pid"=987`, 987, false},
		{`"pid"=123`, 0, true}, {field, 0, true},
		{`"pid"=123` + "\n" + `"CFBundleIdentifier"="com.tencent.workbuddy.mac.helper"`, 0, true},
		{`"pid"=123` + "\n" + `"CFBundleIdentifier"="other"`, 0, true},
		{`"pid"=12x` + "\n" + field, 0, true},
		{`"pid"=0` + "\n" + field, 0, true},
		{`"pid"=2147483648` + "\n" + field, 0, true},
		{`"pid"=123` + "\n" + field + "\n" + `"pid"=124`, 0, true},
	} {
		pid, err := parseWorkBuddyPID(tt.data)
		if pid != tt.pid || (err != nil) != tt.invalid {
			t.Errorf("bad Launch Services result for %q: pid=%d error=%v", tt.data, pid, err)
		}
	}
}

func TestDarwinWorkBuddyProcessEvidence(t *testing.T) {
	proc := func(name string, pid int32, uid uint32) unix.KinfoProc {
		var p unix.KinfoProc
		copy(p.Proc.P_comm[:16], name)
		p.Proc.P_pid = pid
		p.Eproc.Ucred.Uid = uid
		return p
	}
	host, other := proc("Electron", 12, 501), proc("Electron", 14, 501)
	helper := proc("WorkBuddy Helper (Renderer)", 13, 501)
	legacy := proc("WorkBuddy", 21, 501)
	for _, tt := range []struct {
		name             string
		processes        []unix.KinfoProc
		pid              int32
		lookupErr        error
		lookups, matched int
		status           string
	}{
		{"verified host", []unix.KinfoProc{other, host, helper}, 12, nil, 1, 1, Complete},
		{"legacy app", []unix.KinfoProc{legacy, host}, 12, nil, 0, 1, Complete},
		{"different Electron app", []unix.KinfoProc{other}, 0, nil, 1, 0, Complete},
		{"stale or different pid", []unix.KinfoProc{other, helper}, 12, nil, 1, 0, Complete},
		{"helper only", []unix.KinfoProc{helper}, 13, nil, 0, 0, Complete},
		{"helper pid", []unix.KinfoProc{host, helper}, 13, nil, 1, 0, Complete},
		{"another login", []unix.KinfoProc{proc("Electron", 12, 502)}, 12, nil, 0, 0, Complete},
		{"lookup unavailable", []unix.KinfoProc{host}, 0, errors.New("unavailable"), 1, 0, Partial},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls, hits := 0, 0
			status := darwinProcessNames(tt.processes, 501, func() (int32, error) { calls++; return tt.pid, tt.lookupErr }, func(name string) {
				if id := toolForExecutable("darwin", name); id == "workbuddy" {
					hits++
				}
			})
			if status != tt.status || hits != tt.matched || calls != tt.lookups {
				t.Fatalf("status=%s hits=%d lookups=%d", status, hits, calls)
			}
		})
	}
}
