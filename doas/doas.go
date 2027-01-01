// Package doas runs single commands with other privileges through doas(1).
// Commands are executed directly with an explicit argument list, never
// through a shell.
package doas

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// maxOutput limits the output quoted in an error.
const maxOutput = 4096

// Command is one invocation of doas.
type Command struct {
	Doas string // path of doas
	// Args are the arguments of doas: "-n", the program and its arguments.
	Args    []string
	Stdin   []byte
	Timeout time.Duration
	Label   string // names the command in errors
}

// Run executes command with an empty environment and returns its standard
// output. An error contains what the command printed, errors first.
func Run(ctx context.Context, command Command) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, command.Timeout)
	defer cancel()
	process := exec.CommandContext(ctx, command.Doas, command.Args...)
	process.Env = []string{}
	process.Stdin = bytes.NewReader(command.Stdin)
	var stdout, stderr bytes.Buffer
	process.Stdout, process.Stderr = &stdout, &stderr
	if err := process.Run(); err != nil {
		return nil, fmt.Errorf("%s: %w: %s", command.Label, err, Excerpt(stderr.String()+stdout.String()))
	}
	return stdout.Bytes(), nil
}

// Excerpt returns the start of an output, to be quoted in an error.
func Excerpt(output string) string {
	output = strings.TrimSpace(output)
	if len(output) > maxOutput {
		return output[:maxOutput] + " ..."
	}
	return output
}
