package docker

import (
	"slices"
	"testing"
)

func TestCardUse(t *testing.T) {
	gpu := func(ids ...string) []DeviceRequest {
		return []DeviceRequest{{Count: -1, DeviceIDs: ids, Capabilities: [][]string{{"gpu"}}}}
	}
	for i, x := range []struct {
		env     []string
		runtime string
		rs      []DeviceRequest
		want    []string
	}{{nil, "", nil, nil}, {[]string{"NVIDIA_VISIBLE_DEVICES=all"}, "runc", nil, nil}, {nil, "nvidia", nil, []string{"all"}}, {[]string{"NVIDIA_VISIBLE_DEVICES=void"}, "nvidia", nil, nil}, {[]string{"NVIDIA_VISIBLE_DEVICES=0,GPU-b"}, "nvidia", nil, []string{"0", "GPU-b"}}, {nil, "", gpu(), []string{"all"}}, {nil, "", gpu("1"), []string{"1"}}} {
		if got := wants(x.env, x.runtime, x.rs); !slices.Equal(got, x.want) {
			t.Error(i, got)
		}
	}
}
