package manage

import (
	"fmt"
	"testing"
)

func TestKeys(t *testing.T) {
	got := fmt.Sprint(gives("keymaps 0-127\nkeycode 21 = +z +Z\nkeycode 39 = +U+00f6 +U+00d6\nkeycode 26 = semicolon colon\nkeycode 12 = strange thing\n"))
	if got != "[{right of T z} {right of L ö} {right of P ;}]" {
		t.Error(got)
	}
}
