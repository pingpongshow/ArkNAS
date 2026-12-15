// Package s3 is a small server that speaks enough of S3 for tests. It keeps everything in
// memory, and can be full, broken or locked.
package s3

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Server is one. Its zero value has no buckets.
type Server struct {
	Key string // the access key that it lets in

	mu      sync.Mutex
	buckets map[string]map[string]thing
	most    int64 // bytes that fit, or 0
	sum     int64
	calls   map[string]int
	fail    func(method, key string) int // a status to answer with, or 0
}

type thing struct {
	b []byte
	t time.Time
	m http.Header
}

// Most says how many bytes fit. 0 is no limit.
func (s *Server) Most(n int64) { s.mu.Lock(); s.most = n; s.mu.Unlock() }

// Fail lets some requests fail.
func (s *Server) Fail(f func(method, key string) int) { s.mu.Lock(); s.fail = f; s.mu.Unlock() }

// Size is how much is in it.
func (s *Server) Size() int64 { s.mu.Lock(); defer s.mu.Unlock(); return s.sum }

// Calls counts requests since the last time.
func (s *Server) Calls() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.calls
	s.calls = nil
	return c
}

// Keys lists all in a bucket.
func (s *Server) Keys(bucket string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return keys(s.buckets[bucket])
}

// Change lets f change what is stored, or remove it by giving nil.
func (s *Server) Change(bucket, key string, f func([]byte) []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.buckets[bucket][key]
	s.sum -= int64(len(x.b))
	if x.b = f(slices.Clone(x.b)); x.b == nil {
		delete(s.buckets[bucket], key)
		return
	}
	s.sum += int64(len(x.b))
	s.buckets[bucket][key] = x
}

