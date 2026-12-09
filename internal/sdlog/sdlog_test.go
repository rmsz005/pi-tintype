package sdlog

import (
	"bytes"
	"log"
	"os"
	"testing"
)

func TestFormatPrefixPerLevel(t *testing.T) {
	for _, c := range []struct {
		l    Level
		want string
	}{{Error, "<3>boom"}, {Warning, "<4>boom"}, {Info, "<6>boom"}} {
		if got := Format(c.l, "boom", true); got != c.want {
			t.Errorf("level %d: %q, want %q", c.l, got, c.want)
		}
	}
}

func TestFormatMultiLinePrefixesEveryLine(t *testing.T) {
	got := Format(Error, "a\nb\nc\n", true)
	if want := "<3>a\n<3>b\n<3>c"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestFormatNoPrefixesOnTerminal(t *testing.T) {
	if got := Format(Error, "a\nb", false); got != "a\nb" {
		t.Errorf("%q: text must be unchanged", got)
	}
}

func TestIsTerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Error("a regular file is not a terminal")
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if isTerminal(null) {
		t.Error("/dev/null is a character device but not a terminal")
	}
	r, w, _ := os.Pipe()
	defer r.Close()
	defer w.Close()
	if isTerminal(w) {
		t.Error("a pipe is not a terminal")
	}
}

func TestWriteGoesThroughLogWithPrefix(t *testing.T) {
	var buf bytes.Buffer
	oldW, oldF, oldP := log.Writer(), log.Flags(), prefixes
	defer func() { log.SetOutput(oldW); log.SetFlags(oldF); prefixes = oldP }()
	log.SetOutput(&buf)
	log.SetFlags(0)
	prefixes = true
	Warnf("camera: %s (retrying)", "x\ny")
	Infof("hello")
	if want := "<4>camera: x\n<4>y (retrying)\n<6>hello\n"; buf.String() != want {
		t.Errorf("%q, want %q", buf.String(), want)
	}
	buf.Reset()
	prefixes = false
	Errorf("plain %d", 1)
	if buf.String() != "plain 1\n" {
		t.Errorf("%q", buf.String())
	}
}
