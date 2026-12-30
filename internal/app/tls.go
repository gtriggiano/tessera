package app

import (
	"bytes"
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gtriggiano/tessera/internal/config"
	"github.com/gtriggiano/tessera/internal/metrics"
	"github.com/gtriggiano/tessera/internal/source"
	"github.com/gtriggiano/tessera/internal/telemetry"
)

// MaxCertificateFileBytes is the ceiling of each file of server.tls.
const MaxCertificateFileBytes = 1 << 20

// The keys of the files of server.tls, which name a file in errors and
// events.
const (
	certFileKey     = "server.tls.cert_file"
	keyFileKey      = "server.tls.key_file"
	clientCAFileKey = "server.tls.client_ca_file"
)

// Certificate is the certificate of the gRPC listener that LoadCertificate
// read from the files of server.tls, with its private key and the client
// certificate authorities.
type Certificate struct {
	files   certificateFiles
	version *certificateVersion
	// Load is the load of the files: when it ended, and how long it took.
	Load Load
}

// NotAfter returns the end of the validity of the certificate.
func (c *Certificate) NotAfter() time.Time { return c.version.notAfter }

// certificateFiles are the files of server.tls, with what tessera builds
// from them.
type certificateFiles struct {
	// paths are the certificate, the key and, when configured, the client
	// certificate authorities, and keys the configuration key of each.
	paths, keys []string
	minVersion  uint16
}

// certificateVersion is a certificate that tessera can use: the
// configuration of TLS built from the files, the end of the validity of the
// certificate, and the identity of each file, in the order of paths, read in
// a read that started at read.
type certificateVersion struct {
	config   *tls.Config
	notAfter time.Time
	ids      []source.Identity
	read     time.Time
}

// certificateError is a problem of a file of server.tls: the key of the file
// and the problem, which never repeats its path or its content. invalid
// tells content that tessera rejects from a file that it cannot read.
type certificateError struct {
	key, problem string
	invalid      bool
}

func (e *certificateError) Error() string { return e.key + ": " + e.problem }

// LoadCertificate reads the files of server.tls of cfg, a valid
// configuration, and builds the configuration of TLS of the gRPC listener
// from them. It returns nil without server.tls. A file that cannot be read,
// or whose content is invalid, is a *config.Error at its key, with the
// problem, never the content or the path. A certificate that has expired, or
// that is not valid yet, is a warning of cfg at server.tls.cert_file.
func LoadCertificate(cfg *config.Config) (*Certificate, error) {
	t := cfg.Server.TLS
	if t == nil {
		return nil, nil
	}
	files := certificateFiles{
		paths:      []string{t.CertFile, t.KeyFile},
		keys:       []string{certFileKey, keyFileKey},
		minVersion: tls.VersionTLS12,
	}
	if t.MinVersion == config.TLSVersion13 {
		files.minVersion = tls.VersionTLS13
	}
	if t.ClientCAFile != "" {
		files.paths = append(files.paths, t.ClientCAFile)
		files.keys = append(files.keys, clientCAFileKey)
	}
	begin := time.Now()
	v, err := files.read(context.Background(), begin)
	if err != nil {
		return nil, cfg.ErrorAt(err.key, err.problem)
	}
	end := time.Now()
	leaf := v.config.Certificates[0].Leaf
	switch {
	case end.After(leaf.NotAfter):
		cfg.WarnAt(certFileKey, "the certificate has expired")
	case end.Before(leaf.NotBefore):
		cfg.WarnAt(certFileKey, "the certificate is not valid yet")
	}
	return &Certificate{files: files, version: v, Load: Load{At: end, Duration: end.Sub(begin)}}, nil
}

// read reads the files and builds a version from them. begin is the start
// of the check that reads them, and ctx bounds the reading.
func (f certificateFiles) read(ctx context.Context, begin time.Time) (*certificateVersion, *certificateError) {
	contents, ids, err := f.readContents(ctx)
	if err != nil {
		return nil, err
	}
	return f.build(contents, ids, begin)
}

