package extra

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// families are Nvidia's, by the beginning of a chip's name.
var families = map[string]string{"GF": "Fermi", "GK": "Kepler", "GM": "Maxwell", "GP": "Pascal", "GV": "Volta", "TU": "Turing", "GA": "Ampere", "GH": "Hopper", "AD": "Ada Lovelace", "GB": "Blackwell"}

var chip = regexp.MustCompile(`\b(G[FKMPVAHB]|TU|AD)[0-9]{3}[A-Z]*\b`)

// Family splits a name from the list of PCI devices, such as "NVIDIA Corporation AD107
// [GeForce RTX 4060]", into the card's name, its chip and its family.
func Family(long string) (name, made, family string) {
	name = strings.TrimSpace(strings.TrimPrefix(long, "NVIDIA Corporation"))
	if made = chip.FindString(long); made != "" {
		family = families[made[:2]]
	}
	if a, b := strings.Index(long, "["), strings.LastIndex(long, "]"); a >= 0 && b > a {
		name = "Nvidia " + long[a+1:b]
	}
	return name, made, family
}

// Names has each card's long name and its number for the driver, by its place such as
// "0000:01:00.0". proc is /proc.
func Names(proc string) (uuids, numbers map[string]string) {
	uuids, numbers = map[string]string{}, at(proc)
	for p := range numbers {
		b, _ := os.ReadFile(filepath.Join(proc, "driver/nvidia/gpus", p, "information"))
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, _ := strings.Cut(l, ":"); strings.TrimSpace(k) == "GPU UUID" {
				uuids[p] = strings.TrimSpace(v)
			}
		}
	}
	return uuids, numbers
}
