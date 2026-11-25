package output

import (
	"bytes"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	in := "web\x1b[31m-01\x07‮​txt\tx\ny"
	if got := Clean(in); got != "web[31m-01txt x y" {
		t.Fatalf("Clean = %q", got)
	}
}

func TestYAMLKeepsOrderAndStrings(t *testing.T) {
	var buf bytes.Buffer
	doc := `{"z":"1.220000","a":{"yes":"no","n":3,"f":1.5},"list":[true,null],"id":"0123"}`
	if err := WriteYAML(&buf, []byte(doc)); err != nil {
		t.Fatal(err)
	}
	want := "z: \"1.220000\"\na:\n  \"yes\": \"no\"\n  \"n\": 3\n  f: 1.5\nlist:\n  - true\n  - null\nid: \"0123\"\n"
	if buf.String() != want {
		t.Fatalf("yaml:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestTableStripsControlCharacters(t *testing.T) {
	var buf bytes.Buffer
	p := Printer{Out: &buf, Format: Table}
	doc := `{"data":[{"id":"1","hostname":"evil\u001b]0;pwned\u0007","price":{"hourly":"1.22"}},{"id":"2","hostname":null,"price":{}}],"next_cursor":null}`
	if err := p.Raw([]byte(doc), Cols("ID=id", "HOSTNAME=hostname", "HOURLY=price.hourly")); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.ContainsAny(out, "\x1b\x07") {
		t.Fatalf("control characters left: %q", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "ID") || !strings.Contains(lines[1], "1.22") || !strings.Contains(lines[2], "-") {
		t.Fatalf("table:\n%s", out)
	}
}

func TestJSONIsTheSameDocument(t *testing.T) {
	var buf bytes.Buffer
	p := Printer{Out: &buf, Format: JSON}
	if err := p.Raw([]byte(`{"total":"10.50","n":1}`), nil); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "{\n  \"total\": \"10.50\",\n  \"n\": 1\n}\n" {
		t.Fatalf("json: %q", buf.String())
	}
}

func TestFields(t *testing.T) {
	var buf bytes.Buffer
	WriteFields(&buf, map[string]any{"created_at": "t", "hostname": "web", "id": "1", "price": map[string]any{"hourly": "1"}})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if !strings.HasPrefix(lines[0], "ID") || !strings.HasPrefix(lines[1], "HOSTNAME") || !strings.HasPrefix(lines[len(lines)-1], "CREATED_AT") || !strings.Contains(buf.String(), "PRICE.HOURLY") {
		t.Fatalf("fields:\n%s", buf.String())
	}
}
