package claude

// An order-keeping JSON object, so enroll can change its own entries in ~/.claude/settings.json
// and leave every other key where the developer put it. encoding/json's map would sort the keys
// on every write; this keeps them in file order and keeps every untouched value's own bytes.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// object is a JSON object whose keys stay in the order they were read or added.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

func newObject() *object { return &object{vals: map[string]json.RawMessage{}} }

// parseObject reads one JSON object. Empty input is an empty object (a settings file that does
// not exist yet); anything but an object is an error, and nothing is written on an error.
func parseObject(raw []byte) (*object, error) {
	o := newObject()
	if len(bytes.TrimSpace(raw)) == 0 {
		return o, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("not a JSON object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("object key is not a string")
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		o.set(key, v)
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("data after the JSON object")
	}
	return o, nil
}

// objectAt reads the object under key; a missing key or a non-object value is an empty object.
func (o *object) objectAt(key string) *object {
	raw, ok := o.vals[key]
	if !ok {
		return newObject()
	}
	sub, err := parseObject(raw)
	if err != nil {
		return newObject()
	}
	return sub
}

func (o *object) has(key string) bool { _, ok := o.vals[key]; return ok }

func (o *object) get(key string) (json.RawMessage, bool) {
	v, ok := o.vals[key]
	return v, ok
}

// set keeps an existing key in its place and adds a new one at the end.
func (o *object) set(key string, v json.RawMessage) {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = v
}

func (o *object) setObject(key string, sub *object) { o.set(key, sub.compact()) }

func (o *object) del(key string) {
	if _, ok := o.vals[key]; !ok {
		return
	}
	delete(o.vals, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

func (o *object) empty() bool { return len(o.keys) == 0 }

// compact encodes the object on one line, keys in order.
func (o *object) compact() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(encode(k))
		b.WriteByte(':')
		b.Write(o.vals[k])
	}
	b.WriteByte('}')
	return b.Bytes()
}

// render writes the document back: keys in order, indented with indent, one trailing newline.
// Only the values named in fresh are re-indented; every other value is written with exactly the
// bytes it was read with, so a key enroll does not own looks the same after the write. crlf
// keeps a file that used Windows line endings on them.
func (o *object) render(indent string, fresh map[string]bool, crlf bool) ([]byte, error) {
	var out bytes.Buffer
	if o.empty() {
		out.WriteString("{}\n")
	} else {
		out.WriteString("{\n")
		for i, k := range o.keys {
			out.WriteString(indent)
			out.Write(encode(k))
			out.WriteString(": ")
			if fresh[k] {
				if err := json.Indent(&out, o.vals[k], indent, indent); err != nil {
					return nil, fmt.Errorf("encode settings.json: %w", err)
				}
			} else {
				out.Write(o.vals[k])
			}
			if i < len(o.keys)-1 {
				out.WriteByte(',')
			}
			out.WriteByte('\n')
		}
		out.WriteString("}\n")
	}
	// JSON strings hold no raw newline, so line endings can be normalized safely.
	b := bytes.ReplaceAll(out.Bytes(), []byte("\r\n"), []byte("\n"))
	if crlf {
		b = bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))
	}
	return b, nil
}

// encode is json.Marshal without HTML escaping: a hook URL keeps its & as &, not &.
func encode(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(b.Bytes(), "\n")
}

// indentOf finds the indent unit a settings file already uses (the leading spaces or tab of its
// first indented line), so a write does not reformat the whole file; two spaces otherwise.
func indentOf(raw []byte) string {
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed != line && trimmed != "" && trimmed != "\r" {
			return line[:len(line)-len(trimmed)]
		}
	}
	return "  "
}

// sameJSON reports whether two documents are the same JSON in the same key order, whatever the
// whitespace: then --remove can write the developer's original bytes back exactly.
func sameJSON(a, b []byte) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return false
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

// asString is a raw JSON value as Go text: a JSON string unquoted, anything else as written.
func asString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}
