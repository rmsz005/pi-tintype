#!/bin/sh
# Test of deploy/pi/scripts/security-report with a sample journal and sample keys.
# The script fixes its own PATH and reads /etc/passwd, so the test runs a copy with those two
# pointed at a fake bin folder and a fake passwd file. Needs ssh-keygen and python3.
#
#   tools/security-report.test.sh
set -eu
cd "$(dirname "$0")/.."
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
fail() { echo "security-report.test: $*" >&2; exit 1; }

# Two homes: a person (root) with a plain key and a key with from= and no-pty only (not restricted: it has no
# forced command), and a system user with a forced-command key.
mkdir -p "$T/root/.ssh" "$T/var/lib/puller/.ssh" "$T/bin"
ssh-keygen -q -t ed25519 -N '' -C person -f "$T/person"
ssh-keygen -q -t ed25519 -N '' -C puller -f "$T/puller"
ssh-keygen -q -t ed25519 -N '' -C fenced -f "$T/fenced"
cp "$T/person.pub" "$T/root/.ssh/authorized_keys"
printf 'from="192.0.2.8",no-pty %s\n' "$(cat "$T/fenced.pub")" >> "$T/root/.ssh/authorized_keys"
printf 'restrict,command="/usr/local/bin/pull" %s\n' "$(cat "$T/puller.pub")" > "$T/var/lib/puller/.ssh/authorized_keys"
printf 'root:x:0:0:root:%s:/bin/sh\npuller:x:900:900::%s/:/usr/sbin/nologin\nnobody:x:65534:65534::/nonexistent:/usr/sbin/nologin\n' \
	"$T/root" "$T/var/lib/puller" > "$T/passwd"
fp() { ssh-keygen -l -E sha256 -f "$1" | awk '{print $2}'; }
P=$(fp "$T/person.pub")
J=$(fp "$T/puller.pub")
F=$(fp "$T/fenced.pub")

# Sample journal: 2000 pulls by the forced-command key (one a minute, about 33 h), one pull with the same key
# from a new address, 4 other events.
awk -v j="$J" -v p="$P" -v f="$F" 'BEGIN {
	print "2026-11-01T00:00:00+0100 pi dropbear[10]: [10] Nov 01 00:00:00 Bad password attempt for '\''root'\'' from 203.0.113.9:4000"
	for (i = 0; i < 2000; i++) {
		printf "2026-11-01T%02d:%02d:00+0100 pi dropbear[%d]: [%d] Nov 01 %02d:%02d:00 Pubkey auth succeeded for '\''puller'\'' with ssh-ed25519 key %s from 192.0.2.5:%d\n", \
			int(i / 60) % 24, i % 60, 100 + i, 100 + i, int(i / 60) % 24, i % 60, j, 40000 + i
		if (i == 1000) printf "2026-11-01T16:41:00+0100 pi dropbear[9]: [9] Nov 01 16:41:00 Pubkey auth succeeded for '\''root'\'' with ssh-ed25519 key %s from 192.0.2.7:5000\n", p
		if (i == 1200) printf "2026-11-01T20:00:30+0100 pi dropbear[8]: [8] Nov 01 20:00:30 Pubkey auth succeeded for '\''puller'\'' with ssh-ed25519 key %s from 198.51.100.20:7000\n", j
	}
	print "2026-11-02T08:00:00+0100 pi dropbear[13]: [13] Nov 02 08:00:00 Pubkey auth succeeded for '\''root'\'' with ssh-ed25519 key " f " from 192.0.2.8:5100"
	print "2026-11-02T09:00:00+0100 pi sshd[11]: Accepted publickey for puller from 192.0.2.5 port 5 ssh2: ED25519 " j
	print "2026-11-02T09:01:00+0100 pi dropbear[12]: [12] Nov 02 09:01:00 Exit before auth from <198.51.100.1:6000>: Exited normally"
}' > "$T/journal"
printf '#!/bin/sh\ncat %s/journal\n' "$T" > "$T/bin/journalctl"
printf '#!/bin/sh\n' > "$T/bin/ss"
# Three running services: root (empty User=), a named user, a dynamic user with no User= (named after the unit).
printf 'a.service loaded active running A\nb.service loaded active running B\nc.service loaded active running C\n' > "$T/units"
printf 'Id=a.service\nUser=\nDynamicUser=no\n\nUser=tintype\nId=b.service\nDynamicUser=no\n\nId=c.service\nUser=\nDynamicUser=yes\n' > "$T/show"
# shellcheck disable=SC2016 # $* belongs to the fake systemctl, not to this script.
printf '#!/bin/sh\ncase "$1 $*" in list-units*running*) cat %s/units ;; show*) cat %s/show ;; esac\n' "$T" "$T" > "$T/bin/systemctl"
chmod +x "$T/bin/journalctl" "$T/bin/ss" "$T/bin/systemctl"

