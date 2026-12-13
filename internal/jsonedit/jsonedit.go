// Package jsonedit sets or deletes one member of a JSON document and leaves
// every other byte as it was: key order, number spelling, indentation, and, for
// the JSON-with-comments files some tools use for their settings, the comments
// and trailing commas. It exists so a command can add an entry to another
// program's configuration file without rewriting the file.
package jsonedit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// ErrNotObject is returned when the document, or a value on the path that must
// be descended into, is not a JSON object.
var ErrNotObject = errors.New("not a JSON object")

// member is one "key": value pair of an object, as byte offsets into the
// document.
type member struct {
	key      string
	keyStart int
	valStart int
	valEnd   int
}

type scanner struct {
	b []byte
	i int
}

// skipSpace skips whitespace and // and /* */ comments.
func (s *scanner) skipSpace() error {
	for s.i < len(s.b) {
		switch c := s.b[s.i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			s.i++
		case c == '/' && s.i+1 < len(s.b) && s.b[s.i+1] == '/':
			for s.i < len(s.b) && s.b[s.i] != '\n' {
				s.i++
			}
		case c == '/' && s.i+1 < len(s.b) && s.b[s.i+1] == '*':
			end := bytes.Index(s.b[s.i+2:], []byte("*/"))
			if end < 0 {
				return fmt.Errorf("unterminated comment at offset %d", s.i)
			}
			s.i += end + 4
		default:
			return nil
		}
	}
	return nil
}

// skipString moves past the string starting at s.i.
func (s *scanner) skipString() error {
	start := s.i
	s.i++
	for s.i < len(s.b) {
		switch s.b[s.i] {
		case '\\':
			s.i += 2
		case '"':
			s.i++
			return nil
		case '\n':
			return fmt.Errorf("unterminated string at offset %d", start)
		default:
			s.i++
		}
	}
	return fmt.Errorf("unterminated string at offset %d", start)
}

// skipValue moves past the value starting at s.i.
func (s *scanner) skipValue() error {
	if s.i >= len(s.b) {
		return errors.New("unexpected end of document")
	}
	switch s.b[s.i] {
	case '"':
		return s.skipString()
	case '{':
		_, err := s.object()
		return err
	case '[':
		s.i++
		for {
			if err := s.skipSpace(); err != nil {
				return err
			}
			if s.i < len(s.b) && s.b[s.i] == ']' {
				s.i++
				return nil
			}
			if err := s.skipValue(); err != nil {
				return err
			}
			if err := s.skipSpace(); err != nil {
				return err
			}
			if s.i < len(s.b) && s.b[s.i] == ',' {
				s.i++
				continue
			}
			if s.i < len(s.b) && s.b[s.i] == ']' {
				s.i++
				return nil
			}
			return fmt.Errorf("want ',' or ']' at offset %d", s.i)
		}
	}
	start := s.i
	for s.i < len(s.b) && !strings.ContainsRune(",}] \t\r\n/", rune(s.b[s.i])) {
		s.i++
	}
	if s.i == start {
		return fmt.Errorf("unexpected %q at offset %d", s.b[s.i], s.i)
	}
	return nil
}

// object scans the object starting at s.i and returns its members. On return
// s.i is just past the closing brace.
func (s *scanner) object() ([]member, error) {
	if s.i >= len(s.b) || s.b[s.i] != '{' {
		return nil, ErrNotObject
	}
	s.i++
	var members []member
	for {
		if err := s.skipSpace(); err != nil {
			return nil, err
		}
		if s.i < len(s.b) && s.b[s.i] == '}' {
			s.i++
			return members, nil
		}
		if s.i >= len(s.b) || s.b[s.i] != '"' {
			return nil, fmt.Errorf("want a key or '}' at offset %d", s.i)
		}
		m := member{keyStart: s.i}
		if err := s.skipString(); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(s.b[m.keyStart:s.i], &m.key); err != nil {
			return nil, fmt.Errorf("key at offset %d: %w", m.keyStart, err)
		}
		if err := s.skipSpace(); err != nil {
			return nil, err
		}
		if s.i >= len(s.b) || s.b[s.i] != ':' {
			return nil, fmt.Errorf("want ':' at offset %d", s.i)
		}
		s.i++
		if err := s.skipSpace(); err != nil {
			return nil, err
		}
		m.valStart = s.i
		if err := s.skipValue(); err != nil {
			return nil, err
		}
		m.valEnd = s.i
		members = append(members, m)
		if err := s.skipSpace(); err != nil {
			return nil, err
		}
		if s.i < len(s.b) && s.b[s.i] == ',' {
			s.i++
			continue
		}
		if s.i < len(s.b) && s.b[s.i] == '}' {
			s.i++
			return members, nil
		}
		return nil, fmt.Errorf("want ',' or '}' at offset %d", s.i)
	}
}

