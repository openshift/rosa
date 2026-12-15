// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

// Package hack_test exercises the shell helpers in hack/ that have behavior
// worth guarding. govulncheck-wrapper.sh decides which findings an ignore
// entry suppresses, so a regression there can silently hide a reachable
// vulnerability.
package hack_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const wrapperScript = "govulncheck-wrapper.sh"

// mockFinding renders one govulncheck JSON "finding" record. Source mode keeps
// only findings whose trace has more than one element, so a trace with a single
// package-level frame is reported by the binary scan but filtered out of the
// source scan.
func mockFinding(osv string, reachable bool) string {
	trace := `{"module":"stdlib","package":"mime/multipart"}`
	if reachable {
		trace = `{"module":"stdlib","package":"mime/multipart","function":"ReadForm"},` +
			`{"module":"github.com/openshift/rosa","package":"pkg/example","function":"Handle"}`
	}

	return fmt.Sprintf(`{"finding":{"osv":%q,"fixed_version":"v1.27.5","trace":[%s]}}`, osv, trace)
}

// writeMockGovulncheck creates an executable that prints canned govulncheck
// JSON, so the wrapper can be driven without a network call or a real scan.
func writeMockGovulncheck(t *testing.T, dir, output string) string {
	t.Helper()

	path := filepath.Join(dir, "mock-govulncheck")
	script := "#!/usr/bin/env bash\ncat <<'MOCKEOF'\n" + output + "\nMOCKEOF\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("writing mock govulncheck: %v", err)
	}

	return path
}

func writeConfig(t *testing.T, dir, contents string) string {
	t.Helper()

	path := filepath.Join(dir, "ignore.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("writing ignore config: %v", err)
	}

	return path
}

// noYqPath builds a PATH containing only the commands the wrapper needs,
// deliberately excluding yq so that `command -v yq` fails and the awk fallback
// parser runs instead.
func noYqPath(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	for _, name := range []string{"bash", "env", "sh", "jq", "awk", "mktemp", "cat", "grep", "sed", "rm"} {
		resolved, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("awk fallback path needs %q on PATH: %v", name, err)
		}
		if err := os.Symlink(resolved, filepath.Join(dir, name)); err != nil {
			t.Fatalf("linking %q: %v", name, err)
		}
	}

	return dir
}

// runWrapper invokes the real wrapper script and reports its exit code plus
// combined output. pathOverride, when non-empty, replaces PATH entirely.
func runWrapper(t *testing.T, mode, configPath, mockBin, pathOverride string, extraArgs ...string) (int, string) {
	t.Helper()

	args := []string{wrapperScript, "--mode", mode, "--config", configPath}
	args = append(args, extraArgs...)
	if mode == "binary" {
		args = append(args, filepath.Join(t.TempDir(), "fake-binary"))
		if err := os.WriteFile(args[len(args)-1], []byte("binary"), 0o755); err != nil {
			t.Fatalf("writing fake binary: %v", err)
		}
	}

	cmd := exec.Command("bash", args...)
	cmd.Dir = "."
	cmd.Env = append(os.Environ(), "GOVULNCHECK_BIN="+mockBin)
	if pathOverride != "" {
		cmd.Env = append(cmd.Env, "PATH="+pathOverride)
	}

	out, err := cmd.CombinedOutput()
	exitCode := 0
	var exitErr *exec.ExitError
	if err != nil {
		if !asExitError(err, &exitErr) {
			t.Fatalf("running wrapper: %v\n%s", err, out)
		}
		exitCode = exitErr.ExitCode()
	}

	return exitCode, string(out)
}

func asExitError(err error, target **exec.ExitError) bool {
	exitErr, ok := err.(*exec.ExitError)
	if ok {
		*target = exitErr
	}

	return ok
}

