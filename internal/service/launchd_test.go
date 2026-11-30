package service

import "testing"

// launchd から起動されていない (テストなど) ときは、ソケットを受け取らず nil, nil を返す。
func TestActivatedListenerOutsideLaunchd(t *testing.T) {
	ln, err := ActivatedListener(SocketName)
	if err != nil || ln != nil {
		t.Fatalf("ActivatedListener = %v, %v; want nil, nil outside launchd", ln, err)
	}
}
