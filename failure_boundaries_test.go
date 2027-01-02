// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package gbl

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type failingError struct{ value any }

func (e *failingError) Error() string { panic(e.value) }

func TestResponseBoundaries(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := &pooledResponseWriter{w: recorder}
	writer.WriteHeader(202)
	writer.Flush()
	if !recorder.Flushed || recorder.Code != 202 {
		t.Fatal("flush lost the pending response status")
	}
	type binary []byte
	data := binary("raw")
	number := 42
	for _, tc := range []struct {
		v           any
		body, media string
	}{
		{nil, "", textPlainCharset},
		{(*failingError)(nil), "", textPlainCharset},
		{&failingError{"failed"}, string(typeRecognitionError), textPlainCharset},
		{errors.New("denied"), "denied", textPlainCharset},
		{&data, "raw", textPlainCharset},
		{&number, "42", textPlainCharset},
		{map[string]int{"x": 1}, `{"x":1}`, applicationJsonCharset},
		{&[]int{2}, "[2]", applicationJsonCharset},
	} {
		b, m := errorWriteback(tc.v)
		if m != tc.media || errorMediaType(tc.v) != m || string(b) != tc.body {
			t.Errorf("%T rendered as %q (%s)", tc.v, b, m)
		}
	}
	for _, op := range []string{"string", "reader", "flush"} {
		rec := httptest.NewRecorder()
		w := &corsResponseWriter{ResponseWriter: rec, policySet: true, allowOrigin: "https://local.invalid", varyFields: []string{"Origin"}}
		w.Header().Add("Access-Control-Allow-Origin", "*")
		if w.Unwrap() != rec || !w.supportsFlush() {
			t.Fatal("lost writer capabilities")
		}
		switch op {
		case "reader":
			if _, err := w.ReadFrom(strings.NewReader("")); err != nil || w.ensured {
				t.Fatal("empty copy committed policy")
			}
			if n, err := w.ReadFrom(strings.NewReader("data")); err != nil || n != 4 {
				t.Fatal(n, err)
			}
		case "string":
			if n, err := w.WriteString("data"); err != nil || n != 4 {
				t.Fatal(n, err)
			}
		case "flush":
			if err := w.FlushError(); err != nil || !rec.Flushed {
				t.Fatal("flush failed", err)
			}
		}
		resp := rec.Result()
		resp.Body.Close()
		if resp.Header.Get("Vary") != "Origin" || resp.Header.Get("Access-Control-Allow-Origin") != w.allowOrigin {
			t.Error(op, resp.Header)
		}
	}
	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Error("abort swallowed")
		}
	}()
	_ = safeErrorMessage(&failingError{http.ErrAbortHandler})
}

func TestHijackLifetime(t *testing.T) {
	reg := newHijackRegistry()
	if c, ok := reg.track(nil); c != nil || ok {
		t.Fatal("nil hijack")
	}
	for _, state := range []string{"client", "shutdown", "late"} {
		a, b := net.Pipe()
		c, ok := reg.track(a)
		if ok != (state != "late") {
			t.Fatal(state, ok)
		}
		switch state {
		case "client":
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
		case "shutdown":
			reg.closeAll()
		}
		if len(reg.connections) != 0 {
			t.Fatal("connection retained")
		}
		_ = b.SetReadDeadline(time.Now().Add(time.Second))
		_, err := b.Read(make([]byte, 1))
		_ = b.Close()
		if !errors.Is(err, io.EOF) {
			t.Fatalf("%s: %v", state, err)
		}
	}
}

type eventLog struct{ events []string }

func (l *eventLog) Info(s string, _ ...any)  { l.events = append(l.events, "I"+s) }
func (l *eventLog) Warn(s string, _ ...any)  { l.events = append(l.events, "W"+s) }
func (l *eventLog) Error(s string, _ ...any) { l.events = append(l.events, "E"+s) }
func (l *eventLog) Print(s string, _ ...any) { l.events = append(l.events, "P"+s) }

type diagnosticSink struct {
	err    error
	closed bool
}

func (s *diagnosticSink) Write(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	return len(p), nil
}
func (s *diagnosticSink) Close() error { s.closed = true; return io.ErrClosedPipe }

func TestDiagnosticBoundaries(t *testing.T) {
	log := new(eventLog)
	d := decorateLogger(log)
	d.Info("1")
	d.Warn("2")
	d.Error("3")
	d.Print("4")
	if strings.Join(log.events, "") != "I1W2E3P4" {
		t.Fatal("logger forwarding")
	}
	if got := newLoggerFailure("warn", &failingError{"sensitive"}).Error(); !strings.Contains(got, "stage=warn") || strings.Contains(got, "sensitive") {
		t.Fatal(got)
	}
	if got := formatPanicValue("a\nb"); strings.ContainsRune(got, '\n') {
		t.Fatal(got)
	}
	if got := formatPanicValue(time.Second); !strings.HasSuffix(got, "value=1s") {
		t.Fatal(got)
	}
	for _, err := range []error{nil, io.ErrShortWrite} {
		sink := &diagnosticSink{err: err}
		want := err
		if want == nil {
			want = io.ErrClosedPipe
		}
		if got := writeLoggerFailureTo(sink, "diag"); got != want || !sink.closed {
			t.Fatal(got, sink.closed)
		}
	}
	const line = "date\t time WARN details ERROR"
	for _, enabled := range []bool{true, false} {
		var out bytes.Buffer
		writer := colorWriter{w: &out, enabled: enabled}
		n, err := writer.Write([]byte(line))
		want := line
		if enabled {
			want = strings.Replace(want, "WARN", ansiYellow+"WARN"+ansiReset, 1)
		}
		if err != nil || n != len(line) || out.String() != want {
			t.Fatal(n, err, out.String())
		}
	}
	if _, _, _, ok := findLevel([]byte("a b c d ERROR")); ok {
		t.Fatal("tinted user text")
	}
}
