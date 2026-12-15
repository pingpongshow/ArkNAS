// Package vm looks after virtual machines. libvirt runs them. Each machine is described by
// a file in libvirt's own format, which Unraid uses too. We change only those parts of it
// that somebody changes on our pages, so everything else in an imported file stays.
package vm

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// node is an element. Go's own way of writing XML would change the names with a prefix,
// such as qemu:commandline.
type node struct {
	name  string
	attrs []attr
	kids  []*node
	text  string
}

type attr struct{ name, value string }

func full(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

// parse reads one element with everything in it. Comments are left out.
func parse(text string) (*node, error) {
	d := xml.NewDecoder(strings.NewReader(text))
	var at []*node
	var top *node
	for {
		t, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := t.(type) {
		case xml.StartElement:
			n := &node{name: full(t.Name)}
			for _, a := range t.Attr {
				n.attrs = append(n.attrs, attr{full(a.Name), a.Value})
			}
			if len(at) > 0 {
				at[len(at)-1].kids = append(at[len(at)-1].kids, n)
			} else if top == nil {
				top = n
			} else {
				return nil, errors.New("there is more than one description")
			}
			if at = append(at, n); len(at) > 100 {
				return nil, errors.New("it's nested too deeply")
			}
		case xml.EndElement:
			if len(at) == 0 || at[len(at)-1].name != full(t.Name) {
				return nil, fmt.Errorf("</%s> ends nothing", full(t.Name))
			}
			at = at[:len(at)-1]
		case xml.CharData:
			if len(at) > 0 {
				at[len(at)-1].text += string(t)
			}
		case xml.Directive:
			return nil, errors.New("it has a part that isn't allowed")
		}
	}
	if top == nil || len(at) > 0 {
		return nil, errors.New("the description isn't complete")
	}
	top.trim()
	return top, nil
}

func (n *node) trim() {
	if len(n.kids) > 0 || strings.TrimSpace(n.text) == "" {
		n.text = ""
	}
	for _, k := range n.kids {
		k.trim()
	}
}

func (n *node) String() string {
	var b bytes.Buffer
	n.write(&b, "")
	return b.String()
}

func (n *node) write(b *bytes.Buffer, in string) {
	fmt.Fprintf(b, "%s<%s", in, n.name)
	for _, a := range n.attrs {
		b.WriteString(" " + a.name + `="`)
		xml.EscapeText(b, []byte(a.value))
		b.WriteByte('"')
	}
	if n.text == "" && len(n.kids) == 0 {
		b.WriteString("/>\n")
		return
	}
	b.WriteByte('>')
	if len(n.kids) == 0 {
		xml.EscapeText(b, []byte(n.text))
	} else {
		b.WriteByte('\n')
		for _, k := range n.kids {
			k.write(b, in+"  ")
		}
		b.WriteString(in)
	}
	fmt.Fprintf(b, "</%s>\n", n.name)
}

// find goes down a path, such as "os/loader". It's nil if that isn't there, and all other
// functions work with nil.
func (n *node) find(path string) *node {
	for _, p := range strings.Split(path, "/") {
		if n == nil {
			return nil
		}
		i := slices.IndexFunc(n.kids, func(k *node) bool { return k.name == p })
		if i < 0 {
			return nil
		}
		n = n.kids[i]
	}
	return n
}

// all are the children with a name.
func (n *node) all(name string) (out []*node) {
	if n == nil {
		return nil
	}
	for _, k := range n.kids {
		if k.name == name {
			out = append(out, k)
		}
	}
	return out
}

func (n *node) get(name string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.attrs {
		if a.name == name {
			return a.value
		}
	}
	return ""
}

func (n *node) val() string {
	if n == nil {
		return ""
	}
	return n.text
}

// need goes down a path and makes what isn't there.
func (n *node) need(path string) *node {
	for _, p := range strings.Split(path, "/") {
		k := n.find(p)
		if k == nil {
			k = &node{name: p}
			n.kids = append(n.kids, k)
		}
		n = k
	}
	return n
}

// set gives an attribute a value, or removes it if that is "".
func (n *node) set(name, value string) *node {
	i := slices.IndexFunc(n.attrs, func(a attr) bool { return a.name == name })
	switch {
	case value == "" && i >= 0:
		n.attrs = slices.Delete(n.attrs, i, i+1)
	case value != "" && i >= 0:
		n.attrs[i].value = value
	case value != "":
		n.attrs = append(n.attrs, attr{name, value})
	}
	return n
}

func (n *node) say(text string) *node { n.text, n.kids = text, nil; return n }

// drop removes the children for which is is true.
func (n *node) drop(is func(*node) bool) { n.kids = slices.DeleteFunc(n.kids, is) }

func (n *node) without(names ...string) {
	n.drop(func(k *node) bool { return slices.Contains(names, k.name) })
}

func (n *node) add(k *node) *node { n.kids = append(n.kids, k); return k }

// el makes an element: el("source", "file", "/x").
func el(name string, attrs ...string) *node {
	n := &node{name: name}
	for i := 0; i+1 < len(attrs); i += 2 {
		n.set(attrs[i], attrs[i+1])
	}
	return n
}
