package dump

import (
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPosixQuote(t *testing.T) {
	for in, want := range map[string]string{
		"--file=a.dump": "--file=a.dump", "": "''", "a b": "'a b'", "it's": `'it'\''s'`, `C:\x`: `'C:\x'`,
	} {
		if got := posixQuote(in); got != want {
			t.Errorf("posixQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestCmdQuote(t *testing.T) {
	for in, want := range map[string]string{
		"--verbose":           "--verbose",
		`C:\dumps\app.dump`:   `C:\dumps\app.dump`,
		"":                    `""`,
		`C:\Program Files\x`:  `"C:\Program Files\x"`,
		`C:\my dir\`:          `"C:\my dir\\"`,
		"--dbname=h='a b'":    `"--dbname=h='a b'"`,
		"a&b":                 `"a&b"`,
		`--table="My T"`:      `^"--table=\^"My T\^"^"`,
		`a\"b`:                `^"a\\\^"b^"`,
		"100%PATH%":           `^"100^%PATH^%^"`,
		`--table="a&b|c>d^e"`: `^"--table=\^"a^&b^|c^>d^^e\^"^"`,
	} {
		if got := cmdQuote(in); got != want {
			t.Errorf("cmdQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

// quotedArgs are arguments the quoting must carry whole.
var quotedArgs = []string{"plain", "", "a b", "it's", `C:\my dir\`, `C:\x\app.dump`, `--table="My T"`, `a\"b`, `\\srv\share\`,
	"%PATH%", "100%", `"%PATH%"`, "a&b|c<d>e", `"a&b|c<d>e"`, "x^y", `"x^y"`, "(a)", "!x!", "a,b;c=d", "$HOME `id`", "*",
	`--dbname=host=h user='a\\b \'c' application_name='pgMS - pg_dump'`}

// TestShellLineRoundTrip has this platform's shell run this test binary with
// the line shellLine writes, and reads back the arguments it was given. cmd
// reads the line from its input, as typed at a prompt: a batch file's and
// /c's rules for % differ. All ASCII: cmd does not read UTF-8 from a pipe.
func TestShellLineRoundTrip(t *testing.T) {
	const mark = "ARGS:"
	if os.Getenv("PGMS_ECHO_ARGS") != "" {
		b, _ := json.Marshal(os.Args[slices.Index(os.Args, "--")+1:])
		os.Stdout.WriteString("\n" + mark + string(b) + "\n")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	line := shellLine(append([]string{exe, "-test.run=^TestShellLineRoundTrip$", "--"}, quotedArgs...))
	cmd := exec.Command("sh")
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/q", "/d")
		line += "\r\nexit"
	}
	cmd.Env = append(os.Environ(), "PGMS_ECHO_ARGS=1")
	cmd.Stdin = strings.NewReader(line + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	_, rest, ok := strings.Cut(string(out), "\n"+mark)
	rest, _, _ = strings.Cut(rest, "\n")
	var got []string
	if err := json.Unmarshal([]byte(rest), &got); !ok || err != nil {
		t.Fatalf("no arguments read back (%v):\n%s\n%s", err, line, out)
	}
	if !slices.Equal(got, quotedArgs) {
		t.Errorf("the shell passed\n%q, want\n%q\nfor %s", got, quotedArgs, line)
	}
}
