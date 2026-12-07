package proto

import (
	"bytes"
	"testing"
)

func TestLoginPackAuthTypes(t *testing.T) {
	random := bytes.Repeat([]byte{0x42}, 20)

	t.Run("password", func(t *testing.T) {
		p := loginPack(LoginConfig{Hub: "VPN", Username: "user", Password: "secret", AuthType: AuthPassword}, random)
		if got := p.GetInt("authtype"); got != AuthPassword {
			t.Fatalf("authtype = %d, want %d", got, AuthPassword)
		}
		want := SecurePassword(HashPassword("user", "secret"), random)
		if sp, ok := p.GetData("secure_password"); !ok || !bytes.Equal(sp, want[:]) {
			t.Fatalf("secure_password = %x, want %x", sp, want)
		}
		if _, ok := p.GetStr("plain_password"); ok {
			t.Fatal("plain_password must not be sent for password auth")
		}
	})

	t.Run("saved hash", func(t *testing.T) {
		h := HashPassword("user", "secret")
		p := loginPack(LoginConfig{Hub: "VPN", Username: "user", PasswordHash: h[:], AuthType: AuthPassword}, random)
		want := SecurePassword(h, random)
		if sp, ok := p.GetData("secure_password"); !ok || !bytes.Equal(sp, want[:]) {
			t.Fatalf("secure_password = %x, want %x (as with the password)", sp, want)
		}
	})

	t.Run("plain password (RADIUS / NT domain)", func(t *testing.T) {
		p := loginPack(LoginConfig{Hub: "VPN", Username: "user", Password: "secret", AuthType: AuthPlainPassword}, random)
		if got := p.GetInt("authtype"); got != AuthPlainPassword {
			t.Fatalf("authtype = %d, want %d", got, AuthPlainPassword)
		}
		if pw, ok := p.GetStr("plain_password"); !ok || pw != "secret" {
			t.Fatalf("plain_password = %q, %v; want %q", pw, ok, "secret")
		}
		if _, ok := p.GetData("secure_password"); ok {
			t.Fatal("secure_password must not be sent for plain password auth")
		}
	})

	t.Run("anonymous", func(t *testing.T) {
		p := loginPack(LoginConfig{Hub: "VPN", Username: "anon", AuthType: AuthAnonymous}, random)
		if _, ok := p.GetData("secure_password"); ok {
			t.Fatal("secure_password must not be sent for anonymous auth")
		}
		if _, ok := p.GetStr("plain_password"); ok {
			t.Fatal("plain_password must not be sent for anonymous auth")
		}
	})
}
