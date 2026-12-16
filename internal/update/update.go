// Package update checks GitHub for a newer resecon release and downloads it.
//
// The only server it talks to is GitHub: the releases API of the resecon repository, then the
// release asset. Nothing is installed here; the GUI asks the user first (see cmd/resecon-gui).
package update

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Repo is the GitHub repository releases come from. A build can name another one, or turn updates
// off with an empty value (a company that deploys resecon itself, for example):
//
//	go build -ldflags "-X github.com/Igoatyouu/resecon/internal/update.Repo=" ./cmd/resecon-gui
var Repo = "Igoatyouu/resecon"

// Enabled reports whether this build checks for updates.
func Enabled() bool { return Repo != "" }

// AppName is the macOS bundle inside the macOS release zip.
const AppName = "resecon.app"

// maxAssetSize bounds a download (the macOS zip is about 16 MB).
const maxAssetSize = 256 << 20

var (
	apiBase    = "https://api.github.com"
	httpClient = &http.Client{
		Timeout: 10 * time.Minute,
		// The asset URL redirects to GitHub's storage. Integrity comes from the SHA-256 the API
		// published, but never follow a redirect off HTTPS.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return errors.New("update: redirect to a non-HTTPS URL")
			}
			if len(via) >= 5 {
				return errors.New("update: too many redirects")
			}
			return nil
		},
	}
)

// Release is the latest published (not draft, not pre-release) release.
type Release struct {
	Version string // without the leading "v"
	Tag     string
	PageURL string // release page on github.com
	Notes   string // release notes (Markdown)
	Asset   *Asset // archive for this platform, nil if the release has none
	Sums    *Asset // SHA256SUMS, nil if the release has none
	SumsSig *Asset // SHA256SUMS.sig, its signature (see SignedAsset), nil if not signed
}

// Signed reports whether the release has signed checksums (they are checked by SignedAsset).
func (r *Release) Signed() bool { return r.Sums != nil && r.SumsSig != nil }

// Asset is a release archive and the SHA-256 GitHub computed for it.
type Asset struct {
	Name   string
	URL    string
	Size   int64
	SHA256 string // hex; empty if GitHub did not publish a digest (then it must not be installed)
}

// Platform names the release archive for this OS and CPU ("" if there is none).
func Platform() string {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return "macos-arm64"
	case "linux/amd64":
		return "linux-amd64"
	case "linux/arm64":
		return "linux-arm64"
	}
	return ""
}

type apiRelease struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

var digestRe = regexp.MustCompile(`^sha256:([0-9a-f]{64})$`)

// Latest asks GitHub for the latest release. userAgent is required by the GitHub API.
func Latest(ctx context.Context, userAgent string) (*Release, error) {
	if !Enabled() {
		return nil, errors.New("update: this build does not check for updates")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/repos/"+Repo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update: GitHub answered %s", resp.Status)
	}
	var r apiRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return nil, fmt.Errorf("update: %w", err)
	}
	return parseRelease(&r, Platform())
}

func parseRelease(r *apiRelease, platform string) (*Release, error) {
	if r.Draft || r.Prerelease {
		return nil, errors.New("update: the latest release is a draft or a pre-release")
	}
	v := strings.TrimPrefix(r.TagName, "v")
	if _, ok := parseVersion(v); !ok || !strings.HasPrefix(r.TagName, "v") {
		return nil, fmt.Errorf("update: unexpected tag %q", r.TagName)
	}
	rel := &Release{Version: v, Tag: r.TagName, PageURL: "https://github.com/" + Repo + "/releases/tag/" + r.TagName, Notes: r.Body}
	if platform == "" {
		return rel, nil
	}
	want := "resecon-" + r.TagName + "-" + platform + ".zip"
	prefix := "https://github.com/" + Repo + "/releases/download/" + r.TagName + "/"
	for _, a := range r.Assets {
		if (a.Name == sumsName || a.Name == sigName) && a.URL == prefix+a.Name && a.Size > 0 && a.Size <= maxSumsSize {
			asset := &Asset{Name: a.Name, URL: a.URL, Size: a.Size}
			if a.Name == sumsName {
				rel.Sums = asset
			} else {
				rel.SumsSig = asset
			}
			continue
		}
		if a.Name != want || a.URL != prefix+want || a.Size <= 0 || a.Size > maxAssetSize {
			continue
		}
		asset := &Asset{Name: a.Name, URL: a.URL, Size: a.Size}
		if m := digestRe.FindStringSubmatch(a.Digest); m != nil {
			asset.SHA256 = m[1]
		}
		rel.Asset = asset
	}
	return rel, nil
}

