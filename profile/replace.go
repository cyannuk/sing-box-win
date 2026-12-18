package profile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"

	"github.com/cyannuk/sing-box-win/importer"
)

// Node is a server defined in a profile: an outbound or an endpoint that a
// share link can replace.
type Node struct {
	Tag      string
	Type     string
	Endpoint bool
	// Included is set when the node comes from an {"$include": ...} file
	// rather than the profile itself; such nodes are not replaced.
	Included bool
}

// serviceTypes are outbounds that are not servers.
var serviceTypes = map[string]bool{
	"direct": true, "block": true, "dns": true, "selector": true, "urltest": true,
}

// Nodes lists the replaceable nodes of a profile: raw is the stored content,
// resolved the same content with includes expanded.
func Nodes(raw, resolved []byte) ([]Node, error) {
	inline, err := profileNodes(raw)
	if err != nil {
		return nil, err
	}
	all, err := profileNodes(resolved)
	if err != nil {
		return nil, err
	}
	own := make(map[string]bool, len(inline))
	for _, n := range inline {
		own[n.tag()] = true
	}
	nodes := make([]Node, 0, len(all))
	for _, n := range all {
		node := n.Node
		node.Included = !own[n.tag()]
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// ReplaceNode replaces the outbound or endpoint tag in content with node,
// keeping the tag and the dial fields (detour, domain_resolver,
// bind_interface...) of the old one. Only that object is rewritten: the rest
// of the file, comments and formatting included, stays as it was. A node of
// the other kind moves between "outbounds" and "endpoints".
func ReplaceNode(content []byte, tag string, node importer.Node) ([]byte, error) {
	if len(node.CertSHA256) > 0 {
		return nil, errors.New("pcs pins are not resolved (see importer.ResolvePins)")
	}
	root, err := parseJSON(content)
	if err != nil {
		return nil, err
	}
	nodes, err := rootNodes(root)
	if err != nil {
		return nil, err
	}
	var old *located
	for i := range nodes {
		if nodes[i].Tag == tag {
			old = &nodes[i]
			break
		}
	}
	if old == nil {
		return nil, fmt.Errorf("outbound %q is not defined in the profile itself (it may come from $include)", tag)
	}
	if serviceTypes[old.Type] {
		return nil, fmt.Errorf("outbound %q of type %s cannot be replaced", tag, old.Type)
	}

	// Numbers stay sing's json.Number (written back by its encoder in
	// formatObject): float64 would round integers beyond 2^53.
	var oldValues map[string]any
	decoder := sjson.NewDecoderContext(context.Background(), bytes.NewReader(content[old.value.start:old.value.end]))
	decoder.UseNumber()
	if err := decoder.Decode(&oldValues); err != nil {
		return nil, err
	}
	values := make(map[string]any, len(node.Options)+4)
	for key, value := range node.Options {
		values[key] = value
	}
	for _, key := range dialFields() {
		if value, ok := oldValues[key]; ok {
			values[key] = value
		}
	}
	values["tag"] = tag

	base, unit := indentation(content, old.value)
	text, err := formatObject(values, base, unit)
	if err != nil {
		return nil, err
	}

	if node.Endpoint == old.Endpoint {
		return splice(content, edit{old.value.start, old.value.end, text}), nil
	}

	// The node changes kind: remove it from its array, append it to the other.
	edits := []edit{removal(old.array, old.index)}
	targetKey := "outbounds"
	if node.Endpoint {
		targetKey = "endpoints"
	}
	if target := root.member(targetKey); target != nil {
		if target.kind != '[' {
			return nil, fmt.Errorf("%s is not an array", targetKey)
		}
		edits = append(edits, appendElement(content, target, text, base))
	} else {
		// No such array yet: add it right after the one the node leaves.
		sourceKey := "outbounds"
		if old.Endpoint {
			sourceKey = "endpoints"
		}
		member := root.memberEntry(sourceKey)
		keyIndent := lineIndent(content, member.keyStart)
		insert := ",\n" + keyIndent + `"` + targetKey + `": [` + "\n" + base + text + "\n" + keyIndent + "]"
		edits = append(edits, edit{member.value.end, member.value.end, insert})
	}
	return splice(content, edits...), nil
}

// --- nodes in the parsed profile ---------------------------------------------

type located struct {
	Node
	value *jsonValue // the object
	array *jsonValue // "outbounds" or "endpoints"
	index int
}

func (l located) tag() string {
	if l.Endpoint {
		return "endpoint/" + l.Tag
	}
	return l.Tag
}

func profileNodes(content []byte) ([]located, error) {
	root, err := parseJSON(content)
	if err != nil {
		return nil, err
	}
	nodes, err := rootNodes(root)
	if err != nil {
		return nil, err
	}
	result := nodes[:0]
	for _, n := range nodes {
		if !serviceTypes[n.Type] {
			result = append(result, n)
		}
	}
	return result, nil
}

func rootNodes(root *jsonValue) ([]located, error) {
	if root.kind != '{' {
		return nil, errors.New("profile is not a JSON object")
	}
	var nodes []located
	for _, key := range []string{"outbounds", "endpoints"} {
		array := root.member(key)
		if array == nil || array.kind != '[' {
			continue // absent, or a whole-array $include
		}
		for i, element := range array.elems {
			if element.kind != '{' {
				continue
			}
			tag, typ := element.member("tag"), element.member("type")
			if tag == nil || tag.kind != '"' || typ == nil || typ.kind != '"' {
				continue // e.g. an {"$include": ...} placeholder
			}
			nodes = append(nodes, located{
				Node:  Node{Tag: tag.str, Type: typ.str, Endpoint: key == "endpoints"},
				value: element, array: array, index: i,
			})
		}
	}
	return nodes, nil
}

// dialFields are the JSON names of option.DialerOptions: settings of how to
// reach a server rather than of the server itself.
func dialFields() []string {
	var names []string
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			if field.Anonymous && field.Type.Kind() == reflect.Struct {
				walk(field.Type)
				continue
			}
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name != "" && name != "-" {
				names = append(names, name)
			}
		}
	}
	walk(reflect.TypeOf(option.DialerOptions{}))
	return names
}

