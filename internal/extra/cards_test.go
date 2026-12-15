package extra

import (
	"os"
	"testing"
)

func TestFamily(t *testing.T) {
	for long, want := range map[string][3]string{
		"NVIDIA Corporation AD107 [GeForce RTX 4060]":           {"Nvidia GeForce RTX 4060", "AD107", "Ada Lovelace"},
		"NVIDIA Corporation GP106GL [Quadro P2200]":             {"Nvidia Quadro P2200", "GP106GL", "Pascal"},
		"NVIDIA Corporation TU117M [GeForce GTX 1650 [Mobile]]": {"Nvidia GeForce GTX 1650 [Mobile]", "TU117M", "Turing"},
		"NVIDIA Corporation 10de:ffff":                          {"10de:ffff", "", ""},
	} {
		if n, c, f := Family(long); [3]string{n, c, f} != want {
			t.Error(long, n, c, f)
		}
	}
	d := t.TempDir()
	os.MkdirAll(d+"/driver/nvidia/gpus/0000:01:00.0", 0o755)
	os.WriteFile(d+"/driver/nvidia/gpus/0000:01:00.0/information", []byte("Model: \t X\nGPU UUID: \t GPU-a\nDevice Minor: \t 0\n"), 0o644)
	if u, n := Names(d); u["0000:01:00.0"] != "GPU-a" || n["0000:01:00.0"] != "0" {
		t.Error(u, n)
	}
}
