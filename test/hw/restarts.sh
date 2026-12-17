#!/usr/bin/env bash
# Restarts an ArkNAS PC again and again, from another computer, and checks each start.
#
#   restarts.sh [--dry-run] [--risky] [--update FILE] HOST [COUNT]
#
# HOST as for ssh, such as root@nas.local, with key login. COUNT defaults to 20.
#
# Each start: the pool is imported, the shares are there, the containers that ran before run again,
# no unit failed. Writes to the boot stick during each start are counted; above 5 MB it stops.
# The first restart comes 1 s after a change that ArkNAS saves a little later (the container
# arknas-hw-keep's "wait"); it must be kept, because a shutdown saves at once.
#   --update FILE  first installs an update file through ArkNAS's updater, restarts, and checks
#                  the version, the confirmed slot, the settings and the pool
#   --risky        afterwards: 5 resets without shutdown (sysrq b), and the round trip to the
#                  other version and back. They may need someone at the machine
# Only `systemctl reboot` and sysrq b are used, never poweroff. The report goes to ./restarts-TIME.txt.
set -euo pipefail

dry=0 risky=0 update=""
while [[ ${1:-} == --* ]]; do
	case $1 in
	--dry-run) dry=1 ;;
	--risky) risky=1 ;;
	--update) update=${2:?"--update needs a file"}; shift ;;
	*) echo "unknown option $1" >&2; exit 2 ;;
	esac
	shift
done
host=${1:?"usage: restarts.sh [--dry-run] [--risky] [--update FILE] HOST [COUNT]"}
count=${2:-20}
pool=${POOL:-fast}
limit_mb=${STICK_MB_PER_BOOT:-5}
settle=${SETTLE_SECONDS:-180}
crashes=${CRASHES:-5}
here=$(cd "$(dirname "$0")" && pwd)
[[ -z $update || -f $update ]] || { echo "no file $update" >&2; exit 2; }

dir=$(mktemp -d "${TMPDIR:-/tmp}/arknas-hw.XXXXXX")
sock="$dir/ssh"
report="restarts-$(date +%Y%m%d-%H%M%S).txt"
opts=(-o ControlMaster=auto -o ControlPath="$sock" -o ControlPersist=60 -o ConnectTimeout=10 -o ServerAliveInterval=5 -o ServerAliveCountMax=3 -o BatchMode=yes)
[ -z "${KNOWN_HOSTS:-}" ] || opts+=(-o UserKnownHostsFile="$KNOWN_HOSTS") # a host key list of its own, if wanted

say() { local l; l="$(date +%H:%M:%S) $*"; echo "$l"; [[ $dry == 1 ]] || echo "$l" >>"$report"; }
on() { ssh "${opts[@]}" "$host" "$@"; }
ctl() { on python3 - "$@" <"$here/hwctl.py"; } # the PC's side; it only reads, except keep-* , update-file and back
quit() { ssh "${opts[@]}" -O exit "$host" >/dev/null 2>&1 || true; }
look() { ctl look "$pool"; }
get() { sed -n "s/^$1=//p" <<<"$2"; }
trap 'quit; rm -rf "$dir"' EXIT
trap 'say "stopped"; exit 130' INT TERM

first=$(look)
stick=$(get stick "$first")
[[ $stick != "?" && -n $stick ]] || { say "REFUSED: the boot stick can't be told for sure"; exit 3; }
say "host $host, $count restarts; stick $stick (limit $limit_mb MB of writes per start); pool $pool on $(get pool_disks "$first")"
say "before: version $(get version "$first") (slot $(get slot "$first"), confirmed $(get confirmed "$first")); pool $(get pool "$first"); shares: $(get shares "$first"); running: $(get running "$first")"
say "plan: ${update:+update from $(basename "$update"), }$count restarts (the first right after a change)$([[ $risky == 1 ]] && echo ", then $crashes resets without shutdown and the round trip to the other version")"
if [[ $dry == 1 ]]; then say "dry run: nothing changed"; exit 0; fi
[[ $(get pool "$first") == ONLINE ]] || { say "REFUSED: the pool $pool isn't ONLINE before the first restart"; exit 3; }

