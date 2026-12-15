package python

import (
	"regexp"
	"strings"
)

var (
	noMatch = regexp.MustCompile(`No matching distribution found for (\S+)`)
	clash   = regexp.MustCompile(`(?i)conflicting dependencies|dependency conflicts|ResolutionImpossible`)
)

// reason says in plain words why pip failed. If it's unknown, its own last words are kept.
func reason(said string, err error) string {
	switch {
	case strings.Contains(said, "Failed to establish a new connection"), strings.Contains(said, "Temporary failure in name resolution"), strings.Contains(said, "Network is unreachable"), strings.Contains(said, "Connection broken"), strings.Contains(said, "timed out"):
		return "pypi.org can't be reached. Look whether the server reaches the internet"
	case strings.Contains(said, "No space left"):
		return "there is no room left on the pool"
	case clash.MatchString(said):
		return "some of these libraries don't go together in the versions that you chose"
	}
	if m := noMatch.FindStringSubmatch(said); m != nil {
		return "there is no library " + m[1] + " that fits this Python and this computer. Look at its name on pypi.org"
	}
	l := ""
	for _, x := range strings.Split(said, "\n") {
		if x = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(x), "ERROR:")); x != "" && !strings.HasPrefix(x, "[notice]") {
			l = x
		}
	}
	if l == "" {
		return err.Error()
	}
	return l[:min(len(l), 300)]
}