// Standardize returns src as plain JSON: comments become spaces and trailing
// commas are dropped. Offsets of everything else are unchanged.
func Standardize(src []byte) ([]byte, error) {
	out := bytes.Clone(src)
	s := &scanner{b: src}
	lastComma := -1 // offset of a comma not yet followed by a value
	for s.i < len(src) {
		switch src[s.i] {
		case '"':
			if err := s.skipString(); err != nil {
				return nil, err
			}
			lastComma = -1
		case '/':
			start := s.i
			if err := s.skipSpace(); err != nil {
				return nil, err
			}
			if s.i == start {
				return nil, fmt.Errorf("unexpected '/' at offset %d", start)
			}
			for j := start; j < s.i; j++ {
				if out[j] != '\n' {
					out[j] = ' '
				}
			}
		case ',':
			lastComma = s.i
			s.i++
		case '}', ']':
			if lastComma >= 0 {
				out[lastComma] = ' '
			}
			lastComma = -1
			s.i++
		case ' ', '\t', '\n', '\r':
			s.i++
		default:
			lastComma = -1
			s.i++
		}
	}
	return out, nil
}

// decode parses src (comments and trailing commas allowed) into generic
// values, keeping numbers as written.
func decode(src []byte) (any, error) {
	std, err := Standardize(src)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(std))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("more than one JSON value")
	}
	return v, nil
}

// Get returns the value at path, or false when it is absent.
func Get(src []byte, path ...string) (any, bool, error) {
	v, err := decode(src)
	if err != nil {
		return nil, false, err
	}
	for _, k := range path {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, false, nil
		}
		if v, ok = obj[k]; !ok {
			return nil, false, nil
		}
	}
	return v, true, nil
}

// lineIndent is the whitespace at the start of the line containing offset i.
func lineIndent(b []byte, i int) string {
	start := bytes.LastIndexByte(b[:i], '\n') + 1
	end := start
	for end < len(b) && (b[end] == ' ' || b[end] == '\t') {
		end++
	}
	return string(b[start:end])
}

// firstOnLine reports whether only whitespace precedes offset i on its line.
func firstOnLine(b []byte, i int) bool {
	start := bytes.LastIndexByte(b[:i], '\n') + 1
	return len(bytes.TrimLeft(b[start:i], " \t")) == 0
}

// indentUnit is one level of the document's indentation: a tab, or the
// leading spaces of its first indented line. Two spaces when it has none.
func indentUnit(b []byte) string {
	for line := range bytes.SplitSeq(b, []byte("\n")) {
		trimmed := bytes.TrimLeft(line, " \t")
		if len(trimmed) == len(line) || len(trimmed) == 0 {
			continue
		}
		if line[0] == '\t' {
			return "\t"
		}
		return string(line[:len(line)-len(trimmed)])
	}
	return "  "
}

// render encodes v as indented JSON whose continuation lines start with prefix.
func render(v any, prefix, unit string) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent(prefix, unit)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func splice(b []byte, from, to int, with string) []byte {
	out := make([]byte, 0, len(b)-(to-from)+len(with))
	out = append(out, b[:from]...)
	out = append(out, with...)
	return append(out, b[to:]...)
}

// find returns the last member named key (the one a JSON parser keeps).
func find(members []member, key string) (int, bool) {
	for i, m := range slices.Backward(members) {
		if m.key == key {
			return i, true
		}
	}
	return 0, false
}

