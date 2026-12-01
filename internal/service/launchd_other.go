//go:build !darwin || !cgo

package service

import (
	"errors"
	"net"
)

// ActivatedListener は macOS (cgo) 以外ではソケット起動を扱わない。ただし cgo なしでビルドした
// macOS のバイナリが、ソケット起動の plist から起動された場合は誤りとして知らせる
// (自分でソケットを作ろうとすると launchd の待ち受けと衝突する)。
func ActivatedListener(name string) (net.Listener, error) {
	if Managed() && OnDemand() {
		return nil, errors.New("this resecon was built without cgo and cannot use the launchd socket; rebuild with CGO_ENABLED=1")
	}
	return nil, nil
}
