package s3mount

import (
	"os/exec"
	"strings"
)

// runCmd executes a command and returns stdout/stderr strings.
func runCmd(bin string, args ...string) (string, string, error) {
	cmd := exec.Command(bin, args...)
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return out.String(), errBuf.String(), err
}
