package catalogjson

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type testRecord struct {
	Status   string
	Files    map[string]string `json:"files"`
	Metadata json.RawMessage   `json:"metadata"`
}
type testCatalog struct {
	Complete *bool
	Records  []testRecord `json:"records"`
}

func TestDuplicateMembers(t *testing.T) {
	for _, data := range []string{
		`{"Complete":false,"Complete":true}`,
		`{"Complete":true,"complete":false}`,
		`{"complete":false,"Complete":true}`,
		`{"Complete":true,"Complete":true}`,
		`{"Complete":false,"Com\u0070lete":true}`,
		`{"records":[],"RECORDS":[]}`,
		`{"records":[{"Status":"unsupported","status":"supported"}]}`,
		`{"records":[{"Status":"unsupported","ſtatus":"supported"}]}`,
		`{"records":[{"files":{"regular":"variable.ttf","reg\u0075lar":"static.ttf"}}]}`,
		`{"records":[{"metadata":{"nested":[{"axes":[],"axes":null}]}}]}`,
		`{"unknown":{"nested":{"x":1,"x":2}}}`,
	} {
		t.Run(data, func(t *testing.T) {
			var got testCatalog
			err := Unmarshal([]byte(data), &got)
			if err == nil || !strings.Contains(err.Error(), "duplicate JSON field") {
				t.Fatalf("accepted duplicate members: %v", err)
			}
		})
	}
}

func TestDistinctMembersAndRecords(t *testing.T) {
	for _, data := range []string{
		`{"complete":true,"RECORDS":[{"ſtatus":"supported"}]}`,
		`{"records":[{"Status":"supported"},{"Status":"supported"}]}`,
		`{"records":[{"files":{"Case":"one","case":"two"}}]}`,
		`{"unknown":{"Case":1,"case":2},"Unknown":1e1000}`,
		`{"records":[{"metadata":[{"x":1},{"x":2}]}]}`,
		`{"unknown":"{\"x\":1,\"x\":2}"}`,
		`null`,
	} {
		var got testCatalog
		if err := Unmarshal([]byte(data), &got); err != nil {
			t.Fatalf("rejected valid metadata %s: %v", data, err)
		}
	}
}

func TestJSONErrorsPreserved(t *testing.T) {
	var got testCatalog
	var syntax *json.SyntaxError
	if err := Unmarshal([]byte(`{"Complete":`), &got); !errors.As(err, &syntax) {
		t.Fatalf("lost syntax error: %v", err)
	}
	var typeError *json.UnmarshalTypeError
	if err := Unmarshal([]byte(`{"Complete":"true"}`), &got); !errors.As(err, &typeError) {
		t.Fatalf("lost type error: %v", err)
	}
	for _, data := range []string{`{} {}`, strings.Repeat("[", 10001) + strings.Repeat("]", 10001)} {
		if err := Unmarshal([]byte(data), &got); err == nil {
			t.Fatalf("lost syntax/depth validation")
		}
	}
}

func FuzzCatalogJSON(f *testing.F) {
	for _, data := range []string{`{}`, `{"Complete":false,"complete":true}`, `{"records":[{"files":{"regular":"f.ttf"}}]}`, `{"unknown":{"a":[1,null,true]}}`} {
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data string) {
		var got testCatalog
		if err := Unmarshal([]byte(data), &got); err == nil && !json.Valid([]byte(data)) {
			t.Fatal("accepted invalid JSON")
		}
	})
}
