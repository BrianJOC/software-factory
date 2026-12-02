package yamlparse

import (
	"fmt"
	"strconv"
	"strings"
)

// SplitFrontmatter extracts YAML frontmatter from a Markdown file.
// It enforces a trailing newline after the closing "---" delimiter.
func SplitFrontmatter(content string) (string, string, bool, error) {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return "", norm, false, nil
	}
	rest := norm[len("---\n"):]
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		if line == "---" {
			if i == len(lines)-1 {
				return "", "", false, fmt.Errorf("frontmatter closing --- must be followed by a newline")
			}
			fm := strings.Join(lines[:i], "\n")
			body := strings.Join(lines[i+1:], "\n")
			return fm, body, true, nil
		}
	}
	return "", "", false, fmt.Errorf("unterminated YAML frontmatter (missing closing ---)")
}

type lineEntry struct {
	lineNo int
	indent int
	text   string
}

// Parse parses strict block-style YAML into JSON-compatible Go values.
// It rejects inline flow mappings ({k: v}) and unquoted scalars starting with '*'.
func Parse(input string) (any, error) {
	norm := strings.ReplaceAll(input, "\r\n", "\n")
	rawLines := strings.Split(norm, "\n")
	entries := make([]lineEntry, 0, len(rawLines))
	for idx, raw := range rawLines {
		if strings.ContainsRune(raw, '\t') {
			trimmed := strings.TrimLeft(raw, " ")
			if strings.HasPrefix(trimmed, "\t") {
				return nil, fmt.Errorf("line %d: tabs are not allowed for YAML indentation", idx+1)
			}
		}
		cleaned := stripComment(raw)
		if strings.TrimSpace(cleaned) == "" {
			continue
		}
		indent := countLeadingSpaces(cleaned)
		entries = append(entries, lineEntry{
			lineNo: idx + 1,
			indent: indent,
			text:   strings.TrimSpace(cleaned),
		})
	}
	entries, err := stripDocumentMarkers(entries)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return map[string]any{}, nil
	}
	p := &parser{rawLines: rawLines, entries: entries}
	val, err := p.parseBlock(entries[0].indent)
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.entries) {
		e := p.entries[p.pos]
		return nil, fmt.Errorf("line %d: unexpected trailing content %q", e.lineNo, e.text)
	}
	return val, nil
}

func stripDocumentMarkers(entries []lineEntry) ([]lineEntry, error) {
	if len(entries) == 0 {
		return entries, nil
	}
	if entries[0].indent == 0 {
		if entries[0].text == "---" {
			entries = entries[1:]
		} else if hasMarkerPrefix(entries[0].text, "---") {
			return nil, fmt.Errorf("line %d: YAML document start marker '---' must appear on its own line", entries[0].lineNo)
		}
	}
	endIdx := -1
	for i, e := range entries {
		if e.indent != 0 {
			continue
		}
		if e.text == "---" || hasMarkerPrefix(e.text, "---") {
			return nil, fmt.Errorf("line %d: multi-document YAML streams are not supported (unexpected '---')", e.lineNo)
		}
		if hasMarkerPrefix(e.text, "...") {
			return nil, fmt.Errorf("line %d: unexpected content after YAML document end marker '...'", e.lineNo)
		}
		if e.text == "..." {
			if i < len(entries)-1 {
				next := entries[i+1]
				if next.indent == 0 && (next.text == "---" || hasMarkerPrefix(next.text, "---")) {
					return nil, fmt.Errorf("line %d: multi-document YAML streams are not supported (unexpected '---' after '...')", next.lineNo)
				}
				return nil, fmt.Errorf("line %d: unexpected content after YAML document end marker '...': %q", next.lineNo, next.text)
			}
			endIdx = i
		}
	}
	if endIdx != -1 {
		entries = entries[:endIdx]
	}
	return entries, nil
}

func hasMarkerPrefix(text, marker string) bool {
	if !strings.HasPrefix(text, marker) || len(text) <= len(marker) {
		return false
	}
	next := text[len(marker)]
	return next == ' ' || next == '\t'
}

type parser struct {
	rawLines []string
	entries  []lineEntry
	pos      int
}

func (p *parser) parseBlock(minIndent int) (any, error) {
	if p.pos >= len(p.entries) {
		return nil, nil
	}
	cur := p.entries[p.pos]
	if cur.indent < minIndent {
		return nil, nil
	}
	if isSeqItem(cur.text) {
		return p.parseSequence(cur.indent)
	}
	if _, _, ok := splitKeyVal(cur.text); ok {
		return p.parseMapping(cur.indent)
	}
	p.pos++
	return parseScalar(cur.text, cur.lineNo)
}

