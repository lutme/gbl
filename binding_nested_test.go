// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package gbl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNestedBindingSources(t *testing.T) {
	type Child struct {
		ID    int `json:"id"`
		Label string
	}
	type Envelope struct {
		Detail *Child
		Files  []*multipart.FileHeader
		Tags   []string
	}
	e := newEngine()
	defer e.cancelStreams()
	e.registerRoute(methodPost, "/data/{id}", func(v *struct{ Detail *Child }) string {
		if v == nil || v.Detail == nil {
			return "missing"
		}
		return fmt.Sprintf("%d/%s", v.Detail.ID, v.Detail.Label)
	}, []string{"v"})
	e.registerRoute(methodPost, "/files/{id}", func(v Envelope) string {
		if v.Detail == nil || len(v.Files) != 2 {
			return "missing"
		}
		return fmt.Sprintf("%d/%s/%s/%s/%s", v.Detail.ID, v.Detail.Label, strings.Join(v.Tags, ","), v.Files[0].Filename, v.Files[1].Filename)
	}, []string{"v"})
	e.generateRoute()
	check := func(path, media string, b []byte, status int, want string) {
		t.Helper()
		r := httptest.NewRequest("POST", path, bytes.NewReader(b))
		r.Header.Set("Content-Type", media)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		if w.Code != status || status == 200 && w.Body.String() != want {
			t.Errorf("%s got %d %q want %d %q", path, w.Code, w.Body.String(), status, want)
		}
	}
	check("/data/3", "application/json", []byte(`{"detail":{"id":77,"label":"blue"}}`), 200, "3/blue")
	check("/data/4", "application/json", []byte(`{"detail":null}`), 200, "4/")
	check("/data/bad", "application/json", []byte(`{}`), 400, "")
	check("/data/5", "application/x-www-form-urlencoded", []byte("label=blue&id=2"), 200, "5/blue")
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	for _, name := range []string{"a.txt", "b.txt"} {
		f, err := m.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tag := range []string{"a", "b"} {
		if err := m.WriteField("tags", tag); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.WriteField("label", "green"); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	check("/files/6", m.FormDataContentType(), b.Bytes(), 200, "6/green/a,b/a.txt/b.txt")
}

func TestExactRecordListAndDuplicateEnvelopes(t *testing.T) {
	type Record struct {
		Name  string
		Count int
	}
	type Batch struct {
		Rows []Record
		Tail [2]Record
		Data json.RawMessage
	}
	e := newEngine()
	defer e.cancelStreams()
	e.registerRoute(methodPost, "/batch", func(in Batch) string {
		return fmt.Sprintf("%v/%v/%s", in.Rows, in.Tail, in.Data)
	}, []string{"in"})
	e.registerRoute(methodPost, "/rows", func(in []Record) string { return fmt.Sprint(in) }, []string{"in"})
	e.registerRoute(methodPost, "/two", func(v Record, n int) string { return fmt.Sprintf("%s/%d/%d", v.Name, v.Count, n) }, []string{"v", "n"})
	e.generateRoute()
	for _, tc := range []struct {
		path, raw, want string
		code            int
	}{
		{"/rows", `[{"name":"a","count":1},{"name":"b","count":2}]`, "[{a 1} {b 2}]", 200},
		{"/rows", `[]`, "[]", 200},
		{"/rows", `[{"Name":"bad","name":"ok","COUNT":4}]`, "[{ok 0}]", 200},
		{"/rows", `[{"name":"\\","count":2},]`, "", 400},
		{"/batch", `{"rows":[{"name":"a","NAME":"bad"}],"tail":[{"count":3},{"count":4},{"count":5}],"data":{"x":[1]}}`, "[{a 0}]/[{ 3} { 4}]/{\"x\":[1]}", 200},
		{"/two", `{"v":{"name":"one"},"v":{"count":2},"n":8,"n":9}`, "one/2/9", 200},
		{"/two", `{"v":{"name":1},"v":{"name":"two"},"n":9}`, "", 400},
		{"/two", `{"v":{"name":"x"},"n":9,"x":"\u00zz"}`, "", 400},
	} {
		r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.raw))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		if w.Code != tc.code || tc.code == 200 && w.Body.String() != tc.want {
			t.Errorf("%s: got %d %q want %d %q", tc.raw, w.Code, w.Body.String(), tc.code, tc.want)
		}
	}
}
