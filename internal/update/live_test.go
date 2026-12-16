package update

import (
	"context"
	"os"
	"runtime"
	"testing"
)

// TestLiveRelease checks the latest real release end to end without installing anything.
// It talks to GitHub, so it only runs with RESECON_LIVE_UPDATE_TEST=1.
func TestLiveRelease(t *testing.T) {
	if os.Getenv("RESECON_LIVE_UPDATE_TEST") == "" {
		t.Skip("set RESECON_LIVE_UPDATE_TEST=1 to run against GitHub")
	}
	rel, err := Latest(context.Background(), "resecon-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("latest %s, asset %+v", rel.Version, rel.Asset)
	if !Newer(rel.Version, "0.0.1") {
		t.Fatalf("version %q", rel.Version)
	}
	if runtime.GOOS != "darwin" {
		return
	}
	dir := t.TempDir()
	asset, err := SignedAsset(context.Background(), rel, "resecon-test")
	if err != nil {
		t.Fatal(err)
	}
	zipPath, err := Download(context.Background(), asset, dir, "resecon-test", nil)
	if err != nil {
		t.Fatal(err)
	}
	app, err := ExtractApp(zipPath, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyApp(app, rel.Version); err != nil {
		t.Fatal(err)
	}
	if err := VerifyApp(app, "9.9.9"); err == nil {
		t.Error("an app with another version passed the check")
	}
}