// --- text edits --------------------------------------------------------------

type edit struct {
	start, end int
	text       string
}

// splice applies edits; inserted text takes the file's line endings, so a
// CRLF file stays CRLF.
func splice(content []byte, edits ...edit) []byte {
	crlf := bytes.Contains(content, []byte("\r\n"))
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	result := append([]byte(nil), content...)
	for _, e := range edits {
		text := e.text
		if crlf {
			text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
		}
		result = append(result[:e.start], append([]byte(text), result[e.end:]...)...)
	}
	return result
}

// removal deletes element i of array together with one separating comma.
func removal(array *jsonValue, i int) edit {
	elems := array.elems
	switch {
	case i+1 < len(elems):
		return edit{elems[i].start, elems[i+1].start, ""}
	case i > 0:
		return edit{elems[i-1].end, elems[i].end, ""}
	default:
		return edit{array.start + 1, array.end - 1, ""}
	}
}

func appendElement(content []byte, array *jsonValue, text, fallbackIndent string) edit {
	if n := len(array.elems); n > 0 {
		last := array.elems[n-1]
		return edit{last.end, last.end, ",\n" + lineIndent(content, last.start) + text}
	}
	closing := lineIndent(content, array.start)
	return edit{array.start + 1, array.end - 1, "\n" + fallbackIndent + text + "\n" + closing}
}

// indentation returns the indent of the line holding object and the unit
// its members are indented by.
func indentation(content []byte, object *jsonValue) (base, unit string) {
	base = lineIndent(content, object.start)
	unit = "  "
	if len(object.members) > 0 {
		key := object.members[0].keyStart
		if inner := lineIndent(content, key); isLineStart(content, key) && strings.HasPrefix(inner, base) && len(inner) > len(base) {
			unit = inner[len(base):]
		}
	}
	return base, unit
}

func lineIndent(content []byte, pos int) string {
	start := bytes.LastIndexByte(content[:pos], '\n') + 1
	end := start
	for end < len(content) && (content[end] == ' ' || content[end] == '\t') {
		end++
	}
	return string(content[start:end])
}

func isLineStart(content []byte, pos int) bool {
	start := bytes.LastIndexByte(content[:pos], '\n') + 1
	return strings.TrimLeft(string(content[start:pos]), " \t") == ""
}

