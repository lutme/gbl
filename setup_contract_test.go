// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package gbl

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAssemblyInputs(t *testing.T) {
	// The exported setters are single-use. Keep this test synchronous and
	// restore both the engine and the shared upload limits before returning.
	old := defaultEngine
	body, memory, upload := maxBodySize.Load(), maxFileMemory.Load(), maxUploadFileSize.Load()
	e := newEngine()
	defaultEngine = e
	defer func() {
		e.cancelStreams()
		defaultEngine = old
		maxBodySize.Store(body)
		maxFileMemory.Store(memory)
		maxUploadFileSize.Store(upload)
	}()
	log := new(eventLog)
	SetLogger(log)
	Print("probe")
	if len(log.events) == 0 {
		t.Fatal("missing banner")
	}
	cfg := &Config{Port: "0"}
	SetConfig(cfg)
	cfg.Port = "12345"
	if e.cfg.Port != "0" {
		t.Fatal("config mutated")
	}
	SetMaxBodySize(64)
	SetMaxUploadFileSize(32)
	SetMaxFileSize(8)
	if maxBodySize.Load() != 64 || maxFileMemory.Load() != 8 || maxUploadFileSize.Load() != 32 {
		t.Fatal("limits changed")
	}
	EnableClientHeaders()
	SetCompress(DefaultCompression)
	SetCorsConfig(&CorsConfig{AllowedOrigins: []string{"https://app.test"}, AllowedMethods: []string{"POST"}})
	// A custom renderer receives both application panics and size errors.
	RegisterPanicProcessor(func(v any) (any, HTTPStatus) {
		if halt, ok := v.(responseAbort); ok {
			return halt.body, HTTPStatus(halt.status)
		}
		return "handled", 409
	})
	hits := 0
	Use(func(c *Context) { hits++; c.Next() })
	RegisterRoutes([]Route{{Method: "POST", Path: "/panic", Handler: func(name string) string { panic(name) }, ParamNames: []string{"name"}}})
	e.generateRoute()
	for _, tc := range []struct {
		value  string
		status int
	}{{"a", 409}, {strings.Repeat("a", 80), 413}} {
		r := httptest.NewRequest("POST", "/panic", strings.NewReader("name="+tc.value))
		r.Header.Set("Content-Type", xWwwFormUrlencoded)
		r.Header.Set("Origin", "https://app.test")
		w := httptest.NewRecorder()
		e.buildHandler().ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Access-Control-Allow-Origin") != "https://app.test" || tc.status == 409 && w.Body.String() != "handled" {
			t.Fatalf("status=%d body=%q policy=%v", w.Code, w.Body.String(), w.Header())
		}
	}
	if hits == 0 || !e.clientHeaders {
		t.Fatal("assembly ignored")
	}
	for _, invalid := range []func(){func() { SetConfig(cfg) }, func() { SetMaxBodySize(128) }, func() { SetMaxUploadFileSize(128) }, func() { SetMaxFileSize(128) }, func() { SetLogger(log) }} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("duplicate setter accepted")
				}
			}()
			invalid()
		}()
	}
	if maxBodySize.Load() != 64 || maxFileMemory.Load() != 8 || maxUploadFileSize.Load() != 32 {
		t.Fatal("duplicate setter changed limits")
	}
}
