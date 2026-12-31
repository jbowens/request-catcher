package catcher

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"
)

// RequestData is the JSON message sent to clients for each caught request.
type RequestData struct {
	Time       time.Time `json:"time"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	RemoteAddr string    `json:"remote_addr"`
	RawRequest string    `json:"raw_request"`
}

type CaughtRequest struct {
	*http.Request
	time time.Time
	raw  []byte
}

// maxBodySize is the most of a request's body that we'll keep. Anything
// past it is discarded, so that large requests can't exhaust memory.
const maxBodySize = 1 << 20 // 1 MiB

const truncatedNotice = "\n\n[body truncated by request catcher: only the first 1 MiB is shown]"

func convertRequest(req *http.Request) *CaughtRequest {
	truncated := false
	if req.Body != nil {
		// If reading fails partway, show what we did receive.
		body, _ := io.ReadAll(io.LimitReader(req.Body, maxBodySize))
		// Read the rest without keeping it. If we left it unread, the server
		// could close the connection before the sender sees our response.
		discarded, _ := io.Copy(io.Discard, req.Body)
		truncated = discarded > 0
		req.Body = io.NopCloser(bytes.NewReader(body))
	}

	// Dump the request now, while the client connection is still open.
	// Marshaling happens later and only uses the dumped copy.
	raw, _ := httputil.DumpRequest(req, true)
	if truncated {
		raw = append(raw, truncatedNotice...)
	}
	return &CaughtRequest{time: time.Now(), raw: raw, Request: req}
}

func (req *CaughtRequest) MarshalJSON() ([]byte, error) {
	return json.Marshal(&RequestData{
		Time:       req.time,
		Method:     req.Method,
		Path:       req.RequestURI,
		RemoteAddr: hostWithoutPort(req.RemoteAddr),
		RawRequest: string(req.raw),
	})
}

// hostWithoutPort removes the port, if any, from a host or address. It also
// removes the brackets around IPv6 addresses.
func hostWithoutPort(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	// There's no port.
	return strings.TrimSuffix(strings.TrimPrefix(hostport, "["), "]")
}
