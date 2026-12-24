package dump

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// runfiles.go is the files a tool's run reads its credentials from (command)
// and their end: removed once the tool has exited, or, when pgMS was killed
// before it could, by the next pgMS (SweepRunFiles). Each file names, in
// comment lines libpq skips, the processes that need it: pgMS's own, then
// the tool's, which outlives a killed pgMS and may read its password file at
// any time (pg_dump -j, pg_dumpall).

// The patterns of the files' names in the user's temporary directory
// (os.CreateTemp, filepath.Glob).
const (
	passFilePattern    = "pgms-*.pgpass"
	serviceFilePattern = "pgms-*.pg_service.conf"
)

// ownerPrefix opens the comment line naming a process that needs the file.
const ownerPrefix = "# pgms process "

func ownerLine(pid int) string { return fmt.Sprintf("%s%d\n", ownerPrefix, pid) }

// runFiles are the paths of one run's files.
type runFiles []string

// remove removes the files; the tool must have exited.
func (r runFiles) remove() {
	for _, path := range r {
		os.Remove(path)
	}
}

// start starts cmd and names its process in the files. One that cannot be
// written only leaves SweepRunFiles with pgMS's process to go by.
func (r runFiles) start(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	for _, path := range r {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0); err == nil {
			_, _ = f.WriteString(ownerLine(cmd.Process.Pid))
			f.Close()
		}
	}
	return nil
}

// SweepRunFiles removes the files left in the temporary directory by a pgMS
// that was killed during a run: those whose every process has ended. One
// that names none, or cannot be read, is left.
func SweepRunFiles() {
	for _, pattern := range []string{passFilePattern, serviceFilePattern} {
		paths, _ := filepath.Glob(filepath.Join(os.TempDir(), pattern))
		for _, path := range paths {
			if abandoned(path) {
				os.Remove(path)
			}
		}
	}
}

// abandoned reports whether path names processes and none is running.
func abandoned(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	named := false
	for line := range strings.Lines(string(b)) {
		s, ok := strings.CutPrefix(line, ownerPrefix)
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || pid <= 0 || processRunning(pid) {
			return false
		}
		named = true
	}
	return named
}

// processRunning reports whether process pid exists; in doubt it does.
func processRunning(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		// Windows opens a handle: ERROR_INVALID_PARAMETER is no such process,
		// access denied another user's.
		return !errors.Is(err, syscall.Errno(87))
	}
	if runtime.GOOS == "windows" {
		// An ended process still opens while anything holds a handle to it (a
		// virus scanner does, for a while), but waiting for it returns at once.
		// For one still running the goroutine stays until it ends.
		ended := make(chan struct{})
		go func() {
			_, _ = p.Wait()
			close(ended)
		}()
		select {
		case <-ended:
			return false
		case <-time.After(200 * time.Millisecond):
			return true
		}
	}
	defer p.Release()
	err = p.Signal(syscall.Signal(0))
	return !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH)
}
