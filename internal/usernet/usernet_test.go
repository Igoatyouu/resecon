package usernet

import (
	"context"
	"github.com/Igoatyouu/resecon/internal/l2"
	"testing"
)

func TestDNSRequiresVPNResolver(t *testing.T) {
	n := &Net{}
	for _, lease := range []*l2.Lease{nil, {}} {
		n.lease.Store(lease)
		for _, proto := range []string{"tcp", "udp"} {
			if c, err := n.dialDNS(context.Background(), proto, "127.0.0.1:53"); err == nil || c != nil {
				t.Fatal("used DNS outside the VPN")
			}
		}
	}
}
