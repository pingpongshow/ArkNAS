package docker

import "testing"

func TestPages(t *testing.T) {
	for image, want := range map[string]string{
		"nginx":                               "https://hub.docker.com/_/nginx",
		"docker.io/nginx:1":                   "https://hub.docker.com/_/nginx",
		"someone/films:latest@sha256:00":      "https://hub.docker.com/r/someone/films",
		"ghcr.io/owner/photos:release":        "https://ghcr.io/owner/photos",
		"quay.io/owner/x":                     "https://quay.io/repository/owner/x",
		"lscr.io/linuxserver/jellyfin:latest": "https://docs.linuxserver.io/images/docker-jellyfin/",
		"127.0.0.1:5000/web:latest":           "",
		"example.org/own/thing":               "",
	} {
		if got := registry(image); got != want {
			t.Errorf("%s: %s", image, got)
		}
	}
	p := pages(Pages{Project: "javascript:alert(1)", Support: "https://example.org/help", Donate: "data:text/html,x"}, map[string]string{"org.opencontainers.image.source": "https://example.org/code", "org.opencontainers.image.documentation": "//example.org"}, "127.0.0.1:5000/x")
	if p == nil || *p != (Pages{Project: "https://example.org/code", Support: "https://example.org/help"}) {
		t.Errorf("%+v", p)
	}
	if pages(Pages{}, nil, "localhost/x/y") != nil {
		t.Error("pages out of nothing")
	}
	a := New("a")
	b := a
	b.Pages.Support = "https://example.org"
	if a.Version() != b.Version() {
		t.Error("another link doesn't make another container")
	}
}
