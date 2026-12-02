package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// publicKeys are the Ed25519 public keys (base64) that sign releases. A release is signed by
// uploading SHA256SUMS.sig, the signature of its SHA256SUMS file (packaging/release/sign-release.sh).
// The private key never goes to GitHub, so someone who takes over the repository or the account
// cannot publish an update the app installs.
//
// While the list is empty, releases are not signed and the app checks only the checksum GitHub
// publishes. Add a key here, and the versions built from then on install only signed updates: keep
// a second, offline key in the list to be able to replace the first one.
var publicKeys = []string{
	"lDx68vswEc9UBaCPl4cWD/2IH1g2+ce6cX13K3VI67k=", // main key - 2026-12-02
	"QsgizGMPI5rcmJxWjEcJBSZTaDrWLvcHsT3IN+6XnIk=", // backup key, keep offline
}

// SignatureRequired reports whether this build installs only signed releases.
func SignatureRequired() bool { return len(publicKeys) > 0 }

// sumsName and sigName are the release assets with the checksums and their signature.
const (
	sumsName    = "SHA256SUMS"
	sigName     = "SHA256SUMS.sig"
	maxSumsSize = 64 << 10
)

// VerifySums checks that sig (the base64 Ed25519 signature in SHA256SUMS.sig) signs sums with one of
// keys (base64 public keys).
func VerifySums(sums, sig []byte, keys []string) error {
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(s) != ed25519.SignatureSize {
		return errors.New("update: the release signature is malformed")
	}
	for _, k := range keys {
		pub, err := base64.StdEncoding.DecodeString(k)
		if err == nil && len(pub) == ed25519.PublicKeySize && ed25519.Verify(ed25519.PublicKey(pub), sums, s) {
			return nil
		}
	}
	return errors.New("update: the release is not signed with the resecon release key")
}

// SumFor returns the SHA-256 (hex) that sums, in the format of sha256sum, lists for file name.
func SumFor(sums []byte, name string) (string, bool) {
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && digestRe.MatchString("sha256:"+f[0]) {
			return f[0], true
		}
	}
	return "", false
}

// SignedAsset checks the signature of the release's checksums and returns its archive with the
// SHA-256 they list (which must also be the one GitHub published). The archive's name holds the
// version, so the signed checksums of an older release do not fit a newer one.
func SignedAsset(ctx context.Context, rel *Release, userAgent string) (*Asset, error) {
	if rel.Asset == nil || !rel.Signed() {
		return nil, errors.New("update: the release is not signed")
	}
	sums, err := fetchSmall(ctx, rel.Sums, userAgent)
	if err != nil {
		return nil, err
	}
	sig, err := fetchSmall(ctx, rel.SumsSig, userAgent)
	if err != nil {
		return nil, err
	}
	if err := VerifySums(sums, sig, publicKeys); err != nil {
		return nil, err
	}
	sum, ok := SumFor(sums, rel.Asset.Name)
	if !ok {
		return nil, fmt.Errorf("update: %s is not in the signed checksums", rel.Asset.Name)
	}
	if rel.Asset.SHA256 != "" && rel.Asset.SHA256 != sum {
		return nil, errors.New("update: the checksum GitHub published differs from the signed one")
	}
	a := *rel.Asset
	a.SHA256 = sum
	return &a, nil
}

// fetchSmall downloads a small release asset (the checksums or their signature).
func fetchSmall(ctx context.Context, a *Asset, userAgent string) ([]byte, error) {
	if a.Size > maxSumsSize {
		return nil, fmt.Errorf("update: %s is too large", a.Name)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update: download of %s failed: %s", a.Name, resp.Status)
	}
	var b bytes.Buffer
	if _, err := io.Copy(&b, io.LimitReader(resp.Body, maxSumsSize+1)); err != nil {
		return nil, err
	}
	if b.Len() > maxSumsSize {
		return nil, fmt.Errorf("update: %s is too large", a.Name)
	}
	return b.Bytes(), nil
}

// PublicKeys returns the release keys of this build (for packaging/release).
func PublicKeys() []string { return append([]string(nil), publicKeys...) }
