package script

import "strings"

// Scenario is a named script. Each covers states or errors from the driver's
// documentation, or a trap found while reading how it behaves.
type Scenario struct{ Name, Text string }

// single and double are ready, checked arrays with one and two parity disks.
const (
	single = `
disk p 8192
disk a 8192
disk b 4096
load empty
put 0 p
put 1 a
put 2 b
cmd start NEW_ARRAY
write 1 0 8 11
write 2 0 8 12
write 1 2040 8 13
write 2 1016 8 14
cmd check
wait
cmd stop
load keep
put 0 p
put 1 a
put 2 b
`
	double = `
disk p 8192
disk q 8192
disk a 8192
disk b 4096
disk c 6144
load empty
put 0 p
put 1 a
put 2 b
put 4 c
put 29 q
cmd start NEW_ARRAY
write 1 0 8 11
write 2 0 8 12
write 4 0 8 13
write 1 2040 8 14
write 4 1528 8 15
cmd check
wait
cmd stop
load keep
put 0 p
put 1 a
put 2 b
put 4 c
put 29 q
`
	check = "\ncmd check NOCORRECT\nwait\n"
)

var Scenarios = []Scenario{
	{"new-single", single + "file\ncmd start" + check + "read 1 0 8\nread 2 1016 8\ncmd stop\nraw p 0 8\nraw p 2040 8\nraw a 0 8\n"},
	{"new-double", double + "file\ncmd start" + check + "cmd stop\nraw p 0 8\nraw q 0 8\nraw q 1528 8\nraw q 2040 8\n"},
	{"no-parity", "disk a 4096\ndisk b 4096\nload empty\nput 1 a\nput 3 b\ncmd start NEW_ARRAY\nfile\nwrite 1 0 4 5\nread 1 0 4\ncmd check\nwait\ncmd stop\nload keep\nput 1 a\nput 3 b\ncmd start\nread 1 0 4\n"},
	{"one-data-disk", "disk p 4096\ndisk a 4096\nload empty\nput 0 p\nput 1 a\ncmd start NEW_ARRAY\ncmd check\nwait\nwrite 1 3 4 5\ncmd stop\nraw p 3 4\nraw a 3 4\n"},
	{"trust-parity", "disk p 4096\ndisk a 4096\ndisk b 4096\npoke a 0 4 1\npoke b 0 4 1\nload empty\ncmd set invalidslot 98\nput 0 p\nput 1 a\nput 2 b\ncmd start NEW_ARRAY" + check + "file\n"},
	{"trust-single-parity", "disk p 4096\ndisk a 4096\ndisk b 4096\npoke a 0 4 1\npoke b 0 4 1\npoke b 9 1 2\nload empty\ncmd set invalidslot 98 29\nput 0 p\nput 1 a\nput 2 b\ncmd start NEW_ARRAY" + check + "cmd check CORRECT\nwait\ncmd set md_write_method 1\nwrite 1 20 4 3\n" + check + "file\n"},
	{"trust-parity-no-second", "disk p 4096\ndisk a 4096\ndisk b 4096\nload empty\ncmd set invalidslot 99\nput 0 p\nput 1 a\nput 2 b\ncmd start NEW_ARRAY" + check + "file\n"},
	{"new-rebuild-data", "disk p 4096\ndisk a 4096\ndisk b 4096\npoke p 0 4 1\nload empty\ncmd set invalidslot 1 29\nput 0 p\nput 1 a\nput 2 b\ncmd start NEW_ARRAY\ncmd check\nwait\nread 1 0 4\nfile\ncmd set invalidslot\n"},

	{"replace-disk", single + `
none 1
cmd start DISABLE_DISK
file
read 1 0 8
write 1 100 4 21
write 2 100 4 22
read 1 100 4
cmd check NOCORRECT
wait
cmd stop
load keep
disk n 8192
put 0 p
put 1 n
put 2 b
cmd start RECON_DISK
read 1 100 4
write 1 200 4 23
cmd check
wait
read 1 0 8
read 1 200 4
cmd stop
load keep
put 0 p
put 1 n
put 2 b
cmd start
cmd check NOCORRECT
wait
cmd stop
raw n 0 8
raw n 100 4
raw n 200 4
raw n 2040 8
file
`},
	{"replace-directly", single + "disk n 8192\nput 1 n\nload keep\nput 0 p\nput 1 n\nput 2 b\ncmd start RECON_DISK\nread 1 0 8\ncmd check\nwait\nfile\ncmd stop\nraw n 0 8\nraw n 2040 8\n"},
	{"replace-with-larger", single + "disk n 8192\nload keep\nput 0 p\nput 1 a\nput 2 n\ncmd start RECON_DISK\nfile\ncmd check\nwait\nread 2 0 8\nread 2 1016 8\nread 2 1030 4\ncmd check NOCORRECT\nwait\n"},
	{"replace-too-small", single + "disk n 4096\nload keep\nput 0 p\nput 1 n\nput 2 b\ncmd start RECON_DISK\ncmd start ERROR:NEW_DISK_TOO_SMALL\n"},
	{"old-disk-returns", single + "none 1\ncmd start DISABLE_DISK\nwrite 1 0 4 31\ncmd stop\nload keep\nput 0 p\nput 1 a\nput 2 b\ncmd start\nread 1 0 4\nfile\n"},
	{"old-disk-after-removal", single + "none 1\ncmd start DISABLE_DISK\ncmd stop\nload keep\nput 0 p\nnone 1\nput 2 b\ncmd start\nread 1 0 8\ncmd stop\nload keep\nput 0 p\nput 1 a\nput 2 b\ncmd start RECON_DISK\ncmd check\nwait\nread 1 0 8\n"},
	{"rebuild-target-vanishes", single + "disk n 8192\nload keep\nput 0 p\nput 1 n\nput 2 b\ncmd start RECON_DISK\ncmd stop\nload keep\nput 0 p\nnone 1\nput 2 b\ncmd start\nread 1 0 8\nfile\n"},
	{"two-missing", double + "none 1\nnone 4\ncmd start DISABLE_DISK\nread 1 0 8\nread 4 1528 8\nwrite 1 50 4 41\nwrite 2 50 4 42\nwrite 4 50 4 43\nread 1 50 4\ncmd check NOCORRECT\nwait\ncmd stop\nload keep\ndisk m 8192\ndisk n 6144\nput 0 p\nput 1 m\nput 2 b\nput 4 n\nput 29 q\ncmd start RECON_DISK\ncmd check\nwait\ncmd check NOCORRECT\nwait\ncmd stop\nraw m 0 8\nraw m 50 4\nraw n 0 8\nraw n 50 4\nraw n 1528 8\nfile\n"},
	{"one-back-one-missing", double + "none 1\nnone 2\ncmd start DISABLE_DISK\ncmd stop\nload keep\ndisk n 8192\nput 0 p\nput 1 n\nnone 2\nput 4 c\nput 29 q\ncmd start RECON_DISK\nread 2 0 8\ncmd check\nwait\nread 1 0 8\nread 2 0 8\ncmd stop\nraw n 0 8\nfile\n"},
	{"data-and-parity-missing", double + "none 0\nnone 2\ncmd start DISABLE_DISK\nread 2 0 8\nwrite 2 9 2 44\nread 2 9 2\ncmd stop\nload keep\ndisk m 8192\ndisk n 4096\nput 0 m\nput 1 a\nput 2 n\nput 4 c\nput 29 q\ncmd start RECON_DISK\ncmd check\nwait\ncmd check NOCORRECT\nwait\nread 2 9 2\n"},
	{"data-and-second-parity-missing", double + "none 29\nnone 2\ncmd start DISABLE_DISK\nread 2 0 8\nwrite 2 9 2 44\ncmd stop\nload keep\ndisk m 8192\ndisk n 4096\nput 0 p\nput 1 a\nput 2 n\nput 4 c\nput 29 m\ncmd start RECON_DISK\ncmd check\nwait\ncmd check NOCORRECT\nwait\nread 2 9 2\n"},
	{"too-many-missing", single + "none 1\nnone 2\ncmd start ERROR:TOO_MANY_MISSING_DISKS\ncmd start DISABLE_DISK\n"},
	{"three-missing", double + "none 1\nnone 2\nnone 4\ncmd start DISABLE_DISK\n"},
	{"missing-and-wrong", double + "disk n 8192\nload keep\nput 0 p\nput 1 n\nnone 2\nput 4 c\nput 29 q\n"},
	{"swapped-slots", double + "load keep\nput 0 p\nput 1 c\nput 2 b\nput 4 a\nput 29 q\n"},
	{"parity-upgrade", single + "disk n 12288\nload keep\nput 0 n\nput 1 a\nput 2 b\ncmd start RECON_DISK\ncmd check\nwait\ncmd check NOCORRECT\nwait\nfile\n"},
	{"parity-missing", single + "none 0\ncmd start DISABLE_DISK\nwrite 1 5 2 51\ncmd check NOCORRECT\nwait\ncmd stop\nload keep\nput 0 p\nput 1 a\nput 2 b\ncmd start\nread 1 5 2\n"},
	{"add-second-parity", single + "disk q 8192\nload keep\nput 0 p\nput 1 a\nput 2 b\nput 29 q\ncmd start RECON_DISK\ncmd check\nwait\ncmd check NOCORRECT\nwait\nfile\n"},
	{"parity-swap", single + `
none 1
cmd start DISABLE_DISK
cmd stop
load keep
disk n 12288
put 0 p
put 1 p
put 2 b
load keep
put 0 n
put 1 p
put 2 b
cmd start SWAP_DSBL
file
cmd check
wait
file
`},
	{"parity-too-small", "disk p 4096\ndisk a 8192\nload empty\nput 0 p\nput 1 a\ncmd start NEW_ARRAY\ncmd start ERROR:PARITY_NOT_BIGGEST\n"},
	{"second-parity-smaller", "disk p 8192\ndisk q 4096\ndisk a 4096\nload empty\nput 0 p\nput 29 q\nput 1 a\ncmd start NEW_ARRAY\ncmd check\nwait\ncmd check NOCORRECT\nwait\nfile\n"},
	{"only-parity", "disk p 4096\nload empty\nput 0 p\ncmd start NEW_ARRAY\n"},
	{"nothing", "load empty\ncmd start\ncmd check\ncmd start STARTED\ncmd stop\nfile\n"},

	{"add-disk", single + "disk n 4096\npoke n 0 8 61\nput 3 n\ncmd start\nfile\nread 3 0 4\nread 1 0 8\ncmd check\nwait\nread 3 0 8\nfile\ncmd check NOCORRECT\nwait\nwrite 3 7 2 62\ncmd stop\nraw n 0 8\n"},
	{"add-cleared-disk", single + "disk n 4096\nput 3 n erased\ncmd start\nfile\ncmd check NOCORRECT\nwait\n"},
	{"add-uncleared-as-cleared", single + "disk n 4096\npoke n 0 8 61\nput 3 n erased\ncmd start\ncmd check NOCORRECT\nwait\n"},
	{"add-without-parity", "disk a 4096\ndisk b 4096\nload empty\nput 1 a\ncmd start NEW_ARRAY\ncmd stop\nload keep\nput 1 a\nput 2 b\ncmd start\nfile\ncmd check\nwait\n"},
	{"add-two-disks", double + "disk m 4096\ndisk n 6144\npoke m 0 4 1\npoke n 1500 4 1\nput 3 m\nput 5 n\ncmd start\ncmd check\nwait\ncmd check NOCORRECT\nwait\nread 5 1500 4\nfile\n"},
	{"add-while-missing", single + "disk n 4096\nload keep\nput 0 p\nnone 1\nput 2 b\nput 3 n\ncmd start ERROR:INVALID_EXPANSION\n"},
	{"add-while-replacing", single + "disk n 8192\ndisk m 4096\nload keep\nput 0 p\nput 1 n\nput 2 b\nput 3 m\n"},
	{"add-while-degraded", single + "none 1\ncmd start DISABLE_DISK\ncmd stop\nload keep\ndisk m 4096\nput 0 p\nnone 1\nput 2 b\nput 3 m\ncmd start\ncmd check\nwait\nread 1 0 8\ncmd check NOCORRECT\nwait\n"},
	{"add-larger-than-parity", single + "disk n 12288\nput 3 n\ncmd start\n"},

	{"bad-parity-found", single + "poke p 3 1 71\npoke p 500 2 72\npoke b 700 1 73\ncmd start" + check + "cmd check CORRECT\nwait\ncmd check NOCORRECT\nwait\n"},
	{"bad-double-parity", double + "poke p 3 1 71\npoke q 500 2 72\npoke q 3 1 74\npoke c 700 1 73\ncmd start" + check + "cmd check CORRECT\nwait\ncmd check NOCORRECT\nwait\n"},
	{"bad-parity-one-missing", double + "poke q 500 2 72\nnone 1\ncmd start DISABLE_DISK" + check + "cmd check CORRECT\nwait\ncmd check NOCORRECT\nwait\n"},
	{"check-from-offset", single + "poke p 3 1 71\npoke p 900 1 71\ncmd start\ncmd check NOCORRECT 4096\nwait\ncmd check NOCORRECT 4097\ncmd check NOCORRECT 16384\ncmd check NOCORRECT 16376\nwait\n"},
	{"check-options", single + "cmd check\ncmd nocheck\ncmd start\ncmd check nocorrect\nwait\ncmd check sideways\ncmd nocheck sideways\ncmd nocheck pause\ncmd nocheck\ncmd check RESUME\n"},
	{"check-before-status", single + "cmd start\ncmd stop\nload keep\nblind import 0 ark-p 64 8192 0 Maker_p\nblind import 1 ark-a 64 8192 0 Maker_a\nblind import 2 ark-b 64 4096 0 Maker_b\nblind start\nblind check\ncmd status\ncmd check\nwait\n"},

	{"read-error-in-check", single + "cmd start\nfresh\ncmd set rderror 1\ncmd check NOCORRECT\nwait\ncmd check NOCORRECT\nwait\n"},
	{"read-error-in-parity", double + "cmd start\nfresh\ncmd set rderror 29\nfresh\ncmd set rderror 0\ncmd check NOCORRECT\nwait\ncmd check NOCORRECT\nwait\n"},
	{"read-error-on-read", single + "cmd start\nfresh\ncmd set rderror 1\nread 1 300 1\nread 1 300 1\ncmd stop\nraw a 300 1\n"},
	{"read-error-two-parities", double + "cmd start\nfresh\ncmd set rderror 1\nread 1 300 1\nfresh\ncmd set rderror 2\nwrite 2 310 1 5\nread 2 310 1\n"},
	{"read-error-without-parity", "disk a 4096\nload empty\nput 1 a\ncmd start NEW_ARRAY\nfresh\ncmd set rderror 1\nread 1 300 1\nread 1 310 1\n"},
	{"read-error-in-rebuild", single + "disk n 8192\nload keep\nput 0 p\nput 1 n\nput 2 b\ncmd start RECON_DISK\nfresh\ncmd set rderror 2\ncmd check CORRECT 2400\nwait\nfile\n"},
	{"read-error-in-double-rebuild", double + "disk n 8192\nload keep\nput 0 p\nput 1 n\nput 2 b\nput 4 c\nput 29 q\ncmd start RECON_DISK\nfresh\ncmd set rderror 2\ncmd check\nwait\nread 1 0 8\ncmd check NOCORRECT\nwait\n"},

	{"write-error-data", single + "cmd start\nfresh\ncmd set wrerror 1\nwrite 1 20 1 81\nread 1 20 1\nfile\nwrite 1 21 1 82\nread 1 21 1\nread 1 0 8\ncmd check NOCORRECT\nwait\ncmd stop\nload keep\nput 0 p\nput 1 a\nput 2 b\ncmd start\nread 1 20 1\n"},
	{"write-error-parity", single + "cmd start\nfresh\ncmd set wrerror 0\nwrite 1 20 1 81\nread 1 20 1\nwrite 2 20 1 82\nfile\n"},
	{"write-error-three-times", double + "cmd start\nfresh\ncmd set wrerror 1\nwrite 1 20 1 81\nfresh\ncmd set wrerror 2\nwrite 2 20 1 82\nread 1 20 1\nread 2 20 1\nfresh\ncmd set wrerror 4\nwrite 4 20 1 83\nread 1 0 8\nread 2 0 8\nfile\n"},
	{"write-error-without-parity", "disk a 4096\ndisk b 4096\nload empty\nput 1 a\nput 2 b\ncmd start NEW_ARRAY\nfresh\ncmd set wrerror 1\nwrite 1 0 1 5\nwrite 2 0 1 6\nread 2 0 1\nfile\n"},
	{"write-error-corrects", single + "poke p 3 1 71\ncmd start\nfresh\ncmd set wrerror 0\ncmd check CORRECT\nwait\nfile\n"},
	{"rebuild-write-method", double + "cmd start\ncmd set md_write_method 1\nwrite 1 70 2 91\nwrite 4 70 2 92\ncmd set md_write_method 2\ncmd set md_write_method\nwrite 2 70 2 93\ncmd check NOCORRECT\nwait\ncmd stop\nraw p 70 2\nraw q 70 2\n"},

	{"pause-resume", slow(single) + "cmd start\ncmd check NOCORRECT\npartly\ncmd check NOCORRECT\ncmd nocheck PAUSE\nfile\ncmd check RESUME\nwait\ncmd check RESUME\n"},
	{"cancel", slow(single) + "cmd start\ncmd check\npartly\ncmd nocheck\ncmd check RESUME\nfile\ncmd check NOCORRECT\nwait\n"},
	{"stop-during-rebuild", slow(single) + "disk n 65536 slow\nload keep\nput 0 p\nput 1 n\nput 2 b\ncmd start RECON_DISK\ncmd check\npartly\ncmd stop\nfile\nload keep\nput 0 p\nput 1 n\nput 2 b\ncmd start\nread 1 0 8\ncmd check\nwait\nread 1 0 8\nfile\n"},
	{"new-disk-fails-rebuild", slow(single) + "disk n 65536 slow\nload keep\nput 0 p\nput 1 n\nput 2 b\ncmd start RECON_DISK\nfresh\ncmd set wrerror 1\ncmd check\nwait\nread 1 0 8\nfile\n"},
	{"new-disk-fails-clear", slow(single) + "disk n 65536 slow\nput 3 n\ncmd start\nfresh\ncmd set wrerror 3\ncmd check\nwait\nread 3 0 1\nfile\n"},

	{"unplugged-at-assign", single + "load keep\ngone a\nput 0 p\nput 1 a\nput 2 b\nback a\nload keep\nput 0 p\nput 1 a\nput 2 b\ncmd start\nread 1 0 8\n"},
	{"unplugged-at-start", single + "gone a\ncmd start\nback a\ncmd start\nread 1 0 8\n"},
	{"unplugged-at-first-start", "disk p 4096\ndisk a 4096\nload empty\nput 0 p\nput 1 a\ngone a\ncmd start NEW_ARRAY\nfile\nback a\ncmd start NEW_ARRAY\nfile\n"},
	{"not-all-assigned", single + "load keep\nput 0 p\nput 1 a\ncmd start\nput 2 b\ncmd start\n"},
	{"nothing-assigned", single + "load keep\ncmd start\n"},
	{"assigned-twice", single + "put 1 a\nnone 2\nnone 2\nnone 2\nput 2 b\nload keep\nput 0 p\nput 1 a\nput 2 b\n"},
	{"stop-clears-error", single + "none 1\nnone 2\ncmd stop\ncmd start NEW_ARRAY\nload keep\nput 0 p\nput 1 a\nput 2 b\ncmd start\n"},
	{"starts-twice", single + "cmd start\ncmd start\ncmd start STARTED\nput 1 a\ncmd label x\ncmd stop\ncmd stop\ncmd start\nread 1 0 8\n"},
	{"wrong-start-state", single + "cmd start NEW_ARRAY\ncmd start RECON_DISK\ncmd start STOPPED\n"},
	{"device-in-use", single + "cmd start\nhold 1\ncmd stop\nrelease 1\ncmd stop\n"},
	{"array-file-lost", single + "load empty\nput 0 p\nput 1 a\nput 2 b\n"},
	{"array-file-damaged", single + "load damaged\nput 0 p\nput 1 a\nput 2 b\n"},
	{"old-array-file", single + "load v1\nput 0 p\nput 1 a\nput 2 b\nnone 29\ncmd start\nread 1 0 8" + check + "cmd label new\nfile\n"},
	{"same-serial-new-name", single + "load keep\nput 0 p\nput 1 a OtherMaker_Model_a\nput 2 b Maker_x\nfile\ncmd start\n"},
	{"label", "load empty\ncmd label TEST-ONLY\nfile\ncmd label 1234567890123456789012345678901\ncmd label 12345678901234567890123456789012\ncmd label\nfile\n"},
	{"bad-commands", "load empty\ncmd nonsense\ncmd import 30 x 0 4 0 y\ncmd import 1 ark-none 64 4096 0 y\ncmd set\ncmd set nonsense 1\ncmd set md_trace 0\ncmd set md_num_stripes 640\ncmd set md_num_stripes\ncmd status\ncmd dump\ncmd " + strings.Repeat("x", 256) + "\ncmd set " + strings.Repeat("y", 240) + "\n"},
}

// Crashes is kept apart: it brings down a system with the real driver. A missing
// disk is reported correctly, "stop" wipes that away, and "start" then works.
var Crashes = Scenario{"crash", single + "none 1\ncmd stop\nblind start\n"}

// Spoils is kept apart too: it damages memory the whole system shares. See
// sim.ErrSpoiled.
var Spoils = []Scenario{
	{"spoil-by-check", trusting + "cmd check CORRECT\nwait\n"},
	{"spoil-by-write", trusting + "cmd set md_write_method 1\nwrite 1 20 1 3\n"},
}

const trusting = "disk p 4096\ndisk a 4096\ndisk b 4096\npoke a 1023 1 1\nload empty\ncmd set invalidslot 98\nput 0 p\nput 1 a\nput 2 b\ncmd start NEW_ARRAY\n"

// slow makes the disks big and sluggish, so a check can be caught in the middle.
func slow(t string) string {
	t = strings.ReplaceAll(t, " 8192\n", " 65536 slow\n")
	return strings.ReplaceAll(t, " 4096\n", " 32768 slow\n")
}
