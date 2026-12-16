package version

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectChannel(t *testing.T) {
	list := filepath.Join(t.TempDir(), "pgms.list")
	if err := os.WriteFile(list, []byte("/.\n/usr\n/usr/bin\n/usr/bin/pgms\n/usr/share/doc/pgms\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "absent.list")
	cases := []struct {
		name  string
		goos  string
		paths []string
		list  string
		want  Channel
	}{
		{"macOS Homebrew via its bin symlink", "darwin",
			[]string{"/opt/homebrew/bin/pgms", "/opt/homebrew/Cellar/pgms/0.1.0/bin/pgms"}, missing, ChannelHomebrew},
		{"Intel macOS Homebrew", "darwin", []string{"/usr/local/Cellar/pgms/0.1.0/bin/pgms"}, missing, ChannelHomebrew},
		{"Linuxbrew", "linux",
			[]string{"/home/linuxbrew/.linuxbrew/Cellar/pgms/0.1.0/bin/pgms"}, list, ChannelHomebrew},
		{"another formula's keg", "darwin", []string{"/opt/homebrew/Cellar/other/1.0/bin/pgms"}, missing, ChannelRelease},
		{"APT package", "linux", []string{"/usr/bin/pgms"}, list, ChannelAPT},
		{"archive on a system with the package", "linux", []string{"/home/u/pgms_0.1.0/pgms"}, list, ChannelRelease},
		{"/usr/bin without the package", "linux", []string{"/usr/bin/pgms"}, missing, ChannelRelease},
		{"dpkg list ignored off Linux", "darwin", []string{"/usr/bin/pgms"}, list, ChannelRelease},
		{"release archive", "linux", []string{"/home/u/bin/pgms"}, missing, ChannelRelease},
		{"windows", "windows", []string{`C:\Users\u\Cellar\pgms\pgms.exe`}, list, ChannelRelease},
	}
	for _, c := range cases {
		if got := detectChannel(c.goos, c.paths, c.list); got != c.want {
			t.Errorf("%s: detectChannel = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestChannelUpgradeCommand(t *testing.T) {
	cases := map[Channel]string{
		ChannelRelease:  "",
		ChannelStore:    "",
		ChannelHomebrew: "brew upgrade pgms",
		ChannelAPT:      "sudo apt update && sudo apt install --only-upgrade pgms",
	}
	for c, want := range cases {
		if got := c.UpgradeCommand(); got != want {
			t.Errorf("channel %d: UpgradeCommand = %q, want %q", c, got, want)
		}
		if (c.Manager() == "") != (want == "") {
			t.Errorf("channel %d: Manager = %q, inconsistent with UpgradeCommand %q", c, c.Manager(), want)
		}
	}
}

// TestInstallChannelOfTestBinary: the test binary runs from the build cache,
// installed by nothing.
func TestInstallChannelOfTestBinary(t *testing.T) {
	if got := InstallChannel(); got != ChannelRelease {
		t.Errorf("InstallChannel() = %d, want ChannelRelease", got)
	}
}
