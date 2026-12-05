package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func makeChecksumsContent(version string, digestPrefix string) string {
	targets := []struct {
		suffix string
		fill   byte
	}{
		{"darwin-amd64", 'a'},
		{"darwin-arm64", 'b'},
		{"linux-amd64", 'c'},
		{"linux-arm64", 'd'},
	}
	var b strings.Builder
	for _, tgt := range targets {
		digest := padHex(digestPrefix, tgt.fill)
		fmt.Fprintf(&b, "%s  software-factory-v%s-%s.tar.gz\n", digest, version, tgt.suffix)
	}
	return b.String()
}

func padHex(prefix string, fill byte) string {
	if len(prefix) >= 64 {
		return prefix[:64]
	}
	return prefix + strings.Repeat(string(fill), 64-len(prefix))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func TestFreshManifestGeneration(t *testing.T) {
	dir := t.TempDir()
	sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
	writeFile(t, sumsPath, makeChecksumsContent("0.1.1", "011"))

	outWithV := filepath.Join(dir, "with-v.hcl")
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--version", "v0.1.1",
		"--checksums", sumsPath,
		"--out", outWithV,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d; stderr=%s", code, stderr.String())
	}

	got := readFile(t, outWithV)
	want := fmt.Sprintf(`description = "Deterministic verification gates, repo gardening, and HITL recipe CLIs for software-factory."
homepage    = "https://github.com/BrianJOC/software-factory"
binaries = [
  "bin/validate-factory",
  "bin/verify-gate",
  "bin/garden-init",
  "bin/trellis-run",
  "bin/trellis-retro",
]
strip = 1

source = "https://github.com/BrianJOC/software-factory/releases/download/v${version}/software-factory-v${version}-${os}-${arch}.tar.gz"

env = {
  "SOFTWARE_FACTORY_ROOT": "${root}",
}

version "0.1.1" {
  auto-version {
    github-release = "BrianJOC/software-factory"
  }
}

sha256sums = {
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-amd64.tar.gz": "%s",
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-arm64.tar.gz": "%s",
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-linux-amd64.tar.gz": "%s",
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-linux-arm64.tar.gz": "%s",
}

test = "validate-factory --bundle --strict --check-recipes --root ${root}"
`, padHex("011", 'a'), padHex("011", 'b'), padHex("011", 'c'), padHex("011", 'd'))

	if got != want {
		t.Fatalf("rendered manifest mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}

	// Without leading "v" and with nonexistent --manifest should produce byte-for-byte identical output.
	outWithoutV := filepath.Join(dir, "without-v.hcl")
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"--version", "0.1.1",
		"--checksums", sumsPath,
		"--manifest", filepath.Join(dir, "does-not-exist.hcl"),
		"--out", outWithoutV,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0 without leading v, got %d; stderr=%s", code, stderr.String())
	}
	if got2 := readFile(t, outWithoutV); got2 != got {
		t.Fatalf("expected byte-for-byte identical output with and without leading v")
	}
}

func TestCustomRepoAndChecksumNormalization(t *testing.T) {
	dir := t.TempDir()
	sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
	// Test uppercase hex, GNU binary '*' prefix, and './' path prefix.
	content := strings.Join([]string{
		strings.ToUpper(padHex("100", 'a')) + " *software-factory-v1.0.0-darwin-amd64.tar.gz",
		padHex("100", 'b') + "  ./software-factory-v1.0.0-darwin-arm64.tar.gz",
		padHex("100", 'c') + "  dist/release/software-factory-v1.0.0-linux-amd64.tar.gz",
		strings.ToUpper(padHex("100", 'd')) + "  software-factory-v1.0.0-linux-arm64.tar.gz",
		"",
	}, "\n")
	writeFile(t, sumsPath, content)

	outPath := filepath.Join(dir, "software-factory.hcl")
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--version", "v1.0.0",
		"--checksums", sumsPath,
		"--out", outPath,
		"--repo", "acme-org/custom-factory",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d; stderr=%s", code, stderr.String())
	}

	got := readFile(t, outPath)
	for _, needle := range []string{
		`homepage    = "https://github.com/acme-org/custom-factory"`,
		`source = "https://github.com/acme-org/custom-factory/releases/download/v${version}/software-factory-v${version}-${os}-${arch}.tar.gz"`,
		`github-release = "acme-org/custom-factory"`,
		`"https://github.com/acme-org/custom-factory/releases/download/v1.0.0/software-factory-v1.0.0-darwin-amd64.tar.gz": "` + padHex("100", 'a') + `"`,
		`"https://github.com/acme-org/custom-factory/releases/download/v1.0.0/software-factory-v1.0.0-linux-arm64.tar.gz": "` + padHex("100", 'd') + `"`,
	} {
		if !strings.Contains(got, needle) {
			t.Errorf("expected output to contain %q\nfull output:\n%s", needle, got)
		}
	}
}

