// Package errtext turns Go network errors into short messages a person can
// read on one row of a dashboard.
package errtext

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"strings"
	"syscall"

	"github.com/gobyte-software/bounatsa/internal/clean"
)

// Full returns the whole error message, made safe to draw: an error can
// quote text that a remote server chose.
func Full(err error) string {
	if err == nil {
		return ""
	}
	return clean.Text(err.Error())
}

// Short returns a brief, human-readable description of err.
func Short(err error) string { return clean.Text(short(err)) }

func short(err error) string {
	if err == nil {
		return ""
	}

	var (
		dnsErr   *net.DNSError
		certErr  x509.CertificateInvalidError
		hostErr  x509.HostnameError
		authErr  x509.UnknownAuthorityError
		netErr   net.Error
		urlErr   *url.Error
		opErr    *net.OpError
		innerErr = err
	)

	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.As(err, &dnsErr):
		if dnsErr.IsNotFound {
			return "host not found"
		}
		if dnsErr.IsTimeout {
			return "DNS lookup timed out"
		}
		return "DNS lookup failed"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection reset"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "network unreachable"
	case errors.As(err, &certErr):
		if certErr.Reason == x509.Expired {
			return "TLS certificate expired"
		}
		return "TLS certificate invalid"
	case errors.As(err, &hostErr):
		return "TLS certificate is for another host"
	case errors.As(err, &authErr):
		return "TLS certificate not trusted"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "timed out"
	}

	// Strip the `Get "https://…":` and `dial tcp 1.2.3.4:443:` wrappers so
	// only the cause is left.
	for {
		switch {
		case errors.As(innerErr, &urlErr) && urlErr.Err != nil && urlErr.Err != innerErr:
			innerErr = urlErr.Err
			continue
		case errors.As(innerErr, &opErr) && opErr.Err != nil && opErr.Err != innerErr:
			innerErr = opErr.Err
			continue
		}
		break
	}
	msg := strings.TrimSpace(innerErr.Error())
	if msg == "" {
		return "failed"
	}
	return msg
}