// locate walks path as far as it exists. It returns the members and brace
// offsets of the deepest object reached and how many path elements were
// consumed to reach it.
func locate(src []byte, path []string) (members []member, open, closeIdx, depth int, err error) {
	s := &scanner{b: src}
	if err = s.skipSpace(); err != nil {
		return nil, 0, 0, 0, err
	}
	for {
		open = s.i
		if members, err = s.object(); err != nil {
			return nil, 0, 0, 0, err
		}
		closeIdx = s.i - 1
		if depth == len(path)-1 {
			return members, open, closeIdx, depth, nil
		}
		i, ok := find(members, path[depth])
		if !ok {
			return members, open, closeIdx, depth, nil
		}
		if src[members[i].valStart] != '{' {
			return nil, 0, 0, 0, fmt.Errorf("%q: %w", strings.Join(path[:depth+1], "."), ErrNotObject)
		}
		s.i = members[i].valStart
		depth++
	}
}

// Set returns src with the value at path set to value, creating the objects on
// the way when they are missing. An empty src yields a new document.
func Set(src []byte, value any, path ...string) ([]byte, error) {
	if len(path) == 0 {
		return nil, errors.New("jsonedit: empty path")
	}
	if len(bytes.TrimSpace(src)) == 0 {
		for _, k := range slices.Backward(path) {
			value = map[string]any{k: value}
		}
		doc, err := render(value, "", "  ")
		return []byte(doc + "\n"), err
	}
	before, err := decode(src)
	if err != nil {
		return nil, err
	}
	// Already holds exactly this value: leave the bytes alone.
	if cur, ok, _ := Get(src, path...); ok {
		if want, err := normalize(value); err == nil && reflect.DeepEqual(cur, want) {
			return src, nil
		}
	}
	members, open, closeIdx, depth, err := locate(src, path)
	if err != nil {
		return nil, err
	}
	unit := indentUnit(src)
	// Objects that do not exist yet wrap the value.
	for _, k := range slices.Backward(path[depth+1:]) {
		value = map[string]any{k: value}
	}
	key := path[depth]

	var out []byte
	if i, ok := find(members, key); ok {
		m := members[i]
		text, err := render(value, lineIndent(src, m.keyStart), unit)
		if err != nil {
			return nil, err
		}
		out = splice(src, m.valStart, m.valEnd, text)
	} else {
		if out, err = insert(src, members, open, closeIdx, key, value, unit); err != nil {
			return nil, err
		}
	}
	return out, verify(before, out, path[:depth+1], value, false)
}

// insert adds a member to the object between open and closeIdx.
func insert(src []byte, members []member, open, closeIdx int, key string, value any, unit string) ([]byte, error) {
	keyJSON, err := render(key, "", "")
	if err != nil {
		return nil, err
	}
	multiline := bytes.IndexByte(src[open:closeIdx], '\n') >= 0
	if len(members) == 0 && !multiline {
		// {} on one line: open it up.
		outer := lineIndent(src, open)
		text, err := render(value, outer+unit, unit)
		if err != nil {
			return nil, err
		}
		return splice(src, open+1, closeIdx, "\n"+outer+unit+keyJSON+": "+text+"\n"+outer), nil
	}
	if !multiline {
		// A one-line object stays on one line.
		text, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		last := members[len(members)-1]
		return splice(src, last.valEnd, last.valEnd, ", "+keyJSON+": "+string(text)), nil
	}

	indent := lineIndent(src, closeIdx) + unit
	if len(members) > 0 && firstOnLine(src, members[0].keyStart) {
		indent = lineIndent(src, members[0].keyStart)
	}
	text, err := render(value, indent, unit)
	if err != nil {
		return nil, err
	}
	// The new member goes on its own line just before the closing brace.
	at := closeIdx
	line := indent + keyJSON + ": " + text + "\n" + lineIndent(src, closeIdx)
	if firstOnLine(src, closeIdx) {
		at = bytes.LastIndexByte(src[:closeIdx], '\n') + 1
		line = indent + keyJSON + ": " + text + "\n"
	} else {
		line = "\n" + line
	}
	out := splice(src, at, at, line)
	if len(members) > 0 {
		last := members[len(members)-1]
		s := &scanner{b: src, i: last.valEnd}
		if err := s.skipSpace(); err != nil {
			return nil, err
		}
		if src[s.i] != ',' { // no trailing comma yet: the old last member needs one
			out = splice(out, last.valEnd, last.valEnd, ",")
		}
	}
	return out, nil
}