func TestMultiVersionMergeAndSemverSorting(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "software-factory.hcl")

	steps := []struct {
		version string
		prefix  string
	}{
		{"v0.1.1", "011"},
		{"v0.10.0", "0a0"},
		{"v0.2.0", "020"},
	}

	for _, step := range steps {
		sumsPath := filepath.Join(dir, "SHA256SUMS-"+step.version+".txt")
		writeFile(t, sumsPath, makeChecksumsContent(strings.TrimPrefix(step.version, "v"), step.prefix))

		var stdout, stderr bytes.Buffer
		code := run([]string{
			"--version", step.version,
			"--checksums", sumsPath,
			"--manifest", manifestPath,
			"--out", manifestPath,
		}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("merge %s failed with exit %d; stderr=%s", step.version, code, stderr.String())
		}
	}

	got := readFile(t, manifestPath)

	// Semver numerical ascending order: 0.1.1 < 0.2.0 < 0.10.0 (not lexicographical 0.1.1 < 0.10.0 < 0.2.0).
	if !strings.Contains(got, `version "0.1.1" "0.2.0" "0.10.0" {`) {
		t.Fatalf("expected ascending semver version header, got:\n%s", got)
	}

	// Verify all 12 URLs exist and appear in strict lexicographical order.
	wantURLs := []string{
		"https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-amd64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-arm64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-linux-amd64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-linux-arm64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.10.0/software-factory-v0.10.0-darwin-amd64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.10.0/software-factory-v0.10.0-darwin-arm64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.10.0/software-factory-v0.10.0-linux-amd64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.10.0/software-factory-v0.10.0-linux-arm64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.2.0/software-factory-v0.2.0-darwin-amd64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.2.0/software-factory-v0.2.0-darwin-arm64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.2.0/software-factory-v0.2.0-linux-amd64.tar.gz",
		"https://github.com/BrianJOC/software-factory/releases/download/v0.2.0/software-factory-v0.2.0-linux-arm64.tar.gz",
	}

	prevIdx := -1
	for _, u := range wantURLs {
		idx := strings.Index(got, `"`+u+`"`)
		if idx < 0 {
			t.Fatalf("missing expected sha256sums URL %q", u)
		}
		if idx <= prevIdx {
			t.Fatalf("sha256sums URL %q out of lexicographical order", u)
		}
		prevIdx = idx
	}
}

