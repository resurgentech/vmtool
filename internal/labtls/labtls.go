// Package labtls is the TLS policy for vmtool connections.
//
// Daemon is the listener and every client that dials one: TLS 1.3 and only
// ML-KEM-1024. The list has to be that one group. Go picks from its own
// preference order, and a hybrid in the same list wins over ML-KEM-1024.
//
// Store is a client that dials the store through a proxy: TLS 1.3 and only
// X25519MLKEM768, the one group that listener offers.
package labtls

import "crypto/tls"

// Daemon returns a copy of cfg restricted to the daemon policy.
// A nil cfg starts from an empty config.
func Daemon(cfg *tls.Config) *tls.Config {
	return apply(cfg, tls.MLKEM1024)
}

// Store returns a copy of cfg restricted to the store policy.
// A nil cfg starts from an empty config.
func Store(cfg *tls.Config) *tls.Config {
	return apply(cfg, tls.X25519MLKEM768)
}

func apply(cfg *tls.Config, curve tls.CurveID) *tls.Config {
	if cfg == nil {
		cfg = &tls.Config{}
	} else {
		cfg = cfg.Clone()
	}
	cfg.MinVersion = tls.VersionTLS13
	cfg.CurvePreferences = []tls.CurveID{curve}
	return cfg
}
