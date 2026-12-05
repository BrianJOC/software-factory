package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const defaultRepo = "BrianJOC/software-factory"

var (
	semverRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	repoRe   = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	sha256Re = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

	requiredTargets = []string{
		"darwin-amd64",
		"darwin-arm64",
		"linux-amd64",
		"linux-arm64",
	}
)

type semver struct {
	major int
	minor int
	patch int
	raw   string
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hermit-manifest", flag.ContinueOnError)
	fs.SetOutput(stderr)

	versionFlag := fs.String("version", "", "release version (vX.Y.Z or X.Y.Z)")
	checksumsFlag := fs.String("checksums", "", "path to SHA256SUMS.txt")
	manifestFlag := fs.String("manifest", "", "optional existing software-factory.hcl to merge into")
	outFlag := fs.String("out", "", "destination path for rendered software-factory.hcl")
	repoFlag := fs.String("repo", defaultRepo, "GitHub repository slug (owner/name)")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "hermit-manifest: unexpected positional arguments: %v\n", fs.Args())
		return 2
	}

	if err := generate(*versionFlag, *checksumsFlag, *manifestFlag, *outFlag, *repoFlag); err != nil {
		fmt.Fprintf(stderr, "hermit-manifest: %v\n", err)
		return 1
	}
	return 0
}

func generate(rawVersion, checksumsPath, manifestPath, outPath, repo string) error {
	ver, err := parseSemver(rawVersion)
	if err != nil {
		return err
	}
	if strings.TrimSpace(checksumsPath) == "" {
		return errors.New("--checksums is required")
	}
	if strings.TrimSpace(outPath) == "" {
		return errors.New("--out is required")
	}
	if !repoRe.MatchString(repo) {
		return fmt.Errorf("invalid --repo %q: expected owner/name", repo)
	}

	newSums, err := parseChecksumsFile(checksumsPath, ver, repo)
	if err != nil {
		return err
	}

	existingVersions, existingSums, err := parseExistingManifest(manifestPath)
	if err != nil {
		return err
	}

	versionMap := make(map[string]semver, len(existingVersions)+1)
	for _, v := range existingVersions {
		versionMap[v.raw] = v
	}
	versionMap[ver.raw] = ver

	mergedVersions := make([]semver, 0, len(versionMap))
	for _, v := range versionMap {
		mergedVersions = append(mergedVersions, v)
	}
	sort.Slice(mergedVersions, func(i, j int) bool {
		return compareSemver(mergedVersions[i], mergedVersions[j]) < 0
	})

	mergedSums := make(map[string]string, len(existingSums)+len(newSums))
	for u, digest := range existingSums {
		mergedSums[u] = digest
	}
	for u, digest := range newSums {
		mergedSums[u] = digest
	}

	rendered := renderManifest(repo, mergedVersions, mergedSums)
	if err := writeFileAtomic(outPath, []byte(rendered)); err != nil {
		return err
	}
	return nil
}

func parseSemver(raw string) (semver, error) {
	if raw == "" {
		return semver{}, errors.New("--version is required and must match [v]X.Y.Z")
	}
	if strings.TrimSpace(raw) != raw {
		return semver{}, fmt.Errorf("invalid version %q: unexpected surrounding whitespace", raw)
	}
	normalized := strings.TrimPrefix(raw, "v")
	if strings.Contains(normalized, "-") {
		return semver{}, fmt.Errorf("prerelease version %q is rejected", raw)
	}
	if !semverRe.MatchString(normalized) {
		return semver{}, fmt.Errorf("invalid semver %q: must match ^[0-9]+\\.[0-9]+\\.[0-9]+$", raw)
	}
	parts := strings.Split(normalized, ".")
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return semver{}, fmt.Errorf("invalid major version in %q: %w", raw, err)
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return semver{}, fmt.Errorf("invalid minor version in %q: %w", raw, err)
	}
	patch, err := strconv.Atoi(parts[2])
	if err != nil {
		return semver{}, fmt.Errorf("invalid patch version in %q: %w", raw, err)
	}
	return semver{
		major: major,
		minor: minor,
		patch: patch,
		raw:   normalized,
	}, nil
}

func compareSemver(a, b semver) int {
	if a.major != b.major {
		if a.major < b.major {
			return -1
		}
		return 1
	}
	if a.minor != b.minor {
		if a.minor < b.minor {
			return -1
		}
		return 1
	}
	if a.patch != b.patch {
		if a.patch < b.patch {
			return -1
		}
		return 1
	}
	return strings.Compare(a.raw, b.raw)
}

