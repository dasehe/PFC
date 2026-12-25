// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package tlsutil

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestSelfSignedCertificateIsPinned(t *testing.T) {
	dir := t.TempDir()
	cert, err := Ensure(filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()
	get := func(fp string) error {
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: PinnedConfig(fp)}}
		resp, err := c.Get(srv.URL)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	if err := get(Fingerprint(cert)); err != nil {
		t.Fatal(err)
	}
	if get("00"+Fingerprint(cert)[2:]) == nil && Fingerprint(cert)[:2] != "00" {
		t.Fatal("a different certificate was accepted")
	}
	again, _ := Ensure(filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem"))
	if Fingerprint(again) != Fingerprint(cert) {
		t.Fatal("certificate was regenerated")
	}
}