func (p *parser) parseMapping(indent int) (map[string]any, error) {
	out := make(map[string]any)
	for p.pos < len(p.entries) {
		cur := p.entries[p.pos]
		if cur.indent < indent {
			break
		}
		if cur.indent > indent {
			return nil, fmt.Errorf("line %d: unexpected indentation %d (expected %d)", cur.lineNo, cur.indent, indent)
		}
		if isSeqItem(cur.text) {
			break
		}
		key, valStr, ok := splitKeyVal(cur.text)
		if !ok {
			return nil, fmt.Errorf("line %d: expected key: value mapping entry, got %q", cur.lineNo, cur.text)
		}
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("line %d: duplicate key %q", cur.lineNo, key)
		}
		p.pos++

		if valStr == "" {
			if p.pos < len(p.entries) && p.entries[p.pos].indent > indent {
				child, err := p.parseBlock(p.entries[p.pos].indent)
				if err != nil {
					return nil, err
				}
				out[key] = child
			} else if p.pos < len(p.entries) && p.entries[p.pos].indent == indent && isSeqItem(p.entries[p.pos].text) {
				child, err := p.parseSequence(indent)
				if err != nil {
					return nil, err
				}
				out[key] = child
			} else {
				out[key] = nil
			}
			continue
		}

		if valStr == "|" || valStr == "|-" || valStr == ">" || valStr == ">-" {
			block, err := p.parseBlockScalar(cur.lineNo, indent, valStr)
			if err != nil {
				return nil, err
			}
			out[key] = block
			continue
		}

		val, err := parseInlineValue(valStr, cur.lineNo)
		if err != nil {
			return nil, err
		}
		out[key] = val
	}
	return out, nil
}

func (p *parser) parseSequence(indent int) ([]any, error) {
	out := make([]any, 0)
	for p.pos < len(p.entries) {
		cur := p.entries[p.pos]
		if cur.indent < indent {
			break
		}
		if cur.indent > indent {
			return nil, fmt.Errorf("line %d: unexpected sequence indentation %d (expected %d)", cur.lineNo, cur.indent, indent)
		}
		if !isSeqItem(cur.text) {
			break
		}
		itemRest := strings.TrimSpace(strings.TrimPrefix(cur.text, "-"))
		p.pos++

		if itemRest == "" {
			if p.pos < len(p.entries) && p.entries[p.pos].indent > indent {
				child, err := p.parseBlock(p.entries[p.pos].indent)
				if err != nil {
					return nil, err
				}
				out = append(out, child)
			} else {
				out = append(out, nil)
			}
			continue
		}

		if key, valStr, ok := splitKeyVal(itemRest); ok {
			itemMap := make(map[string]any)
			itemIndent := indent + 2
			if valStr == "" {
				if p.pos < len(p.entries) && p.entries[p.pos].indent > itemIndent {
					child, err := p.parseBlock(p.entries[p.pos].indent)
					if err != nil {
						return nil, err
					}
					itemMap[key] = child
				} else if p.pos < len(p.entries) && p.entries[p.pos].indent == itemIndent && isSeqItem(p.entries[p.pos].text) {
					child, err := p.parseSequence(itemIndent)
					if err != nil {
						return nil, err
					}
					itemMap[key] = child
				} else {
					itemMap[key] = nil
				}
			} else if valStr == "|" || valStr == "|-" || valStr == ">" || valStr == ">-" {
				block, err := p.parseBlockScalar(cur.lineNo, itemIndent, valStr)
				if err != nil {
					return nil, err
				}
				itemMap[key] = block
			} else {
				val, err := parseInlineValue(valStr, cur.lineNo)
				if err != nil {
					return nil, err
				}
				itemMap[key] = val
			}

			if p.pos < len(p.entries) && p.entries[p.pos].indent > indent && !isSeqItem(p.entries[p.pos].text) {
				siblingIndent := p.entries[p.pos].indent
				more, err := p.parseMapping(siblingIndent)
				if err != nil {
					return nil, err
				}
				for mk, mv := range more {
					if _, dup := itemMap[mk]; dup {
						return nil, fmt.Errorf("line %d: duplicate key %q in sequence item", cur.lineNo, mk)
					}
					itemMap[mk] = mv
				}
			}
			out = append(out, itemMap)
			continue
		}

		if itemRest == "|" || itemRest == "|-" || itemRest == ">" || itemRest == ">-" {
			block, err := p.parseBlockScalar(cur.lineNo, indent, itemRest)
			if err != nil {
				return nil, err
			}
			out = append(out, block)
			continue
		}

		val, err := parseInlineValue(itemRest, cur.lineNo)
		if err != nil {
			return nil, err
		}
		out = append(out, val)
	}
	return out, nil
}

