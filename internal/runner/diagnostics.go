package runner

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"hash"
	"os"
	"os/exec"
)

const stderrLimit = 4096

// Hash only a bounded prefix and keep draining the pipe so a noisy child
// can finish normally. Never retain child text for a diagnostic.
type stderrDigest struct {
	sum       hash.Hash
	used      int
	truncated bool
}

func (d *stderrDigest) Write(p []byte) (int, error) {
	n := min(len(p), stderrLimit-d.used)
	if n > 0 {
		d.sum.Write(p[:n])
		d.used += n
	}
	if n < len(p) {
		d.truncated = true
	}
	return len(p), nil
}

func (d *stderrDigest) String() string {
	if d.used == 0 {
		return "stderr empty"
	}
	detail := fmt.Sprintf("stderr sha256:%x", d.sum.Sum(nil))
	if d.truncated {
		detail += " (truncated)"
	}
	return detail
}

func (d *stderrDigest) report(kind, status string) {
	check := "gate command and its dependencies"
	if kind == "skill" {
		check = "skill backend and its configuration"
	}
	fmt.Fprintf(os.Stderr, "%s %s, %s. Check the %s locally.\n", kind, status, d, check)
}

// Only stdout crosses the executor boundary into verification and audit.
func runWithDiagnostics(cmd *exec.Cmd, kind string) (int, []byte, *stderrDigest) {
	stderr := &stderrDigest{sum: sha256.New()}
	cmd.Stderr = stderr
	out, err := cmd.Output()
	code := exitCodeFromErr(err)
	if err != nil {
		status := fmt.Sprintf("exited %d", code)
		if cmd.ProcessState == nil {
			status = "could not start"
		}
		stderr.report(kind, status)
		// Keep existing failure digests stable. Successful stdout is evidence.
		out = bytes.TrimSpace(out)
	}
	return code, out, stderr
}
