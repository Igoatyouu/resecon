package main

import (
	"context"
	"errors"
	"log"
	"net/url"
	"os"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/service"
	"github.com/Igoatyouu/resecon/internal/update"
)

// version is set in release builds with -ldflags "-X main.version=...". Development builds ("dev")
// never check for updates on their own.
var version = "dev"

const (
	prefAutoCheck = "update.autoCheck" // bool, default true
	prefSkip      = "update.skip"      // version the user chose to skip
	checkEvery    = 24 * time.Hour
	firstCheck    = 5 * time.Second // after start, so the tray and the daemon come first
)

func userAgent() string { return "resecon/" + version }

func (g *gui) autoCheckEnabled() bool {
	return g.app.Preferences().BoolWithFallback(prefAutoCheck, true)
}

func (g *gui) toggleAutoCheck() {
	g.app.Preferences().SetBool(prefAutoCheck, !g.autoCheckEnabled())
	g.render()
}

// updateLoop checks GitHub at start and then once a day, while automatic checks are on.
// It only ever offers the update: nothing is downloaded until the user says so.
func (g *gui) updateLoop() {
	if !update.Enabled() {
		return // this build does not check (see update.Repo)
	}
	time.Sleep(firstCheck)
	for {
		var auto bool
		fyne.DoAndWait(func() { auto = g.autoCheckEnabled() })
		if auto && update.Newer(version, "0.0.0") {
			g.checkUpdate(false)
		}
		time.Sleep(checkEvery)
	}
}

