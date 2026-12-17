package main

import (
	"testing"
)

func TestEventHTTPErrors(t *testing.T) {
	h := routes(t)
	request(t, h, "GET", "/events", "", 100006)
	request(t, h, "GET", "/events", "", 100006, "uk_source", "uk_source")
	request(t, h, "GET", "/events/"+sourceID, "", 300001, "uk_source")
	for _, query := range []string{"page=abc", "page_size=2147483648", "page=1&page=2", "page=0"} {
		request(t, h, "GET", "/events?"+query, "", 100001, "uk_source")
	}
	for _, body := range []string{`null`, `{`, `{"source":"webui"}`, `{"identity_type":"user"}`, `{"metadata":{"x":42}}`, `{} {}`} {
		request(t, h, "POST", "/events", body, 100003, "sk_source")
	}
	request(t, h, "POST", "/events/result", `{"target_service_id":"other"}`, 100003, "sk_agent")
}
