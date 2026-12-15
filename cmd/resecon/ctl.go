package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Igoatyouu/resecon/internal/api"
	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/transport"
)

func client() *api.Client { return api.NewClient(api.ClientSocket()) }

func ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}

func runStatus(args []string) error {
	c, cancel := ctx()
	defer cancel()
	st, err := client().Status(c)
	if err != nil {
		return err
	}
	if len(args) == 1 {
		for _, s := range st {
			if s.Name == args[0] {
				printDetail(s)
				return nil
			}
		}
		return i18n.Errorf("cli.noSuchProfile", args[0])
	}
	if len(st) == 0 {
		fmt.Println(i18n.T("cli.noProfiles"))
		return nil
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tMODE\tSTATE\tADDRESS\tSERVER")
	for _, s := range st {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.Name, s.Mode, s.State, dash(s.Address), s.Server)
	}
	return tw.Flush()
}

func printDetail(s engine.Status) {
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	row := func(key, v string) {
		if v != "" {
			fmt.Fprintf(tw, "%s:\t%s\n", i18n.T(key), v)
		}
	}
	fmt.Fprintf(tw, "%s:\t%s\n", i18n.T("col.name"), s.Name)
	row("detail.mode", s.Mode)
	row("detail.server", s.Server)
	row("detail.hubUser", s.Hub+" / "+s.User)
	row("detail.state", fmt.Sprintf("%s (%s)", s.State, s.Since.Local().Format(time.DateTime)))
	if k := certCheckKey[s.CertCheck]; k != "" {
		row("detail.certCheck", i18n.T(k))
	}
	row("detail.error", s.Error)
	for _, w := range s.Warnings {
		row("detail.warning", w)
	}
	if s.Cert != nil {
		row("detail.refusedCert", transport.FormatFingerprint(s.Cert.SHA256))
	}
	row("detail.session", s.Session)
	row("detail.serverInfo", s.ServerInfo)
	row("detail.interface", s.Interface)
	row("detail.address", s.Address)
	row("detail.networks", strings.Join(s.Networks, ", "))
	row("detail.existingNetworks", strings.Join(s.ExistingNetworks, ", "))
	row("detail.gateway", s.Gateway)
	row("detail.dns", strings.Join(s.DNS, ", "))
	row("detail.socks", s.Socks)
	for _, f := range s.Forwards {
		row("detail.forward", f)
	}
	if s.State == engine.StateConnected {
		row("detail.uptime", time.Since(s.Since).Round(time.Second).String())
		row("detail.received", i18n.T("detail.traffic", fmt.Sprintf("%d bytes", s.BytesIn), s.PacketsIn))
		row("detail.sent", i18n.T("detail.traffic", fmt.Sprintf("%d bytes", s.BytesOut), s.PacketsOut))
	}
	tw.Flush()
}

