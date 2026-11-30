//go:build darwin && cgo

package service

/*
#include <launch.h>
#include <stdlib.h>
#include <errno.h>
#include <unistd.h>
*/
import "C"

import (
	"fmt"
	"net"
	"os"
	"unsafe"
)

// ActivatedListener は launchd が plist の Sockets で待ち受けているソケット name を受け取る。
// launchd から起動されていない、またはそのソケットが無ければ nil, nil を返す。
func ActivatedListener(name string) (net.Listener, error) {
	cname := C.CString(name)
	defer C.free(unsafe.Pointer(cname))
	var fds *C.int
	var cnt C.size_t
	if rc := C.launch_activate_socket(cname, &fds, &cnt); rc != 0 {
		if rc == C.ESRCH || rc == C.ENOENT {
			return nil, nil
		}
		return nil, fmt.Errorf("launch_activate_socket(%s): errno %d", name, int(rc))
	}
	defer C.free(unsafe.Pointer(fds))
	if cnt == 0 {
		return nil, nil
	}
	all := unsafe.Slice(fds, int(cnt))
	for _, fd := range all[1:] {
		C.close(fd) // Unix ソケット 1 本しか使わない
	}
	f := os.NewFile(uintptr(all[0]), name)
	defer f.Close() // FileListener が複製を持つ
	return net.FileListener(f)
}
