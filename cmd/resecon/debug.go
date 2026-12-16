//go:build resecon_debug

package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"time"

	"github.com/Igoatyouu/resecon/internal/config"
	"github.com/Igoatyouu/resecon/internal/proto"
	"github.com/Igoatyouu/resecon/internal/transport"
)

func runDebug(args []string) error {
	if len(args) < 1 {
		usage()
	}
	switch args[0] {
	case "dump":
		return runDump(args[1:])
	case "socks":
		return runSocks(args[1:])
	}
	usage()
	return nil
}

// connFlags は接続に関する共通フラグ。
type connFlags struct {
	server, hub, user, pin, proxy *string
	ask, radius                   *bool
}

func addConnFlags(fs *flag.FlagSet) *connFlags {
	return &connFlags{
		server: fs.String("server", "", "VPN server host:port"),
		hub:    fs.String("hub", "VPN", "virtual hub name"),
		user:   fs.String("user", "", "user name"),
		ask:    fs.Bool("ask-password", false, "read the VPN password from the terminal or stdin"),
		proxy:  fs.String("proxy", "", "HTTP proxy URL"),
		pin:    fs.String("cert-sha256", "", "verified certificate fingerprint (required for RADIUS)"),
		radius: fs.Bool("radius", false, "RADIUS / NT domain authentication (plain password)"),
	}
}

func (cf *connFlags) options() (transport.Options, error) {
	p := config.Profile{Name: "diagnostics", Server: *cf.server, Hub: *cf.hub, User: *cf.user, CertSHA256: *cf.pin, Proxy: *cf.proxy}
	if err := p.Normalize(); err != nil {
		return transport.Options{}, err
	}
	if u := p.ProxyURL(); u != nil && u.User != nil {
		return transport.Options{}, errors.New("diagnostics do not accept proxy credentials")
	}
	if *cf.radius && p.CertSHA256 == "" {
		return transport.Options{}, transport.ErrPinRequired
	}
	return transport.Options{Server: p.Server, Proxy: p.ProxyURL(), PinSHA256: p.CertSHA256, RequirePin: *cf.radius}, nil
}

func (cf *connFlags) connect(ctx context.Context) (*proto.Session, error) {
	opts, err := cf.options()
	if err != nil {
		return nil, err
	}
	login := proto.LoginConfig{Hub: *cf.hub, Username: *cf.user, AuthType: proto.AuthAnonymous}
	if *cf.ask || *cf.radius {
		login.Password, err = readSecret("VPN password: ")
		if err != nil {
			return nil, err
		}
		if login.Password == "" {
			return nil, errors.New("empty password")
		}
		login.AuthType = proto.AuthPassword
		if *cf.radius {
			login.AuthType = proto.AuthPlainPassword
		}
	}
	conn, err := transport.Dial(ctx, opts)
	if err != nil {
		return nil, err
	}
	log.Printf("TLS connected: %s (cert sha256=%s)", conn.RemoteAddr(), transport.CertFingerprint(conn.ConnectionState()))
	sess, hello, err := proto.Handshake(conn, login)
	if err != nil {
		conn.Close()
		return nil, err
	}
	w := sess.Welcome
	log.Printf("server: %q ver=%d build=%d", hello.Server, hello.Version, hello.Build)
	log.Printf("session: %q / %q max_connection=%d timeout=%s", w.SessionName, w.ConnectionName, w.MaxConnection, w.Timeout)
	if w.Message != "" {
		log.Printf("server message: %q", w.Message)
	}
	return sess, nil
}