func parseChecksumsFile(checksumsPath string, ver semver, repo string) (map[string]string, error) {
	raw, err := os.ReadFile(checksumsPath)
	if err != nil {
		return nil, fmt.Errorf("read checksums %s: %w", checksumsPath, err)
	}

	byArchive := make(map[string]string)
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("%s:%d: expected '<sha256> <filename>', got %d fields", checksumsPath, i+1, len(fields))
		}
		digest := strings.ToLower(fields[0])
		if !sha256Re.MatchString(digest) {
			return nil, fmt.Errorf("%s:%d: invalid SHA-256 digest %q", checksumsPath, i+1, fields[0])
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.ReplaceAll(name, "\\", "/")
		base := path.Base(name)
		if prev, exists := byArchive[base]; exists && prev != digest {
			return nil, fmt.Errorf("%s:%d: conflicting duplicate checksum for %q", checksumsPath, i+1, base)
		}
		byArchive[base] = digest
	}

	sums := make(map[string]string, len(requiredTargets))
	var missing []string
	for _, target := range requiredTargets {
		archive := fmt.Sprintf("software-factory-v%s-%s.tar.gz", ver.raw, target)
		digest, ok := byArchive[archive]
		if !ok {
			missing = append(missing, archive)
			continue
		}
		url := fmt.Sprintf("https://github.com/%s/releases/download/v%s/%s", repo, ver.raw, archive)
		sums[url] = digest
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required platform checksums in %s: %s", checksumsPath, strings.Join(missing, ", "))
	}
	return sums, nil
}

func parseExistingManifest(manifestPath string) ([]semver, map[string]string, error) {
	if strings.TrimSpace(manifestPath) == "" {
		return nil, nil, nil
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("read manifest %s: %w", manifestPath, err)
	}

	p := &hclParser{src: string(raw)}
	versions, sums, err := p.parseManifest()
	if err != nil {
		return nil, nil, fmt.Errorf("parse existing manifest %s: %w", manifestPath, err)
	}
	if len(versions) == 0 {
		return nil, nil, fmt.Errorf("existing manifest %s contains no version entries", manifestPath)
	}
	if len(sums) == 0 {
		return nil, nil, fmt.Errorf("existing manifest %s contains no sha256sums entries", manifestPath)
	}
	return versions, sums, nil
}

type hclParser struct {
	src string
	pos int
}

func (p *hclParser) eof() bool {
	return p.pos >= len(p.src)
}

func (p *hclParser) peek() byte {
	return p.src[p.pos]
}

func (p *hclParser) skipWSAndComments() error {
	for !p.eof() {
		ch := p.peek()
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			p.pos++
			continue
		}
		if ch == '#' {
			p.skipLineComment()
			continue
		}
		if ch == '/' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '/' {
			p.skipLineComment()
			continue
		}
		if ch == '/' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '*' {
			p.pos += 2
			closed := false
			for p.pos+1 < len(p.src) {
				if p.src[p.pos] == '*' && p.src[p.pos+1] == '/' {
					p.pos += 2
					closed = true
					break
				}
				p.pos++
			}
			if !closed {
				return errors.New("unclosed block comment")
			}
			continue
		}
		break
	}
	return nil
}

func (p *hclParser) skipLineComment() {
	for !p.eof() && p.peek() != '\n' {
		p.pos++
	}
}

func (p *hclParser) readIdent() (string, error) {
	if p.eof() {
		return "", errors.New("unexpected end of file while reading identifier")
	}
	start := p.pos
	if !isIdentStart(p.src[p.pos]) {
		return "", fmt.Errorf("unexpected character %q at offset %d", p.src[p.pos], p.pos)
	}
	p.pos++
	for !p.eof() && isIdentPart(p.src[p.pos]) {
		p.pos++
	}
	return p.src[start:p.pos], nil
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9') || b == '-'
}

func (p *hclParser) readString() (string, error) {
	if p.eof() || p.peek() != '"' {
		return "", fmt.Errorf("expected quoted string at offset %d", p.pos)
	}
	p.pos++
	var b strings.Builder
	for !p.eof() {
		ch := p.peek()
		if ch == '"' {
			p.pos++
			return b.String(), nil
		}
		if ch == '\n' || ch == '\r' {
			return "", fmt.Errorf("unterminated string literal at offset %d", p.pos)
		}
		if ch == '\\' {
			p.pos++
			if p.eof() {
				return "", errors.New("unterminated escape sequence in string literal")
			}
			esc := p.peek()
			p.pos++
			switch esc {
			case '"', '\\', '/':
				b.WriteByte(esc)
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte('\\')
				b.WriteByte(esc)
			}
			continue
		}
		b.WriteByte(ch)
		p.pos++
	}
	return "", errors.New("unterminated string literal at EOF")
}

