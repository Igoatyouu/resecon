package proto

import (
	"bytes"
	"testing"
)

// サーバは HUB の ClientMinimumRequiredBuild や、NoSavePassword / AutoDisconnect ポリシー時の
// build 6560 未満を ERR_VERSION_INVALID (87) で拒否する (Cedar/Protocol.c:ServerAccept)。
func TestLoginPackAnnouncesRecentClientBuild(t *testing.T) {
	p := loginPack(LoginConfig{Hub: "VPN", Username: "u", AuthType: AuthAnonymous}, bytes.Repeat([]byte{1}, 20))
	for _, name := range []string{"build", "client_build"} {
		if got := p.GetInt(name); got < 6560 {
			t.Errorf("%s = %d, servers with NoSavePassword/AutoDisconnect policies reject builds below 6560", name, got)
		}
	}
}