func runDump(args []string) error {
	fs := flag.NewFlagSet("debug dump", flag.ExitOnError)
	cf := addConnFlags(fs)
	pcapPath := fs.String("pcap", "", "pcap file to write received frames to")
	dur := fs.Duration("duration", 10*time.Second, "how long to receive")
	arp := fs.String("arp", "", "IPv4 address to send an ARP request to (checks sending)")
	fs.Parse(args)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	sess, err := cf.connect(ctx)
	if err != nil {
		return err
	}
	defer sess.Close()

	var pw *pcapWriter
	if *pcapPath != "" {
		f, err := os.OpenFile(*pcapPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		if pw, err = newPcapWriter(f); err != nil {
			return err
		}
	}

	mac := randomMAC()
	if *arp != "" {
		target, err := netip.ParseAddr(*arp)
		if err != nil || !target.Is4() {
			return fmt.Errorf("invalid -arp address %q", *arp)
		}
		if err := sess.WriteFrames(arpProbe(mac, target)); err != nil {
			return err
		}
		log.Printf("sent ARP probe for %s from %s", target, mac)
	}

	go func() {
		select {
		case <-ctx.Done():
		case <-time.After(*dur):
		}
		sess.Close()
	}()

	buf := make([]byte, proto.MaxFrameSize)
	count := 0
	for {
		n, err := sess.ReadFrame(buf)
		if err != nil {
			if count > 0 && (errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF)) {
				break
			}
			if ctx.Err() == nil && errors.Is(err, net.ErrClosed) {
				break
			}
			return err
		}
		count++
		f := buf[:n]
		log.Printf("frame %4d: %s", n, describeFrame(f, mac))
		if pw != nil {
			pw.write(f)
		}
	}
	log.Printf("received %d frames", count)
	return nil
}

func randomMAC() net.HardwareAddr {
	m := make(net.HardwareAddr, 6)
	rand.Read(m)
	m[0] = 0x5e // SoftEther と同じくローカル管理アドレス
	return m
}

// arpProbe は送信元 IP 0.0.0.0 の ARP 要求 (RFC 5227 の probe) を作る。
func arpProbe(src net.HardwareAddr, target netip.Addr) []byte {
	f := make([]byte, 0, 42)
	f = append(f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
	f = append(f, src...)
	f = append(f, 0x08, 0x06)             // ARP
	f = append(f, 0, 1, 8, 0, 6, 4, 0, 1) // Ethernet/IPv4, request
	f = append(f, src...)
	f = append(f, 0, 0, 0, 0)
	f = append(f, 0, 0, 0, 0, 0, 0)
	t := target.As4()
	return append(f, t[:]...)
}

func describeFrame(f []byte, self net.HardwareAddr) string {
	if len(f) < 14 {
		return "short frame"
	}
	dst, src := net.HardwareAddr(f[0:6]), net.HardwareAddr(f[6:12])
	et := binary.BigEndian.Uint16(f[12:14])
	s := fmt.Sprintf("%s -> %s type=%04x", src, dst, et)
	if et == 0x0806 && len(f) >= 42 {
		op := binary.BigEndian.Uint16(f[20:22])
		spa, tpa := netip.AddrFrom4([4]byte(f[28:32])), netip.AddrFrom4([4]byte(f[38:42]))
		s += fmt.Sprintf(" ARP op=%d %s(%s) -> %s", op, spa, net.HardwareAddr(f[22:28]), tpa)
		if op == 2 && dst.String() == self.String() {
			s += "  <== reply to us"
		}
	}
	return s
}

type pcapWriter struct{ w io.Writer }

func newPcapWriter(w io.Writer) (*pcapWriter, error) {
	h := make([]byte, 24)
	binary.LittleEndian.PutUint32(h[0:], 0xa1b2c3d4)
	binary.LittleEndian.PutUint16(h[4:], 2)
	binary.LittleEndian.PutUint16(h[6:], 4)
	binary.LittleEndian.PutUint32(h[16:], 65535)
	binary.LittleEndian.PutUint32(h[20:], 1) // Ethernet
	_, err := w.Write(h)
	return &pcapWriter{w}, err
}

func (p *pcapWriter) write(f []byte) {
	now := time.Now()
	h := make([]byte, 16)
	binary.LittleEndian.PutUint32(h[0:], uint32(now.Unix()))
	binary.LittleEndian.PutUint32(h[4:], uint32(now.Nanosecond()/1000))
	binary.LittleEndian.PutUint32(h[8:], uint32(len(f)))
	binary.LittleEndian.PutUint32(h[12:], uint32(len(f)))
	p.w.Write(h)
	p.w.Write(f)
}