// formatObject writes values as an indented object; type and tag come first,
// then server and server_port, then the rest by name.
func formatObject(values map[string]any, base, unit string) (string, error) {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	rank := map[string]int{"type": 0, "tag": 1, "server": 2, "server_port": 3}
	sort.Slice(keys, func(i, j int) bool {
		ri, iok := rank[keys[i]]
		rj, jok := rank[keys[j]]
		switch {
		case iok && jok:
			return ri < rj
		case iok != jok:
			return iok
		}
		return keys[i] < keys[j]
	})
	var b strings.Builder
	b.WriteString("{\n")
	for i, key := range keys {
		var raw, buf bytes.Buffer
		encoder := sjson.NewEncoder(&raw) // knows sing's json.Number
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(values[key]); err != nil {
			return "", fmt.Errorf("%s: %w", key, err)
		}
		if err := json.Indent(&buf, raw.Bytes(), base+unit, unit); err != nil {
			return "", fmt.Errorf("%s: %w", key, err)
		}
		name, _ := json.Marshal(key)
		b.WriteString(base + unit + string(name) + ": " + strings.TrimSuffix(buf.String(), "\n"))
		if i < len(keys)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString(base + "}")
	return b.String(), nil
}

// --- a JSON parser that keeps positions --------------------------------------
//
// It accepts what sing-box accepts in a profile: // /* */ # comments and
// trailing commas.

type jsonValue struct {
	start, end int  // byte span of the value
	kind       byte // '{', '[', '"', or 'x' for numbers, true, false, null
	members    []jsonMember
	elems      []*jsonValue
	str        string // decoded, for strings
}

type jsonMember struct {
	key      string
	keyStart int
	value    *jsonValue
}

func (v *jsonValue) member(key string) *jsonValue {
	if m := v.memberEntry(key); m != nil {
		return m.value
	}
	return nil
}

func (v *jsonValue) memberEntry(key string) *jsonMember {
	for i := len(v.members) - 1; i >= 0; i-- { // the last duplicate wins
		if v.members[i].key == key {
			return &v.members[i]
		}
	}
	return nil
}

type jsonParser struct {
	data []byte
	pos  int
}

func parseJSON(content []byte) (*jsonValue, error) {
	p := &jsonParser{data: content}
	if bytes.HasPrefix(content, []byte("\ufeff")) {
		p.pos = 3
	}
	value, err := p.value(0)
	if err != nil {
		return nil, err
	}
	if p.skip(); p.pos != len(p.data) {
		return nil, p.errorf("unexpected data after the top-level value")
	}
	return value, nil
}

func (p *jsonParser) errorf(format string, args ...any) error {
	line := bytes.Count(p.data[:p.pos], []byte("\n")) + 1
	return fmt.Errorf("line %d: %s", line, fmt.Sprintf(format, args...))
}

// skip moves past whitespace and comments.
func (p *jsonParser) skip() {
	for p.pos < len(p.data) {
		switch c := p.data[p.pos]; {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			p.pos++
		case c == '#' || bytes.HasPrefix(p.data[p.pos:], []byte("//")):
			if end := bytes.IndexByte(p.data[p.pos:], '\n'); end >= 0 {
				p.pos += end + 1
			} else {
				p.pos = len(p.data)
			}
		case bytes.HasPrefix(p.data[p.pos:], []byte("/*")):
			if end := bytes.Index(p.data[p.pos+2:], []byte("*/")); end >= 0 {
				p.pos += end + 4
			} else {
				p.pos = len(p.data)
			}
		default:
			return
		}
	}
}

func (p *jsonParser) value(depth int) (*jsonValue, error) {
	if depth > 128 {
		return nil, p.errorf("nesting too deep")
	}
	p.skip()
	if p.pos >= len(p.data) {
		return nil, p.errorf("unexpected end of JSON")
	}
	switch p.data[p.pos] {
	case '{':
		return p.object(depth)
	case '[':
		return p.array(depth)
	case '"':
		return p.string()
	default:
		start := p.pos
		for p.pos < len(p.data) && !strings.ContainsRune(" \t\r\n,:]}/#", rune(p.data[p.pos])) {
			p.pos++
		}
		if p.pos == start {
			return nil, p.errorf("unexpected %q", p.data[p.pos])
		}
		return &jsonValue{start: start, end: p.pos, kind: 'x'}, nil
	}
}

func (p *jsonParser) string() (*jsonValue, error) {
	start := p.pos
	for p.pos++; p.pos < len(p.data); p.pos++ {
		switch p.data[p.pos] {
		case '\\':
			p.pos++
		case '"':
			p.pos++
			var s string
			if err := json.Unmarshal(p.data[start:p.pos], &s); err != nil {
				return nil, p.errorf("invalid string: %v", err)
			}
			return &jsonValue{start: start, end: p.pos, kind: '"', str: s}, nil
		}
	}
	return nil, p.errorf("unterminated string")
}

func (p *jsonParser) object(depth int) (*jsonValue, error) {
	v := &jsonValue{start: p.pos, kind: '{'}
	p.pos++
	for {
		p.skip()
		if p.pos < len(p.data) && p.data[p.pos] == '}' {
			p.pos++
			v.end = p.pos
			return v, nil
		}
		if p.pos >= len(p.data) || p.data[p.pos] != '"' {
			return nil, p.errorf("object key expected")
		}
		key, err := p.string()
		if err != nil {
			return nil, err
		}
		p.skip()
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return nil, p.errorf("':' expected")
		}
		p.pos++
		value, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		v.members = append(v.members, jsonMember{key: key.str, keyStart: key.start, value: value})
		if err := p.separator('}'); err != nil {
			return nil, err
		}
	}
}

func (p *jsonParser) array(depth int) (*jsonValue, error) {
	v := &jsonValue{start: p.pos, kind: '['}
	p.pos++
	for {
		p.skip()
		if p.pos < len(p.data) && p.data[p.pos] == ']' {
			p.pos++
			v.end = p.pos
			return v, nil
		}
		value, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		v.elems = append(v.elems, value)
		if err := p.separator(']'); err != nil {
			return nil, err
		}
	}
}

// separator consumes the comma after a member or element; the closing
// bracket itself is left for the caller.
func (p *jsonParser) separator(closing byte) error {
	p.skip()
	if p.pos >= len(p.data) {
		return p.errorf("unexpected end of JSON")
	}
	switch p.data[p.pos] {
	case ',':
		p.pos++
		return nil
	case closing:
		return nil
	}
	return p.errorf("',' or '%c' expected", closing)
}
