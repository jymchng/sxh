package netx

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// maxPEMFile bounds a certificate or key file (Claude Code: 1 MiB).
const maxPEMFile = 1 << 20

// rootPool is the system trust store plus the certificates of the extra
// CA file. warnings report a file that could be read only in part.
func rootPool(s Settings) (*x509.CertPool, []string) {
	var warnings []string
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
		warnings = append(warnings, fmt.Sprintf("CA certs: the system certificate store could not be read: %v", err))
	}
	if s.ExtraCACerts == "" {
		return pool, warnings
	}
	added, skipped, err := appendPEMFile(pool, s.ExtraCACerts)
	switch {
	case err != nil:
		warnings = append(warnings, fmt.Sprintf("CA certs: failed to read %s (%s): %v", s.ExtraCACerts, s.ExtraCASource, err))
	case added == 0:
		warnings = append(warnings, fmt.Sprintf("CA certs: sxh ignored all of %s (%s): it holds no certificate that sxh can read; give a file of PEM \"CERTIFICATE\" blocks", s.ExtraCACerts, s.ExtraCASource))
	case skipped > 0:
		warnings = append(warnings, fmt.Sprintf("CA certs: sxh used only the %d certificates it could read in full from %s (%s); %d blocks were skipped", added, s.ExtraCACerts, s.ExtraCASource, skipped))
	}
	return pool, warnings
}

// appendPEMFile adds every certificate of a PEM file and counts the
// blocks it could not use.
func appendPEMFile(pool *x509.CertPool, path string) (added, skipped int, err error) {
	data, err := readSmall(path)
	if err != nil {
		return 0, 0, err
	}
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			break
		}
		if b.Type != "CERTIFICATE" {
			skipped++
			continue
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			skipped++
			continue
		}
		pool.AddCert(c)
		added++
	}
	return added, skipped, nil
}

func readSmall(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxPEMFile {
		return nil, fmt.Errorf("not a regular file or over %d bytes", maxPEMFile)
	}
	return os.ReadFile(path)
}

// clientCerts loads the mutual-TLS pair and reloads it when either file
// changes, so a rotation reaches the next connection without a restart.
// A pair that does not load (half-written rotation, mismatched files)
// keeps the previous one.
type clientCerts struct {
	certPath, keyPath, passphrase string

	mu      sync.Mutex
	cert    *tls.Certificate
	certMod time.Time
	keyMod  time.Time
	lastErr error
}

func newClientCerts(s Settings) (*clientCerts, error) {
	if s.ClientCert == "" || s.ClientKey == "" {
		return nil, nil
	}
	c := &clientCerts{certPath: s.ClientCert, keyPath: s.ClientKey, passphrase: s.ClientKeyPassphrase}
	if _, err := c.get(); err != nil {
		return c, err
	}
	return c, nil
}

func modTime(path string) time.Time {
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// get returns the current pair, reloading it when a file changed.
func (c *clientCerts) get() (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cm, km := modTime(c.certPath), modTime(c.keyPath)
	if c.cert != nil && cm.Equal(c.certMod) && km.Equal(c.keyMod) {
		return c.cert, nil
	}
	pair, err := loadPair(c.certPath, c.keyPath, c.passphrase)
	if err != nil {
		c.lastErr = err
		if c.cert != nil {
			return c.cert, nil
		}
		return nil, err
	}
	c.cert, c.certMod, c.keyMod, c.lastErr = pair, cm, km, nil
	return c.cert, nil
}

// getClientCertificate is the tls.Config hook.
func (c *clientCerts) getClientCertificate(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	cert, err := c.get()
	if err != nil || cert == nil {
		// No certificate: the server decides whether that is fatal.
		return &tls.Certificate{}, nil
	}
	return cert, nil
}

// loadPair reads a PEM certificate chain and its private key, decrypting
// the key with passphrase when it is encrypted.
func loadPair(certPath, keyPath, passphrase string) (*tls.Certificate, error) {
	certPEM, err := readSmall(certPath)
	if err != nil {
		return nil, fmt.Errorf("mTLS: client certificate %s: %w", certPath, err)
	}
	keyPEM, err := readSmall(keyPath)
	if err != nil {
		return nil, fmt.Errorf("mTLS: client key %s: %w", keyPath, err)
	}
	keyDER, keyType, err := decodeKey(keyPEM, passphrase)
	if err != nil {
		return nil, fmt.Errorf("mTLS: client key %s: %w", keyPath, err)
	}
	pair, err := tls.X509KeyPair(certPEM, pem.EncodeToMemory(&pem.Block{Type: keyType, Bytes: keyDER}))
	if err != nil {
		return nil, fmt.Errorf("mTLS: %s and %s: %w", certPath, keyPath, err)
	}
	return &pair, nil
}

// decodeKey finds the private key block of a PEM file and decrypts it:
// PKCS#8 "ENCRYPTED PRIVATE KEY" (PBES2) and legacy OpenSSL
// "Proc-Type: 4,ENCRYPTED" keys need the passphrase.
func decodeKey(data []byte, passphrase string) (der []byte, typ string, err error) {
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return nil, "", errors.New("no PEM private key block")
		}
		switch {
		case b.Type == "ENCRYPTED PRIVATE KEY":
			if passphrase == "" {
				return nil, "", errors.New("the key is encrypted; set SXH_CLIENT_KEY_PASSPHRASE or CLAUDE_CODE_CLIENT_KEY_PASSPHRASE")
			}
			der, err := decryptPKCS8(b.Bytes, []byte(passphrase))
			if err != nil {
				return nil, "", err
			}
			return der, "PRIVATE KEY", nil
		case b.Headers["Proc-Type"] == "4,ENCRYPTED":
			if passphrase == "" {
				return nil, "", errors.New("the key is encrypted; set SXH_CLIENT_KEY_PASSPHRASE or CLAUDE_CODE_CLIENT_KEY_PASSPHRASE")
			}
			//nolint:staticcheck // legacy OpenSSL encryption is still met in the field.
			der, err := x509.DecryptPEMBlock(b, []byte(passphrase))
			if err != nil {
				return nil, "", fmt.Errorf("decrypt: %w", err)
			}
			return der, b.Type, nil
		case b.Type == "PRIVATE KEY" || b.Type == "RSA PRIVATE KEY" || b.Type == "EC PRIVATE KEY":
			return b.Bytes, b.Type, nil
		}
	}
}

// buildTLS returns the client TLS configuration and the warnings met.
func buildTLS(s Settings) (*tls.Config, *clientCerts, []string) {
	pool, warnings := rootPool(s)
	cfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	if s.InsecureSkipVerify {
		cfg.InsecureSkipVerify = true //nolint:gosec // explicit opt-in (NODE_TLS_REJECT_UNAUTHORIZED=0)
	}
	cc, err := newClientCerts(s)
	if err != nil {
		warnings = append(warnings, err.Error()+"; no client certificate is sent until the files load")
	}
	if cc != nil {
		cfg.GetClientCertificate = cc.getClientCertificate
	}
	return cfg, cc, warnings
}
