#!/bin/sh
# Test of deploy/pi/scripts/tintype-cert-install with a test CA. The script reads
# /etc/default/tintype-cert-install, so the test runs a copy pointed at its own
# settings file (test paths, the test CA, the current user and group). Needs openssl.
#
#   tools/cert-install.test.sh
set -eu
cd "$(dirname "$0")/.."
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
fail() { echo "cert-install.test: $*" >&2; exit 1; }

sed "s|/etc/default/tintype-cert-install|$T/conf|g" deploy/pi/scripts/tintype-cert-install > "$T/run"
mkdir "$T/tls"
cat > "$T/conf" <<EOF
NAME=cam.example.test
CERT=$T/tls/fullchain.pem
KEY=$T/tls/key.pem
OWNER=$(id -un)
GROUP=$(id -gn)
CAFILE=$T/root.pem
EOF

# A root, an intermediate, and leaves signed by the intermediate.
ossl() { openssl "$@" 2> "$T/ossl.err" || { cat "$T/ossl.err" >&2; fail "openssl $1"; }; }
ext() { printf '%s\n' "$1" > "$T/ext"; }
ossl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$T/root.key" -out "$T/root.pem" \
	-subj /CN=test-root -days 30 -addext basicConstraints=critical,CA:true -addext keyUsage=critical,keyCertSign
ossl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$T/mid.key" -out "$T/mid.csr" -subj /CN=test-mid
ext 'basicConstraints=critical,CA:true
keyUsage=critical,keyCertSign'
ossl x509 -req -in "$T/mid.csr" -CA "$T/root.pem" -CAkey "$T/root.key" -CAcreateserial -days 30 -extfile "$T/ext" -out "$T/mid.pem"
leaf() { # leaf <name> <dns> <days> [signer key] [signer cert]
	ossl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$T/$1.key" -out "$T/$1.csr" -subj "/CN=$2"
	ext "subjectAltName=DNS:$2"
	ossl x509 -req -in "$T/$1.csr" -CA "${5:-$T/mid.pem}" -CAkey "${4:-$T/mid.key}" -CAcreateserial \
		-days "$3" -extfile "$T/ext" -out "$T/$1.pem"
	cat "$T/$1.pem" "${5:-$T/mid.pem}" > "$T/$1.chain"
}
leaf good cam.example.test 20
leaf good2 cam.example.test 25
leaf other other.example.test 20
leaf short cam.example.test 3
# A CA nobody trusts.
ossl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$T/evil.key" -out "$T/evil.pem" \
	-subj /CN=evil -days 30 -addext basicConstraints=critical,CA:true -addext keyUsage=critical,keyCertSign
leaf rogue cam.example.test 20 "$T/evil.key" "$T/evil.pem"
# A leaf that is valid for client sign-in only, not for a TLS server.
ossl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$T/client.key" -out "$T/client.csr" -subj /CN=cam.example.test
ext 'subjectAltName=DNS:cam.example.test
extendedKeyUsage=clientAuth'
ossl x509 -req -in "$T/client.csr" -CA "$T/mid.pem" -CAkey "$T/mid.key" -CAcreateserial -days 20 -extfile "$T/ext" -out "$T/client.pem"
cat "$T/client.pem" "$T/mid.pem" > "$T/client.chain"

run() { sh "$T/run" > "$T/out" 2>&1; }
refused() { # refused <why> <stdin file>: must fail with <why> and change nothing
	before=$(cat "$T/tls/"* 2>/dev/null | cksum)
	if run < "$2"; then fail "accepted: $1"; fi
	grep -q "$1" "$T/out" || fail "wrong reason for '$1': $(cat "$T/out")"
	[ "$(cat "$T/tls/"* 2>/dev/null | cksum)" = "$before" ] || fail "files changed on: $1"
	[ -z "$(find "$T/tls" -name '*.new')" ] || fail "temp file left on: $1"
}

# Good bundle: installed, mode 640, the key matches.
cat "$T/good.key" "$T/good.chain" > "$T/b"
run < "$T/b" || fail "good bundle refused: $(cat "$T/out")"
grep -q installed "$T/out" || fail "no install line"
cmp -s "$T/good.chain" "$T/tls/fullchain.pem" || fail "chain not installed"
cmp -s "$T/good.key" "$T/tls/key.pem" || fail "key not installed"
[ "$(stat -c %a "$T/tls/key.pem")" = 640 ] || fail "key mode $(stat -c %a "$T/tls/key.pem")"
# The same again: unchanged, the file is not touched.
m=$(stat -c %Y.%i "$T/tls/fullchain.pem")
run < "$T/b" || fail "same bundle refused"
grep -q unchanged "$T/out" || fail "same bundle not seen as unchanged"
[ "$(stat -c %Y.%i "$T/tls/fullchain.pem")" = "$m" ] || fail "unchanged bundle rewrote the file"
# A renewal replaces both; here the key comes after the chain.
cat "$T/good2.chain" "$T/good2.key" > "$T/b"
run < "$T/b" || fail "renewal refused: $(cat "$T/out")"
cmp -s "$T/good2.chain" "$T/tls/fullchain.pem" || fail "renewal not installed"

# Refused, nothing changes.
cat "$T/other.key" "$T/other.chain" > "$T/b"
refused "does not cover cam.example.test" "$T/b"
cat "$T/short.key" "$T/short.chain" > "$T/b"
refused "ends in less than 7 days" "$T/b"
cat "$T/good.key" "$T/good2.chain" > "$T/b"
refused "key does not match" "$T/b"
cat "$T/rogue.key" "$T/rogue.chain" > "$T/b"
refused "chain does not verify" "$T/b"
cat "$T/good.key" "$T/good.pem" > "$T/b"
refused "chain does not verify" "$T/b"
cat "$T/client.key" "$T/client.chain" > "$T/b"
refused "chain does not verify" "$T/b"
cat "$T/good2.chain" > "$T/b"
refused "exactly one private key" "$T/b"
cat "$T/good.key" "$T/good2.key" "$T/good2.chain" > "$T/b"
refused "exactly one private key" "$T/b"
printf 'hello\n' > "$T/b"
refused "exactly one private key" "$T/b"
head -c 70000 /dev/zero > "$T/b"
refused "over 64 KiB" "$T/b"
sed -i '/^NAME=/d' "$T/conf"
cat "$T/good.key" "$T/good.chain" > "$T/b"
refused "NAME is not set" "$T/b"
echo "cert-install.test: ok"
