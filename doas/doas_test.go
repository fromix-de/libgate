package doas

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestMain turns the test binary into the called program when it runs with
// the arguments of TestRun.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "-n" {
		os.Exit(program(os.Args[2]))
	}
	os.Exit(m.Run())
}

func program(mode string) int {
	if mode == "fail" {
		os.Stdout.WriteString("output")
		os.Stderr.WriteString("reason ")
		return 1
	}
	input := make([]byte, 16)
	n, _ := os.Stdin.Read(input)
	os.Stdout.WriteString("read " + string(input[:n]))
	return 0
}

func TestRun(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(mode string) (string, error) {
		output, err := Run(context.Background(), Command{Doas: self, Args: []string{"-n", mode}, Stdin: []byte("key"), Timeout: 10 * time.Second, Label: "check"})
		return string(output), err
	}
	if output, err := run("ok"); err != nil || output != "read key" {
		t.Errorf("ok = %q, %v", output, err)
	}
	if _, err := run("fail"); err == nil || !strings.HasPrefix(err.Error(), "check: ") || !strings.HasSuffix(err.Error(), ": reason output") {
		t.Errorf("fail = %v", err)
	}
}