func TestIdempotentRerun(t *testing.T) {
	dir := t.TempDir()
	sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
	writeFile(t, sumsPath, makeChecksumsContent("0.1.1", "011"))
	manifestPath := filepath.Join(dir, "software-factory.hcl")

	var stdout, stderr bytes.Buffer
	if code := run([]string{
		"--version", "v0.1.1",
		"--checksums", sumsPath,
		"--out", manifestPath,
	}, &stdout, &stderr); code != 0 {
		t.Fatalf("first run failed with exit %d; stderr=%s", code, stderr.String())
	}
	first := readFile(t, manifestPath)

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{
		"--version", "0.1.1",
		"--checksums", sumsPath,
		"--manifest", manifestPath,
		"--out", manifestPath,
	}, &stdout, &stderr); code != 0 {
		t.Fatalf("second run failed with exit %d; stderr=%s", code, stderr.String())
	}
	second := readFile(t, manifestPath)

	if first != second {
		t.Fatalf("idempotent re-run changed output:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

func TestPrereleaseAndInvalidSemverFailClosed(t *testing.T) {
	dir := t.TempDir()
	sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
	writeFile(t, sumsPath, makeChecksumsContent("0.2.0", "020"))

	cases := []struct {
		name    string
		version string
	}{
		{"prerelease with v", "v0.2.0-rc.1"},
		{"prerelease without v", "0.2.0-alpha.1"},
		{"build metadata", "v0.2.0+build.1"},
		{"empty version", ""},
		{"two segments", "v0.2"},
		{"four segments", "v0.2.0.1"},
		{"double v prefix", "vv0.2.0"},
		{"non-numeric", "v0.two.0"},
		{"whitespace", " v0.2.0 "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outPath := filepath.Join(dir, "out-"+strings.ReplaceAll(tc.name, " ", "_")+".hcl")
			var stdout, stderr bytes.Buffer
			code := run([]string{
				"--version", tc.version,
				"--checksums", sumsPath,
				"--out", outPath,
			}, &stdout, &stderr)
			if code != 1 {
				t.Fatalf("version %q: expected exit 1, got %d", tc.version, code)
			}
			if strings.TrimSpace(stderr.String()) == "" {
				t.Fatalf("version %q: expected stderr diagnostic", tc.version)
			}
			if _, err := os.Stat(outPath); !os.IsNotExist(err) {
				t.Fatalf("version %q: expected --out not to be written on failure", tc.version)
			}
		})
	}
}

func TestChecksumsValidationFailClosed(t *testing.T) {
	dir := t.TempDir()
	full := strings.Split(strings.TrimSpace(makeChecksumsContent("0.1.1", "011")), "\n")

	cases := []struct {
		name    string
		content string
	}{
		{"missing darwin-amd64", strings.Join(full[1:], "\n") + "\n"},
		{"missing darwin-arm64", strings.Join([]string{full[0], full[2], full[3]}, "\n") + "\n"},
		{"missing linux-amd64", strings.Join([]string{full[0], full[1], full[3]}, "\n") + "\n"},
		{"missing linux-arm64", strings.Join(full[:3], "\n") + "\n"},
		{"short hex digest", strings.Replace(strings.Join(full, "\n"), padHex("011", 'a'), "deadbeef", 1)},
		{"non-hex digest", strings.Replace(strings.Join(full, "\n"), padHex("011", 'b'), strings.Repeat("g", 64), 1)},
		{"malformed single column", "not-a-valid-line\n" + strings.Join(full, "\n")},
		{"conflicting duplicate entry", strings.Join(full, "\n") + "\n" + padHex("fff", 'f') + "  software-factory-v0.1.1-darwin-amd64.tar.gz\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sumsPath := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".txt")
			writeFile(t, sumsPath, tc.content)
			outPath := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".hcl")

			var stdout, stderr bytes.Buffer
			code := run([]string{
				"--version", "v0.1.1",
				"--checksums", sumsPath,
				"--out", outPath,
			}, &stdout, &stderr)
			if code != 1 {
				t.Fatalf("%s: expected exit 1, got %d; stderr=%s", tc.name, code, stderr.String())
			}
			if strings.TrimSpace(stderr.String()) == "" {
				t.Fatalf("%s: expected stderr diagnostic", tc.name)
			}
			if _, err := os.Stat(outPath); !os.IsNotExist(err) {
				t.Fatalf("%s: expected --out not to be written", tc.name)
			}
		})
	}
}

