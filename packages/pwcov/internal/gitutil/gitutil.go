// Package gitutil reads commit information from a Git working tree through the `git` command.
package gitutil

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const commandTimeout = 10 * time.Second

func run(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Head returns the commit hash checked out in dir, or "" when dir is not inside a Git working tree
// or `git` is not installed.
func Head(dir string) string {
	if dir == "" {
		return ""
	}
	out, err := run(dir, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

// CommitsBehind returns how many commits HEAD of the repository at dir is ahead of baseCommit,
// i.e. how many commits the snapshot measured at baseCommit is behind.
func CommitsBehind(dir, baseCommit string) (int, error) {
	if baseCommit == "" {
		return 0, fmt.Errorf("the snapshot has no application commit recorded")
	}
	out, err := run(dir, "rev-list", "--count", baseCommit+"..HEAD")
	if err != nil {
		return 0, fmt.Errorf("commit %s was not found in %s", baseCommit, dir)
	}
	n, err := strconv.Atoi(out)
	if err != nil {
		return 0, err
	}
	return n, nil
}
