package catcher

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func dial(t *testing.T, s *httptest.Server, host string) *websocket.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(s.URL, "http") + "/init-client"
	ws, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Host": {host}})
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func post(t *testing.T, s *httptest.Server, host string) string {
	t.Helper()
	req, _ := http.NewRequest("POST", s.URL+"/hook", strings.NewReader("hello"))
	req.Host = host
	resp, err := s.Client().Do(req)
	if err != nil {
		t.Error(err)
		return ""
	}
	defer resp.Body.Close()
	var body [64]byte
	n, _ := resp.Body.Read(body[:])
	return string(body[:n])
}

func hostCount(c *Catcher) int {
	c.hostsMu.Lock()
	defer c.hostsMu.Unlock()
	return len(c.hosts)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestHostRemovedWithLastClient(t *testing.T) {
	c := NewCatcher(&Configuration{RootHost: "root.test"})
	s := httptest.NewServer(c)
	defer s.Close()

	clientCount := func() int {
		c.hostsMu.Lock()
		defer c.hostsMu.Unlock()
		if h, ok := c.hosts["a.test"]; ok {
			return h.clientCount
		}
		return 0
	}

	first, second := dial(t, s, "a.test"), dial(t, s, "a.test")
	waitFor(t, "both clients", func() bool { return clientCount() == 2 })

	// The host must survive while any client is still listening.
	first.Close()
	waitFor(t, "first client to leave", func() bool { return clientCount() == 1 })
	if got := post(t, s, "a.test"); got != "request caught" {
		t.Errorf("with one client left: got %q", got)
	}
	var msg RequestData
	second.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := second.ReadJSON(&msg); err != nil || msg.Path != "/hook" {
		t.Errorf("remaining client got path %q, err %v", msg.Path, err)
	}

	second.Close()
	waitFor(t, "host removal", func() bool { return hostCount(c) == 0 })
	if got := post(t, s, "a.test"); got != "request ignored" {
		t.Errorf("with no clients: got %q", got)
	}

	// A removed host can be used again.
	third := dial(t, s, "a.test")
	defer third.Close()
	waitFor(t, "host to return", func() bool { return hostCount(c) == 1 })
	if got := post(t, s, "a.test"); got != "request caught" {
		t.Errorf("after reconnecting: got %q", got)
	}
}

// Clients join and leave a few shared hosts while requests arrive, to exercise
// races between adding, removing and broadcasting.
func TestHostChurn(t *testing.T) {
	c := NewCatcher(&Configuration{RootHost: "root.test"})
	s := httptest.NewServer(c)
	defer s.Close()
	s.Client().Timeout = 10 * time.Second
	before := runtime.NumGoroutine()

	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		host := fmt.Sprintf("h%d.test", i%3)
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				url := "ws" + strings.TrimPrefix(s.URL, "http") + "/init-client"
				ws, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Host": {host}})
				if err != nil {
					t.Error(err)
					return
				}
				ws.Close()
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				post(t, s, host)
			}
		}()
	}
	wg.Wait()

	waitFor(t, "all hosts to be removed", func() bool { return hostCount(c) == 0 })
	s.Client().CloseIdleConnections()
	waitFor(t, "goroutines to exit", func() bool { return runtime.NumGoroutine() <= before+5 })
}