sed "s|^PATH=.*|PATH=$T/bin:/usr/sbin:/usr/bin:/sbin:/bin|; s|/etc/passwd|$T/passwd|" \
	deploy/pi/scripts/security-report > "$T/report.sh"
sh "$T/report.sh" > "$T/out"

python3 - "$T/out" "$P" "$J" "$F" <<'EOF' || fail "unexpected report"
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1])]
person, puller, fenced = sys.argv[2], sys.argv[3], sys.argv[4]
assert rows[-1] == {"section": "end"}, rows[-1]
assert len(rows) < 2000, len(rows)
svc = [r for r in rows if r["section"] == "service"]
assert svc == [{"section": "service", "unit": "a.service", "user": "root", "dynamic_user": "no"},
               {"section": "service", "unit": "b.service", "user": "tintype", "dynamic_user": "no"},
               {"section": "service", "unit": "c.service", "user": "c", "dynamic_user": "yes"}], svc
keys = {r["fingerprint"]: r for r in rows if r["section"] == "authorized_key"}
assert keys[person]["restricted"] is False, keys
assert keys[puller]["restricted"] is True, keys
assert keys[fenced]["restricted"] is False, keys
assert keys[puller]["file"].endswith("/var/lib/puller/.ssh/authorized_keys"), keys
ssh = [r["event"] for r in rows if r["section"] == "ssh"]
assert len(ssh) == 4, ssh
assert ssh[0].startswith("Bad password attempt for 'root'"), ssh
assert ssh[1].startswith("Pubkey auth succeeded for 'root'") and person in ssh[1], ssh
assert ssh[2].startswith("Pubkey auth succeeded for 'root'") and fenced in ssh[2], ssh
assert ssh[3].startswith("Exit before auth"), ssh
win = [r for r in rows if r["section"] == "ssh-window"]
assert win == [{"section": "ssh-window", "since": "-7d", "listed": 4, "left_out": 0}], win
summ = [r for r in rows if r["section"] == "ssh-summary"]
assert summ == [{"section": "ssh-summary", "user": "puller", "fingerprint": puller, "from": "192.0.2.5", "ok": 2001,
                 "first": "2026-11-01T00:00:00+0100", "last": "2026-11-02T09:00:00+0100"},
                {"section": "ssh-summary", "user": "puller", "fingerprint": puller, "from": "198.51.100.20", "ok": 1,
                 "first": "2026-11-01T20:00:30+0100", "last": "2026-11-01T20:00:30+0100"}], summ
EOF

# The cap: 1600 refusals, only the newest 1500 are listed.
awk 'BEGIN { for (i = 0; i < 1600; i++) printf "2026-11-01T00:00:00+0100 pi dropbear[1]: [1] Nov 01 00:00:00 Bad password attempt for '\''root'\'' from 203.0.113.%d:1\n", i % 250 }' > "$T/journal"
sh "$T/report.sh" > "$T/out"
[ "$(grep -c '"section":"ssh"' "$T/out")" = 1500 ] || fail "cap: not 1500 ssh lines"
grep -q '"section":"ssh-window","since":"-7d","listed":1500,"left_out":100' "$T/out" || fail "cap: wrong ssh-window"
echo "security-report.test: ok"
