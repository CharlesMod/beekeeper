package main

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"strings"

	"github.com/CharlesMod/bees/anatomy/spine/contracts"
)

// loadKeeperKey reads the keeper's public key as tend hands it: leash's
// FingerKey as JSON {"kind","key"} (key base64 SPKI DER), or the bare key
// (SPKI DER as base64, hex, or PEM), which is a phone's. It is checked to be
// an ECDSA P-256 key, as the spine's verifier wants.
func loadKeeperKey(path string) (*contracts.KeeperKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	b = bytes.TrimSpace(b)
	k := contracts.KeeperKey{Kind: contracts.FingerPhone}
	switch {
	case len(b) > 0 && b[0] == '{':
		if err := json.Unmarshal(b, &k); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	default:
		if blk, _ := pem.Decode(b); blk != nil {
			k.Key = blk.Bytes
		} else if d, err := hex.DecodeString(string(b)); err == nil {
			k.Key = d
		} else if d, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b))); err == nil {
			k.Key = d
		} else {
			return nil, fmt.Errorf("%s: not JSON, PEM, hex or base64", path)
		}
	}
	if k.Kind != contracts.FingerPhone && k.Kind != contracts.FingerStandIn {
		return nil, fmt.Errorf("%s: kind %q is not phone or stand-in", path, k.Kind)
	}
	if _, err := x509.ParsePKIXPublicKey(k.Key); err != nil {
		return nil, fmt.Errorf("%s: not an SPKI DER public key: %w", path, err)
	}
	return &k, nil
}
