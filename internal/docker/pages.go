package docker

import (
	"cmp"
	"net/url"
	"strings"
)

// Pages are web pages about a program. They open only when somebody chooses them.
type Pages struct {
	Project  string `toml:"project,omitempty" json:"project,omitempty"`
	Support  string `toml:"support,omitempty" json:"support,omitempty"`
	More     string `toml:"more,omitempty" json:"more,omitempty"`
	Registry string `toml:"registry,omitempty" json:"registry,omitempty"` // where the image comes from
	Donate   string `toml:"donate,omitempty" json:"donate,omitempty"`
}

// page lets only usual web addresses through, because they can come from anywhere. Others
// could run in our own pages.
func page(s string) string {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil || len(s) > 500 {
		return ""
	}
	return u.String()
}

// pages are those of the description, or what the image says about itself, or where it's from.
func pages(p Pages, labels map[string]string, image string) *Pages {
	const oci = "org.opencontainers.image."
	out := Pages{
		Project:  cmp.Or(page(p.Project), page(labels[oci+"url"]), page(labels[oci+"source"])),
		Support:  page(p.Support),
		More:     cmp.Or(page(p.More), page(labels[oci+"documentation"])),
		Registry: cmp.Or(page(p.Registry), registry(image)),
		Donate:   page(p.Donate),
	}
	if out == (Pages{}) {
		return nil
	}
	return &out
}

// registry is the page of an image, where the usual places have one.
func registry(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	at, rest, ok := strings.Cut(image, "/")
	if !ok {
		at, rest = "docker.io", "library/"+image
	} else if !strings.ContainsAny(at, ".:") && at != "localhost" {
		at, rest = "docker.io", image
	}
	owner, name, ok := strings.Cut(rest, "/")
	if !ok && at == "docker.io" {
		owner, name, ok = "library", rest, true
	}
	if !ok || owner == "" || name == "" {
		return ""
	}
	switch at {
	case "docker.io", "index.docker.io", "registry-1.docker.io":
		if owner == "library" {
			return page("https://hub.docker.com/_/" + name)
		}
		return page("https://hub.docker.com/r/" + rest)
	case "ghcr.io":
		return page("https://ghcr.io/" + rest)
	case "quay.io":
		return page("https://quay.io/repository/" + rest)
	case "lscr.io":
		if owner == "linuxserver" {
			return page("https://docs.linuxserver.io/images/docker-" + name + "/")
		}
	}
	return ""
}
