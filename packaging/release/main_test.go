package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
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

func TestVerifyArchives(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{base64.StdEncoding.EncodeToString(pub)}
	dir := t.TempDir()
	path := filepath.Join(dir, "SHA256SUMS")
	archive := filepath.Join(dir, "resecon-v1.2.3-linux-arm64.zip")
	data := []byte("archive")
	sums := []byte(fmt.Sprintf("%x  %s\n", sha256.Sum256(data), filepath.Base(archive)))
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(name, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, sums)
	write(archive, data)
	if err := verifyFiles(path, keys, []string{archive}); err == nil {
		t.Fatal("missing signature")
	}
	write(path+".sig", signature(priv, sums))
	if err := verifyFiles(path, keys, []string{archive}); err != nil {
		t.Fatal(err)
	}
	write(archive, []byte("changed"))
	if err := verifyFiles(path, keys, []string{archive}); err == nil {
		t.Fatal("accepted different content")
	}
	other := archive + ".other"
	write(other, data)
	if err := verifyFiles(path, keys, []string{other}); err == nil {
		t.Fatal("accepted wrong archive name")
	}
}