func (p *hclParser) parseManifest() ([]semver, map[string]string, error) {
	var versions []semver
	sums := make(map[string]string)

	for {
		if err := p.skipWSAndComments(); err != nil {
			return nil, nil, err
		}
		if p.eof() {
			break
		}

		ident, err := p.readIdent()
		if err != nil {
			return nil, nil, err
		}

		switch ident {
		case "version":
			blockVersions, err := p.parseVersionBlock()
			if err != nil {
				return nil, nil, err
			}
			versions = append(versions, blockVersions...)
		case "sha256sums":
			if err := p.parseSHA256SumsAttr(sums); err != nil {
				return nil, nil, err
			}
		default:
			if err := p.skipAttrOrBlock(); err != nil {
				return nil, nil, fmt.Errorf("statement %q: %w", ident, err)
			}
		}
	}

	return versions, sums, nil
}

func (p *hclParser) parseVersionBlock() ([]semver, error) {
	var parsed []semver
	for {
		if err := p.skipWSAndComments(); err != nil {
			return nil, err
		}
		if p.eof() {
			return nil, errors.New("unexpected EOF inside version block header")
		}
		if p.peek() == '{' {
			break
		}
		if p.peek() != '"' {
			return nil, fmt.Errorf("unexpected token %q in version block header at offset %d", p.peek(), p.pos)
		}
		rawVer, err := p.readString()
		if err != nil {
			return nil, err
		}
		sv, err := parseSemver(rawVer)
		if err != nil {
			return nil, fmt.Errorf("invalid version entry in manifest: %w", err)
		}
		parsed = append(parsed, sv)
	}
	if len(parsed) == 0 {
		return nil, errors.New("version block must declare at least one version string")
	}
	if err := p.skipBlock(); err != nil {
		return nil, err
	}
	return parsed, nil
}

func (p *hclParser) parseSHA256SumsAttr(sums map[string]string) error {
	if err := p.skipWSAndComments(); err != nil {
		return err
	}
	if p.eof() || p.peek() != '=' {
		return fmt.Errorf("expected '=' after sha256sums at offset %d", p.pos)
	}
	p.pos++
	if err := p.skipWSAndComments(); err != nil {
		return err
	}
	if p.eof() || p.peek() != '{' {
		return fmt.Errorf("expected '{' to start sha256sums map at offset %d", p.pos)
	}
	p.pos++

	for {
		if err := p.skipWSAndComments(); err != nil {
			return err
		}
		if p.eof() {
			return errors.New("unclosed sha256sums block")
		}
		if p.peek() == '}' {
			p.pos++
			return nil
		}
		urlStr, err := p.readString()
		if err != nil {
			return fmt.Errorf("sha256sums key: %w", err)
		}
		if !strings.HasPrefix(urlStr, "https://") && !strings.HasPrefix(urlStr, "http://") {
			return fmt.Errorf("sha256sums key %q is not an http(s) URL", urlStr)
		}
		if strings.IndexFunc(urlStr, unicode.IsSpace) >= 0 {
			return fmt.Errorf("sha256sums key %q contains whitespace", urlStr)
		}

		if err := p.skipWSAndComments(); err != nil {
			return err
		}
		if p.eof() || (p.peek() != ':' && p.peek() != '=') {
			return fmt.Errorf("expected ':' or '=' after sha256sums key %q at offset %d", urlStr, p.pos)
		}
		p.pos++

		if err := p.skipWSAndComments(); err != nil {
			return err
		}
		digestRaw, err := p.readString()
		if err != nil {
			return fmt.Errorf("sha256sums value for %q: %w", urlStr, err)
		}
		digest := strings.ToLower(digestRaw)
		if !sha256Re.MatchString(digest) {
			return fmt.Errorf("invalid SHA-256 digest %q for %q", digestRaw, urlStr)
		}
		if prev, exists := sums[urlStr]; exists && prev != digest {
			return fmt.Errorf("conflicting duplicate sha256sums entry for %q", urlStr)
		}
		sums[urlStr] = digest

		sepStart := p.pos
		if err := p.skipWSAndComments(); err != nil {
			return err
		}
		hasNewline := strings.ContainsRune(p.src[sepStart:p.pos], '\n')
		if p.eof() {
			return errors.New("unclosed sha256sums block")
		}
		if p.peek() == ',' {
			p.pos++
			continue
		}
		if p.peek() == '}' || hasNewline {
			continue
		}
		return fmt.Errorf("expected ',' or newline after sha256sums entry %q at offset %d", urlStr, p.pos)
	}
}

