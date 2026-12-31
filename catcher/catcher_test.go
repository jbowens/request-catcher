package catcher

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCatchRequestsAccept(t *testing.T) {
	const (
		host      = "test.example.com"
		plainType = "text/plain; charset=utf-8"
		htmlType  = "text/html; charset=utf-8"
		jsonType  = "application/json"
		plainBody = "request caught"
		htmlBody  = "<p>request caught</p>"
		jsonBody  = `{"msg":"request caught"}`
	)
	c := NewCatcher(&Configuration{RootHost: "example.com"})
	h := c.host(host)
	t.Cleanup(func() { close(h.broadcast) })

	for _, tt := range []struct {
		name     string
		accept   []string
		wantType string
		wantBody string
	}{
		{"default", nil, plainType, plainBody},
		{"unsupported", []string{"application/json-seq"}, plainType, plainBody},
		{"wildcard", []string{"*/*"}, plainType, plainBody},
		{"plain text", []string{"text/plain"}, plainType, plainBody},
		{"HTML", []string{"text/html"}, htmlType, htmlBody},
		{"JSON", []string{"application/json"}, jsonType, jsonBody},
		{"weighted list", []string{"application/xml", "text/html;q=0.5, Application/JSON;q=0.8"}, jsonType, jsonBody},
		{"equal weights", []string{"text/html, application/json"}, htmlType, htmlBody},
		{"unacceptable JSON", []string{"application/json;q=0"}, plainType, plainBody},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "http://"+host+"/webhook", nil)
			for _, value := range tt.accept {
				r.Header.Add("Accept", value)
			}
			w := httptest.NewRecorder()
			c.ServeHTTP(w, r)
			res := w.Result()
			defer res.Body.Close()

			if got := res.StatusCode; got != http.StatusOK {
				t.Errorf("status = %d, want %d", got, http.StatusOK)
			}
			if got := res.Header.Get("Content-Type"); got != tt.wantType {
				t.Errorf("Content-Type = %q, want %q", got, tt.wantType)
			}
			if got := res.Header.Get("Vary"); got != "Accept" {
				t.Errorf("Vary = %q, want Accept", got)
			}
			if body := w.Body.String(); tt.wantType == htmlType {
				if !strings.Contains(body, tt.wantBody) {
					t.Errorf("body = %q, want HTML containing %q", body, tt.wantBody)
				}
			} else if body != tt.wantBody {
				t.Errorf("body = %q, want %q", body, tt.wantBody)
			}
		})
	}
}
