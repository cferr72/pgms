package dump

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestMain doubles as the process TestSweepRunFiles waits on.
func TestMain(m *testing.M) {
	if os.Getenv("PGMS_TEST_WAIT") != "" {
		_, _ = os.Stdin.Read(make([]byte, 1))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// A run's files are removed by a later pgMS once pgMS and the tool have both
// ended, and never before: a tool outlives a killed pgMS, and reads its
// password file again for each connection.
func TestSweepRunFiles(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, dir)
	}
	t.Setenv("PGMS_TEST_WAIT", "1")
	tool := func() (*exec.Cmd, func()) {
		cmd := exec.Command(os.Args[0])
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		return cmd, func() { stdin.Close(); _ = cmd.Wait() }
	}
	// A process that has ended, standing for the killed pgMS.
	dead, end := tool()
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	end()

	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	gone := ownerLine(dead.Process.Pid)
	pass, service := write("pgms-1.pgpass", "*:*:*:*:pw\n"+gone), write("pgms-1.pg_service.conf", "[s]\n"+gone)
	unnamed, others := write("pgms-2.pgpass", "*:*:*:*:pw\n"), write("my.pgpass", gone)
	mine, err := writePassFile("pw")
	if err != nil {
		t.Fatal(err)
	}

	cmd, end := tool()
	if err := (runFiles{pass, service}).start(cmd); err != nil {
		t.Fatal(err)
	}
	SweepRunFiles()
	if !exists(pass) || !exists(service) {
		t.Error("a running tool's files were removed")
	}
	end()
	SweepRunFiles()
	if exists(pass) || exists(service) {
		t.Error("an ended run's files were left")
	}
	if !exists(unnamed) || !exists(others) || !exists(mine) {
		t.Errorf("removed a file not abandoned: naming no process %v, not a run's %v, this pgMS's %v",
			!exists(unnamed), !exists(others), !exists(mine))
	}
}
