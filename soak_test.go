// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

//go:build soak

package gbl

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Run with go test -tags=soak -race -run '^TestHTTPSoak$' -timeout=25m -count=1 -v .
// GBLIT_DURATION controls the run length. Increase the test timeout for longer runs.
func TestHTTPSoak(t *testing.T) {
	duration := 20 * time.Minute
	if s := os.Getenv("GBLIT_DURATION"); s != "" {
		var err error
		if duration, err = time.ParseDuration(s); err != nil || duration < time.Second {
			t.Fatal("invalid duration")
		}
	}
	const workers = 16
	e := newEngine()
	defer e.cancelStreams()
	e.setCompress(DefaultCompression)
	e.use(func(c *Context) { c.Set("token", c.Header("X-Token")); c.Next() })
	type payload struct{ Value string }
	pad := strings.Repeat("compressed text ", 200)
	e.registerRoute(methodGet, "/read/{id}", func(c *Context, id int, q string) string {
		return fmt.Sprintf("%d/%s/%s", id, q, c.Value[string]("token"))
	}, []string{"c", "id", "q"})
	e.registerRoute(methodPost, "/body", func(p payload) string { return p.Value }, []string{"p"})
	e.registerRoute(methodPost, "/form", func(value string) string { return value }, []string{"value"})
	e.registerRoute(methodGet, "/gzip", func() string { return pad }, nil)
	e.generateRoute()
	server := httptest.NewServer(e.buildHandler())
	defer server.Close()
	tr := &http.Transport{MaxIdleConnsPerHost: workers, MaxConnsPerHost: workers}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	check := func(seq int) error {
		id := strconv.Itoa(seq)
		path, method, content, body, want := "/read/"+id+"?q="+id, "GET", "", "", id+"/"+id+"/"+id
		switch seq % 4 {
		case 1:
			path, method, content, body, want = "/body", "POST", "application/json", "{\"value\":\""+id+"\"}", id
		case 2:
			path, method, content, body, want = "/form", "POST", "application/x-www-form-urlencoded", "value=a%2B"+id, "a+"+id
		case 3:
			path, want = "/gzip", pad
		}
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("X-Token", id)
		if content != "" {
			req.Header.Set("Content-Type", content)
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != 200 || string(data) != want || path == "/gzip" && !resp.Uncompressed {
			return fmt.Errorf("request %d status=%d bytes=%d gzip=%v read=%v", seq, resp.StatusCode, len(data), resp.Uncompressed, err)
		}
		return nil
	}
	for i := 0; i < 4; i++ {
		if err := check(i); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	var failed atomic.Int64
	var hist [5001]atomic.Int64
	start := time.Now()
	for w := range workers {
		wg.Go(func() {
			tick := time.NewTicker(15 * time.Millisecond)
			defer tick.Stop()
			for seq := w; time.Since(start) < duration; seq += workers {
				<-tick.C
				before := time.Now()
				if err := check(seq); err != nil && failed.Add(1) <= 3 {
					t.Error(err)
				}
				hist[min(5000, time.Since(before).Milliseconds())].Add(1)
			}
		})
	}
	report := func() int64 {
		var total int64
		var counts [len(hist)]int64
		for i := range hist {
			counts[i] = hist[i].Load()
			total += counts[i]
		}
		percentile := func(p int64) int {
			var sum int64
			for i, c := range counts {
				sum += c
				if sum*100 >= total*p {
					return i + 1
				}
			}
			return 0
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		t.Logf("elapsed=%s total=%d failed=%d p95<%dms p99<%dms heapKiB=%d goroutines=%d gc=%d", time.Since(start).Round(time.Second), total, failed.Load(), percentile(95), percentile(99), m.HeapAlloc/1024, runtime.NumGoroutine(), m.NumGC)
		return total
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	sample := time.NewTicker(time.Minute)
	defer sample.Stop()
	for {
		select {
		case <-sample.C:
			report()
		case <-done:
			if report() == 0 || failed.Load() != 0 {
				t.Fatal("soak failed")
			}
			return
		}
	}
}
