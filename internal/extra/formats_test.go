package extra

import (
	"slices"
	"testing"
)

func TestFormats(t *testing.T) {
	l, d := readFormats(`libva info: VA-API version 1.22.0
vainfo: VA-API version: 1.22 (libva 2.22.0)
vainfo: Driver version: Intel iHD driver for Intel(R) Gen Graphics - 25.2.3 ()
vainfo: Supported profile and entrypoints
      VAProfileNone                   :	VAEntrypointVideoProc
      VAProfileH264Main               :	VAEntrypointVLD
      VAProfileH264Main               :	VAEntrypointEncSliceLP
      VAProfileJPEGBaseline           :	VAEntrypointVLD
      VAProfileJPEGBaseline           :	VAEntrypointEncPicture
      VAProfileHEVCMain               :	VAEntrypointVLD
      VAProfileHEVCMain10             :	VAEntrypointVLD
      VAProfileHEVCMain10             :	VAEntrypointEncSlice
      VAProfileVP9Profile2            :	VAEntrypointVLD
      VAProfileSomethingNew           :	VAEntrypointVLD
`)
	want := []Format{{"H.264", 8, true, true}, {"H.265", 8, true, false}, {"H.265", 10, true, true}, {"VP9", 10, true, false}, {"JPEG", 8, true, true}}
	if !slices.Equal(l, want) || d != "Intel iHD driver for Intel(R) Gen Graphics - 25.2.3 ()" {
		t.Error(l, d)
	}
	if l, _ := readFormats("error: failed to initialize display"); len(l) != 0 {
		t.Error(l)
	}
}
