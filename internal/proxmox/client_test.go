package proxmox

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testToken = "tenant@pve!lodger=0f5e1c2a-1111-2222-3333-444455556666"

func TestParseToken(t *testing.T) {
	for _, ok := range []string{testToken, "PVEAPIToken=" + testToken, testToken + "\n"} {
		if got, err := parseToken(ok); err != nil || got != testToken {
			t.Errorf("parseToken(%q) = %q, %v", ok, got, err)
		}
	}
	for _, bad := range []string{"", "tenant@pve", "tenant@pve!lodger", "tenant@pve!lodger=secret with space", "root:password", "a!b=c\nd"} {
		if _, err := parseToken(bad); err == nil {
			t.Errorf("parseToken(%q) accepted", bad)
		}
	}
}

func tlsServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *x509.Certificate) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	return srv, srv.Certificate()
}

func TestClientPinsTheServerCertificate(t *testing.T) {
	var auth string
	srv, cert := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.Write([]byte(`{"data":{"version":"9.3.1"}}`))
	})
	c, err := newClient(srv.URL, testToken, cert)
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Version string }
	if err := c.get(context.Background(), "/version", nil, &v); err != nil || v.Version != "9.3.1" {
		t.Fatalf("pinned get = %+v, %v", v, err)
	}
	if auth != "PVEAPIToken="+testToken {
		t.Errorf("Authorization = %q", auth)
	}

	wrong, _ := newClient(srv.URL, testToken, otherCert(t))
	if err := wrong.get(context.Background(), "/version", nil, &v); err == nil || !strings.Contains(err.Error(), "-server-cert") {
		t.Errorf("a different pinned certificate should be refused, got %v", err)
	}

	unpinned, _ := newClient(srv.URL, testToken, nil)
	if err := unpinned.get(context.Background(), "/version", nil, &v); err == nil {
		t.Error("without a pin, a self-signed certificate should fail the normal check")
	}
}

func otherCert(t *testing.T) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestClientRefusesPlainHTTP(t *testing.T) {
	if _, err := newClient("http://pve.example.net:8006", testToken, nil); err == nil {
		t.Error("an http endpoint should be refused")
	}
}

func TestClientErrors(t *testing.T) {
	srv, cert := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/forbidden":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"data":null}`))
		case "/api2/json/unauthorized":
			w.WriteHeader(http.StatusUnauthorized)
		case "/api2/json/invalid":
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"data":null,"errors":{"memory":"value must have a minimum value of 16"}}`))
		}
	})
	c, _ := newClient(srv.URL+"/", testToken, cert)
	ctx := context.Background()

	err := c.get(ctx, "/forbidden", nil, nil)
	if !isStatus(err, http.StatusForbidden) {
		t.Errorf("403 should be recognisable, got %v", err)
	}
	if err := c.get(ctx, "/unauthorized", nil, nil); err == nil || !strings.Contains(err.Error(), "API token") {
		t.Errorf("401 should mention the token, got %v", err)
	}
	if err := c.put(ctx, "/invalid", nil, nil); err == nil || !strings.Contains(err.Error(), "memory: value must have a minimum value of 16") {
		t.Errorf("field errors should be shown, got %v", err)
	}
}

func TestClientSendsForms(t *testing.T) {
	var got string
	srv, cert := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got = r.Method + " " + r.Header.Get("Content-Type") + " " + r.PostForm.Get("sshkeys")
		w.Write([]byte(`{"data":"UPID:pve9:1:2:3:qmconfig:100:tenant@pve!lodger:"}`))
	})
	c, _ := newClient(srv.URL, testToken, cert)
	var upid string
	if err := c.put(context.Background(), "/nodes/pve9/qemu/100/config", map[string][]string{"sshkeys": {encodeSSHKeys("ssh-ed25519 AAAA me@host")}}, &upid); err != nil {
		t.Fatal(err)
	}
	if got != "PUT application/x-www-form-urlencoded ssh-ed25519%20AAAA%20me%40host" {
		t.Errorf("request = %q", got)
	}
	if !strings.HasPrefix(upid, "UPID:") {
		t.Errorf("upid = %q", upid)
	}
}