func keys(m map[string]thing) (out []string) {
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

type fault struct {
	XMLName xml.Name `xml:"Error"`
	Code    string
	Message string
}

func say(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	xml.NewEncoder(w).Encode(fault{Code: code, Message: code})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	who := q.Header.Get("Authorization")
	if who == "" {
		who = "Credential=" + q.URL.Query().Get("X-Amz-Credential")
	}
	if !strings.Contains(who, "Credential="+s.Key+"/") {
		say(w, 403, "InvalidAccessKeyId")
		return
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(q.URL.Path, "/"), "/")
	var body []byte
	if q.Method == "PUT" {
		var err error
		if body, err = io.ReadAll(q.Body); err != nil || q.ContentLength >= 0 && int64(len(body)) != q.ContentLength {
			say(w, 400, "IncompleteBody")
			return
		}
		if strings.HasPrefix(q.Header.Get("X-Amz-Content-Sha256"), "STREAMING") {
			say(w, 501, "NotImplemented")
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls == nil {
		s.calls = map[string]int{}
	}
	kind := q.Method
	if key == "" {
		kind += " list"
	}
	s.calls[kind]++
	if s.fail != nil {
		if n := s.fail(q.Method, key); n != 0 {
			say(w, n, map[int]string{503: "SlowDown", 500: "InternalError", 403: "AccessDenied"}[n])
			return
		}
	}
	if bucket == "" {
		type b struct {
			Name         string
			CreationDate string
		}
		x := struct {
			XMLName xml.Name `xml:"ListAllMyBucketsResult"`
			Buckets struct{ Bucket []b }
		}{}
		for n := range s.buckets {
			x.Buckets.Bucket = append(x.Buckets.Bucket, b{n, "2020-01-01T00:00:00.000Z"})
		}
		xml.NewEncoder(w).Encode(x)
		return
	}
	in := s.buckets[bucket]
	if key == "" && q.Method == "PUT" {
		if s.buckets == nil {
			s.buckets = map[string]map[string]thing{}
		}
		if in == nil {
			s.buckets[bucket] = map[string]thing{}
		}
		return
	}
	if in == nil {
		say(w, 404, "NoSuchBucket")
		return
	}
	if key == "" {
		if q.Method == "GET" && !q.URL.Query().Has("location") {
			list(w, q, bucket, in)
		}
		return
	}
	x, there := in[key]
	switch q.Method {
	case "PUT":
		if q.Header.Get("X-Amz-Copy-Source") != "" || q.URL.Query().Has("uploadId") {
			say(w, 501, "NotImplemented")
			return
		}
		if s.most > 0 && s.sum-int64(len(x.b))+int64(len(body)) > s.most {
			say(w, 403, "QuotaExceeded")
			return
		}
		s.sum += int64(len(body) - len(x.b))
		x = thing{body, time.Now().UTC(), http.Header{}}
		for k, v := range q.Header {
			if strings.HasPrefix(k, "X-Amz-Meta-") {
				x.m[k] = v
			}
		}
		in[key] = x
		w.Header().Set("ETag", tag(x.b))
	case "GET", "HEAD":
		if !there {
			say(w, 404, "NoSuchKey")
			return
		}
		for k, v := range x.m {
			w.Header()[k] = v
		}
		w.Header().Set("ETag", tag(x.b))
		w.Header().Set("Last-Modified", x.t.Format(http.TimeFormat))
		b, status := x.b, 200
		if r := q.Header.Get("Range"); r != "" {
			from, to, _ := strings.Cut(strings.TrimPrefix(r, "bytes="), "-")
			a, e := strconv.Atoi(from)
			z, e2 := strconv.Atoi(to)
			if e2 != nil || z >= len(b) {
				z = len(b) - 1
			}
			if e != nil || a > z {
				say(w, 416, "InvalidRange")
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", a, z, len(b)))
			b, status = b[a:z+1], 206
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.WriteHeader(status)
		if q.Method == "GET" {
			w.Write(b)
		}
	case "DELETE":
		s.sum -= int64(len(x.b))
		delete(in, key)
		w.WriteHeader(204)
	default:
		say(w, 501, "NotImplemented")
	}
}

func tag(b []byte) string { h := md5.Sum(b); return `"` + hex.EncodeToString(h[:]) + `"` }

func list(w http.ResponseWriter, q *http.Request, bucket string, in map[string]thing) {
	v := q.URL.Query()
	prefix, cut := v.Get("prefix"), v.Get("delimiter")
	after := max(v.Get("marker"), v.Get("start-after"), v.Get("continuation-token"))
	most, err := strconv.Atoi(v.Get("max-keys"))
	if err != nil || most > 1000 {
		most = 1000
	}
	type content struct {
		Key          string
		LastModified string
		ETag         string
		Size         int
		StorageClass string
	}
	type common struct{ Prefix string }
	x := struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		Name, Prefix          string
		IsTruncated           bool
		NextMarker            string `xml:",omitempty"`
		NextContinuationToken string `xml:",omitempty"`
		KeyCount, MaxKeys     int
		Contents              []content
		CommonPrefixes        []common
	}{Name: bucket, Prefix: prefix, MaxKeys: most}
	last := ""
	for _, k := range keys(in) {
		if !strings.HasPrefix(k, prefix) || k <= after || cut != "" && strings.HasSuffix(after, cut) && strings.HasPrefix(k, after) {
			continue
		}
		p := ""
		if i := strings.Index(k[len(prefix):], cut); cut != "" && i >= 0 {
			if p = k[:len(prefix)+i+len(cut)]; p == last {
				continue
			}
		}
		if x.KeyCount == most {
			x.IsTruncated, x.NextMarker, x.NextContinuationToken = true, last, last
			break
		}
		x.KeyCount++
		if last = k; p != "" {
			last = p
			x.CommonPrefixes = append(x.CommonPrefixes, common{p})
		} else {
			x.Contents = append(x.Contents, content{k, in[k].t.Format("2006-01-02T15:04:05.000Z"), tag(in[k].b), len(in[k].b), "STANDARD"})
		}
	}
	w.Header().Set("Content-Type", "application/xml")
	xml.NewEncoder(w).Encode(x)
}
