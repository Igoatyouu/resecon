package socks5

import (
	"bufio"
	"bytes"
	"testing"
)

func TestAuthenticationRequired(t *testing.T) {
	server := Server{Username: "u", CheckPassword: func(p string) bool { return p == "p" || p == "" }}
	for _, tc := range []struct {
		name           string
		request, reply []byte
		ok             bool
	}{
		{"no credentials", []byte{5, 1, 0}, []byte{5, 255}, false},
		{"empty", []byte{5, 1, 2, 1, 1, 'u', 0}, []byte{5, 2, 1, 1}, false},
		{"wrong", []byte{5, 1, 2, 1, 1, 'u', 1, 'x'}, []byte{5, 2, 1, 1}, false},
		{"valid", []byte{5, 2, 0, 2, 1, 1, 'u', 1, 'p'}, []byte{5, 2, 1, 0}, true},
	} {
		var reply bytes.Buffer
		err := server.negotiate(bufio.NewReader(bytes.NewReader(tc.request)), &reply)
		if (err == nil) != tc.ok || !bytes.Equal(reply.Bytes(), tc.reply) {
			t.Errorf("%s: %v %v", tc.name, err, reply.Bytes())
		}
	}
}