bad=0 n=0
# down HOW: restarts the server by "reboot" or "crash", waits until it's back and settled, checks it.
# Sets $now to its look. Returns 1 if something isn't right.
down() {
	local was t0 x b up wait mb problems=()
	n=$((n + 1))
	was=$(get boot "$(look)")
	t0=$(date +%s)
	if [[ $1 == crash ]]; then
		# no sync and no shutdown: as if the power went. The connection just ends.
		timeout 20 ssh "${opts[@]}" "$host" 'echo b > /proc/sysrq-trigger' >/dev/null 2>&1 || true
	else
		on systemctl reboot || true
	fi
	quit
	sleep 20
	now=""
	while (($(date +%s) - t0 < 1500)); do
		if x=$(look 2>/dev/null) && b=$(get boot "$x") && [[ -n $b && $b != "$was" ]]; then now=$x; break; fi
		sleep 10
	done
	if [[ -z $now ]]; then say "start $n ($1): the server didn't come back within 25 minutes"; exit 1; fi
	up=$(($(date +%s) - t0))
	wait=$((settle - $(get uptime "$now")))
	((wait > 0)) && sleep "$wait"
	now=$(look)
	mb=$(($(get stick_sectors "$now") * 512 / 1048576))
	[[ $(get pool "$now") == ONLINE ]] || problems+=("pool $(get pool "$now")")
	[[ $(get shares "$now") == "$(get shares "$first")" ]] || problems+=("shares: $(get shares "$now")")
	for c in $(get running "$first"); do [[ " $(get running "$now") " == *" $c "* ]] || problems+=("container $c doesn't run"); done
	[[ -z $(get failed "$now" | tr -d ' ') ]] || problems+=("failed: $(get failed "$now")")
	say "start $n ($1): back after ${up}s, state $(get state "$now"), version $(get version "$now") slot $(get slot "$now"), stick ${mb} MB written since the start${problems[*]:+; ${problems[*]}}"
	if ((mb > limit_mb)); then say "STOP: one start wrote ${mb} MB to the stick, more than $limit_mb MB"; exit 2; fi
	((${#problems[@]} == 0)) || { bad=$((bad + 1)); return 1; }
}
check() { # check WHAT CONDITION-RESULT
	if [[ $2 == ok ]]; then say "ok: $1"; else say "FAIL: $1 ($2)"; bad=$((bad + 1)); fi
}
kept() { # kept VALUE WHAT: the container's setting has the value that was set before
	check "$2: the change made before is kept" "$(ctl keep-check "$1")"
}

ctl keep-make >/dev/null
trap 'ctl keep-remove >/dev/null 2>&1 || true; quit; rm -rf "$dir"' EXIT

# ---- an update through ArkNAS's own updater
if [[ -n $update ]]; then
	before=$(ctl update-state)
	on mkdir -p /run/arknas-stress
	say "sending $(basename "$update") ($(($(wc -c <"$update") / 1048576)) MB) to the PC's memory"
	scp -q "${opts[@]}" "$update" "$host:/run/arknas-stress/u.update"
	r=$(ctl update-file /run/arknas-stress/u.update) || { on rm -f /run/arknas-stress/u.update; say "FAIL: the updater refused it: $r"; exit 1; }
	on rm -f /run/arknas-stress/u.update
	check "the update is installed and waits for the restart" "$([[ $(get next "$r") == true ]] && echo ok || echo "next=$(get next "$r")")"
	v=$(ctl keep-change)
	down reboot || true
	for _ in $(seq 60); do # it confirms itself when it works
		s=$(ctl update-state); [[ $(get confirmed "$s") == true ]] && break; sleep 10
	done
	check "the new version runs: $(get version "$before") $(get build "$before") -> $(get version "$s") $(get build "$s")" "$([[ $(get build "$s") != "$(get build "$before")" ]] && echo ok || echo "same build")"
	# trial stays in the boot line for the whole first start; confirmed is what counts
	check "from the other slot ($(get slot "$before") -> $(get slot "$s")), confirmed" "$([[ $(get slot "$s") != "$(get slot "$before")" && $(get confirmed "$s") == true ]] && echo ok || echo "slot $(get slot "$s") confirmed $(get confirmed "$s") trial $(get trial "$s")")"
	kept "$v" "after the update"
fi

# ---- clean restarts; the first right after a change
for ((i = 1; i <= count; i++)); do
	if ((i == 1)); then
		v=$(ctl keep-change)
		sleep 1
		down reboot || true
		kept "$v" "a restart 1 s after a change (saved at shutdown)"
	else
		down reboot || true
	fi
done

# ---- risky: resets without shutdown, and the round trip to the other version
if [[ $risky == 1 ]]; then
	for ((i = 1; i <= crashes; i++)); do
		v=$(ctl keep-change)
		sleep 130 # ArkNAS saves within 2 minutes of a change
		down crash || true
		kept "$v" "reset $i without shutdown, 130 s after a change"
	done
	s=$(ctl update-state)
	if [[ -z $(get other "$s") || $(get update_failed "$s") == true ]]; then
		say "skipped the round trip: there is no other version that works on the stick"
	else
		slot=$(get slot "$s")
		ctl back >/dev/null
		down reboot || true
		t=$(ctl update-state)
		check "the other version runs: $(get version "$t") from slot $(get slot "$t")" "$([[ $(get slot "$t") != "$slot" ]] && echo ok || echo "still slot $slot")"
		v=$(ctl keep-change)
		ctl back >/dev/null
		down reboot || true
		t=$(ctl update-state)
		check "and back: $(get version "$t") from slot $(get slot "$t")" "$([[ $(get slot "$t") == "$slot" ]] && echo ok || echo "slot $(get slot "$t")")"
		kept "$v" "a change made on the other version"
	fi
fi

say "done: $n starts, $bad problems; report $report"
((bad == 0))
