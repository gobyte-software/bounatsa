package ip

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gobyte-software/bounatsa/internal/clean"
)

// Info describes who announces an address and where it is.
type Info struct {
	ISP         string
	ASN         string // "AS64500", or empty
	City        string
	Region      string
	Country     string // full name when the provider gives one
	CountryCode string // ISO 3166-1 alpha-2, or empty
}

// Network returns the ISP and ASN on one line, e.g. "Example Net · AS64500".
func (i Info) Network() string {
	return joinNonEmpty(" · ", i.ISP, i.ASN)
}

// Location returns the city and country, e.g. "Athens, Greece".
func (i Info) Location() string {
	country := i.Country
	if country == "" {
		country = i.CountryCode
	}
	return joinNonEmpty(", ", i.City, country)
}

// ShortLocation returns the city and country code, e.g. "Athens, GR".
func (i Info) ShortLocation() string {
	country := i.CountryCode
	if country == "" {
		country = i.Country
	}
	return joinNonEmpty(", ", i.City, country)
}

// parseInfo reads the JSON shapes used by the common keyless providers
// (ipwho.is, ipinfo.io, ipapi.co, ifconfig.co, ip-api.com, ip.sb), so the
// provider can be swapped in config without code changes.
func parseInfo(body []byte) (Info, error) {
	info, err := parseRawInfo(body)
	// The provider chose every word of this; make it safe to draw.
	info.ISP, info.ASN = clean.Text(info.ISP), clean.Text(info.ASN)
	info.City, info.Region = clean.Text(info.City), clean.Text(info.Region)
	info.Country, info.CountryCode = clean.Text(info.Country), clean.Text(info.CountryCode)
	return info, err
}

func parseRawInfo(body []byte) (Info, error) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return Info{}, errors.New("answer is not valid JSON")
	}

	// Providers report failures (rate limits, reserved ranges) in the body.
	failed := m["success"] == false || m["error"] == true || m["status"] == "fail"
	if failed {
		if reason := str(m, "message", "reason"); reason != "" {
			return Info{}, errors.New(strings.ToLower(reason))
		}
		return Info{}, errors.New("lookup refused")
	}

	conn, _ := m["connection"].(map[string]any)

	info := Info{
		City:        str(m, "city"),
		Region:      str(m, "region", "regionName", "region_name"),
		Country:     str(m, "country_name", "country"),
		CountryCode: str(m, "country_code", "countryCode", "country_iso"),
		ISP:         first(str(conn, "isp", "org"), str(m, "isp", "asn_org", "asn_organization", "org", "organization")),
		ASN:         first(str(conn, "asn"), str(m, "asn")),
	}

	// ipinfo.io and ip-api.com pack both into one field: "AS64500 Example Net".
	for _, packed := range []string{str(m, "org"), str(m, "as")} {
		asn, name, ok := splitASN(packed)
		if !ok {
			continue
		}
		if info.ASN == "" {
			info.ASN = asn
		}
		if info.ISP == "" || info.ISP == packed {
			info.ISP = name
		}
	}
	info.ASN = normalizeASN(info.ASN)

	// ipinfo.io puts the code in "country".
	if len(info.Country) == 2 && info.Country == strings.ToUpper(info.Country) {
		if info.CountryCode == "" {
			info.CountryCode = info.Country
		}
		info.Country = ""
	}

	if info == (Info{}) {
		return Info{}, errors.New("answer has no details")
	}
	return info, nil
}

// splitASN splits "AS64500 Example Net" into its two halves.
func splitASN(s string) (asn, name string, ok bool) {
	head, rest, _ := strings.Cut(strings.TrimSpace(s), " ")
	if len(head) < 3 || !strings.EqualFold(head[:2], "AS") {
		return "", "", false
	}
	if _, err := strconv.ParseUint(head[2:], 10, 32); err != nil {
		return "", "", false
	}
	return "AS" + head[2:], strings.TrimSpace(rest), true
}

func normalizeASN(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if _, err := strconv.ParseUint(s, 10, 32); err == nil {
		return "AS" + s
	}
	if asn, _, ok := splitASN(s); ok {
		return asn
	}
	return s
}

// str returns the first non-empty value among keys, as a string.
func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case json.Number:
			return v.String()
		case fmt.Stringer:
			return v.String()
		}
	}
	return ""
}

func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func joinNonEmpty(sep string, parts ...string) string {
	kept := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}