// checkUpdate asks GitHub for the latest release. manual means the user asked (tray menu): then
// the result is always shown, even "up to date" or a version they skipped.
func (g *gui) checkUpdate(manual bool) {
	if !update.Newer(version, "0.0.0") {
		if manual {
			fyne.Do(func() { g.showInfo(i18n.T("update.noUpdateTitle"), i18n.T("update.devBuild", version)) })
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	rel, err := update.Latest(ctx, userAgent())
	cancel()
	fyne.Do(func() {
		if err != nil {
			log.Printf("update check: %v", err)
			if manual {
				g.showInfo(i18n.T("update.noUpdateTitle"), i18n.T("update.checkFailed", err))
			}
			return
		}
		if update.SignatureRequired() && !rel.Signed() && update.Newer(rel.Version, version) {
			// Not signed yet (it is signed after it is published): offer it once it is
			log.Printf("update: resecon %s is not signed yet", rel.Version)
			if manual {
				g.showInfo(i18n.T("update.noUpdateTitle"), i18n.T("update.unsigned", rel.Version))
			}
			return
		}
		if !update.Newer(rel.Version, version) {
			g.update = nil
			g.render()
			if manual {
				g.showInfo(i18n.T("update.noUpdateTitle"), i18n.T("update.upToDate", version))
			}
			return
		}
		g.update = rel
		g.render()
		switch {
		case manual:
			g.showUpdate()
		case g.app.Preferences().String(prefSkip) == rel.Version || g.updateOffered == rel.Version:
			// skipped, or already offered in this session: the tray item is enough
		case g.manager != nil && g.manager.visible:
			g.updateOffered = rel.Version
			g.showUpdate()
		default:
			// Started at login, no window: say it once, and offer it when the manager opens
			g.updateOffered = rel.Version
			g.offerOnManager = true
			g.app.SendNotification(fyne.NewNotification("resecon", i18n.T("update.notify", rel.Version)))
		}
	})
}

// canInstall reports whether this build can install rel itself (a macOS app from a release, with
// a checksum published by GitHub); otherwise the dialog links to the release page.
func canInstall(rel *update.Release) bool {
	return update.CanInstall && update.CurrentApp() != "" && rel.Asset != nil && rel.Asset.SHA256 != "" &&
		(!update.SignatureRequired() || rel.Signed())
}

// showUpdate shows the available update in the connection manager. Never forced: Later and Skip
// This Version leave everything as it is.
func (g *gui) showUpdate() {
	rel := g.update
	if rel == nil || g.updating {
		return
	}
	g.offerOnManager = false
	g.showManagerWindow()
	w := g.manager.w

	msg := widget.NewLabelWithStyle(i18n.T("update.available", rel.Version, version), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	items := []fyne.CanvasObject{msg}
	if rel.Notes != "" {
		notes := widget.NewRichTextFromMarkdown(rel.Notes)
		notes.Wrapping = fyne.TextWrapWord
		scroll := container.NewVScroll(notes)
		scroll.SetMinSize(fyne.NewSize(460, 160))
		items = append(items, scroll)
	}
	if u, err := url.Parse(rel.PageURL); err == nil {
		items = append(items, widget.NewHyperlink(i18n.T("update.notes"), u))
	}
	install := canInstall(rel)
	note := i18n.T("update.manualNote")
	if install {
		note = i18n.T("update.installNote")
	}
	hint := widget.NewLabel(note)
	hint.Wrapping = fyne.TextWrapWord
	items = append(items, hint)

	d := dialog.NewCustomWithoutButtons(i18n.T("update.title"), container.NewVBox(items...), w)
	later := widget.NewButton(i18n.T("update.later"), d.Hide)
	skip := widget.NewButton(i18n.T("update.skip"), func() {
		g.app.Preferences().SetString(prefSkip, rel.Version)
		d.Hide()
	})
	var primary *widget.Button
	if install {
		primary = widget.NewButton(i18n.T("update.install"), func() { d.Hide(); g.installUpdate(rel) })
	} else {
		primary = widget.NewButton(i18n.T("update.download"), func() {
			d.Hide()
			if u, err := url.Parse(rel.PageURL); err == nil {
				g.app.OpenURL(u)
			}
		})
	}
	primary.Importance = widget.HighImportance
	d.SetButtons([]fyne.CanvasObject{skip, later, primary})
	d.Resize(fyne.NewSize(520, 0))
	d.Show()
}

// installUpdate downloads, checks and installs rel, then starts the new version. A dismissed
// administrator dialog cancels quietly; any error leaves the installed app as it was.
func (g *gui) installUpdate(rel *update.Release) {
	target := update.CurrentApp()
	g.updating = true
	g.render()
	w := g.manager.w
	status := widget.NewLabel(i18n.T("update.downloading", rel.Version))
	bar := widget.NewProgressBar()
	d := dialog.NewCustomWithoutButtons(i18n.T("update.progressTitle"), container.NewVBox(status, bar), w)
	d.Resize(fyne.NewSize(420, 0))
	d.Show()
	step := func(text string) { fyne.Do(func() { status.SetText(text) }) }

	go func() {
		err := func() error {
			dir, err := os.MkdirTemp("", "resecon-update-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(dir)
			asset := rel.Asset
			if update.SignatureRequired() {
				// Before anything from the download runs: the checksums must carry the release key
				if asset, err = update.SignedAsset(context.Background(), rel, userAgent()); err != nil {
					return err
				}
			}
			last := -1
			zipPath, err := update.Download(context.Background(), asset, dir, userAgent(), func(done, total int64) {
				if pct := int(done * 100 / max(total, 1)); pct != last {
					last = pct
					fyne.Do(func() { bar.SetValue(float64(pct) / 100) })
				}
			})
			if err != nil {
				return err
			}
			step(i18n.T("update.verifying"))
			app, err := update.ExtractApp(zipPath, dir)
			if err != nil {
				return err
			}
			if err := update.VerifyApp(app, rel.Version); err != nil {
				return err
			}
			step(i18n.T("update.installing"))
			if err := update.Install(zipPath, asset.SHA256, rel.Version, target, i18n.T("update.authPrompt", rel.Version)); err != nil {
				return err
			}
			return update.Relaunch(target)
		}()
		fyne.Do(func() {
			d.Hide()
			g.updating = false
			g.render()
			switch {
			case err == nil:
				g.app.Quit() // the new version opens in a second
			case errors.Is(err, service.ErrCanceled):
			default:
				log.Printf("update: %v", err)
				dialog.ShowError(err, w)
			}
		})
	}()
}

// showInfo shows a message in the connection manager.
func (g *gui) showInfo(title, msg string) {
	g.showManagerWindow()
	dialog.ShowInformation(title, msg, g.manager.w)
}
