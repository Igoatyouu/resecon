package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testKey(t *testing.T) (string, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(pub), priv
}

func signSums(priv ed25519.PrivateKey, sums []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums)) + "\n")
}

const zipName = "resecon-v0.6.0-macos-arm64.zip"

func testSums(sum string) []byte {
	return []byte(strings.Repeat("11", 32) + "  resecon-v0.6.0-linux-amd64.zip\n" + sum + "  " + zipName + "\n")
}

func TestVerifySums(t *testing.T) {
	pub, priv := testKey(t)
	other, _ := testKey(t)
	sums := testSums(strings.Repeat("ab", 32))
	sig := signSums(priv, sums)
	if err := VerifySums(sums, sig, []string{other, pub}); err != nil {
		t.Fatalf("valid signature refused: %v", err)
	}
	tampered := append([]byte(nil), sums...)
	tampered[0] = '2'
	for name, c := range map[string]struct {
		sums, sig []byte
		keys      []string
	}{
		"tampered sums": {tampered, sig, []string{pub}},
		"other key":     {sums, sig, []string{other}},
		"no key":        {sums, sig, nil},
		"garbage":       {sums, []byte("not base64!"), []string{pub}},
		"empty":         {sums, nil, []string{pub}},
	} {
		if err := VerifySums(c.sums, c.sig, c.keys); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSumFor(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	sums := testSums(sum)
	if got, ok := SumFor(sums, zipName); !ok || got != sum {
		t.Errorf("SumFor = %q, %v", got, ok)
	}
	if _, ok := SumFor(sums, "resecon-v0.5.0-macos-arm64.zip"); ok {
		t.Error("found a file that is not listed")
	}
	// sha256sum's binary mode marks names with '*'
	if got, ok := SumFor([]byte(sum+" *"+zipName+"\n"), zipName); !ok || got != sum {
		t.Errorf("binary mode: %q, %v", got, ok)
	}
}

func TestSignedAsset(t *testing.T) {
	pub, priv := testKey(t)
	old := publicKeys
	publicKeys = []string{pub}
	defer func() { publicKeys = old }()

	zipSum := sha256.Sum256([]byte("zip"))
	sum := hex.EncodeToString(zipSum[:])
	sums := testSums(sum)
	sig := signSums(priv, sums)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			w.Write(sums)
		case "/SHA256SUMS.sig":
			w.Write(sig)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldClient := httpClient
	httpClient = srv.Client()
	defer func() { httpClient = oldClient }()

	rel := func(digest string) *Release {
		return &Release{
			Asset:   &Asset{Name: zipName, URL: srv.URL + "/zip", Size: 3, SHA256: digest},
			Sums:    &Asset{Name: "SHA256SUMS", URL: srv.URL + "/SHA256SUMS", Size: int64(len(sums))},
			SumsSig: &Asset{Name: "SHA256SUMS.sig", URL: srv.URL + "/SHA256SUMS.sig", Size: int64(len(sig))},
		}
	}
	a, err := SignedAsset(context.Background(), rel(sum), "test")
	if err != nil {
		t.Fatal(err)
	}
	if a.SHA256 != sum || a.Name != zipName {
		t.Errorf("asset = %+v", a)
	}
	// GitHub's checksum and the signed one must agree
	if _, err := SignedAsset(context.Background(), rel(strings.Repeat("00", 32)), "test"); err == nil {
		t.Error("accepted an archive whose GitHub checksum differs from the signed one")
	}
	// The archive must be listed in the signed file (its name holds the version)
	r := rel(sum)
	r.Asset.Name = "resecon-v0.7.0-macos-arm64.zip"
	if _, err := SignedAsset(context.Background(), r, "test"); err == nil {
		t.Error("accepted an archive the signed checksums do not list")
	}
	// A wrong signature
	publicKeys = []string{base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))}
	if _, err := SignedAsset(context.Background(), rel(sum), "test"); err == nil {
		t.Error("accepted a signature from another key")
	}
	// An unsigned release
	r = rel(sum)
	r.SumsSig = nil
	if _, err := SignedAsset(context.Background(), r, "test"); err == nil {
		t.Error("accepted an unsigned release")
	}
}

func TestAmbiguousManifestRejected(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	if _, ok := SumFor(append(testSums(sum), testSums(sum)...), zipName); ok {
		t.Fatal("duplicate archive accepted")
	}
}
