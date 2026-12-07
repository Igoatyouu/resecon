package secret

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	h, err := Hash("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !Valid(h) || !strings.HasPrefix(h, "pbkdf2-sha256$") || strings.Contains(h, "correct horse") {
		t.Fatalf("hash %q", h)
	}
	if h2, _ := Hash("correct horse"); h2 == h {
		t.Error("two hashes of the same password are equal: no random salt")
	}
	v := NewVerifier(h)
	for i := 0; i < 2; i++ { // the second time from the remembered password
		if !v.Verify("correct horse") {
			t.Fatalf("check %d: the right password is refused", i)
		}
		if v.Verify("wrong") || v.Verify("") {
			t.Fatalf("check %d: a wrong password is accepted", i)
		}
	}
	if NewVerifier("not a hash").Verify("") {
		t.Error("an invalid hash accepts a password")
	}
	for _, bad := range []string{"", "pbkdf2-sha256$x$AAAA$AAAA", "md5$1$a$b", "pbkdf2-sha256$1000$" + strings.Repeat("A", 22) + "$short"} {
		if Valid(bad) {
			t.Errorf("Valid(%q) = true", bad)
		}
	}
}