// version is a parsed "X.Y.Z" or "X.Y.Z-pre".
type version struct {
	n   [3]int
	pre string
}

func parseVersion(s string) (version, bool) {
	var v version
	main, pre, _ := strings.Cut(s, "-")
	parts := strings.Split(main, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || (len(p) > 1 && p[0] == '0') {
			return v, false
		}
		v.n[i] = n
	}
	v.pre = pre
	return v, true
}

// Newer reports whether version a is newer than b ("0.5.0" > "0.4.1" > "0.4.1-rc.1").
// It is false when either is not a version (a development build is never offered an update).
func Newer(a, b string) bool {
	va, ok1 := parseVersion(a)
	vb, ok2 := parseVersion(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range va.n {
		if va.n[i] != vb.n[i] {
			return va.n[i] > vb.n[i]
		}
	}
	switch {
	case va.pre == vb.pre:
		return false
	case va.pre == "":
		return true // a release is newer than its pre-releases
	case vb.pre == "":
		return false
	}
	return va.pre > vb.pre
}

// Download saves the asset in dir and checks its size and SHA-256 against what GitHub published.
// progress (may be nil) gets the bytes received so far.
func Download(ctx context.Context, a *Asset, dir, userAgent string, progress func(done, total int64)) (string, error) {
	if a == nil {
		return "", errors.New("update: no archive for this platform")
	}
	if a.SHA256 == "" {
		return "", errors.New("update: GitHub did not publish a checksum for this archive; download it by hand")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("update: download failed: %s", resp.Status)
	}
	dst := filepath.Join(dir, a.Name)
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	w := &progressWriter{w: io.MultiWriter(f, h), total: a.Size, fn: progress}
	n, err := io.Copy(w, io.LimitReader(resp.Body, a.Size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != a.Size {
		err = fmt.Errorf("update: got %d bytes, expected %d", n, a.Size)
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		err = errors.New("update: the downloaded archive does not match the checksum GitHub published")
	}
	if err != nil {
		os.Remove(dst)
		return "", err
	}
	return dst, nil
}

type progressWriter struct {
	w     io.Writer
	done  int64
	total int64
	fn    func(done, total int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	if p.fn != nil {
		p.fn(p.done, p.total)
	}
	return n, err
}

// ExtractApp extracts resecon.app from the macOS release zip into dest and returns its path.
// Other files are skipped. Absolute paths, "..", links and anything that is not a plain file or
// directory are refused.
func ExtractApp(zipPath, dest string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	found := false
	var total uint64
	if len(zr.File) > 4096 {
		return "", errors.New("update: too many archive entries")
	}
	for _, f := range zr.File {
		name := f.Name
		if name != AppName+"/" && !strings.HasPrefix(name, AppName+"/") {
			continue
		}
		clean := path.Clean(name)
		if strings.TrimSuffix(name, "/") != clean || strings.Contains(name, "\\") || (clean != AppName && !strings.HasPrefix(clean, AppName+"/")) {
			return "", fmt.Errorf("update: unsafe path %q in the archive", name)
		}
		mode := f.Mode()
		target := filepath.Join(dest, filepath.FromSlash(clean))
		switch {
		case mode.IsDir():
			if err := os.MkdirAll(target, 0o755); err != nil {
				return "", err
			}
		case mode.IsRegular():
			if strings.HasSuffix(name, "/") || f.UncompressedSize64 > maxAssetSize-total {
				return "", errors.New("update: invalid or oversized app archive")
			}
			total += f.UncompressedSize64
			if err := extractFile(f, target, mode.Perm()&0o755|0o600); err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("update: %q is not a plain file", name)
		}
		found = true
	}
	app := filepath.Join(dest, AppName)
	if _, err := os.Stat(filepath.Join(app, "Contents", "Info.plist")); !found || err != nil {
		return "", fmt.Errorf("update: %s not found in the archive", AppName)
	}
	return app, nil
}

func extractFile(f *zip.File, target string, perm os.FileMode) error {
	if f.UncompressedSize64 > maxAssetSize {
		return fmt.Errorf("update: %q is too large", f.Name)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(rc, maxAssetSize))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
