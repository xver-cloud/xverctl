// Package output prints what the API answered as a table, JSON or YAML. JSON and YAML keep the shape
// of the API; tables are for people and strip control characters from what customers named.
package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"gopkg.in/yaml.v3"
)

// Formats of output.
const (
	Table = "table"
	JSON  = "json"
	YAML  = "yaml"
)

// ValidFormat reports whether f is a known format.
func ValidFormat(f string) error {
	switch f {
	case Table, JSON, YAML:
		return nil
	}
	return fmt.Errorf("unknown output format %q (use table, json or yaml)", f)
}

// Column is one column of a table: a header and a dotted path into each item.
type Column struct {
	Header string
	Path   string
}

// Cols makes columns from "HEADER=path" pairs.
func Cols(spec ...string) []Column {
	out := make([]Column, 0, len(spec))
	for _, s := range spec {
		h, p, _ := strings.Cut(s, "=")
		out = append(out, Column{Header: h, Path: p})
	}
	return out
}

// Printer writes results.
type Printer struct {
	Out    io.Writer
	Format string
}

// Raw prints a JSON document in the chosen format. columns are used for a list in table format;
// without columns, a list or an object is shown field by field.
func (p *Printer) Raw(doc []byte, columns []Column) error {
	switch p.Format {
	case JSON:
		return WriteJSON(p.Out, doc)
	case YAML:
		return WriteYAML(p.Out, doc)
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("the API answered with something that is not JSON: %w", err)
	}
	if m, ok := v.(map[string]any); ok {
		if data, ok := m["data"].([]any); ok && columns != nil {
			return WriteTable(p.Out, columns, data)
		}
		return WriteFields(p.Out, m)
	}
	if list, ok := v.([]any); ok && columns != nil {
		return WriteTable(p.Out, columns, list)
	}
	_, err := fmt.Fprintln(p.Out, Clean(Scalar(v)))
	return err
}

// WriteJSON prints doc indented, as one JSON document.
func WriteJSON(w io.Writer, doc []byte) error {
	var buf bytes.Buffer
	if err := json.Indent(&buf, bytes.TrimSpace(doc), "", "  "); err != nil {
		return fmt.Errorf("the API answered with something that is not JSON: %w", err)
	}
	buf.WriteByte('\n')
	_, err := w.Write(buf.Bytes())
	return err
}

// WriteYAML prints doc as YAML, keeping the order of the fields.
func WriteYAML(w io.Writer, doc []byte) error {
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	node, err := yamlNode(dec)
	if err != nil {
		return fmt.Errorf("the API answered with something that is not JSON: %w", err)
	}
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	if err := enc.Encode(node); err != nil {
		return err
	}
	return enc.Close()
}

func yamlNode(dec *json.Decoder) (*yaml.Node, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := k.(string)
				v, err := yamlNode(dec)
				if err != nil {
					return nil, err
				}
				n.Content = append(n.Content, strNode(key), v)
			}
			_, err := dec.Token()
			return n, err
		case '[':
			n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			for dec.More() {
				v, err := yamlNode(dec)
				if err != nil {
					return nil, err
				}
				n.Content = append(n.Content, v)
			}
			_, err := dec.Token()
			return n, err
		}
	case string:
		// Money and IDs stay strings, quoted when YAML would read them as something else.
		return strNode(t), nil
	case json.Number:
		tag := "!!int"
		if strings.ContainsAny(string(t), ".eE") {
			tag = "!!float"
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: string(t)}, nil
	case bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(t)}, nil
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
	return nil, fmt.Errorf("unexpected JSON token %v", tok)
}

// yaml11Words are read as booleans by YAML 1.1 parsers, so they are always quoted.
var yaml11Words = map[string]bool{"y": true, "n": true, "yes": true, "no": true, "on": true, "off": true, "true": true, "false": true}

func strNode(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if yaml11Words[strings.ToLower(s)] {
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}

// Lookup follows a dotted path into decoded JSON.
func Lookup(v any, path string) any {
	if path == "" {
		return v
	}
	for _, part := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[part]
	}
	return v
}

// Scalar shows one value in a cell.
func Scalar(v any) string {
	switch t := v.(type) {
	case nil:
		return "-"
	case string:
		if t == "" {
			return "-"
		}
		return t
	case bool:
		if t {
			return "yes"
		}
		return "no"
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case []any:
		if len(t) == 0 {
			return "-"
		}
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = Scalar(x)
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		b, _ := json.Marshal(t)
		return string(b)
	}
	return fmt.Sprint(v)
}

// Clean removes control characters and other invisible format characters, so that a name chosen by
// someone cannot move the cursor, recolour the terminal or hide text.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
}

// WriteTable prints items under columns.
func WriteTable(w io.Writer, columns []Column, items []any) error {
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	headers := make([]string, len(columns))
	for i, c := range columns {
		headers[i] = c.Header
	}
	fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, item := range items {
		cells := make([]string, len(columns))
		for i, c := range columns {
			cells[i] = Clean(Scalar(Lookup(item, c.Path)))
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	return tw.Flush()
}

// WriteFields prints an object one field per line, nested objects with dotted names.
func WriteFields(w io.Writer, m map[string]any) error {
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	var rows [][2]string
	flatten("", m, &rows)
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\n", strings.ToUpper(r[0]), Clean(r[1]))
	}
	return tw.Flush()
}

func flatten(prefix string, m map[string]any, rows *[][2]string) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		return fieldRank(keys[i]) < fieldRank(keys[j]) || fieldRank(keys[i]) == fieldRank(keys[j]) && keys[i] < keys[j]
	})
	for _, k := range keys {
		name := k
		if prefix != "" {
			name = prefix + "." + k
		}
		if sub, ok := m[k].(map[string]any); ok && len(sub) > 0 {
			flatten(name, sub, rows)
			continue
		}
		*rows = append(*rows, [2]string{name, Scalar(m[k])})
	}
}

// fieldRank puts the fields people look for first at the top.
func fieldRank(k string) int {
	switch k {
	case "id":
		return 0
	case "name", "hostname", "slug":
		return 1
	case "status", "kind":
		return 2
	case "created_at", "updated_at", "finished_at":
		return 9
	}
	return 5
}
