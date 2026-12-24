package browserhub

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type bidiError struct{ Code, Message string }

func (e *bidiError) Error() string { return fmt.Sprintf("BiDi %s: %s", e.Code, e.Message) }

type bidiTransportError struct{ err error }

func (e *bidiTransportError) Error() string { return e.err.Error() }
func (e *bidiTransportError) Unwrap() error { return e.err }

type bidiClient struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	mu  sync.Mutex
	id  int
}

func upstream(id string) (*exec.Cmd, io.WriteCloser, io.ReadCloser, error) {
	cmd := exec.Command("docker", "exec", "-i", id, "sh", "-c", "if command -v nc >/dev/null 2>&1; then exec nc 127.0.0.1 9222; else exec socat - TCP:127.0.0.1:9222; fi")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	err = cmd.Start()
	if err != nil {
		return nil, nil, nil, err
	}
	return cmd, in, out, nil
}
func dialBidi(id string) (*bidiClient, error) {
	cmd, in, out, err := upstream(id)
	if err != nil {
		return nil, err
	}
	c := &bidiClient{cmd: cmd, in: in, out: bufio.NewReader(out)}
	key := make([]byte, 16)
	_, err = rand.Read(key)
	if err != nil {
		c.close()
		return nil, err
	}
	_, err = fmt.Fprintf(in, "GET /session HTTP/1.1\r\nHost: 127.0.0.1:9222\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", base64.StdEncoding.EncodeToString(key))
	if err != nil {
		c.close()
		return nil, err
	}
	line, err := c.out.ReadString('\n')
	if err != nil || !strings.Contains(line, " 101 ") {
		c.close()
		return nil, fmt.Errorf("BiDi handshake failed: %s: %v", strings.TrimSpace(line), err)
	}
	for {
		line, err = c.out.ReadString('\n')
		if err != nil {
			c.close()
			return nil, err
		}
		if line == "\r\n" {
			break
		}
	}
	return c, nil
}
func writeFrame(w io.Writer, opcode byte, data []byte) error {
	h := []byte{0x80 | opcode}
	n := len(data)
	switch {
	case n < 126:
		h = append(h, 0x80|byte(n))
	case n <= 65535:
		h = append(h, 0xfe, byte(n>>8), byte(n))
	default:
		h = append(h, 0xff)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		h = append(h, b[:]...)
	}
	var mask [4]byte
	_, err := rand.Read(mask[:])
	if err != nil {
		return err
	}
	h = append(h, mask[:]...)
	payload := make([]byte, n)
	for i := range data {
		payload[i] = data[i] ^ mask[i%4]
	}
	_, err = w.Write(append(h, payload...))
	return err
}
func readMessage(r io.Reader, w io.Writer) ([]byte, error) {
	var result []byte
	for {
		var h [2]byte
		_, err := io.ReadFull(r, h[:])
		if err != nil {
			return nil, err
		}
		n := uint64(h[1] & 127)
		if n == 126 {
			var b [2]byte
			_, err = io.ReadFull(r, b[:])
			n = uint64(binary.BigEndian.Uint16(b[:]))
		} else if n == 127 {
			var b [8]byte
			_, err = io.ReadFull(r, b[:])
			n = binary.BigEndian.Uint64(b[:])
		}
		if err != nil {
			return nil, err
		}
		if n > 64<<20 {
			return nil, fmt.Errorf("BiDi frame too large")
		}
		var mask [4]byte
		if h[1]&128 != 0 {
			_, err = io.ReadFull(r, mask[:])
			if err != nil {
				return nil, err
			}
		}
		data := make([]byte, int(n))
		_, err = io.ReadFull(r, data)
		if err != nil {
			return nil, err
		}
		if h[1]&128 != 0 {
			for i := range data {
				data[i] ^= mask[i%4]
			}
		}
		switch h[0] & 15 {
		case 8:
			return nil, io.EOF
		case 9:
			err = writeFrame(w, 10, data)
			if err != nil {
				return nil, err
			}
			continue
		case 10:
			continue
		case 0, 1:
			result = append(result, data...)
			if h[0]&128 != 0 {
				return result, nil
			}
		default:
			return nil, fmt.Errorf("unsupported WebSocket opcode")
		}
	}
}
func (c *bidiClient) call(method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.id++
	id := c.id
	req := map[string]any{"id": id, "method": method, "params": params}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	err = writeFrame(c.in, 1, b)
	if err != nil {
		return nil, &bidiTransportError{err: err}
	}
	for {
		b, err = readMessage(c.out, c.in)
		if err != nil {
			return nil, &bidiTransportError{err: err}
		}
		var e struct {
			Id      int             `json:"id"`
			Type    string          `json:"type"`
			Result  json.RawMessage `json:"result"`
			Error   string          `json:"error"`
			Message string          `json:"message"`
		}
		err = json.Unmarshal(b, &e)
		if err != nil {
			return nil, err
		}
		if e.Id != id {
			continue
		}
		if e.Type == "error" {
			return nil, &bidiError{Code: e.Error, Message: e.Message}
		}
		return e.Result, nil
	}
}
func (c *bidiClient) close() { c.in.Close(); c.cmd.Process.Kill(); c.cmd.Wait() }

func (c *bidiClient) endAndClose() {
	done := make(chan struct{})
	go func() { _, _ = c.call("session.end", map[string]any{}); close(done) }()
	select {
	case <-done:
		c.close()
	case <-time.After(1500 * time.Millisecond):
		c.close()
		<-done
	}
}
