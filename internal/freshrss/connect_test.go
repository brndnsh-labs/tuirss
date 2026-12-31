package freshrss

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCleanAddress(t *testing.T) {
	for in, want := range map[string]string{
		"freshrss.example.com":                             "https://freshrss.example.com",
		"  https://FreshRSS.example.com/  ":                "https://freshrss.example.com",
		"https://freshrss.example.com/i/?a=normal&get=c_1": "https://freshrss.example.com",
		"https://example.com/rss/i/index.php":              "https://example.com/rss",
		"https://example.com/rss/api/greader.php":          "https://example.com/rss",
		"https://example.com/rss/api/":                     "https://example.com/rss",
		"192.0.2.10:8080":                                  "https://192.0.2.10:8080",
		"http://nas.example:8080/FreshRSS":                 "http://nas.example:8080/FreshRSS",
	} {
		if got, err := CleanAddress(in); err != nil || got != want {
			t.Errorf("%q → %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "ftp://example.com", "https://", "my server"} {
		if got, err := CleanAddress(in); err == nil {
			t.Errorf("%q should be refused, got %q", in, got)
		}
	}
}

// withProbe makes the fake answer a bare API request, like FreshRSS does.
func withProbe(f *fakeServer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/greader.php" {
			fmt.Fprint(w, "OK")
			return
		}
		f.Config.Handler.ServeHTTP(w, r)
	})
}

func TestConnect(t *testing.T) {
	ctx := context.Background()
	fake := newFake(t)
	srv := httptest.NewServer(withProbe(fake))
	defer srv.Close()

	if addr, err := Connect(ctx, srv.URL+"/i/?a=normal", fakeUser, fakePass); err != nil || addr != srv.URL {
		t.Errorf("Connect = %q, %v; want %q", addr, err, srv.URL)
	}
	if _, err := Connect(ctx, srv.URL, fakeUser, "wrong"); !errors.Is(err, ErrBadLogin) {
		t.Errorf("wrong password: %v", err)
	}
	moved := httptest.NewServer(http.RedirectHandler(srv.URL+"/api/greader.php", http.StatusMovedPermanently))
	defer moved.Close()
	if addr, err := Connect(ctx, moved.URL, fakeUser, fakePass); err != nil || addr != srv.URL {
		t.Errorf("after a redirect: %q, %v; want %q", addr, err, srv.URL)
	}
}

func TestConnectExplainsProblems(t *testing.T) {
	const probe, login, subs = "/api/greader.php", "/api/greader.php/accounts/ClientLogin", "/api/greader.php/reader/api/0/subscription/list"
	type page struct {
		status int
		body   string
	}
	for name, tc := range map[string]struct {
		pages map[string]page
		want  string
	}{
		"another site":     {map[string]page{probe: {200, "<html>Welcome"}}, "couldn't find FreshRSS"},
		"nothing there":    {nil, "couldn't find FreshRSS"},
		"server down":      {map[string]page{probe: {502, "Bad Gateway"}}, "502"},
		"API turned off":   {map[string]page{probe: {200, "OK"}, login: {503, "Service Unavailable!"}}, "turned off"},
		"invalid username": {map[string]page{probe: {200, "OK"}, login: {400, "Bad Request!"}}, `no user called "me@x"`},
		"header dropped":   {map[string]page{probe: {200, "OK"}, login: {200, "Auth=me/x\n"}, subs: {401, "Unauthorized!"}}, "Authorization header"},
	} {
		t.Run(name, func(t *testing.T) {
			sent := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.ParseForm()
				sent = sent || r.Form.Has("Passwd")
				p, ok := tc.pages[r.URL.Path]
				if !ok {
					p = page{404, "not found"}
				}
				w.WriteHeader(p.status)
				fmt.Fprint(w, p.body)
			}))
			defer srv.Close()
			_, err := Connect(context.Background(), srv.URL, "me@x", "pw")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to mention %q", err, tc.want)
			}
			if isFreshRSS := tc.pages[probe].body == "OK"; sent != isFreshRSS {
				t.Errorf("password sent = %v to a server where FreshRSS = %v", sent, isFreshRSS)
			}
		})
	}
}

func TestConnectRefusesDowngrade(t *testing.T) {
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	srv := httptest.NewTLSServer(http.RedirectHandler(plain.URL, http.StatusFound))
	defer srv.Close()
	old := http.DefaultTransport
	http.DefaultTransport = srv.Client().Transport // trusts the test certificate
	defer func() { http.DefaultTransport = old }()
	if _, err := Connect(context.Background(), srv.URL, "me", "pw"); err == nil || !strings.Contains(err.Error(), "unencrypted") {
		t.Errorf("err = %v", err)
	}
}
