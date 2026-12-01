#!/bin/bash
# client-linux でユーザ権限のデーモン + CLI (SOCKS モード) を試す。
# 使い方: daemon-socks.sh <resecon バイナリ> <VPN 接続先 host:port>
source "$(dirname "$0")/lib.sh"
RESECON=$1 SERVER=$2
CFG=$(mktemp -d)/config.toml
cat >"$CFG" <<EOF
[[profile]]
name = "lab"
server = "$SERVER"
hub = "VPN"
user = "test"
password = "testpass"
mode = "socks"
insecure_skip_verify = true

[[profile.forward]]
listen = "127.0.0.1:2222"
target = "10.99.0.1:22"

[[profile]]
name = "badpass"
server = "$SERVER"
hub = "VPN"
user = "test"
password = "nope"
insecure_skip_verify = true
socks = { listen = "127.0.0.1:1081" }
EOF
export RESECON_SOCKET=$(dirname "$CFG")/resecon.sock
(timeout 100 "$RESECON" daemon -config "$CFG" -socket "$RESECON_SOCKET" >"$(dirname "$CFG")/daemon.log" 2>&1) &
DPID=$!
sleep 1
echo "== status"; "$RESECON" status
echo "== connect lab"; "$RESECON" connect lab
echo "== connect badpass"; "$RESECON" connect badpass
echo "== status"; "$RESECON" status
echo "== detail"; "$RESECON" status lab
echo "== use"; curl -s -x socks5h://127.0.0.1:1080 http://target.vpn.test/; timeout 3 nc 127.0.0.1 2222 </dev/null | head -1
echo "== disconnect"; "$RESECON" disconnect lab; "$RESECON" disconnect badpass; "$RESECON" status
curl -s --max-time 3 -x socks5h://127.0.0.1:1080 http://target.vpn.test/ || echo "(socks closed as expected)"
pkill -TERM -f "$RESECON daemon -config"; wait $DPID
echo "== daemon log"; cat "$(dirname "$CFG")/daemon.log"
