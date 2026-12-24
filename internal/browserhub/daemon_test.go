package browserhub

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFlattenContexts(t *testing.T) {
	roots := []browserContext{{Context: "root", Children: []browserContext{{Context: "child", Children: []browserContext{{Context: "leaf"}}}}}, {Context: "second"}}
	contexts := flattenContexts(roots)
	want := []string{"root", "child", "leaf", "second"}
	if len(contexts) != len(want) {
		t.Fatalf("got %d contexts", len(contexts))
	}
	for i, id := range want {
		if contexts[i].Context != id {
			t.Fatalf("context %d = %q", i, contexts[i].Context)
		}
	}
}

func TestInvalidContextKeepsSession(t *testing.T) {
	clientRead, serverWrite := io.Pipe()
	serverRead, clientWrite := io.Pipe()
	defer clientRead.Close()
	defer serverWrite.Close()
	defer serverRead.Close()
	defer clientWrite.Close()
	c := &bidiClient{in: clientWrite, out: bufio.NewReader(clientRead)}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 5; i++ {
			msg, err := readMessage(serverRead, io.Discard)
			if err != nil {
				done <- err
				return
			}
			var req struct {
				Id     int    `json:"id"`
				Method string `json:"method"`
			}
			err = json.Unmarshal(msg, &req)
			if err != nil {
				done <- err
				return
			}
			var body string
			if req.Method == "browsingContext.getTree" {
				body = fmt.Sprintf(`{"type":"success","id":%d,"result":{"contexts":[{"context":"valid","url":"https://example.com","children":[]}]}}`, req.Id)
			} else if i == 2 {
				body = fmt.Sprintf(`{"type":"error","id":%d,"error":"no such frame","message":"gone"}`, req.Id)
			} else {
				body = fmt.Sprintf(`{"type":"success","id":%d,"result":{"type":"success","result":{"type":"number","value":1}}}`, req.Id)
			}
			payload := []byte(body)
			header := []byte{0x81, byte(len(payload))}
			if len(payload) >= 126 {
				header = []byte{0x81, 126, byte(len(payload) >> 8), byte(len(payload))}
			}
			_, err = serverWrite.Write(append(header, payload...))
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	d := &daemonControl{client: c}
	first := httptest.NewRecorder()
	d.serve(first, httptest.NewRequest("POST", "/eval", strings.NewReader(`{"context":"missing","js":"1"}`)))
	if first.Code != 404 || !strings.Contains(first.Body.String(), "not found") {
		t.Fatalf("status %d: %s", first.Code, first.Body.String())
	}
	second := httptest.NewRecorder()
	d.serve(second, httptest.NewRequest("POST", "/eval", bytes.NewBufferString(`{"js":"1"}`)))
	if second.Code != 500 || !strings.Contains(second.Body.String(), "no such frame") {
		t.Fatalf("status %d: %s", second.Code, second.Body.String())
	}
	third := httptest.NewRecorder()
	d.serve(third, httptest.NewRequest("POST", "/eval", bytes.NewBufferString(`{"js":"1"}`)))
	if third.Code != 200 {
		t.Fatalf("status %d: %s", third.Code, third.Body.String())
	}
	if d.client != c {
		t.Fatal("client replaced after invalid context")
	}
	err := <-done
	if err != nil {
		t.Fatal(err)
	}
}
