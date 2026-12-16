//go:build resecon_debug

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Igoatyouu/resecon/internal/forward"
	"github.com/Igoatyouu/resecon/internal/socks5"
	"github.com/Igoatyouu/resecon/internal/usernet"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func debugListenAllowed(addr string) bool {
	ap, err := netip.ParseAddrPort(addr)
	return err == nil && ap.Addr().IsLoopback() && (ap.Port() == 0 || ap.Port() >= 1024)
}

// runSocks は SOCKS モードをフォアグラウンドで動かす (デーモン実装までの確認用)。
func runSocks(args []string) error {
	fs := flag.NewFlagSet("debug socks", flag.ExitOnError)
	cf := addConnFlags(fs)
	listen := fs.String("listen", "127.0.0.1:1080", "SOCKS5 listen address (empty = disabled)")
	var fwds multiFlag
	fs.Var(&fwds, "forward", "port forward listen=target (repeatable)")
	fs.Parse(args)
	if *listen != "" && !debugListenAllowed(*listen) {
		return fmt.Errorf("diagnostic listeners require a numeric loopback address and unprivileged port")
	}
	for _, f := range fwds {
		addr, _, ok := strings.Cut(f, "=")
		if !ok || !debugListenAllowed(addr) {
			return fmt.Errorf("invalid diagnostic forward listener")
		}
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	sess, err := cf.connect(ctx)
	if err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	n, err := usernet.Start(ctx, sess, usernet.Config{MAC: randomMAC(), Hostname: hostname})
	if err != nil {
		return err
	}
	defer n.Close()

	var lns []net.Listener
	defer func() {
		for _, ln := range lns {
			ln.Close()
		}
	}()
	if *listen != "" {
		ln, err := net.Listen("tcp", *listen)
		if err != nil {
			return err
		}
		lns = append(lns, ln)
		log.Printf("socks5 listening on %s", ln.Addr())
		go (&socks5.Server{Dialer: n}).Serve(ln)
	}
	for _, f := range fwds {
		l, t, ok := strings.Cut(f, "=")
		if !ok {
			return fmt.Errorf("bad -forward %q", f)
		}
		ln, err := net.Listen("tcp", l)
		if err != nil {
			return err
		}
		lns = append(lns, ln)
		log.Printf("forward %s -> %s", ln.Addr(), t)
		go forward.Serve(ln, n, t, nil)
	}

	select {
	case <-ctx.Done():
		log.Print("shutting down")
		return nil
	case <-n.Done():
		return n.Err()
	}
}
