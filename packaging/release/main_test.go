package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"testing"

	"github.com/Igoatyouu/resecon/internal/update"
)

func TestKeyFileRoundTrip(t *testing.T) {
	file, pub, err := newKeyFile("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(file, []byte("staple")) {
		t.Fatal("the passphrase is in the key file")
	}
	priv, err := openKeyFile(file, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if got := base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)); got != pub {
		t.Errorf("public key %s, want %s", got, pub)
	}
	if _, err := openKeyFile(file, "wrong passphrase!!"); err == nil {
		t.Error("opened with a wrong passphrase")
	}
	tampered := bytes.Replace(file, []byte("public "), []byte("public A"), 1)
	if _, err := openKeyFile(tampered, "correct horse battery staple"); err == nil {
		t.Error("opened a key file whose public key was changed")
	}
}

// What the tool signs, the app verifies.
func TestSignatureVerifiesInTheUpdater(t *testing.T) {
	file, pub, err := newKeyFile("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	priv, err := openKeyFile(file, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	sums := []byte("abab  resecon-v0.6.0-macos-arm64.zip\n")
	sig := signature(priv, sums)
	if err := update.VerifySums(sums, sig, []string{pub}); err != nil {
		t.Fatal(err)
	}
}