func (p *hclParser) skipAttrOrBlock() error {
	if err := p.skipWSAndComments(); err != nil {
		return err
	}
	if p.eof() {
		return errors.New("unexpected EOF after identifier")
	}
	if p.peek() == '=' {
		p.pos++
		return p.skipValue()
	}
	for !p.eof() && p.peek() == '"' {
		if _, err := p.readString(); err != nil {
			return err
		}
		if err := p.skipWSAndComments(); err != nil {
			return err
		}
	}
	if p.eof() || p.peek() != '{' {
		return fmt.Errorf("expected '=' or block '{' at offset %d", p.pos)
	}
	return p.skipBlock()
}

func (p *hclParser) skipValue() error {
	if err := p.skipWSAndComments(); err != nil {
		return err
	}
	if p.eof() {
		return errors.New("unexpected EOF while reading value")
	}
	switch p.peek() {
	case '"':
		_, err := p.readString()
		return err
	case '[':
		return p.skipDelimited('[', ']')
	case '{':
		return p.skipDelimited('{', '}')
	default:
		start := p.pos
		for !p.eof() {
			ch := p.peek()
			if ch == '\n' || ch == '\r' || ch == ',' || ch == '}' || ch == ']' || ch == '#' {
				break
			}
			if ch == '/' && p.pos+1 < len(p.src) && (p.src[p.pos+1] == '/' || p.src[p.pos+1] == '*') {
				break
			}
			p.pos++
		}
		val := strings.TrimSpace(p.src[start:p.pos])
		if val == "" {
			return fmt.Errorf("empty value at offset %d", start)
		}
		return nil
	}
}

func (p *hclParser) skipBlock() error {
	return p.skipDelimited('{', '}')
}

func (p *hclParser) skipDelimited(open, close byte) error {
	if p.eof() || p.peek() != open {
		return fmt.Errorf("expected %q at offset %d", open, p.pos)
	}
	p.pos++
	for {
		if err := p.skipWSAndComments(); err != nil {
			return err
		}
		if p.eof() {
			return fmt.Errorf("unclosed %q block", open)
		}
		ch := p.peek()
		if ch == close {
			p.pos++
			return nil
		}
		switch ch {
		case '"':
			if _, err := p.readString(); err != nil {
				return err
			}
		case '{':
			if err := p.skipDelimited('{', '}'); err != nil {
				return err
			}
		case '[':
			if err := p.skipDelimited('[', ']'); err != nil {
				return err
			}
		default:
			p.pos++
		}
	}
}

func renderManifest(repo string, versions []semver, sums map[string]string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "description = \"Deterministic verification gates, repo gardening, and HITL recipe CLIs for software-factory.\"\n")
	fmt.Fprintf(&b, "homepage    = \"https://github.com/%s\"\n", repo)
	b.WriteString("binaries = [\n")
	b.WriteString("  \"bin/validate-factory\",\n")
	b.WriteString("  \"bin/verify-gate\",\n")
	b.WriteString("  \"bin/garden-init\",\n")
	b.WriteString("  \"bin/trellis-run\",\n")
	b.WriteString("  \"bin/trellis-retro\",\n")
	b.WriteString("]\n")
	b.WriteString("strip = 1\n\n")

	fmt.Fprintf(&b, "source = \"https://github.com/%s/releases/download/v${version}/software-factory-v${version}-${os}-${arch}.tar.gz\"\n\n", repo)

	b.WriteString("env = {\n")
	b.WriteString("  \"SOFTWARE_FACTORY_ROOT\": \"${root}\",\n")
	b.WriteString("}\n\n")

	b.WriteString("version")
	for _, v := range versions {
		fmt.Fprintf(&b, " %q", v.raw)
	}
	b.WriteString(" {\n")
	b.WriteString("  auto-version {\n")
	fmt.Fprintf(&b, "    github-release = %q\n", repo)
	b.WriteString("  }\n")
	b.WriteString("}\n\n")

	urls := make([]string, 0, len(sums))
	for u := range sums {
		urls = append(urls, u)
	}
	sort.Strings(urls)

	b.WriteString("sha256sums = {\n")
	for _, u := range urls {
		fmt.Fprintf(&b, "  %q: %q,\n", u, sums[u])
	}
	b.WriteString("}\n\n")

	b.WriteString("test = \"validate-factory --bundle --strict --check-recipes --root ${root}\"\n")
	return b.String()
}

func writeFileAtomic(outPath string, data []byte) error {
	dir := filepath.Dir(outPath)
	tmp, err := os.CreateTemp(dir, ".hermit-manifest-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file %s: %w", tmpPath, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", outPath, err)
	}
	cleanup = false
	return nil
}
