package core

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"clash-halo/mihomo"
)

// Command sends compiled configuration over stdin. Each process has a private
// working directory for its cache and never reads a user-supplied YAML file.
func Command(ctx context.Context, exe, home string, raw []byte, validate bool) (*exec.Cmd, error) {
	config, err := mihomo.Compile(raw, 0)
	if err != nil {
		return nil, err
	}
	args := []string{"-d", home, "-f", "-"}
	if validate {
		args = append([]string{"-t"}, args...)
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = home
	cmd.Env = []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "CLASH_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Stdin = bytes.NewReader(config)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd, nil
}

func RunFile(exe, home, path string) (*exec.Cmd, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Command(context.Background(), exe, home, raw, false)
}
