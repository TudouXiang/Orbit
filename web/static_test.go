package web

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func TestStaticVersions(t *testing.T) {
	h := Handler()
	get := func(url, encoding, etag string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", url, nil)
		r.Header.Set("Accept-Encoding", encoding)
		r.Header.Set("If-None-Match", etag)
		h.ServeHTTP(w, r)
		return w
	}
	index := get("/", "", "")
	if index.Code != 200 || !strings.Contains(index.Header().Get("Cache-Control"), "no-cache") {
		t.Fatal("HTML must revalidate")
	}
	match := regexp.MustCompile(`/app\.js\?v=[a-f0-9]+`).FindString(index.Body.String())
	if match == "" {
		t.Fatal("no version for app.js")
	}
	plain := get(match, "br, gzip;q=0", "")
	packed := get(match, "br, gzip", "")
	if plain.Header().Get("Content-Encoding") != "" || packed.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("unexpected encoding")
	}
	if !strings.Contains(plain.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("expected immutable cache")
	}
	if strings.Contains(get("/app.js?v=old", "", "").Header().Get("Cache-Control"), "immutable") {
		t.Fatal("old version should revalidate")
	}
	g, err := gzip.NewReader(packed.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	data, err := io.ReadAll(g)
	if err != nil || string(data) != plain.Body.String() {
		t.Fatal("incorrect gzip data")
	}
	tag := packed.Header().Get("ETag")
	if get(match, "gzip", tag).Code != 304 || get(match, "", tag).Code != 200 {
		t.Fatal("ETags must be representation-specific")
	}
	for _, path := range []string{"/../main.go", "/static.go", "/static_test.go", "/fleet-mobile.html"} {
		if get(path, "", "").Code != http.StatusNotFound {
			t.Errorf("unexpected asset %s", path)
		}
	}
}

func BenchmarkStaticColdIndex(b *testing.B) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Encoding", "br, gzip")
	b.ReportAllocs()
	for b.Loop() {
		w := httptest.NewRecorder()
		newStaticHandler().ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			b.Fatal(w.Code)
		}
	}
}

func BenchmarkStaticVersioned(b *testing.B) {
	h := newStaticHandler()
	index := httptest.NewRecorder()
	h.ServeHTTP(index, httptest.NewRequest("GET", "/", nil))
	url := regexp.MustCompile(`/app\.js\?v=[a-f0-9]+`).FindString(index.Body.String())
	r := httptest.NewRequest("GET", url, nil)
	r.Header.Set("Accept-Encoding", "br, gzip")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "gzip" {
		b.Fatal("missing versioned asset")
	}
	r.Header.Set("If-None-Match", w.Header().Get("ETag"))
	b.ReportAllocs()
	for b.Loop() {
		response := httptest.NewRecorder()
		h.ServeHTTP(response, r)
		if response.Code != http.StatusNotModified {
			b.Fatal(response.Code)
		}
	}
}

// Parallel first requests for a stylesheet must see a complete, stable gzip
// stream. A range request for the same URL always reads uncompressed bytes.
func TestStaticConcurrentFirstRead(t *testing.T) {
	h := newStaticHandler()
	source, err := assets.ReadFile("style.css")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 18 {
		wg.Go(func() {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/style.css", nil)
			r.Header.Set("Accept-Encoding", "gzip")
			if i%3 == 0 {
				r.Header.Set("Range", "bytes=0-7")
			}
			h.ServeHTTP(w, r)
			if i%3 == 0 {
				if w.Code != 206 || w.Header().Get("Content-Encoding") != "" || w.Body.String() != string(source[:8]) {
					t.Error("wrong range response")
				}
				return
			}
			z, err := gzip.NewReader(w.Body)
			if err != nil {
				t.Error(err)
				return
			}
			defer z.Close()
			plain, err := io.ReadAll(z)
			if w.Code != 200 || err != nil || string(plain) != string(source) {
				t.Error("incomplete compressed stylesheet")
			}
		})
	}
	wg.Wait()
}
