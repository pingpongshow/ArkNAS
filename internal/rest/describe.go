package rest

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type object = map[string]any

// Describe makes the description of an API in OpenAPI format, from its routes and the Go types.
func Describe(title string, routes []Route) map[string]any {
	types := object{}
	paths := map[string]object{}
	answer := func(says string, kind string, schema any) object {
		c := object{}
		if schema != nil {
			c["schema"] = schema
		}
		return object{"description": says, "content": object{kind: c}}
	}
	for _, r := range routes {
		kind := r.Type
		if kind == "" {
			kind = "application/json"
		}
		var out any = object{"type": "string"}
		if r.Out != nil {
			out = schema(reflect.TypeOf(r.Out), types)
		}
		code := "200"
		if r.Code != 0 {
			code = strconv.Itoa(r.Code)
		}
		op := object{"summary": r.Says, "operationId": id(r), "responses": object{
			code:      answer("Done", kind, out),
			"default": answer("It failed", "application/json", schema(reflect.TypeOf(Problem{}), types)),
		}}
		var ps []any
		for _, m := range regexp.MustCompile(`\{(\w+)\}`).FindAllStringSubmatch(r.Path, -1) {
			ps = append(ps, object{"name": m[1], "in": "path", "required": true, "schema": object{"type": "string"}})
		}
		for _, n := range r.Query {
			ps = append(ps, object{"name": n, "in": "query", "schema": object{"type": "string"}})
		}
		if ps != nil {
			op["parameters"] = ps
		}
		if r.In != nil {
			op["requestBody"] = object{"required": true, "content": object{"application/json": object{"schema": schema(reflect.TypeOf(r.In), types)}}}
		}
		if paths[r.Path] == nil {
			paths[r.Path] = object{}
		}
		paths[r.Path][strings.ToLower(r.Method)] = op
	}
	return object{"openapi": "3.1.0", "info": object{"title": title, "version": "1.0.0"}, "servers": []any{object{"url": Base}},
		"paths": paths, "components": object{"schemas": types}}
}

func id(r Route) string {
	out := strings.ToLower(r.Method)
	for _, p := range strings.FieldsFunc(r.Path, func(c rune) bool { return c == '/' || c == '{' || c == '}' || c == '.' }) {
		out += strings.ToUpper(p[:1]) + p[1:]
	}
	return out
}

// named is a type's name in the description. Several packages have a type called Care.
func named(t reflect.Type) string {
	p := t.PkgPath()
	p = p[strings.LastIndex(p, "/")+1:]
	if p == "api" || p == "array" || p == "rest" || p == "manage" || p == "" {
		return t.Name()
	}
	return strings.ToUpper(p[:1]) + p[1:] + t.Name()
}

// schema describes a type, and adds the structs it uses to the named ones.
func schema(t reflect.Type, types object) any {
	switch {
	case t == reflect.TypeOf(time.Time{}):
		return object{"type": "string", "format": "date-time"}
	case t.Kind() == reflect.Pointer:
		return schema(t.Elem(), types)
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8:
		return object{"type": "string", "contentEncoding": "base64"}
	case t.Kind() == reflect.Slice:
		return object{"type": "array", "items": schema(t.Elem(), types)}
	case t.Kind() == reflect.Struct:
		if types[named(t)] == nil {
			s := object{"type": "object"}
			types[named(t)] = s // before its fields, in case it contains itself
			ps, need := object{}, []string{}
			fields(t, ps, &need, types)
			s["properties"] = ps
			if len(need) > 0 {
				s["required"] = need
			}
		}
		return object{"$ref": "#/components/schemas/" + named(t)}
	case t.Kind() == reflect.Bool:
		return object{"type": "boolean"}
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Uint64:
		return object{"type": "integer"}
	case t.Kind() == reflect.Float64:
		return object{"type": "number"}
	case t.Kind() == reflect.Map:
		return object{"type": "object", "additionalProperties": schema(t.Elem(), types)}
	}
	return object{"type": "string"}
}

func fields(t reflect.Type, ps object, need *[]string, types object) {
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if f.Anonymous && tag == "" {
			fields(f.Type, ps, need, types)
			continue
		}
		n, opts, _ := strings.Cut(tag, ",")
		if n == "-" || n == "" {
			continue
		}
		ps[n] = schema(f.Type, types)
		if !strings.Contains(opts, "omit") {
			*need = append(*need, n)
		}
	}
}
