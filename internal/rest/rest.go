// Package rest has what both of our services need to answer requests: the list of routes,
// the way errors look, and the description of everything in OpenAPI format.
package rest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
)

// Base comes before every path.
const Base = "/api/v1"

// Route is one request that is answered.
type Route struct {
	Method, Path, Says string
	In, Out            any      // examples of the types, or nil
	Type               string   // of the answer, if it isn't JSON
	Code               int      // of a good answer, if it isn't 200
	Query              []string // names that may follow a question mark
}

// Problem is the answer to a request that failed.
type Problem struct {
	Error string `json:"error"`
	// Code is for programs: refused, busy, expired, changed, unknown, invalid or failed, and
	// for those who aren't signed in or may not do it: sign-in, second, forbidden or slow.
	Code string `json:"code"`
}

// Failure is an error with a status code.
type Failure struct {
	Status int
	Code   string
	error
}

func (f Failure) Unwrap() error { return f.error }

// With adds a status code to an error.
func With(status int, code string, err error) Failure { return Failure{status, code, err} }

// Fail makes an error with one.
func Fail(status int, code, f string, a ...any) error { return With(status, code, fmt.Errorf(f, a...)) }

// Invalid says that the request itself is wrong.
func Invalid(f string, a ...any) error { return Fail(http.StatusBadRequest, "invalid", f, a...) }

// Send answers with JSON.
func Send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// Refuse answers with an error.
func Refuse(w http.ResponseWriter, err error) {
	f := With(http.StatusInternalServerError, "failed", err)
	errors.As(err, &f)
	Send(w, f.Status, Problem{Error: f.Error(), Code: f.Code})
}

// Read takes JSON, and refuses fields it doesn't know: a misspelt safety option
// mustn't be ignored. Its errors never repeat the contents, which may hold a key.
//
// v may already hold the present values, so that what isn't given stays. A list that is given
// replaces the old one whole: without help, Go would fill its entries over the old ones, and
// what an entry leaves out would come from whichever was at its place.
func Read(q *http.Request, v any) error {
	d := json.NewDecoder(q.Body)
	d.DisallowUnknownFields()
	back := func() {}
	if s := reflect.ValueOf(v).Elem(); s.Kind() == reflect.Struct {
		old := reflect.New(s.Type()).Elem()
		old.Set(s)
		each := func(do func(now, was reflect.Value)) {
			for i := range s.NumField() {
				if f := s.Field(i); f.CanSet() && (f.Kind() == reflect.Slice || f.Kind() == reflect.Map) {
					do(f, old.Field(i))
				}
			}
		}
		each(func(now, _ reflect.Value) { now.SetZero() })
		back = func() {
			each(func(now, was reflect.Value) {
				if now.IsNil() {
					now.Set(was)
				}
			})
		}
	}
	err := d.Decode(v)
	back()
	if err != nil {
		var kind *json.UnmarshalTypeError
		if errors.As(err, &kind) {
			return Invalid("%q has the wrong type", kind.Field)
		}
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			s := strings.TrimPrefix(err.Error(), "json: ")
			return Invalid("%s", strings.ToValidUTF8(s[:min(len(s), 100)], ""))
		}
		return Invalid("the request isn't valid JSON")
	}
	if _, err := d.Token(); err != io.EOF {
		return Invalid("there is something after the JSON")
	}
	return nil
}

func (p Problem) String() string { return p.Error }