func (p *parser) parseBlockScalar(headerLineNo, parentIndent int, style string) (string, error) {
	lines := make([]string, 0)
	blockIndent := -1
	lastConsumedLine := headerLineNo

	for rawIdx := headerLineNo; rawIdx < len(p.rawLines); rawIdx++ {
		raw := p.rawLines[rawIdx]
		if strings.TrimSpace(raw) == "" {
			lines = append(lines, "")
			lastConsumedLine = rawIdx + 1
			continue
		}
		ind := countLeadingSpaces(raw)
		if ind <= parentIndent {
			break
		}
		if blockIndent == -1 {
			blockIndent = ind
		}
		if ind < blockIndent {
			break
		}
		lines = append(lines, raw[blockIndent:])
		lastConsumedLine = rawIdx + 1
	}

	for p.pos < len(p.entries) && p.entries[p.pos].lineNo <= lastConsumedLine {
		p.pos++
	}

	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	var result string
	if strings.HasPrefix(style, ">") {
		var parts []string
		var para []string
		for _, l := range lines {
			if l == "" {
				if len(para) > 0 {
					parts = append(parts, strings.Join(para, " "))
					para = nil
				}
			} else {
				para = append(para, strings.TrimSpace(l))
			}
		}
		if len(para) > 0 {
			parts = append(parts, strings.Join(para, " "))
		}
		result = strings.Join(parts, "\n")
	} else {
		result = strings.Join(lines, "\n")
	}

	if !strings.HasSuffix(style, "-") && result != "" {
		result += "\n"
	}
	return result, nil
}

func parseInlineValue(raw string, lineNo int) (any, error) {
	s := strings.TrimSpace(raw)
	if s == "{}" {
		return map[string]any{}, nil
	}
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		return nil, fmt.Errorf("line %d: inline YAML flow mappings are forbidden; use block-style mappings", lineNo)
	}
	if s == "[]" {
		return []any{}, nil
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		return parseInlineArray(s[1:len(s)-1], lineNo)
	}
	return parseScalar(s, lineNo)
}

func parseInlineArray(inner string, lineNo int) ([]any, error) {
	items := make([]any, 0)
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false

	flush := func() error {
		token := strings.TrimSpace(cur.String())
		cur.Reset()
		if token == "" {
			return nil
		}
		val, err := parseInlineValue(token, lineNo)
		if err != nil {
			return err
		}
		items = append(items, val)
		return nil
	}

	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if inDouble && ch == '\\' {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(ch)
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(ch)
			continue
		}
		if ch == ',' && !inSingle && !inDouble {
			if err := flush(); err != nil {
				return nil, err
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if inSingle || inDouble {
		return nil, fmt.Errorf("line %d: unterminated string in inline array", lineNo)
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return items, nil
}

func parseScalar(s string, lineNo int) (any, error) {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		unq, err := strconv.Unquote(s)
		if err != nil {
			return nil, fmt.Errorf("line %d: invalid double-quoted string %s: %w", lineNo, s, err)
		}
		return unq, nil
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	}
	if strings.HasPrefix(s, "*") {
		return nil, fmt.Errorf("line %d: unquoted scalar starting with '*' (%q) is forbidden; quote glob patterns", lineNo, s)
	}
	switch s {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null", "~":
		return nil, nil
	}
	if iv, err := strconv.ParseInt(s, 10, 64); err == nil {
		return float64(iv), nil
	}
	if fv, err := strconv.ParseFloat(s, 64); err == nil {
		return fv, nil
	}
	return s, nil
}

func isSeqItem(text string) bool {
	return text == "-" || strings.HasPrefix(text, "- ")
}

func splitKeyVal(text string) (string, string, bool) {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == ':' && !inSingle && !inDouble {
			if i+1 == len(text) || text[i+1] == ' ' {
				rawKey := strings.TrimSpace(text[:i])
				if rawKey == "" {
					return "", "", false
				}
				key := unquoteKey(rawKey)
				val := strings.TrimSpace(text[i+1:])
				return key, val, true
			}
		}
	}
	return "", "", false
}

func unquoteKey(k string) string {
	if len(k) >= 2 && k[0] == '"' && k[len(k)-1] == '"' {
		if u, err := strconv.Unquote(k); err == nil {
			return u
		}
	}
	if len(k) >= 2 && k[0] == '\'' && k[len(k)-1] == '\'' {
		return k[1 : len(k)-1]
	}
	return k
}

func stripComment(line string) string {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '#' && !inSingle && !inDouble {
			if i == 0 || line[i-1] == ' ' {
				return line[:i]
			}
		}
	}
	return line
}

func countLeadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}
