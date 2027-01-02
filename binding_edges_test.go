// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package gbl

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type checkedRecord struct{ Value int }

func (v *checkedRecord) Validate() error {
	if v.Value < 1 {
		return errors.New("value required")
	}
	return nil
}

func TestValidationReceiversAndRecursiveLeaves(t *testing.T) {
	type Filter struct {
		Key  string
		Next *Filter
	}
	e := newEngine()
	defer e.cancelStreams()
	e.registerRoute(methodGet, "/filter", func(f *Filter) string {
		if f == nil {
			return "none"
		}
		if f.Next != nil {
			return "unexpected recursion"
		}
		return f.Key
	}, []string{"f"})
	calls := 0
	e.registerRoute(methodPost, "/value", func(v checkedRecord) string { calls++; return "ok" }, []string{"v"})
	e.registerRoute(methodPost, "/ptr", func(v *checkedRecord) string { calls++; return "ok" }, []string{"v"})
	e.generateRoute()
	for _, tc := range []struct{ path, want string }{{"/filter", "none"}, {"/filter?f=ignored", "none"}, {"/filter?key=present", "present"}} {
		w := httptest.NewRecorder()
		e.ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		if w.Code != 200 || w.Body.String() != tc.want {
			t.Error(tc.path, w.Code, w.Body.String())
		}
	}
	for _, path := range []string{"/value", "/ptr"} {
		for text, code := range map[string]int{`{"value":0}`: 400, `{"value":1}`: 200} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", path, strings.NewReader(text))
			r.Header.Set("Content-Type", applicationJson)
			e.ServeHTTP(w, r)
			if w.Code != code {
				t.Error(path, text, w.Code)
			}
		}
	}
	if calls != 2 {
		t.Fatalf("handler called %d times", calls)
	}
}

func TestExactLookupAndPromotedCollisions(t *testing.T) {
	for _, keys := range [][]string{{"id", "role"}, {"id", "role", "a", "b", "c", "d", "e", "f", "g"}} {
		out := make(map[string]json.RawMessage)
		dup, err := decodeJSONFieldsIntoState([]byte(`{"\u0069d":1,"id":2,"ID":3,"r\u006fle":"x","\u0058":0}`), keys, buildJSONKeyTable(keys), out)
		if err != nil || len(out) != 2 || string(out["role"]) != `"x"` || len(dup["id"]) != 2 || string(dup["id"][1]) != "2" {
			t.Fatal(out, dup, err)
		}
	}
	type User struct{ ID int }
	typ := reflect.TypeFor[User]()
	fields := []bindFieldCandidate{{name: "id", path: "A.ID", tagged: true}, {name: "id", path: "B.ID"}}
	if err := resolvePromotedBindFields(typ, fields); err != nil {
		t.Fatal(err)
	}
	fields[1].tagged = true
	for _, name := range []string{"id", "ID"} {
		fields[1].name = name
		err := resolvePromotedBindFields(typ, fields)
		if err == nil || !strings.Contains(err.Error(), "A.ID") || !strings.Contains(err.Error(), "B.ID") {
			t.Error(err)
		}
	}
	type List struct{ Rows []struct{ Count int } }
	got := postJSON(t, false, "/list", "/list", []string{"list"}, func(list List) int {
		if len(list.Rows) != 2 {
			return -1
		}
		return list.Rows[0].Count + list.Rows[1].Count
	}, map[string]any{"rows": []any{map[string]int{"count": 4}, map[string]int{"count": 7}}})
	if got != "11" {
		t.Fatal(got)
	}
}
