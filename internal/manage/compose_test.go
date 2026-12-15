package manage

import (
	"net/url"
	"testing"
)

func TestPlainFile(t *testing.T) {
	for in, want := range map[string][2]string{
		"https://github.com/anna/films/blob/main/docker/compose.yml#L3": {"https://raw.githubusercontent.com/anna/films/main/docker/compose.yml", "films"},
		"https://gitlab.com/a/b/my-app/-/blob/main/compose.yml":         {"https://gitlab.com/a/b/my-app/-/raw/main/compose.yml", "my-app"},
		"https://example.com/photos/compose.yml":                        {"https://example.com/photos/compose.yml", "photos"},
		"https://example.com/compose.yml":                               {"https://example.com/compose.yml", ""},
	} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		plainFile(u)
		if u.String() != want[0] || nameOf(u) != want[1] {
			t.Error(in, u, nameOf(u))
		}
	}
}
