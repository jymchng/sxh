package netx

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
)

// IsCertificateError reports whether err is a failed check of the
// server's certificate (unknown authority, expired, wrong host). Claude
// Code does not retry these: the certificate setup has to be fixed.
func IsCertificateError(err error) bool {
	if err == nil {
		return false
	}
	var (
		unknown  x509.UnknownAuthorityError
		invalid  x509.CertificateInvalidError
		hostname x509.HostnameError
		verify   *tls.CertificateVerificationError
	)
	return errors.As(err, &unknown) || errors.As(err, &invalid) || errors.As(err, &hostname) || errors.As(err, &verify)
}

// CertificateHint is appended to certificate failures, after Claude
// Code's message.
const CertificateHint = "the certificate comes from an authority sxh doesn't trust, usually a TLS-inspecting corporate proxy or a gateway signed by a private CA: set NODE_EXTRA_CA_CERTS (or SXH_EXTRA_CA_CERTS) to that CA bundle, or add it to the system certificate store"
