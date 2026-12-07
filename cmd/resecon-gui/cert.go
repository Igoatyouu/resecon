package main

// Server certificates: the dialog shown when a connection stops on the server certificate, and the
// offer to turn the check on for profiles that skip it.

import (
	"context"
	"net/url"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/transport"
)

// prefCertKeepOff + a profile name is set when the user chose to keep its certificate check off.
const prefCertKeepOff = "cert.keepOff."

// certPromptKey identifies one refused attempt: connecting again and failing again asks again.
func certPromptKey(s engine.Status) string {
	return s.Name + "\x00" + s.Cert.SHA256 + "\x00" + s.Since.Format(time.RFC3339Nano)
}

// certPrompts returns the profiles whose last attempt stopped on the server certificate and that
// were not asked about yet.
func certPrompts(st []engine.Status, shown map[string]bool) []engine.Status {
	var out []engine.Status
	for _, s := range st {
		if s.State == engine.StateFailed && s.Cert != nil && !shown[certPromptKey(s)] {
			out = append(out, s)
		}
	}
	return out
}

// uncheckedProfiles returns the profiles that do not check the server certificate, except those
// the user chose to keep that way.
func uncheckedProfiles(st []engine.Status, keptOff func(name string) bool) []string {
	var out []string
	for _, s := range st {
		if s.CertCheck == config.CertCheckOff && !keptOff(s.Name) {
			out = append(out, s.Name)
		}
	}
	return out
}

// proxyForSave builds the proxy URL to save from the proxy field and the proxy password field.
// keep reports that the saved proxy password must be kept (saved: there is one; the field was left
// empty, and the URL still names a user and has no password of its own).
func proxyForSave(proxyURL, password string, saved bool) (string, bool, error) {
	if proxyURL == "" {
		return "", false, nil
	}
	if password != "" {
		u, err := config.WithProxyPassword(proxyURL, password)
		return u, false, err
	}
	u, err := url.Parse(proxyURL)
	if err != nil || u.User == nil || u.User.Username() == "" {
		return proxyURL, false, nil // no user any more: no proxy authentication
	}
	if _, ok := u.User.Password(); ok {
		return proxyURL, false, nil
	}
	return proxyURL, saved, nil
}

// reentryNeeded is the daemon's rule (config.Profile.KeepPasswords) checked before saving, so the
// editor can say which password to type again. orig is the profile as the daemon returned it.
func reentryNeeded(orig *config.Profile, p config.Profile) error {
	if orig == nil {
		return nil
	}
	if p.PasswordSet && p.Password == "" && p.PasswordMustBeReentered(*orig) {
		return &config.ReentryError{}
	}
	if p.ProxyPasswordSet && p.ProxyPasswordMustBeReentered(*orig) {
		return &config.ReentryError{Proxy: true}
	}
	return nil
}

// fingerprintLines writes a SHA-256 fingerprint on two lines of 16 bytes, easier to compare.
func fingerprintLines(fp string) string {
	s := transport.FormatFingerprint(fp)
	if len(s) > 48 {
		return s[:47] + "\n" + s[48:]
	}
	return s
}

// showCertPrompts shows a dialog for each connection that just stopped on the server certificate
// (main goroutine). The connection manager is brought up: the user just tried to connect, and
// nothing connects until the certificate is decided.
func (g *gui) showCertPrompts(st []engine.Status) {
	for _, s := range certPrompts(st, g.certShown) {
		g.certShown[certPromptKey(s)] = true
		g.showManagerWindow()
		if s.Cert.Problem == engine.CertUntrusted {
			g.showUntrustedCert(s)
		} else {
			g.showChangedCert(s)
		}
	}
}

func certDialogText(text string) *widget.Label {
	l := widget.NewLabel(text)
	l.Wrapping = fyne.TextWrapWord
	return l
}

