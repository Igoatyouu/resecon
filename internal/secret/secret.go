// Package secret hashes the passwords resecon checks itself, such as the SOCKS5 password, so that
// the config file does not hold them.
package secret

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

const (
	scheme     = "pbkdf2-sha256"
	iterations = 600_000 // OWASP's figure for PBKDF2-HMAC-SHA256
	saltSize   = 16
	keySize    = 32
)

var b64 = base64.RawStdEncoding

// derivations limits how many keys are derived at once. Each attempt with a wrong password costs a
// fraction of a second of CPU: without a limit, anyone who can reach a SOCKS5 port could keep every
// core of the computer busy by opening connections. Attempts beyond the limit wait their turn.
var derivations = make(chan struct{}, 2)

// Hash returns "pbkdf2-sha256$<iterations>$<salt>$<key>" for password, with a random salt.
func Hash(password string) (string, error) {
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, keySize)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s$%d$%s$%s", scheme, iterations, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Valid reports whether h is a hash made by Hash.
func Valid(h string) bool {
	_, _, _, err := parse(h)
	return err == nil
}

func parse(h string) (iter int, salt, key []byte, err error) {
	parts := strings.Split(h, "$")
	if len(parts) != 4 || parts[0] != scheme {
		return 0, nil, nil, fmt.Errorf("not a %s hash", scheme)
	}
	if iter, err = strconv.Atoi(parts[1]); err != nil || iter < 1 || iter > 10_000_000 {
		return 0, nil, nil, fmt.Errorf("bad iteration count %q", parts[1])
	}
	if salt, err = b64.DecodeString(parts[2]); err != nil || len(salt) < 8 {
		return 0, nil, nil, fmt.Errorf("bad salt")
	}
	if key, err = b64.DecodeString(parts[3]); err != nil || len(key) != keySize {
		return 0, nil, nil, fmt.Errorf("bad key")
	}
	return iter, salt, key, nil
}

// Verifier checks passwords against one hash. Deriving the key takes a fraction of a second, and
// a SOCKS5 client such as a browser opens many connections: once a password matched, it is
// remembered (as its SHA-256, in memory only) and later checks of it are immediate.
type Verifier struct {
	hash string

	mu   sync.Mutex
	good [sha256.Size]byte
	ok   bool
}

func NewVerifier(hash string) *Verifier { return &Verifier{hash: hash} }

// Verify reports whether password matches the hash.
func (v *Verifier) Verify(password string) bool {
	sum := sha256.Sum256([]byte(password))
	v.mu.Lock()
	if v.ok && subtle.ConstantTimeCompare(sum[:], v.good[:]) == 1 {
		v.mu.Unlock()
		return true
	}
	v.mu.Unlock()
	iter, salt, key, err := parse(v.hash)
	if err != nil {
		return false
	}
	derivations <- struct{}{}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(key))
	<-derivations
	if err != nil || subtle.ConstantTimeCompare(got, key) != 1 {
		return false
	}
	v.mu.Lock()
	v.good, v.ok = sum, true
	v.mu.Unlock()
	return true
}
