package neterr

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"testing"
)

func TestFriendly(t *testing.T) {
	wrap := func(err error) error { return &url.Error{Op: "Get", URL: "https://x.example", Err: err} }
	for want, err := range map[string]error{
		"couldn't find x.example":                                        wrap(&net.DNSError{Name: "x.example", IsNotFound: true}),
		"the site took too long to answer":                               wrap(context.DeadlineExceeded),
		"connection refused":                                             wrap(errors.New("connection refused")),
		"the site doesn't support https; start the address with http://": wrap(http.ErrSchemeMismatch),
	} {
		if got := Friendly(err).Error(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if !errors.Is(Friendly(wrap(context.Canceled)), context.Canceled) {
		t.Error("cancellation must stay recognizable")
	}
}
