// Command release manages the key that signs resecon releases (see internal/update/sign.go).
//
//	go run ./packaging/release keygen [keyfile]          create the key; prints the public key
//	go run ./packaging/release sign [keyfile] SHA256SUMS  write SHA256SUMS.sig
//	go run ./packaging/release verify SHA256SUMS [archives...]          check SHA256SUMS.sig with the app's keys
//
// The private key is encrypted with a passphrase (PBKDF2-SHA256 and AES-256-GCM) and must never
// be copied to GitHub: signing proves a release comes from whoever holds it, even if the GitHub
// account is taken over. keyfile defaults to ~/.config/resecon/release-signing.key. Keep a backup
// offline, and a second key for when this one must be replaced.
package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Igoatyouu/resecon/internal/secret"
	"github.com/Igoatyouu/resecon/internal/update"
)

const (
	keyHeader      = "resecon release signing key v1"
	pbkdf2Rounds   = 600000
	minPassphrase  = 12
	defaultKeyFile = ".config/resecon/release-signing.key"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: release keygen [keyfile] | sign [keyfile] SHA256SUMS | verify SHA256SUMS [archives...]")
	}
	home, _ := os.UserHomeDir()
	keyFile := filepath.Join(home, defaultKeyFile)
	switch cmd, rest := args[0], args[1:]; {
	case cmd == "keygen" && len(rest) <= 1:
		if len(rest) == 1 {
			keyFile = rest[0]
		}
		return keygen(keyFile)
	case cmd == "sign" && (len(rest) == 1 || len(rest) == 2):
		if len(rest) == 2 {
			keyFile, rest = rest[0], rest[1:]
		}
		return sign(keyFile, rest[0])
	case cmd == "verify" && len(rest) >= 1:
		return verifyFiles(rest[0], update.PublicKeys(), rest[1:])
	}
	return errors.New("usage: release keygen [keyfile] | sign [keyfile] SHA256SUMS | verify SHA256SUMS [archives...]")
}

func keygen(keyFile string) error {
	if _, err := os.Stat(keyFile); err == nil {
		return fmt.Errorf("%s exists; move it away first", keyFile)
	}
	pass, err := readPassphrase("Passphrase for the new key: ")
	if err != nil {
		return err
	}
	if len(pass) < minPassphrase {
		return fmt.Errorf("use a passphrase of at least %d characters", minPassphrase)
	}
	again, err := readPassphrase("Same passphrase again: ")
	if err != nil {
		return err
	}
	if again != pass {
		return errors.New("the passphrases differ")
	}
	file, pub, err := newKeyFile(pass)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(keyFile), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(keyFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = out.Write(file)
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	fmt.Printf("Wrote %s (keep a backup offline; never put it on GitHub).\n\n", keyFile)
	fmt.Printf("Public key, to add to publicKeys in internal/update/sign.go:\n\n\t%q,\n", pub)
	return nil
}

func sign(keyFile, sumsPath string) error {
	file, err := os.ReadFile(keyFile)
	if err != nil {
		return err
	}
	sums, err := os.ReadFile(sumsPath)
	if err != nil {
		return err
	}
	pass, err := readPassphrase("Passphrase of " + keyFile + ": ")
	if err != nil {
		return err
	}
	priv, err := openKeyFile(file, pass)
	if err != nil {
		return err
	}
	sig := signature(priv, sums)
	pub := base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
	if err := update.VerifySums(sums, sig, []string{pub}); err != nil {
		return err
	}
	if err := os.WriteFile(sumsPath+".sig", sig, 0o644); err != nil {
		return err
	}
	fmt.Printf("Wrote %s.sig (key %s)\n", sumsPath, pub)
	return nil
}

func verifyFiles(sumsPath string, keys, archives []string) error {
	sums, err := os.ReadFile(sumsPath)
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(sumsPath + ".sig")
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return errors.New("the app has no release key yet (internal/update/sign.go)")
	}
	if err := update.VerifySums(sums, sig, keys); err != nil {
		return err
	}
	for _, archive := range archives {
		name := filepath.Base(archive)
		want, ok := update.SumFor(sums, name)
		if !ok {
			return fmt.Errorf("%s missing or ambiguous in signed checksums", name)
		}
		file, err := os.Open(archive)
		if err != nil {
			return err
		}
		hash := sha256.New()
		_, err = io.Copy(hash, file)
		file.Close()
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", hash.Sum(nil)) != want {
			return fmt.Errorf("checksum mismatch for %s", name)
		}
	}
	fmt.Printf("signature OK, %d archive(s) verified\n", len(archives))
	return nil
}

// signature is the content of SHA256SUMS.sig: the base64 Ed25519 signature of sums.
func signature(priv ed25519.PrivateKey, sums []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums)) + "\n")
}

// newKeyFile creates a key and returns it encrypted with passphrase, with its public key.
func newKeyFile(passphrase string) ([]byte, string, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	salt := make([]byte, 16)
	nonce := make([]byte, 12)
	rand.Read(salt)
	rand.Read(nonce)
	aead, err := keyCipher(passphrase, salt)
	if err != nil {
		return nil, "", err
	}
	// The public key is authenticated too: changing it in the file makes it fail to open
	sealed := aead.Seal(nil, nonce, priv.Seed(), []byte(keyHeader+"\n"+pubB64))
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\nsalt %s\nnonce %s\nkey %s\npublic %s\n", keyHeader,
		base64.StdEncoding.EncodeToString(salt), base64.StdEncoding.EncodeToString(nonce),
		base64.StdEncoding.EncodeToString(sealed), pubB64)
	return b.Bytes(), pubB64, nil
}

// openKeyFile decrypts a key file written by newKeyFile.
func openKeyFile(file []byte, passphrase string) (ed25519.PrivateKey, error) {
	lines := strings.Split(strings.TrimSpace(string(file)), "\n")
	if len(lines) != 5 || lines[0] != keyHeader {
		return nil, errors.New("not a resecon release key file")
	}
	field := func(i int, name string) ([]byte, string, error) {
		v, ok := strings.CutPrefix(lines[i], name+" ")
		if !ok {
			return nil, "", errors.New("not a resecon release key file")
		}
		b, err := base64.StdEncoding.DecodeString(v)
		return b, v, err
	}
	salt, _, err1 := field(1, "salt")
	nonce, _, err2 := field(2, "nonce")
	sealed, _, err3 := field(3, "key")
	_, pubB64, err4 := field(4, "public")
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return nil, err
	}
	aead, err := keyCipher(passphrase, salt)
	if err != nil {
		return nil, err
	}
	if len(nonce) != aead.NonceSize() {
		return nil, errors.New("not a resecon release key file")
	}
	seed, err := aead.Open(nil, nonce, sealed, []byte(keyHeader+"\n"+pubB64))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("wrong passphrase, or a damaged key file")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func keyCipher(passphrase string, salt []byte) (cipher.AEAD, error) {
	k, err := pbkdf2.Key(sha256.New, passphrase, salt, pbkdf2Rounds, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// readPassphrase reads a line from the terminal without showing it (or from standard input when
// it is not a terminal).
func readPassphrase(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	return secret.ReadLine(os.Stdin)
}
