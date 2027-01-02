// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package gbl

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDispatchBoundaries(t *testing.T) {
	e := newEngine()
	defer e.cancelStreams()
	e.registerRoute(methodGet, "/key/{a}/{b}/{c}/{d}/{p}", func(c *Context) string {
		return c.PathParam("p") + "/" + c.PathParam("a") + "/" + c.PathParam("absent")
	}, []string{"c"})
	e.registerRoute(methodGet, "/abort", func(c *Context, w http.ResponseWriter) {
		w.WriteHeader(202)
		c.AbortWithStatusString(409, "discard")
	}, []string{"c", "w"})
	e.registerRoute(methodGet, "/float", func() map[string]float64 { return map[string]float64{"x": math.NaN()} }, nil)
	e.registerRoute(methodGet, "/events", func(stream SSEWriter) {
		if err := stream.Send("ready"); err != nil {
			t.Error(err)
		}
	}, []string{"stream"})
	e.generateRoute()
	for _, tc := range []struct {
		method, path string
		code         int
		body         string
	}{
		{"GET", "/key/a/b/c/d/e", 200, "e/a/"},
		{"GET", "/key/f/g/h/i/j", 200, "j/f/"},
		{"GET", "/abort", 202, ""},
		{"GET", "/float", 500, responseSerializationFailed},
		{"POST", "/key/a/b/c/d/e", 405, "Method Not Allowed"},
		{"GET", strings.Repeat("/x", maxRoutePathSegments+1), 414, ""},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		if w.Code != tc.code || tc.code != 414 && w.Body.String() != tc.body {
			t.Errorf("%s: status=%d body=%q", tc.path[:min(16, len(tc.path))], w.Code, w.Body.String())
		}
	}
	sink := &streamSink{ResponseRecorder: httptest.NewRecorder()}
	e.ServeHTTP(sink, httptest.NewRequest("GET", "/events", nil))
	if sink.Code != 200 || !sink.Flushed || !strings.Contains(sink.Body.String(), "ready") {
		t.Fatal("missing SSE data", sink.Code, sink.Body)
	}
	long := strings.Repeat("n", 1024)
	if normalizedPath("///"+long+"//tail/") != "/"+long+"/tail" {
		t.Fatal("long path normalization")
	}
	allowed := map[string]struct{}{"x-key": {}, long: {}}
	if !containsInMap(allowed, "X-KEY") || containsInMap(allowed, "X-Other") || !containsInMap(allowed, strings.ToUpper(long)) {
		t.Fatal("CORS normalization")
	}
}

func TestStartupRollbackAndLateRegistration(t *testing.T) {
	e := newEngine()
	defer e.cancelStreams()
	hooks := delayedReady{closed: make(chan struct{})}
	e.life = newLifecycleRun(hooks)
	e.life.earlyStop = t.Context()
	e.rollbackPreparation()
	select {
	case <-hooks.closed:
	case <-time.After(time.Second):
		t.Fatal("cleanup skipped")
	}
	if !e.shutdownDone.Load() || !errors.Is(e.life.startup.Err(), context.Canceled) {
		t.Fatal("startup still active")
	}
	e.runState.Store(runStateStopped)
	defer func() {
		if recover() == nil {
			t.Error("late mutation accepted")
		}
	}()
	e.setConfig(&Config{Port: "0"})
}

type rejectedJSON int

var errRejectedJSON = errors.New("invalid custom value")

func (*rejectedJSON) UnmarshalJSON([]byte) error { return errRejectedJSON }

func TestIdentityDecoderPreservesCustomErrors(t *testing.T) {
	var dst struct {
		Items  [2]int
		Names  []string
		Reject rejectedJSON
		Extra  int
	}
	dst.Items[1] = 9
	raw := []byte(`{"items":[1],"names":["a","b"],"reject":3,"extra":8}`)
	// Follow the active encoding/json implementation's continuation
	// semantics. A recoverable leaf error is returned at the root.
	want := dst
	if err := json.Unmarshal(raw, &want); !errors.Is(err, errRejectedJSON) {
		t.Fatal("standard decoder did not reach the custom leaf", err)
	}
	d := jsonIdentityDecoder{jsonExactParser: jsonExactParser{data: raw}}
	err := d.valueInto(reflect.ValueOf(&dst).Elem(), false)
	if err == nil {
		err = d.saved
	}
	if !errors.Is(err, errRejectedJSON) || !reflect.DeepEqual(dst, want) {
		t.Fatalf("dst=%+v err=%v", dst, err)
	}
}
