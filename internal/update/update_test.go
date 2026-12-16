package update

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.5.0", "0.4.0", true},
		{"0.4.1", "0.4.0", true},
		{"1.0.0", "0.9.9", true},
		{"0.10.0", "0.9.0", true},
		{"0.4.0", "0.4.0", false},
		{"0.4.0", "0.5.0", false},
		{"0.4.0", "0.4.0-rc.1", true},
		{"0.4.0-rc.2", "0.4.0-rc.1", true},
		{"0.4.0-rc.1", "0.4.0", false},
		{"0.5.0", "dev", false}, // development builds are never offered an update
		{"garbage", "0.4.0", false},
		{"0.05.0", "0.4.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func apiJSON(tag, name, url, digest string) apiRelease {
	r := apiRelease{TagName: tag, HTMLURL: "x", Body: "notes"}
	r.Assets = append(r.Assets, struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	}{name, url, 100, digest})
	return r
}

func TestParseReleasePicksOnlyTheExpectedAsset(t *testing.T) {
	good := "https://github.com/Igoatyouu/resecon/releases/download/v0.5.0/resecon-v0.5.0-macos-arm64.zip"
	sum := strings.Repeat("ab", 32)

	r := apiJSON("v0.5.0", "resecon-v0.5.0-macos-arm64.zip", good, "sha256:"+sum)
	rel, err := parseRelease(&r, "macos-arm64")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.5.0" || rel.Asset == nil || rel.Asset.SHA256 != sum {
		t.Fatalf("release = %+v asset = %+v", rel, rel.Asset)
	}
	if rel.PageURL != "https://github.com/Igoatyouu/resecon/releases/tag/v0.5.0" {
		t.Errorf("PageURL = %s", rel.PageURL)
	}

	// An asset hosted anywhere else is ignored
	r = apiJSON("v0.5.0", "resecon-v0.5.0-macos-arm64.zip", "https://evil.example/resecon-v0.5.0-macos-arm64.zip", "sha256:"+sum)
	if rel, _ := parseRelease(&r, "macos-arm64"); rel.Asset != nil {
		t.Errorf("asset from another host accepted: %+v", rel.Asset)
	}
	// No digest: listed, but without a checksum (Download refuses it)
	r = apiJSON("v0.5.0", "resecon-v0.5.0-macos-arm64.zip", good, "")
	if rel, _ := parseRelease(&r, "macos-arm64"); rel.Asset == nil || rel.Asset.SHA256 != "" {
		t.Errorf("asset without digest = %+v", rel.Asset)
	}
	// Tags that are not versions are refused
	r = apiJSON("nightly", "x", good, "")
	if _, err := parseRelease(&r, "macos-arm64"); err == nil {
		t.Error("tag nightly accepted")
	}
	r = apiJSON("v0.5.0", "x", good, "")
	r.Prerelease = true
	if _, err := parseRelease(&r, "macos-arm64"); err == nil {
		t.Error("pre-release accepted")
	}
}

func TestDownloadChecksSHA256(t *testing.T) {
	body := []byte(strings.Repeat("resecon", 100))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	old := httpClient
	httpClient = srv.Client()
	defer func() { httpClient = old }()

	sum := sha256.Sum256(body)
	a := &Asset{Name: "a.zip", URL: srv.URL, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
	p, err := Download(context.Background(), a, t.TempDir(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != string(body) {
		t.Error("content differs")
	}

	dir := t.TempDir()
	a.SHA256 = strings.Repeat("00", 32)
	if _, err := Download(context.Background(), a, dir, "test", nil); err == nil {
		t.Error("wrong checksum accepted")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Error("a file that failed the check was left behind")
	}
	a.SHA256 = ""
	if _, err := Download(context.Background(), a, t.TempDir(), "test", nil); err == nil {
		t.Error("asset without checksum downloaded")
	}
}

func writeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "r.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for name, content := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o755)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(content))
	}
	zw.Close()
	f.Close()
	return p
}

func TestExtractApp(t *testing.T) {
	z := writeZip(t, map[string]string{
		"resecon.app/Contents/Info.plist":        "plist",
		"resecon.app/Contents/MacOS/resecon":     "bin",
		"resecon.app/Contents/MacOS/resecon-gui": "gui",
		"LICENSE":                                "skipped",
	})
	dest := t.TempDir()
	app, err := ExtractApp(z, dest)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(app, "Contents", "MacOS", "resecon"))
	if err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("binary missing or not executable: %v %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "LICENSE")); err == nil {
		t.Error("files outside the app were extracted")
	}

	for _, bad := range []string{"resecon.app/../../evil", "resecon.app/Contents/../../../evil"} {
		z := writeZip(t, map[string]string{"resecon.app/Contents/Info.plist": "p", bad: "x"})
		if _, err := ExtractApp(z, t.TempDir()); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	z = writeZip(t, map[string]string{"LICENSE": "x"})
	if _, err := ExtractApp(z, t.TempDir()); err == nil {
		t.Error("archive without the app accepted")
	}
}

func TestParseReleaseFindsTheSignature(t *testing.T) {
	prefix := "https://github.com/Igoatyouu/resecon/releases/download/v0.6.0/"
	r := apiJSON("v0.6.0", "resecon-v0.6.0-macos-arm64.zip", prefix+"resecon-v0.6.0-macos-arm64.zip", "sha256:"+strings.Repeat("ab", 32))
	add := func(name, url string) {
		r.Assets = append(r.Assets, struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
		}{name, url, 100, ""})
	}
	add("SHA256SUMS", prefix+"SHA256SUMS")
	rel, err := parseRelease(&r, "macos-arm64")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Signed() {
		t.Error("a release without SHA256SUMS.sig counts as signed")
	}
	add("SHA256SUMS.sig", "https://evil.example/SHA256SUMS.sig")
	if rel, _ := parseRelease(&r, "macos-arm64"); rel.Signed() {
		t.Error("a signature hosted elsewhere was accepted")
	}
	r.Assets = r.Assets[:len(r.Assets)-1]
	add("SHA256SUMS.sig", prefix+"SHA256SUMS.sig")
	if rel, _ := parseRelease(&r, "macos-arm64"); !rel.Signed() || rel.Sums.URL != prefix+"SHA256SUMS" {
		t.Errorf("signature not found: %+v %+v", rel.Sums, rel.SumsSig)
	}
}

// A build made with -ldflags "-X github.com/Igoatyouu/resecon/internal/update.Repo=" never checks.
func TestUpdatesCanBeTurnedOff(t *testing.T) {
	old := Repo
	Repo = ""
	defer func() { Repo = old }()
	if Enabled() {
		t.Error("Enabled with no repository")
	}
	if _, err := Latest(context.Background(), "test"); err == nil {
		t.Error("Latest checked with no repository")
	}
}

func TestExtractAppRejectsNonCanonicalPath(t *testing.T) {
	for _, name := range []string{"resecon.app/../other", "resecon.app/Contents/../extra", "resecon.app//extra"} {
		z := writeZip(t, map[string]string{"resecon.app/Contents/Info.plist": "plist", name: "bad"})
		if _, err := ExtractApp(z, t.TempDir()); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}
