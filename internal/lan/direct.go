package lan

import (
	"fmt"
	"maps"
	"slices"

	"arrayinspect/internal/share"
)

// Direct is a whole disk or pool that some people see beside the shares. Nothing is merged
// there, and no rule of the shares applies.
type Direct struct {
	Name  string   `toml:"name" json:"name"` // "disk1", or a pool's name
	Write []string `toml:"write" json:"write"`
	Read  []string `toml:"read" json:"read"`
}

// ValidDirect checks the list. Nobody gets such access without being named.
func ValidDirect(ds []Direct) error {
	seen := map[string]bool{}
	for _, d := range ds {
		if d.Name == "" || seen[d.Name] {
			return fmt.Errorf("each disk or pool can be in the list once")
		}
		seen[d.Name] = true
		if len(d.Write)+len(d.Read) == 0 {
			return fmt.Errorf("%s: choose who may use it", d.Name)
		}
	}
	return nil
}

// AddDirect offers those that are there now. places are the folders by name.
func (w *Want) AddDirect(ds []Direct, places map[string]string) {
	if len(ds) == 0 {
		return
	}
	w.Where = maps.Clone(w.Where)
	if w.Where == nil {
		w.Where = map[string]string{}
	}
	for _, d := range ds {
		dir := places[d.Name]
		if dir == "" || slices.ContainsFunc(w.Shares, func(s share.Share) bool { return s.Name == d.Name }) {
			continue
		}
		w.Where[d.Name] = dir
		w.Shares = append(slices.Clip(w.Shares), share.Share{Name: d.Name, Comment: "The whole " + d.Name + ", without the rules of the shares",
			SMB: share.SMB{Export: "yes", Security: "private", Write: d.Write, Read: d.Read}, NFS: share.NFS{Export: "no"}})
	}
}
