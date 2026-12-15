package stickmaker

import "testing"

func TestOwn(t *testing.T) {
	if own("quiet arknas.slot=a arknas.id=1a2b3c4d x") != "1a2b3c4d" || own("root=/dev/sda1") != "" {
		t.Error("the stick's number")
	}
	if running("", "sda") || !running("1a2b3c4d", "no-such-drive") {
		t.Error("what can't be read must count as the stick, but only on ArkNAS")
	}
}
