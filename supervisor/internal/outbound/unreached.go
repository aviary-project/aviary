package outbound

import (
	"context"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"strings"
	"syscall"
	"unicode"
)

// MaxLine is the most characters of a Line.
const MaxLine = 200

// Line returns the first line of what an endpoint said, without control
// characters, cut to MaxLine characters.
func Line(said string) string {
	said, _, _ = strings.Cut(strings.TrimSpace(said), "\n")
	said = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(said))
	if runes := []rune(said); len(runes) > MaxLine {
		said = string(runes[:MaxLine-1]) + "…"
	}
	return said
}

// Unreached says why the endpoint, which what names, was not reached: the error
// of a request with ctx.
func Unreached(ctx context.Context, err error, what string) string {
	var unknownName *net.DNSError
	var unknownAuthority x509.UnknownAuthorityError
	var invalidCertificate x509.CertificateInvalidError
	var otherHost x509.HostnameError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return what + " did not answer in time"
	case Refused(err):
		return what + "'s address is not one that the Supervisor reaches"
	case errors.As(err, &unknownName):
		return what + "'s host name is not found"
	case errors.Is(err, syscall.ECONNREFUSED):
		return what + " refused the connection"
	case errors.As(err, &unknownAuthority), errors.As(err, &invalidCertificate), errors.As(err, &otherHost):
		return what + "'s TLS certificate is not trusted"
	}
	slog.InfoContext(ctx, "reach an endpoint", "error", err)
	return what + " cannot be reached"
}