// TestWrapperModeScopedIgnores is the regression guard for an ignore entry that
// is meant to apply to one scan only. Before the `mode` field existed, entries
// matched on id+module alone, so a binary-only exception also suppressed a
// reachable source-mode finding for the same ID.
func TestWrapperModeScopedIgnores(t *testing.T) {
	const binaryOnlyID = "GO-2026-7037"

	binaryOnlyConfig := `ignored_vulnerabilities:
  - id: ` + binaryOnlyID + `
    module: stdlib
    mode: binary
    reason: "binary-scan-only exception"
`

	// No mode key: must keep applying to both scans.
	unscopedConfig := `ignored_vulnerabilities:
  - id: ` + binaryOnlyID + `
    module: stdlib
    reason: "applies to both scans"
`

	testCases := []struct {
		name         string
		config       string
		mode         string
		reachable    bool
		wantExitCode int
		wantContains string
	}{
		{
			name:         "binary-only entry does not suppress a reachable source finding",
			config:       binaryOnlyConfig,
			mode:         "source",
			reachable:    true,
			wantExitCode: 1,
			wantContains: "1 unignored, 0 ignored",
		},
		{
			name:         "binary-only entry suppresses the binary finding",
			config:       binaryOnlyConfig,
			mode:         "binary",
			reachable:    false,
			wantExitCode: 0,
			wantContains: "0 unignored, 1 ignored",
		},
		{
			name:         "entry without mode still applies in source mode",
			config:       unscopedConfig,
			mode:         "source",
			reachable:    true,
			wantExitCode: 0,
			wantContains: "0 unignored, 1 ignored",
		},
		{
			name:         "entry without mode still applies in binary mode",
			config:       unscopedConfig,
			mode:         "binary",
			reachable:    false,
			wantExitCode: 0,
			wantContains: "0 unignored, 1 ignored",
		},
	}

	parsers := []struct {
		name string
		path func(t *testing.T) string
	}{
		{
			name: "yq",
			path: func(t *testing.T) string {
				t.Helper()
				if _, err := exec.LookPath("yq"); err != nil {
					t.Skip("yq not installed; the awk fallback variant still covers this matrix")
				}

				return ""
			},
		},
		{
			name: "awk-fallback",
			path: noYqPath,
		},
	}

	for _, parser := range parsers {
		t.Run(parser.name, func(t *testing.T) {
			for _, testCase := range testCases {
				t.Run(testCase.name, func(t *testing.T) {
					pathOverride := parser.path(t)

					dir := t.TempDir()
					mockBin := writeMockGovulncheck(t, dir, mockFinding(binaryOnlyID, testCase.reachable))
					configPath := writeConfig(t, dir, testCase.config)

					exitCode, output := runWrapper(t, testCase.mode, configPath, mockBin, pathOverride)

					if exitCode != testCase.wantExitCode {
						t.Errorf("exit code = %d, want %d\noutput:\n%s", exitCode, testCase.wantExitCode, output)
					}
					if !strings.Contains(output, testCase.wantContains) {
						t.Errorf("output does not contain %q\noutput:\n%s", testCase.wantContains, output)
					}
					if parser.name == "awk-fallback" && !strings.Contains(output, "awk fallback") {
						t.Errorf("expected the awk fallback parser to run\noutput:\n%s", output)
					}
				})
			}
		})
	}
}

// TestWrapperStaleReportingRespectsMode checks that an entry scoped to the
// other scan is not announced as stale. A binary-only entry legitimately
// matches nothing during a source scan, so reporting it as stale would invite
// someone to delete an exception the binary scan still needs.
func TestWrapperStaleReportingRespectsMode(t *testing.T) {
	dir := t.TempDir()
	// The scan reports an unrelated ID, so no ignore entry matches.
	mockBin := writeMockGovulncheck(t, dir, mockFinding("GO-2026-9999", true))
	configPath := writeConfig(t, dir, `ignored_vulnerabilities:
  - id: GO-2026-7037
    module: stdlib
    mode: binary
    reason: "binary-scan-only exception"
  - id: GO-2026-7038
    module: stdlib
    reason: "applies to both scans"
`)

	_, output := runWrapper(t, "source", configPath, mockBin, "", "--verbose")

	if strings.Contains(output, "stale ignore entry GO-2026-7037") {
		t.Errorf("binary-only entry must not be reported stale during a source scan\noutput:\n%s", output)
	}
	// The unscoped entry applies to this scan and matched nothing, so it is
	// genuinely stale here; this keeps the test honest about the mechanism.
	if !strings.Contains(output, "stale ignore entry GO-2026-7038") {
		t.Errorf("expected the both-scans entry to be reported stale\noutput:\n%s", output)
	}
}

