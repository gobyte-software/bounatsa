package ip

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h) // listens on 127.0.0.1
	t.Cleanup(srv.Close)
	return srv
}

func text(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) }
}

func TestPublicPlainText(t *testing.T) {
	srv := serve(t, text("203.0.113.7\n"))
	got, err := New(srv.URL, "", "").Public(context.Background(), V4)
	if err != nil {
		t.Fatal(err)
	}
	if want := netip.MustParseAddr("203.0.113.7"); got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPublicJSON(t *testing.T) {
	srv := serve(t, text(`{"ip": "203.0.113.7", "country": "GR"}`))
	got, err := New(srv.URL, "", "").Public(context.Background(), V4)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "203.0.113.7" {
		t.Errorf("got %v", got)
	}
}

func TestPublicSendsUserAgent(t *testing.T) {
	var ua string
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		ua = r.UserAgent()
		fmt.Fprint(w, "203.0.113.7")
	})
	if _, err := New(srv.URL, "", "bounatsa/test").Public(context.Background(), V4); err != nil {
		t.Fatal(err)
	}
	if ua != "bounatsa/test" {
		t.Errorf("User-Agent = %q", ua)
	}
}

// The test server only listens on IPv4, so a forced IPv6 dial cannot reach
// it. That must read as "no IPv6", proving the family is really forced.
func TestPublicForcesFamily(t *testing.T) {
	srv := serve(t, text("2001:db8::1"))
	_, err := New(srv.URL, "", "").Public(context.Background(), V6)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestPublicOverIPv6(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback here: %v", err)
	}
	srv := httptest.NewUnstartedServer(text("2001:db8::1"))
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	c := New(srv.URL, "", "")
	got, err := c.Public(context.Background(), V6)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "2001:db8::1" {
		t.Errorf("got %v", got)
	}
	if _, err := c.Public(context.Background(), V4); !errors.Is(err, ErrUnavailable) {
		t.Errorf("IPv4 dial to an IPv6-only server: err = %v, want ErrUnavailable", err)
	}
}

// A translated connection (NAT64, transparent proxy) answers with an address
// from the other family. That is not our address over the family we asked for.
func TestPublicRejectsWrongFamilyAnswer(t *testing.T) {
	srv := serve(t, text("2001:db8::1"))
	_, err := New(srv.URL, "", "").Public(context.Background(), V4)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestPublicUnmapsIPv4InIPv6(t *testing.T) {
	srv := serve(t, text("::ffff:203.0.113.7"))
	got, err := New(srv.URL, "", "").Public(context.Background(), V4)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "203.0.113.7" {
		t.Errorf("got %v", got)
	}
}

func TestPublicErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"http error", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "nope", http.StatusServiceUnavailable)
		}, "answered 503"},
		{"html page", text("<html>captive portal</html>"), "not an IP address"},
		{"empty", text(""), "not an IP address"},
		{"broken json", text(`{"ip": `), "not valid JSON"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, tt.handler)
			_, err := New(srv.URL, "", "").Public(context.Background(), V4)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
			if errors.Is(err, ErrUnavailable) {
				t.Error("a provider failure must not read as a missing address family")
			}
		})
	}
}

func TestPublicHonoursTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := serve(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := New(srv.URL, "", "").Public(ctx, V4)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %v, the timeout was ignored", took)
	}
}

func TestInfoSubstitutesAddress(t *testing.T) {
	var path string
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		fmt.Fprint(w, `{"city": "Athens", "country": "Greece"}`)
	})
	_, err := New("", srv.URL+"/{ip}/json", "").Info(context.Background(), netip.MustParseAddr("203.0.113.7"))
	if err != nil {
		t.Fatal(err)
	}
	if path != "/203.0.113.7/json" {
		t.Errorf("path = %q", path)
	}
}

func TestInfoProviderShapes(t *testing.T) {
	tests := []struct {
		name string
		body string
		want Info
	}{
		{
			name: "ipwho.is",
			body: `{"ip":"203.0.113.7","success":true,"country":"Greece","country_code":"GR","region":"Attica","city":"Athens",
				"connection":{"asn":64500,"org":"Example Org","isp":"Example Net","domain":"example.net"}}`,
			want: Info{ISP: "Example Net", ASN: "AS64500", City: "Athens", Region: "Attica", Country: "Greece", CountryCode: "GR"},
		},
		{
			name: "ipinfo.io",
			body: `{"ip":"203.0.113.7","city":"Athens","region":"Attica","country":"GR","org":"AS64500 Example Net"}`,
			want: Info{ISP: "Example Net", ASN: "AS64500", City: "Athens", Region: "Attica", CountryCode: "GR"},
		},
		{
			name: "ipapi.co",
			body: `{"ip":"203.0.113.7","city":"Athens","region":"Attica","country":"GR","country_name":"Greece",
				"country_code":"GR","asn":"AS64500","org":"Example Net"}`,
			want: Info{ISP: "Example Net", ASN: "AS64500", City: "Athens", Region: "Attica", Country: "Greece", CountryCode: "GR"},
		},
		{
			name: "ifconfig.co",
			body: `{"ip":"203.0.113.7","country":"Greece","country_iso":"GR","asn":"AS64500","asn_org":"Example Net"}`,
			want: Info{ISP: "Example Net", ASN: "AS64500", Country: "Greece", CountryCode: "GR"},
		},
		{
			name: "ip-api.com",
			body: `{"status":"success","country":"Greece","countryCode":"GR","regionName":"Attica","city":"Athens",
				"isp":"Example Net","org":"Example Org","as":"AS64500 Example Net","query":"203.0.113.7"}`,
			want: Info{ISP: "Example Net", ASN: "AS64500", City: "Athens", Region: "Attica", Country: "Greece", CountryCode: "GR"},
		},
		{
			name: "ip.sb",
			body: `{"isp":"Example Net","city":"Athens","asn_organization":"Example Org","asn":64500,"country":"Greece","country_code":"GR","region":"Attica"}`,
			want: Info{ISP: "Example Net", ASN: "AS64500", City: "Athens", Region: "Attica", Country: "Greece", CountryCode: "GR"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, text(tt.body))
			got, err := New("", srv.URL, "").Info(context.Background(), netip.MustParseAddr("203.0.113.7"))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("\n got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestInfoErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"ipwho.is failure", `{"success":false,"message":"Reserved range"}`, "reserved range"},
		{"ipapi.co rate limit", `{"error":true,"reason":"RateLimited"}`, "ratelimited"},
		{"ip-api.com failure", `{"status":"fail","message":"private range"}`, "private range"},
		{"not json", `<html>`, "not valid JSON"},
		{"nothing useful", `{"hello":"world"}`, "no details"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, text(tt.body))
			_, err := New("", srv.URL, "").Info(context.Background(), netip.MustParseAddr("203.0.113.7"))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestInfoFormatting(t *testing.T) {
	full := Info{ISP: "Example Net", ASN: "AS64500", City: "Athens", Country: "Greece", CountryCode: "GR"}
	if got := full.Network(); got != "Example Net · AS64500" {
		t.Errorf("Network() = %q", got)
	}
	if got := full.Location(); got != "Athens, Greece" {
		t.Errorf("Location() = %q", got)
	}
	if got := full.ShortLocation(); got != "Athens, GR" {
		t.Errorf("ShortLocation() = %q", got)
	}
	if got := (Info{CountryCode: "GR"}).Location(); got != "GR" {
		t.Errorf("Location() with only a code = %q", got)
	}
}
