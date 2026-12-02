package proto

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A server (or someone impersonating it) must not make the root daemon allocate hundreds of MB
// for a control message: the Hello and Welcome packs are a few KB.
func TestReadPackResponseRefusesAHugeBody(t *testing.T) {
	resp := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", maxControlPack+1)
	_, err := readPackResponse(bufio.NewReader(strings.NewReader(resp)))
	if err == nil || !strings.Contains(err.Error(), "content-length") {
		t.Fatalf("err = %v, want a content-length error", err)
	}
}

// Duplicate names are refused (the server would do the same), without comparing every element
// with every other one: 200,000 elements must not take minutes.
func TestUnmarshalPackManyElementsIsFast(t *testing.T) {
	const n = 200000
	b := binary.BigEndian.AppendUint32(nil, n)
	for i := range n {
		name := fmt.Sprintf("e%d", i)
		b = binary.BigEndian.AppendUint32(b, uint32(len(name)+1))
		b = append(b, name...)
		b = binary.BigEndian.AppendUint32(b, TypeInt)
		b = binary.BigEndian.AppendUint32(b, 1)
		b = binary.BigEndian.AppendUint32(b, uint32(i))
	}
	start := time.Now()
	p, err := UnmarshalPack(b)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	if p.GetInt("E199999") != 199999 {
		t.Error("lookup is no longer case-insensitive")
	}
}

// Lookups match names with strings.EqualFold, so duplicates are names EqualFold matches: "ſ" (long
// s) folds to "s", "K" (Kelvin sign) to "k".
func TestUnmarshalPackRefusesFoldedDuplicates(t *testing.T) {
	for _, pair := range [][2]string{{"session_name", "ſession_name"}, {"key", "Key"}, {"Msg", "msg"}} {
		var b []byte
		b = binary.BigEndian.AppendUint32(b, 2)
		for _, name := range pair {
			b = binary.BigEndian.AppendUint32(b, uint32(len(name)+1))
			b = append(b, name...)
			b = binary.BigEndian.AppendUint32(b, TypeInt)
			b = binary.BigEndian.AppendUint32(b, 1)
			b = binary.BigEndian.AppendUint32(b, 1)
		}
		if _, err := UnmarshalPack(b); err == nil {
			t.Errorf("%q and %q both accepted", pair[0], pair[1])
		}
	}
}