// certCheckKey is the message of each certificate check (engine.Status.CertCheck).
var certCheckKey = map[string]string{
	config.CertCheckSystem: "certCheck.system",
	config.CertCheckPinned: "certCheck.pinned",
	config.CertCheckOff:    "certCheck.off",
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func runConnect(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: resecon connect <profile>")
	}
	c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client()
	// A profile that does not save its password (ask_password) needs it to connect
	var password string
	if st, err := cl.Status(c); err == nil {
		for _, s := range st {
			running := s.State == engine.StateConnected || s.State == engine.StateConnecting || s.State == engine.StateReconnecting
			if s.Name == args[0] && s.AskPassword && !running { // a running profile already has it
				if password, err = readSecret(i18n.T("cli.connectPasswordPrompt", args[0])); err != nil || password == "" {
					return i18n.Errorf("cli.passwordNeeded", args[0])
				}
			}
		}
	}
	// この時刻より前のエラー (前回の試行の結果) で失敗と判定しないため
	t0 := time.Now().Add(-time.Second)
	if err := cl.Connect(c, args[0], password); err != nil {
		return err
	}
	// 接続完了 (またはこのあとに起きたエラー) まで待つ
	var final *engine.Status
	err := cl.Events(c, func(st []engine.Status) {
		for _, s := range st {
			if s.Name != args[0] {
				continue
			}
			done := s.State == engine.StateConnected ||
				(s.State == engine.StateFailed || s.State == engine.StateReconnecting && s.Error != "") && s.Since.After(t0)
			if done {
				final = &s
				cancel()
			}
		}
	})
	if final == nil {
		switch {
		case c.Err() != nil:
			return i18n.Errorf("cli.waitTimeout")
		case err == nil:
			return i18n.Errorf("cli.streamClosed")
		}
		return err
	}
	switch {
	case final.State == engine.StateConnected:
	case final.Cert != nil && final.Cert.PinRequired:
		return i18n.Errorf("cli.certPinRequired", final.Name, transport.FormatFingerprint(final.Cert.SHA256), final.Name)
	case final.Cert != nil && final.Cert.Problem == engine.CertUntrusted:
		return i18n.Errorf("cli.certUntrusted", final.Name, transport.FormatFingerprint(final.Cert.SHA256), final.Name)
	case final.Cert != nil:
		return i18n.Errorf("cli.certChanged", final.Name, transport.FormatFingerprint(final.Cert.SHA256))
	case final.State == engine.StateFailed:
		return i18n.Errorf("cli.connectStopped", final.Name, final.Error)
	default:
		return i18n.Errorf("cli.connectFailed", final.State, final.Error, final.Name)
	}
	fmt.Println(i18n.T("cli.connected", final.Name, final.Address))
	return nil
}

// runTrust pins the certificate that the last connection attempt of a profile refused, then
// connects. With a fingerprint argument (from the server's administrator), it checks that the
// server presented that one; without, it shows the certificate and asks.
func runTrust(args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("usage: resecon trust <profile> [sha256]")
	}
	name := args[0]
	c, cancel := ctx()
	defer cancel()
	cl := client()
	st, err := cl.Status(c)
	if err != nil {
		return err
	}
	var s *engine.Status
	for i := range st {
		if st[i].Name == name {
			s = &st[i]
		}
	}
	switch {
	case s == nil:
		return i18n.Errorf("cli.noSuchProfile", name)
	case s.Cert == nil:
		return i18n.Errorf("cli.noPendingCert", name, name)
	case s.Cert.Problem != engine.CertUntrusted:
		return i18n.Errorf("cli.certChanged", name, transport.FormatFingerprint(s.Cert.SHA256))
	}
	fp := s.Cert.SHA256
	if len(args) == 2 {
		if transport.NormalizeFingerprint(args[1]) != fp {
			return i18n.Errorf("cli.certOther", name, transport.FormatFingerprint(fp))
		}
	} else {
		details := "cli.certDetails"
		if s.Cert.PinRequired {
			details = "cli.certPinDetails"
		}
		fmt.Print(i18n.T(details, name, transport.FormatFingerprint(fp), s.Cert.Subject, s.Cert.Issuer, s.Cert.NotAfter.Local().Format(time.DateOnly)))
		var answer string
		fmt.Scanln(&answer)
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println(i18n.T("cli.notTrusted"))
			return nil
		}
	}
	// A saved password is not sent to a certificate it was not saved with: the daemon wants it
	var password string
	if s.PasswordSaved {
		password, _ = readSecret(i18n.T("cli.passwordPrompt", name))
	}
	tc, cancel2 := ctx()
	defer cancel2()
	if err := cl.TrustCert(tc, name, fp, password); err != nil {
		return err
	}
	fmt.Println(i18n.T("cli.trusted", name))
	return runConnect([]string{name})
}

// readSecret asks for a secret on the terminal without showing it, or reads a line from standard
// input when it is not a terminal.
func readSecret(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	hide := exec.Command("stty", "-echo")
	hide.Stdin = os.Stdin
	if hide.Run() == nil {
		defer func() {
			show := exec.Command("stty", "echo")
			show.Stdin = os.Stdin
			show.Run()
			fmt.Fprintln(os.Stderr)
		}()
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func runDisconnect(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: resecon disconnect <profile>")
	}
	c, cancel := ctx()
	defer cancel()
	return client().Disconnect(c, args[0])
}

func runReload(args []string) error {
	c, cancel := ctx()
	defer cancel()
	return client().Reload(c)
}