// readContents reads the content of each file, in the order of paths, with
// the identity of what it read, until ctx ends. On an error, the identities
// end with that of the file at fault, zero unless its content is invalid.
func (f certificateFiles) readContents(ctx context.Context) ([][]byte, []source.Identity, *certificateError) {
	contents := make([][]byte, len(f.paths))
	ids := make([]source.Identity, len(f.paths))
	for i, path := range f.paths {
		data, id, err := source.ReadContext(ctx, path, readPEM)
		if err != nil {
			var invalid *source.Invalid
			problem := source.Problem(err)
			if ctx.Err() != nil {
				problem = "reading the file took too long"
			}
			ids[i] = id
			return nil, ids[:i+1], &certificateError{key: f.keys[i], problem: problem, invalid: errors.As(err, &invalid)}
		}
		contents[i], ids[i] = data, id
	}
	return contents, ids, nil
}

// readPEM reads the content of a file of server.tls, of at most
// MaxCertificateFileBytes.
func readPEM(r io.Reader, _ int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxCertificateFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxCertificateFileBytes {
		return nil, errors.New("the file is larger than 1 MiB")
	}
	return data, nil
}

// build builds a version from the content of the files, in the order of
// paths, whose identities are ids, read in a check that started at begin.
// Each version has its own configuration of TLS: a client cannot resume a
// session of another version, and tessera resumes no session, so that every
// new connection is checked against the files in use.
func (f certificateFiles) build(contents [][]byte, ids []source.Identity, begin time.Time) (*certificateVersion, *certificateError) {
	chain, err := parseCertificates(contents[0])
	if err != nil {
		return nil, &certificateError{key: certFileKey, problem: err.Error(), invalid: true}
	}
	key, err := privateKey(contents[1])
	if err != nil {
		return nil, &certificateError{key: keyFileKey, problem: err.Error(), invalid: true}
	}
	public, ok := chain[0].PublicKey.(interface{ Equal(crypto.PublicKey) bool })
	if !ok || !public.Equal(key.Public()) {
		return nil, &certificateError{key: keyFileKey, problem: "the private key does not match the certificate", invalid: true}
	}
	cert := tls.Certificate{PrivateKey: key, Leaf: chain[0]}
	for _, c := range chain {
		cert.Certificate = append(cert.Certificate, c.Raw)
	}
	config := &tls.Config{
		Certificates:           []tls.Certificate{cert},
		MinVersion:             f.minVersion,
		SessionTicketsDisabled: true,
	}
	if len(contents) > 2 {
		authorities, err := parseCertificates(contents[2])
		if err != nil {
			return nil, &certificateError{key: clientCAFileKey, problem: err.Error(), invalid: true}
		}
		config.ClientCAs = x509.NewCertPool()
		for _, a := range authorities {
			config.ClientCAs.AddCert(a)
		}
		config.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return &certificateVersion{config: config, notAfter: chain[0].NotAfter, ids: ids, read: begin}, nil
}

// pemStart starts every PEM block.
var pemStart = []byte("-----BEGIN")

// pemBlocks returns the PEM blocks of data, in order. Text before, between
// and after the blocks is ignored, as the lines that OpenSSL writes before a
// certificate. A block that is not complete, such as the last block of a file
// read while it is written, makes the whole file invalid: tessera never uses
// part of a file.
func pemBlocks(data []byte) ([]*pem.Block, error) {
	var out []*pem.Block
	for {
		block, rest := pem.Decode(data)
		if block == nil {
			if bytes.Contains(data, pemStart) {
				return nil, errIncompletePEM
			}
			return out, nil
		}
		// pem.Decode skips a block that it cannot read, before the one it
		// returns.
		if bytes.Count(data[:len(data)-len(rest)], pemStart) > 1 {
			return nil, errIncompletePEM
		}
		out = append(out, block)
		data = rest
	}
}

var errIncompletePEM = errors.New("the file has an incomplete PEM block")

// parseCertificates reads the certificates of data, the PEM blocks
// CERTIFICATE, in order. It skips the other blocks.
func parseCertificates(data []byte) ([]*x509.Certificate, error) {
	blocks, err := pemBlocks(data)
	if err != nil {
		return nil, err
	}
	var out []*x509.Certificate
	for _, block := range blocks {
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, errors.New("certificate " + strconv.Itoa(len(out)+1) + " of the file is not a valid X.509 certificate")
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, errors.New("the file has no PEM certificate")
	}
	return out, nil
}

// privateKey reads the first private key of data, in PEM: PKCS #8 (PRIVATE
// KEY), PKCS #1 (RSA PRIVATE KEY) or SEC 1 (EC PRIVATE KEY), not encrypted.
// It skips the other blocks.
func privateKey(data []byte) (crypto.Signer, error) {
	blocks, err := pemBlocks(data)
	if err != nil {
		return nil, err
	}
	for _, block := range blocks {
		if block.Type == "ENCRYPTED PRIVATE KEY" || strings.Contains(block.Headers["Proc-Type"], "ENCRYPTED") {
			return nil, errors.New("the private key is encrypted")
		}
		var key any
		var err error
		switch block.Type {
		case "PRIVATE KEY":
			key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		case "RSA PRIVATE KEY":
			key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
		case "EC PRIVATE KEY":
			key, err = x509.ParseECPrivateKey(block.Bytes)
		default:
			continue
		}
		if err != nil {
			return nil, errors.New("the private key is not valid")
		}
		signer, ok := key.(crypto.Signer)
		if !ok {
			return nil, errors.New("the private key is of a type that TLS cannot use")
		}
		return signer, nil
	}
	return nil, errors.New("the file has no PEM private key")
}

// stat describes the files, in the order of paths: the identity of each,
// until one cannot be described.
func (f certificateFiles) stat() ([]source.Identity, *certificateError) {
	ids := make([]source.Identity, len(f.paths))
	for i, path := range f.paths {
		id, err := source.Stat(path)
		ids[i] = id
		if err != nil {
			return ids, &certificateError{key: f.keys[i], problem: source.Problem(err)}
		}
	}
	return ids, nil
}

// checkTimeout bounds a check of the files at a new connection, the wait for
// a check in progress included. grpc-go gives the whole handshake of a
// connection extauthz.HandshakeTimeout from its accept: the bound leaves it
// the time to end with the certificate in use.
const checkTimeout = time.Second

// racyTrust is how long tessera trusts the identities of a racy version of
// the files after a read found them (see source.Identity.Racy): it reads such
// a version at most once a second, even a version whose modification time is
// ahead of its clock, which stays racy as long as it is.
const racyTrust = time.Second

// trusted reports whether ids, the identities of the files now, are those of
// the version that a read started at read found, then, and can be trusted at
// now: none is racy, or the read was less than racyTrust ago.
func trusted(ids, then []source.Identity, read, now time.Time) bool {
	racy := false
	for i, id := range ids {
		if !id.Same(then[i]) {
			return false
		}
		racy = racy || then[i].Racy(read)
	}
	return !racy || now.Sub(read) < racyTrust
}

// certificateHooks are the hooks of the tests of the checks of the files.
type certificateHooks struct {
	// read, when set, runs before each read of the files after the startup,
	// with the context that bounds the read.
	read func(context.Context)
	// wait, when set, runs when a connection starts to wait for a check in
	// progress.
	wait func()
	// now, when set, replaces time.Now, and timeout, when positive,
	// checkTimeout.
	now     func() time.Time
	timeout time.Duration
}

// certificates gives each new TLS connection of the gRPC listener the
// certificate in use, from its GetConfigForClient, configFor.
//
// At each new connection, it describes the files. When they have the
// identities of the version in use, which can be trusted, the connection
// gets it at once. Otherwise the connection checks them, as a refresher
// checks the file of a set: it reads them, and compares their content with
// that of the version in use before it parses them. Content equal to that in
// use changes nothing. A new valid content becomes the version in use,
// atomically, for this connection and the next ones. Invalid content, files
// that cannot be read, and a read longer than checkTimeout leave the
// version in use. A version of the files that was rejected is not read again
// until a file changes, and a racy one is read at most once a second. A check
// lasts at most checkTimeout. After a read that took longer, the connections
// of the next racyTrust get the version in use without a check: the volume
// is slow.
//
// One check runs at a time. A connection that arrives during a check waits
// for it, within its own checkTimeout, then compares its own description of
// the files with the version in use: when they match, it reads nothing, so
// that concurrent connections read a change once. A connection keeps the
// certificate it got.
type certificates struct {
	files   certificateFiles
	reports certificateReports
	hooks   certificateHooks

	current atomic.Pointer[certificateVersion]
	failing atomic.Bool // failure is set
	// slowUntil is the time, in Unix nanoseconds of now, until which the
	// connections get the version in use without a check, after a read that
	// took too long; zero for none.
	slowUntil atomic.Int64
	// slot is full while a check runs: a connection fills it to check.
	slot chan struct{}
	// emit keeps the reports of the checks, written once a check has left
	// slot, in the order of the checks.
	emit    sync.Mutex
	failure *certificateFailure // slot is held
}

// certificateFailure is a check that failed: the identities of the files, as
// the check read or last described them, when the check started, and the
// error. content holds the identities, with the sums, of the content that was
// rejected, or nil when the files could not be read.
type certificateFailure struct {
	ids     []source.Identity
	read    time.Time
	err     *certificateError
	content []source.Identity
}

// certificateReport is what a check reports: a version loaded, read in
// took, or a new failure; nil for nothing.
type certificateReport struct {
	loaded *certificateVersion
	took   time.Duration
	failed *certificateError
}

func newCertificates(c *Certificate, reports certificateReports, hooks certificateHooks) *certificates {
	certs := &certificates{files: c.files, reports: reports, hooks: hooks, slot: make(chan struct{}, 1)}
	certs.current.Store(c.version)
	return certs
}

func (c *certificates) now() time.Time {
	if c.hooks.now != nil {
		return c.hooks.now()
	}
	return time.Now()
}

func (c *certificates) timeout() time.Duration {
	if c.hooks.timeout > 0 {
		return c.hooks.timeout
	}
	return checkTimeout
}

// slow reports whether at is within the back-off of a read that took too
// long.
func (c *certificates) slow(at time.Time) bool {
	until := c.slowUntil.Load()
	return until != 0 && at.UnixNano() < until
}

// configFor returns the configuration of TLS of a new connection: that of
// the certificate in use, after a check of the files when they changed. It
// never fails: the version in use stays when a check fails.
func (c *certificates) configFor(*tls.ClientHelloInfo) (*tls.Config, error) {
	begin := c.now()
	if c.slow(begin) {
		return c.current.Load().config, nil
	}
	ids, described := c.files.stat()
	// After a failure, the files of the version in use, back, need a check:
	// it clears the failure.
	if v := c.current.Load(); described == nil && !c.failing.Load() && trusted(ids, v.ids, v.read, begin) {
		return v.config, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout())
	defer cancel()
	select {
	case c.slot <- struct{}{}:
	default:
		if c.hooks.wait != nil {
			c.hooks.wait()
		}
		select {
		case c.slot <- struct{}{}:
		case <-ctx.Done():
			// The check in progress takes too long: the version in use.
			return c.current.Load().config, nil
		}
	}
	// The slot taken at the deadline, or after a read that took too long:
	// the version in use, without a check.
	if ctx.Err() != nil || c.slow(c.now()) {
		<-c.slot
		return c.current.Load().config, nil
	}
	r := c.check(ctx, begin, ids, described)
	c.emit.Lock()
	<-c.slot
	c.reports.write(r)
	c.emit.Unlock()
	return c.current.Load().config, nil
}

// check checks the files once, from their identities ids or the error of
// their description, within ctx, and records the result. slot is held.
func (c *certificates) check(ctx context.Context, begin time.Time, ids []source.Identity, described *certificateError) *certificateReport {
	if described != nil {
		return c.failed(ids, begin, described, nil)
	}
	now := c.now()
	// A check that ended while this connection waited found these files.
	if v := c.current.Load(); !c.failing.Load() && trusted(ids, v.ids, v.read, now) {
		return nil
	}
	if f := c.failure; f != nil && f.err.invalid && trusted(ids, f.ids, f.read, now) {
		// The version of the files that the last check rejected.
		return nil
	}
	if c.hooks.read != nil {
		c.hooks.read(ctx)
	}
	contents, read, err := c.files.readContents(ctx)
	if err != nil {
		if ctx.Err() != nil {
			c.slowUntil.Store(c.now().Add(racyTrust).UnixNano())
		} else {
			// The files can have changed since ids: describe them again, as
			// the next connection does, so that it does not take this
			// failure for a new one.
			ids, _ = c.files.stat()
		}
		if err.invalid {
			// The file at fault keeps the identity that was read: the one
			// described, before or after the read, can be that of a valid
			// version, which would count as rejected and never be read.
			copy(ids, read)
		}
		return c.failed(ids, begin, err, nil)
	}
	current := c.current.Load()
	if sameContent(read, current.ids) {
		// The content in use, in other files or in a racy version: the
		// identities change, the configuration stays.
		c.clearFailure()
		c.current.Store(&certificateVersion{config: current.config, notAfter: current.notAfter, ids: read, read: begin})
		return nil
	}
	if f := c.failure; f != nil && f.content != nil && sameContent(read, f.content) {
		// The content that the last check rejected, which it would reject
		// again.
		return c.failed(read, begin, f.err, read)
	}
	v, err := c.files.build(contents, read, begin)
	if err != nil {
		return c.failed(read, begin, err, read)
	}
	c.clearFailure()
	c.current.Store(v)
	return &certificateReport{loaded: v, took: c.now().Sub(begin)}
}

func (c *certificates) clearFailure() {
	c.failure = nil
	c.failing.Store(false)
}

// failed records a failed check, and returns its report when it is new:
// another version of the files or another error than the last failure.
func (c *certificates) failed(ids []source.Identity, begin time.Time, err *certificateError, content []source.Identity) *certificateReport {
	last := c.failure
	c.failure = &certificateFailure{ids: ids, read: begin, err: err, content: content}
	c.failing.Store(true)
	if last != nil && *last.err == *err && sameFiles(last.ids, ids) {
		return nil
	}
	return &certificateReport{failed: err}
}

func sameFiles(a, b []source.Identity) bool {
	for i := range a {
		if !a[i].Same(b[i]) {
			return false
		}
	}
	return true
}

func sameContent(a, b []source.Identity) bool {
	for i := range a {
		if a[i].Sum != b[i].Sum {
			return false
		}
	}
	return true
}

// certificateReports records what happens to the certificate of the gRPC
// listener in the metrics and in log events.
type certificateReports struct {
	metrics *metrics.Metrics
	logger  *slog.Logger
}

// loaded reports that v, read in took, is in use from now on.
func (r certificateReports) loaded(v *certificateVersion, took time.Duration) {
	r.metrics.CertificateLoaded(v.notAfter)
	r.logger.Info("certificate_loaded", "not_after", v.notAfter.UTC().Format(time.RFC3339), "duration_ms", telemetry.Milliseconds(took))
}

// failed reports a new failure of a check of the files.
func (r certificateReports) failed(err *certificateError) {
	r.logger.Warn("certificate_load_failed", "key", err.key, "error", err.problem)
}

// write writes the report of a check, if any.
func (r certificateReports) write(report *certificateReport) {
	switch {
	case report == nil:
	case report.loaded != nil:
		r.loaded(report.loaded, report.took)
	default:
		r.failed(report.failed)
	}
}
