#!/bin/bash
# システムサービスとして登録し、一般ユーザから CLI で操作できるか試す。
# 使い方 (一般ユーザで実行、内部で sudo を使う): service.sh <resecon バイナリ> <VPN 接続先>
source "$(dirname "$0")/lib.sh"
RESECON=$1 SERVER=$2
# デーモンは "resecon" グループがあればそれにソケットを開放する。テスト用に作って自分を入れ、sg で使う
sudo groupadd -f resecon 2>/dev/null || sudo dseditgroup -o create resecon 2>/dev/null
if [ "$(uname)" = Linux ]; then
  sudo usermod -aG resecon "$(id -un)"
  resecon() { sg resecon -c "/usr/local/bin/resecon $*"; }
else
  resecon() { /usr/local/bin/resecon "$@"; }  # macOS は admin グループ
fi
sudo install -m 755 "$RESECON" /usr/local/bin/resecon
sudo rm -f /etc/resecon/config.toml
echo "== install"; sudo /usr/local/bin/resecon service install -config /etc/resecon/config.toml
sudo tee /etc/resecon/config.toml >/dev/null <<EOF
[[profile]]
name = "lab"
server = "$SERVER"
hub = "VPN"
user = "test"
password = "testpass"
mode = "socks"
auto_connect = true
insecure_skip_verify = true
EOF
sleep 1
echo "== reload (as $(id -un))"; resecon reload
for i in $(seq 20); do resecon status | grep -q connected && break; sleep 0.5; done
resecon status
echo "== use"; curl -s -x socks5h://127.0.0.1:1080 http://target.vpn.test/
echo "== socket perms"; ls -l /var/run/resecon.sock
echo "== uninstall"; sudo /usr/local/bin/resecon service uninstall
sleep 1; resecon status 2>&1 | head -1
