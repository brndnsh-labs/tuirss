// Package neterr rewords the network errors people actually run into. Go's own
// read like `Get "https://…": dial tcp: lookup …: no such host`.
package neterr

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
)

// Friendly returns a plain-language version of an error from http.Client.Do.
func Friendly(err error) error {
	var dns *net.DNSError
	var ne net.Error
	var ue *url.Error
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.As(err, &dns) && dns.IsNotFound:
		return fmt.Errorf("couldn't find %s", dns.Name)
	case errors.As(err, &ne) && ne.Timeout():
		return errors.New("the site took too long to answer")
	case errors.Is(err, http.ErrSchemeMismatch):
		return errors.New("the site doesn't support https; start the address with http://")
	case errors.As(err, &ue):
		return ue.Err
	}
	return err
}
