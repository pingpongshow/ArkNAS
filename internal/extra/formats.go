package extra

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Intel and AMD are packages with the programs for graphics units of these makers. Their
// drivers are in the kernel, and their firmware is in the system.
const (
	Intel = "intel"
	AMD   = "amd"
)

// At is where the files of a package are.
func At(run, name string) string { return filepath.Join(run, name) }

// Format is a kind of video, and what a graphics unit can do with it by itself.
type Format struct {
	Name  string `json:"name"`  // such as "H.265"
	Bits  int    `json:"bits"`  // of each colour: 8, 10 or 12
	Read  bool   `json:"read"`  // it can play it
	Write bool   `json:"write"` // it can make it
}

// Formats asks the driver of a graphics unit. top is where the package is, and node such as
// "/dev/dri/renderD128".
func Formats(ctx context.Context, top, node string) ([]Format, string, error) {
	ctx, end := context.WithTimeout(ctx, 15*time.Second)
	defer end()
	c := exec.CommandContext(ctx, filepath.Join(top, "usr/bin/vainfo"), "--display", "drm", "--device", node)
	lib := filepath.Join(top, "usr/lib/x86_64-linux-gnu")
	c.Env = []string{"LD_LIBRARY_PATH=" + lib, "LIBVA_DRIVERS_PATH=" + lib + "/dri", "LC_ALL=C", "HOME=/nonexistent"}
	b, err := c.CombinedOutput()
	l, driver := readFormats(string(b))
	if err != nil && len(l) == 0 {
		return nil, driver, errors.New("this graphics unit doesn't say which videos it can work with")
	}
	return l, driver, nil
}

var (
	profile = regexp.MustCompile(`VAProfile(\w+)\s*:\s*VAEntrypoint(\w+)`)
	driverV = regexp.MustCompile(`(?m)Driver version: (.+)$`)
)

// kinds are the driver's names of the formats, by how they begin. The first that fits counts.
var kinds = []struct {
	is, name string
	bits     int
}{
	{"H264High10", "H.264", 10}, {"H264", "H.264", 8}, {"HEVCMain12", "H.265", 12}, {"HEVCMain422_12", "H.265", 12}, {"HEVCMain444_12", "H.265", 12}, {"HEVCMain10", "H.265", 10}, {"HEVCMain422_10", "H.265", 10}, {"HEVCMain444_10", "H.265", 10}, {"HEVCSccMain10", "H.265", 10}, {"HEVCSccMain444_10", "H.265", 10}, {"HEVC", "H.265", 8},
	{"AV1Profile0", "AV1", 10}, {"AV1Profile1", "AV1", 10}, {"VP9Profile0", "VP9", 8}, {"VP9Profile1", "VP9", 8}, {"VP9Profile2", "VP9", 10}, {"VP9Profile3", "VP9", 10}, {"VP8", "VP8", 8}, {"VVCMain10", "H.266", 10}, {"MPEG2", "MPEG-2", 8}, {"VC1", "VC-1", 8}, {"JPEG", "JPEG", 8},
}

var order = []string{"H.264", "H.265", "H.266", "AV1", "VP9", "VP8", "MPEG-2", "VC-1", "JPEG"}

// readFormats reads what vainfo writes.
func readFormats(text string) (out []Format, driver string) {
	if m := driverV.FindStringSubmatch(text); m != nil {
		driver = strings.TrimSpace(m[1])
	}
	out = []Format{}
	for _, m := range profile.FindAllStringSubmatch(text, -1) {
		k := slices.IndexFunc(kinds, func(k struct {
			is, name string
			bits     int
		}) bool {
			return strings.HasPrefix(m[1], k.is)
		})
		read, write := m[2] == "VLD", strings.HasPrefix(m[2], "EncSlice") || m[2] == "EncPicture"
		if k < 0 || !read && !write {
			continue
		}
		i := slices.IndexFunc(out, func(f Format) bool { return f.Name == kinds[k].name && f.Bits == kinds[k].bits })
		if i < 0 {
			i, out = len(out), append(out, Format{Name: kinds[k].name, Bits: kinds[k].bits})
		}
		out[i].Read, out[i].Write = out[i].Read || read, out[i].Write || write
	}
	slices.SortStableFunc(out, func(a, b Format) int {
		if a.Name != b.Name {
			return slices.Index(order, a.Name) - slices.Index(order, b.Name)
		}
		return a.Bits - b.Bits
	})
	return out, driver
}
