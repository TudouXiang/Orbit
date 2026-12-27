package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

type resource struct {
	raw        []byte
	mime       string
	version    string
	query      string
	etag       string
	gzipETag   string
	compressed func() []byte
}

// First requests for different files can arrive together over HTTP/2.
// Limit compressor memory on small hosts and let GC reclaim idle writers.
var gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}
var compressionSlots = make(chan struct{}, 2)

func gzipResource(data []byte) []byte {
	compressionSlots <- struct{}{}
	defer func() { <-compressionSlots }()
	var buf bytes.Buffer
	w := gzipWriters.Get().(*gzip.Writer)
	w.Reset(&buf)
	w.Write(data)
	w.Close()
	w.Reset(nil)
	gzipWriters.Put(w)
	return buf.Bytes()
}

func newResource(mime string, data []byte) *resource {
	v := fmt.Sprintf("%.16x", sha256.Sum256(data))
	return &resource{
		raw:        data,
		mime:       mime,
		version:    v,
		query:      "v=" + v,
		etag:       `"` + v + `"`,
		gzipETag:   `"` + v + `-gzip"`,
		compressed: sync.OnceValue(func() []byte { return gzipResource(data) }),
	}
}

func (obj *resource) versioned(r *http.Request) bool {
	q := r.URL.RawQuery
	return q != "" && !strings.HasPrefix(obj.mime, "text/html") && (q == obj.query || r.URL.Query().Get("v") == obj.version)
}

// Resources never change during this process. Reference immutable versions
// from the HTML so the browser only needs to revalidate the entry point.
var staticHandler = sync.OnceValue(newStaticHandler)

func newStaticHandler() http.Handler {
	page, err := assets.ReadFile("web/index.html")
	if err != nil {
		panic(err)
	}
	entries, err := assets.ReadDir("web")
	if err != nil {
		panic(err)
	}
	types := map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml"}
	files := make(map[string]*resource, len(entries)+1)
	replacements := make([]string, 0, 2*len(entries))
	for _, entry := range entries {
		name := entry.Name()
		mime := types[path.Ext(name)]
		if entry.IsDir() || mime == "" {
			continue
		}
		data, err := assets.ReadFile("web/" + name)
		if err != nil {
			panic(err)
		}
		url := "/" + name
		obj := newResource(mime, data)
		files[url] = obj
		replacements = append(replacements, `"`+url+`"`, `"`+url+"?"+obj.query+`"`)
	}
	html := strings.NewReplacer(replacements...).Replace(string(page))
	files["/"] = newResource("text/html; charset=utf-8", []byte(html))
	files["/index.html"] = files["/"]
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "HEAD" {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		obj, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", obj.mime)
		h.Set("Vary", "Accept-Encoding")
		if obj.versioned(r) {
			h.Set("Cache-Control", "private, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "private, no-cache")
		}
		body, tag := obj.raw, obj.etag
		if r.Header.Get("Range") == "" && acceptsGzip(r.Header.Get("Accept-Encoding")) {
			body, tag = obj.compressed(), obj.gzipETag
			h.Set("Content-Encoding", "gzip")
			h.Set("Content-Length", strconv.Itoa(len(body)))
		}
		h.Set("ETag", tag)
		http.ServeContent(w, r, r.URL.Path, time.Time{}, bytes.NewReader(body))
	})
}

func acceptsGzip(header string) bool {
	for token := range strings.SplitSeq(header, ",") {
		name, args, has := strings.Cut(token, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		if !has {
			return true
		}
		key, val, _ := strings.Cut(args, "=")
		q, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		return strings.EqualFold(strings.TrimSpace(key), "q") && err == nil && q > 0 && q <= 1
	}
	return false
}