func TestCorruptedExistingManifestFailClosed(t *testing.T) {
	dir := t.TempDir()
	sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
	writeFile(t, sumsPath, makeChecksumsContent("0.2.0", "020"))

	cases := []struct {
		name    string
		content string
	}{
		{
			name:    "random garbage",
			content: "this is not valid hcl at all\n",
		},
		{
			name: "missing sha256sums block",
			content: `version "0.1.1" {
  auto-version {
    github-release = "BrianJOC/software-factory"
  }
}
`,
		},
		{
			name: "missing version block",
			content: fmt.Sprintf(`sha256sums = {
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-amd64.tar.gz": "%s",
}
`, padHex("011", 'a')),
		},
		{
			name: "invalid semver in version block",
			content: fmt.Sprintf(`version "0.1.1-rc.1" {
  auto-version {
    github-release = "BrianJOC/software-factory"
  }
}

sha256sums = {
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-amd64.tar.gz": "%s",
}
`, padHex("011", 'a')),
		},
		{
			name: "corrupted version header token",
			content: fmt.Sprintf(`version "0.1.1" stray_token {
  auto-version {
    github-release = "BrianJOC/software-factory"
  }
}

sha256sums = {
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-amd64.tar.gz": "%s",
}
`, padHex("011", 'a')),
		},
		{
			name: "invalid digest inside sha256sums",
			content: `version "0.1.1" {
  auto-version {
    github-release = "BrianJOC/software-factory"
  }
}

sha256sums = {
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-amd64.tar.gz": "not-a-valid-sha256",
}
`,
		},
		{
			name: "unclosed brace in sha256sums",
			content: fmt.Sprintf(`version "0.1.1" {
  auto-version {
    github-release = "BrianJOC/software-factory"
  }
}

sha256sums = {
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-amd64.tar.gz": "%s",
`, padHex("011", 'a')),
		},
		{
			name: "stray token inside sha256sums",
			content: fmt.Sprintf(`version "0.1.1" {
  auto-version {
    github-release = "BrianJOC/software-factory"
  }
}

sha256sums = {
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-amd64.tar.gz": "%s",
  corrupted_entry
}
`, padHex("011", 'a')),
		},
		{
			name:    "empty 0-byte existing manifest",
			content: "",
		},
		{
			name:    "whitespace-only existing manifest",
			content: "   \n\t\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifestPath := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".hcl")
			writeFile(t, manifestPath, tc.content)

			var stdout, stderr bytes.Buffer
			code := run([]string{
				"--version", "v0.2.0",
				"--checksums", sumsPath,
				"--manifest", manifestPath,
				"--out", manifestPath,
			}, &stdout, &stderr)
			if code != 1 {
				t.Fatalf("%s: expected exit 1, got %d; stderr=%s", tc.name, code, stderr.String())
			}
			if strings.TrimSpace(stderr.String()) == "" {
				t.Fatalf("%s: expected stderr diagnostic", tc.name)
			}
			if got := readFile(t, manifestPath); got != tc.content {
				t.Fatalf("%s: existing manifest must not be modified on fail-closed error", tc.name)
			}
		})
	}
}

func TestParseExistingManifestWithInlineCommentsNoComma(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "software-factory.hcl")
	writeFile(t, manifestPath, fmt.Sprintf(`version "0.1.1" {
  auto-version {
    github-release = "BrianJOC/software-factory"
  }
}

sha256sums = {
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-amd64.tar.gz": "%s" # hash comment
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-darwin-arm64.tar.gz": "%s" // slash comment
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-linux-amd64.tar.gz": "%s"
  "https://github.com/BrianJOC/software-factory/releases/download/v0.1.1/software-factory-v0.1.1-linux-arm64.tar.gz": "%s"
}
`, padHex("011", 'a'), padHex("011", 'b'), padHex("011", 'c'), padHex("011", 'd')))

	sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
	writeFile(t, sumsPath, makeChecksumsContent("0.1.2", "012"))

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--version", "v0.1.2",
		"--checksums", sumsPath,
		"--manifest", manifestPath,
		"--out", manifestPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0 merging manifest with inline comments and no commas, got %d; stderr=%s", code, stderr.String())
	}
	got := readFile(t, manifestPath)
	if !strings.Contains(got, `version "0.1.1" "0.1.2"`) {
		t.Fatalf("expected merged versions 0.1.1 and 0.1.2, got:\n%s", got)
	}
}

