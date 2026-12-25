package proxy

import (
	"net/http"
	"testing"

	"github.com/fadlee/gowa-manager/internal/instances"
)

func TestManagerSessionCookieIsNotForwarded(t *testing.T) {
	forwarders := map[string]func(http.Header) http.Header{
		"http": func(h http.Header) http.Header {
			return PrepareForwardHeaders(h, instances.Instance{Key: "K"}, nil, nil)
		},
		"websocket": func(h http.Header) http.Header { return prepareWSHeaders(h, instances.Instance{Key: "K"}, false) },
	}
	for name, forward := range forwarders {
		t.Run(name, func(t *testing.T) {
			in := http.Header{"Cookie": {"a=1; gowa_session=secret; gowa_admin_auth_K=x", "gowa_session=secret; b=2"}}
			if got := forward(in).Get("Cookie"); got != "a=1; gowa_admin_auth_K=x; b=2" {
				t.Errorf("Cookie = %q", got)
			}
			if in["Cookie"][1] != "gowa_session=secret; b=2" {
				t.Errorf("incoming headers were changed: %v", in)
			}
			if got := forward(http.Header{"Cookie": {"gowa_session=secret"}}); got.Values("Cookie") != nil {
				t.Errorf("Cookie = %v, want no header", got.Values("Cookie"))
			}
		})
	}
}