func fingerprintLabel(fp string) *widget.Label {
	l := widget.NewLabelWithStyle(fingerprintLines(fp), fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	l.Selectable = true
	return l
}

func (g *gui) showUntrustedCert(s engine.Status) {
	w := g.manager.w
	c := s.Cert
	details := certDialogText(i18n.T("cert.details", c.Subject, c.Issuer, c.NotAfter.Local().Format(time.DateOnly)))
	details.Importance = widget.LowImportance
	title, text := i18n.T("cert.untrustedTitle"), i18n.T("cert.untrustedText", s.Name)
	if c.PinRequired {
		title, text = i18n.T("cert.pinTitle"), i18n.T("cert.pinText", s.Name)
	}
	content := container.NewVBox(certDialogText(text), fingerprintLabel(c.SHA256), details)
	// A saved password is not sent to a certificate it was not saved with (the daemon refuses):
	// whoever trusts the certificate types the password
	password := widget.NewPasswordEntry()
	switch {
	case s.PasswordSaved:
		password.SetPlaceHolder(i18n.T("cert.passwordPlaceholder"))
		content.Add(certDialogText(i18n.T("cert.passwordText")))
		content.Add(password)
	case s.AskPassword: // to connect right after
		password.SetPlaceHolder(i18n.T("cert.passwordPlaceholder"))
		content.Add(certDialogText(i18n.T("cert.askPasswordText")))
		content.Add(password)
	}
	name, fp, ask := s.Name, c.SHA256, s.AskPassword
	d := dialog.NewCustomConfirm(title, i18n.T("cert.trust"), i18n.T("btn.cancel"), content, func(ok bool) {
		if ok {
			if ask {
				g.trustCert(name, fp, "", password.Text)
			} else {
				g.trustCert(name, fp, password.Text, "")
			}
		}
	}, w)
	d.SetConfirmImportance(widget.WarningImportance)
	d.Resize(fyne.NewSize(520, 0))
	d.Show()
}

func (g *gui) showChangedCert(s engine.Status) {
	content := container.NewVBox(certDialogText(i18n.T("cert.changedText", s.Name)), fingerprintLabel(s.Cert.SHA256))
	d := dialog.NewCustom(i18n.T("cert.changedTitle"), i18n.T("btn.ok"), content, g.manager.w)
	d.Resize(fyne.NewSize(520, 0))
	d.Show()
}

// trustCert pins the certificate the daemon refused for profile name, then connects. password
// replaces the saved one; typed is for a profile that does not save it (ask_password). A refusal
// (no password, another certificate presented meanwhile, the profile changed) is shown in a dialog.
func (g *gui) trustCert(name, fp, password, typed string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := g.client.TrustCert(ctx, name, fp, password)
		if err == nil {
			fyne.Do(func() {
				if e, ok := g.editors[name]; ok {
					e.pinned(fp)
				}
			})
			if g.trustDone != nil {
				g.trustDone <- name
			}
			err = g.client.Connect(ctx, name, typed)
		}
		if err != nil {
			fyne.Do(func() {
				g.showManagerWindow()
				dialog.ShowError(err, g.manager.w)
			})
		}
	}()
}

// offerCertCheck offers, once per session, to turn the certificate check on for the profiles that
// skip it (resecon 0.5.2 created new profiles that way). "Keep Off" is remembered per profile.
func (g *gui) offerCertCheck() {
	if g.certOffered || g.manager == nil || !g.manager.visible || g.daemonErr != nil {
		return
	}
	prefs := g.app.Preferences()
	names := uncheckedProfiles(g.status, func(name string) bool { return prefs.Bool(prefCertKeepOff + name) })
	if len(names) == 0 {
		return
	}
	g.certOffered = true
	content := certDialogText(i18n.T("cert.offText", strings.Join(names, ", ")))
	d := dialog.NewCustomConfirm(i18n.T("cert.offTitle"), i18n.T("cert.turnOn"), i18n.T("cert.keepOff"), content, func(on bool) {
		if !on {
			for _, n := range names {
				prefs.SetBool(prefCertKeepOff+n, true)
			}
			return
		}
		go g.turnCertCheckOn(names)
	}, g.manager.w)
	d.Resize(fyne.NewSize(520, 0))
	d.Show()
}

// turnCertCheckOn turns the certificate check on for the profiles names. Their passwords are kept:
// checking more is always allowed.
func (g *gui) turnCertCheckOn(names []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ps, err := g.client.Profiles(ctx)
	for _, p := range ps {
		if err != nil {
			break
		}
		for _, n := range names {
			if p.Name == n && p.Insecure {
				p.Insecure = false
				err = g.client.PutProfile(ctx, n, p)
			}
		}
	}
	if err != nil {
		fyne.Do(func() {
			g.showManagerWindow()
			dialog.ShowError(err, g.manager.w)
		})
	}
}

// askPassword asks for the password of profile name in the connection manager, then calls connect
// with it (main goroutine).
func (g *gui) askPassword(name string, connect func(password string)) {
	g.showManagerWindow()
	password := widget.NewPasswordEntry()
	password.SetPlaceHolder(i18n.T("cert.passwordPlaceholder"))
	items := []*widget.FormItem{widget.NewFormItem(i18n.T("field.password"), password)}
	d := dialog.NewForm(i18n.T("ask.title", name), i18n.T("btn.connect"), i18n.T("btn.cancel"), items, func(ok bool) {
		if ok && password.Text != "" {
			connect(password.Text)
		}
	}, g.manager.w)
	password.OnSubmitted = func(string) { d.Submit() }
	d.Resize(fyne.NewSize(400, 0))
	d.Show()
	g.manager.w.Canvas().Focus(password)
}
