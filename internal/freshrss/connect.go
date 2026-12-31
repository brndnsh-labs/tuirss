package freshrss

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/brndnsh-labs/tuirss/internal/config"
	"github.com/brndnsh-labs/tuirss/internal/neterr"
)

// Connect checks an address, username and API password typed by a person, and
// returns the server address to save. The password is only sent once the
// address turns out to be a FreshRSS server.
func Connect(ctx context.Context, address, user, password string) (string, error) {
	addr, err := CleanAddress(address)
	if err != nil {
		return "", err
	}
	addr, err = findServer(ctx, addr)
	if err != nil {
		return "", err
	}
	return addr, Verify(ctx, config.FreshRSS{URL: addr, Username: user}, password)
}

// CleanAddress turns what people paste, such as the address of a page inside
// FreshRSS, into the server's own address. Without a scheme it means https.
func CleanAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || strings.Contains(u.Host, " ") {
		return "", errors.New("that isn't a web address; it should look like https://freshrss.example.com")
	}
	path := strings.TrimRight(u.Path, "/")
	for _, page := range []string{"/api/greader.php", "/api/fever.php", "/api", "/i/index.php", "/i"} {
		if p, ok := strings.CutSuffix(path, page); ok {
			path = p
			break
		}
	}
	clean := url.URL{Scheme: u.Scheme, User: u.User, Host: strings.ToLower(u.Host), Path: strings.TrimRight(path, "/")}
	return clean.String(), nil
}

// findServer checks that FreshRSS answers at addr and follows redirects, say
// from http to https, to where it really is.
func findServer(ctx context.Context, addr string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, NewClient(addr, "", "").base, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	client := http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if via[0].URL.Scheme == "https" && next.URL.Scheme != "https" {
				return errors.New("the server redirects to an unencrypted address, so tuirss won't send your password")
			}
			if len(via) >= 10 {
				return errors.New("the server keeps redirecting")
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", neterr.Friendly(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= 500 {
		return "", fmt.Errorf("%s is having problems: it answered %s", req.URL.Host, resp.Status)
	}
	// FreshRSS answers a bare request to its API with "OK", even with API
	// access turned off. Anything else is another site, or a login page in front.
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "OK" {
		return "", fmt.Errorf("couldn't find FreshRSS at %s; use the address you open it at in the browser, including any path", addr)
	}
	return CleanAddress(resp.Request.URL.String())
}
