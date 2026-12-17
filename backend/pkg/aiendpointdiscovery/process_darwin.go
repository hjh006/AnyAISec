//go:build darwin && !ios

package aiendpointdiscovery

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const workBuddyBundleID = "com.tencent.workbuddy.mac"

func nativeProcessNames(add func(string)) string {
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return Unavailable
	}
	return darwinProcessNames(processes, uint32(os.Geteuid()), workBuddyPID, add)
}

func darwinProcessNames(processes []unix.KinfoProc, uid uint32, lookup func() (int32, error), add func(string)) string {
	status := Complete
	if len(processes) > maxProcesses {
		processes = processes[:maxProcesses]
		status = Partial
	}
	// A generic Electron host or the truncated 16-byte "WorkBuddy Helper"
	// alone cannot identify the application. Match the current user's
	// main process against the exact running bundle in the current session.
	var electron []int32
	hasWorkBuddy := false
	for i := range processes {
		p := &processes[i]
		name := unix.ByteSliceToString(p.Proc.P_comm[:])
		add(name)
		if name == "WorkBuddy" {
			hasWorkBuddy = true
		}
		if name == "Electron" && p.Eproc.Ucred.Uid == uid && p.Proc.P_pid > 0 {
			electron = append(electron, p.Proc.P_pid)
		}
	}
	if !hasWorkBuddy && len(electron) > 0 {
		pid, err := lookup()
		if err != nil {
			return Partial
		}
		if slices.Contains(electron, pid) {
			add("WorkBuddy")
		}
	}
	return status
}

func workBuddyPID() (int32, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// Only query these two fields for a fixed bundle. Do not pass enrollment
	// variables to the helper or inspect executable paths or arguments.
	cmd := exec.CommandContext(ctx, "/usr/bin/lsappinfo", "-currentSession", "-nonames",
		"info", "-only", "pid", "-only", "bundleid", workBuddyBundleID)
	cmd.Env = []string{"LC_ALL=C"}
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	return parseWorkBuddyPID(string(out))
}

var errBundleLookup = errors.New("invalid running application identity")

func parseWorkBuddyPID(output string) (int32, error) {
	// A successful lookup with no output means the app is not running.
	if strings.TrimSpace(output) == "" {
		return 0, nil
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 2 {
		return 0, errBundleLookup
	}
	if strings.HasPrefix(lines[0], `"CFBundleIdentifier"=`) {
		lines[0], lines[1] = lines[1], lines[0]
	}
	raw, ok := strings.CutPrefix(lines[0], `"pid"=`)
	if !ok || lines[1] != `"CFBundleIdentifier"="`+workBuddyBundleID+`"` {
		return 0, errBundleLookup
	}
	pid, err := strconv.ParseUint(raw, 10, 31)
	if err != nil || pid == 0 {
		return 0, errBundleLookup
	}
	return int32(pid), nil
}