func TestCLIFlagErrors(t *testing.T) {
	dir := t.TempDir()
	sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
	writeFile(t, sumsPath, makeChecksumsContent("0.1.1", "011"))
	outPath := filepath.Join(dir, "out.hcl")

	t.Run("unknown flag exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--unknown-flag"}, &stdout, &stderr)
		if code != 2 {
			t.Fatalf("expected exit 2, got %d", code)
		}
	})

	t.Run("unexpected positional arg exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--version", "v0.1.1", "--checksums", sumsPath, "--out", outPath, "extra"}, &stdout, &stderr)
		if code != 2 {
			t.Fatalf("expected exit 2, got %d", code)
		}
	})

	t.Run("missing checksums exits 1", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--version", "v0.1.1", "--out", outPath}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("expected exit 1, got %d", code)
		}
		if strings.TrimSpace(stderr.String()) == "" {
			t.Fatalf("expected stderr diagnostic")
		}
	})

	t.Run("missing out exits 1", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--version", "v0.1.1", "--checksums", sumsPath}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("expected exit 1, got %d", code)
		}
		if strings.TrimSpace(stderr.String()) == "" {
			t.Fatalf("expected stderr diagnostic")
		}
	})

	t.Run("invalid repo slug exits 1", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--version", "v0.1.1", "--checksums", sumsPath, "--out", outPath, "--repo", "not-a-repo"}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("expected exit 1, got %d", code)
		}
		if strings.TrimSpace(stderr.String()) == "" {
			t.Fatalf("expected stderr diagnostic")
		}
	})
}

func TestHermitManifestValidateIntegration(t *testing.T) {
	hermitBin := filepath.Join("..", "..", "bin", "hermit")
	if _, err := os.Stat(hermitBin); err != nil {
		t.Fatalf("expected hermit binary at %s: %v", hermitBin, err)
	}

	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "software-factory.hcl")

	for _, step := range []struct {
		version string
		prefix  string
	}{
		{"v0.1.1", "011"},
		{"v0.2.0", "020"},
	} {
		sumsPath := filepath.Join(t.TempDir(), "SHA256SUMS.txt")
		writeFile(t, sumsPath, makeChecksumsContent(strings.TrimPrefix(step.version, "v"), step.prefix))

		var stdout, stderr bytes.Buffer
		code := run([]string{
			"--version", step.version,
			"--checksums", sumsPath,
			"--manifest", manifestPath,
			"--out", manifestPath,
		}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("generate %s failed with exit %d; stderr=%s", step.version, code, stderr.String())
		}

		sourceURI := "file://" + dir
		cmd := exec.Command(hermitBin, "--no-self-update", "manifest", "validate", sourceURI)
		cmd.Env = envWithoutHermitEnv("")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("hermit manifest validate failed after %s: %v\noutput:\n%s\nmanifest:\n%s",
				step.version, err, string(out), readFile(t, manifestPath))
		}
	}

	// Verify Hermit actually loads and resolves the multi-version manifest via a local file:// env,
	// even if the caller's shell has an unrelated HERMIT_ENV activated.
	envDir := t.TempDir()
	absHermit, err := filepath.Abs(hermitBin)
	if err != nil {
		t.Fatalf("resolve hermit path: %v", err)
	}
	initCmd := exec.Command(absHermit, "--no-self-update", "init", "--sources", "file://"+dir, envDir)
	initCmd.Env = envWithoutHermitEnv("")
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("hermit init failed: %v\noutput:\n%s", err, string(out))
	}
	infoCmd := exec.Command(filepath.Join(envDir, "bin", "hermit"), "--no-self-update", "info", "software-factory")
	infoCmd.Dir = envDir
	infoCmd.Env = envWithoutHermitEnv(envDir)
	infoOut, err := infoCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("hermit info software-factory failed: %v\noutput:\n%s\nmanifest:\n%s",
			err, string(infoOut), readFile(t, manifestPath))
	}
	for _, want := range []string{
		"Name: software-factory",
		"Version: 0.2.0",
		"Homepage: https://github.com/BrianJOC/software-factory",
		"SOFTWARE_FACTORY_ROOT=",
	} {
		if !strings.Contains(string(infoOut), want) {
			t.Errorf("expected hermit info output to contain %q, got:\n%s", want, string(infoOut))
		}
	}
}

func envWithoutHermitEnv(hermitEnv string) []string {
	var out []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "HERMIT_ENV=") || strings.HasPrefix(kv, "HERMIT_BIN=") {
			continue
		}
		out = append(out, kv)
	}
	if hermitEnv != "" {
		out = append(out, "HERMIT_ENV="+hermitEnv)
	}
	return out
}