// TestAwkFallbackRefusesToGuess covers the parser CI actually uses: the
// presubmit image installs jq but not yq. An unseen `mode` key defaults to the
// widest value, so any YAML the awk fallback cannot model must fail loudly
// rather than silently re-widening a scan-scoped exception.
func TestAwkFallbackRefusesToGuess(t *testing.T) {
	t.Run("spaced colon is still parsed as a mode key", func(t *testing.T) {
		dir := t.TempDir()
		mockBin := writeMockGovulncheck(t, dir, mockFinding("GO-2026-7037", true))
		// "mode : binary" is valid YAML. Missing it would default the
		// entry to both scans and suppress this reachable source finding.
		configPath := writeConfig(t, dir, `ignored_vulnerabilities:
  - id: GO-2026-7037
    module: stdlib
    mode : binary
    reason: "spaced colon"
`)

		exitCode, output := runWrapper(t, "source", configPath, mockBin, noYqPath(t))

		if exitCode != 1 {
			t.Errorf("exit code = %d, want 1 (the finding must stay unignored)\noutput:\n%s", exitCode, output)
		}
		if !strings.Contains(output, "1 unignored, 0 ignored") {
			t.Errorf("binary-only entry must not suppress a source finding\noutput:\n%s", output)
		}
	})

	rejected := []struct {
		name    string
		config  string
		wantMsg string
	}{
		{
			name: "unsupported key",
			config: `ignored_vulnerabilities:
  - id: GO-2026-7037
    module: stdlib
    modee: binary
    reason: "typo'd key could drop the real mode"
`,
			wantMsg: "unsupported line for the awk fallback",
		},
		{
			name: "block scalar",
			config: `ignored_vulnerabilities:
  - id: GO-2026-7037
    module: stdlib
    reason: >
      a folded scalar continues over lines
      this parser cannot attribute to a key
`,
			wantMsg: "block scalars are not supported",
		},
	}

	for _, testCase := range rejected {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			mockBin := writeMockGovulncheck(t, dir, mockFinding("GO-2026-7037", true))
			configPath := writeConfig(t, dir, testCase.config)

			exitCode, output := runWrapper(t, "source", configPath, mockBin, noYqPath(t))

			if exitCode == 0 {
				t.Errorf("expected a non-zero exit\noutput:\n%s", output)
			}
			if !strings.Contains(output, testCase.wantMsg) {
				t.Errorf("expected %q\noutput:\n%s", testCase.wantMsg, output)
			}
		})
	}
}

// TestWrapperValidatesConfigWithoutFindings pins validation to startup. When it
// ran lazily from the findings loop, a malformed ignore file passed unnoticed
// on any scan that reported nothing.
func TestWrapperValidatesConfigWithoutFindings(t *testing.T) {
	dir := t.TempDir()
	mockBin := writeMockGovulncheck(t, dir, "")
	configPath := writeConfig(t, dir, `ignored_vulnerabilities:
  - id: GO-2026-7037
    module: stdlib
    mode: Binary
    reason: "wrong case is not a valid mode"
`)

	exitCode, output := runWrapper(t, "source", configPath, mockBin, "")

	if exitCode == 0 {
		t.Errorf("expected a non-zero exit for an invalid mode even with no findings\noutput:\n%s", output)
	}
	if !strings.Contains(output, "invalid mode") {
		t.Errorf("expected an invalid mode error\noutput:\n%s", output)
	}
}

// TestWrapperRejectsUnknownMode ensures a typo in the mode field fails loudly
// rather than silently widening or disabling an exception.
func TestWrapperRejectsUnknownMode(t *testing.T) {
	dir := t.TempDir()
	mockBin := writeMockGovulncheck(t, dir, mockFinding("GO-2026-7037", true))
	configPath := writeConfig(t, dir, `ignored_vulnerabilities:
  - id: GO-2026-7037
    module: stdlib
    mode: bianry
    reason: "typo in mode"
`)

	exitCode, output := runWrapper(t, "source", configPath, mockBin, "")

	if exitCode == 0 {
		t.Errorf("expected a non-zero exit for an invalid mode\noutput:\n%s", output)
	}
	if !strings.Contains(output, "invalid mode") {
		t.Errorf("expected an invalid mode error\noutput:\n%s", output)
	}
}
