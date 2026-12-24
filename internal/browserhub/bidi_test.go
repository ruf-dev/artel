package browserhub

import (
	"bytes"
	"strings"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	for _, n := range []int{125, 200, 70000} {
		data := bytes.Repeat([]byte("x"), n)
		var wire bytes.Buffer
		err := writeFrame(&wire, 1, data)
		if err != nil {
			t.Fatal(err)
		}
		got, err := readMessage(&wire, &bytes.Buffer{})
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("length %d: %v", n, err)
		}
	}
}
func TestFragmentAndPing(t *testing.T) {
	wire := bytes.NewBuffer([]byte{1, 1, 'a', 0x89, 1, 'x', 0x80, 1, 'b'})
	var pong bytes.Buffer
	data, err := readMessage(wire, &pong)
	if err != nil || string(data) != "ab" {
		t.Fatalf("%q %v", data, err)
	}
	if pong.Len() == 0 {
		t.Fatal("missing pong")
	}
}
func TestRewriteHost(t *testing.T) {
	got := string(rewriteHost([]byte("GET /session HTTP/1.1\r\nHost: localhost:123\r\nUpgrade: websocket\r\n\r\n")))
	if !strings.Contains(got, "Host: 127.0.0.1:9222\r\n") {
		t.Fatal(got)
	}
}