// Delete returns src without the member at path, and whether it was there.
func Delete(src []byte, path ...string) ([]byte, bool, error) {
	if len(path) == 0 {
		return nil, false, errors.New("jsonedit: empty path")
	}
	if len(bytes.TrimSpace(src)) == 0 {
		return src, false, nil
	}
	before, err := decode(src)
	if err != nil {
		return nil, false, err
	}
	if _, ok, _ := Get(src, path...); !ok {
		return src, false, nil
	}
	members, open, closeIdx, _, err := locate(src, path)
	if err != nil {
		return nil, false, err
	}
	i, _ := find(members, path[len(path)-1])
	m := members[i]
	var out []byte
	switch {
	case i < len(members)-1:
		out = splice(src, m.keyStart, members[i+1].keyStart, "")
	case i > 0:
		if out, err = deleteLast(src, members[i-1], m); err != nil {
			return nil, false, err
		}
	default:
		s := &scanner{b: src, i: m.valEnd}
		if err := s.skipSpace(); err != nil {
			return nil, false, err
		}
		end := m.valEnd
		if src[s.i] == ',' {
			end = s.i + 1
		}
		out = splice(src, m.keyStart, end, "")
		// Nothing but whitespace left between the braces: close them up.
		rest := closeIdx - (end - m.keyStart)
		if len(bytes.TrimSpace(out[open+1:rest])) == 0 {
			out = splice(out, open+1, rest, "")
		}
	}
	return out, true, verify(before, out, path, nil, true)
}

// deleteLast removes m, the last member of its object, which follows prev.
func deleteLast(src []byte, prev, m member) ([]byte, error) {
	between := src[prev.valEnd:m.keyStart]
	if len(bytes.TrimSpace(between)) == 1 { // only the comma and whitespace
		return splice(src, prev.valEnd, m.valEnd, ""), nil
	}
	// A comment sits between the two (typically at the end of prev's line):
	// keep it, and remove only m and the comma that separated them.
	s := &scanner{b: src, i: prev.valEnd}
	if err := s.skipSpace(); err != nil {
		return nil, err
	}
	comma := s.i
	s.i = m.valEnd
	if err := s.skipSpace(); err != nil {
		return nil, err
	}
	start, end := m.keyStart, m.valEnd
	trailing := src[s.i] == ','
	if trailing {
		end = s.i + 1
	}
	if firstOnLine(src, m.keyStart) {
		start = bytes.LastIndexByte(src[:m.keyStart], '\n') + 1
		if nl := bytes.IndexByte(src[end:], '\n'); nl >= 0 && len(bytes.TrimSpace(src[end:end+nl])) == 0 {
			end += nl + 1
		}
	}
	out := splice(src, start, end, "")
	if !trailing { // prev is last now and had no trailing comma before
		out = splice(out, comma, comma+1, "")
	}
	return out, nil
}

// normalize converts v to the generic form decode produces.
func normalize(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return decode(raw)
}

// verify re-parses the edited document and checks that it differs from the
// original by exactly the requested change, so a scanner mistake can never
// reach a file.
func verify(before any, edited []byte, path []string, value any, deleted bool) error {
	after, err := decode(edited)
	if err != nil {
		return fmt.Errorf("jsonedit: the edited document does not parse: %w", err)
	}
	if !deleted {
		if value, err = normalize(value); err != nil {
			return err
		}
	}
	want, ok := before.(map[string]any)
	if !ok {
		return ErrNotObject
	}
	obj := want
	for _, k := range path[:len(path)-1] {
		next, ok := obj[k].(map[string]any)
		if !ok {
			return fmt.Errorf("jsonedit: %q: %w", k, ErrNotObject)
		}
		obj = next
	}
	if deleted {
		delete(obj, path[len(path)-1])
	} else {
		obj[path[len(path)-1]] = value
	}
	if !reflect.DeepEqual(want, after) {
		return errors.New("jsonedit: the edit would change more than the requested entry; nothing was written")
	}
	return nil
}
