package catcher

import (
	"encoding/json"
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

func convertRequest(req *http.Request) *CaughtRequest {
	// Dump the request now, while the client connection is still open.
	// Marshaling happens later and only uses the dumped copy.
	raw, _ := httputil.DumpRequest(req, true)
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

func hostWithoutPort(host string) string {
	if sepIndex := strings.IndexRune(host, ':'); sepIndex != -1 {
		host = host[:sepIndex]
	}
	return host
}
