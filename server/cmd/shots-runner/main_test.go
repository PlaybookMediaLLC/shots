package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
)

func TestAirGapPolicyBlocksCloudMetadataAndUnapprovedHosts(t *testing.T) {
	policy := airGapPolicy{
		AllowedHosts: []string{"staging.internal.test", "*.preview.internal.test"},
		AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16")},
	}

	// Cloud metadata endpoints MUST be blocked even if 169.254.0.0/16 was mistakenly configured!
	for _, meta := range []string{"169.254.169.254", "169.254.170.2", "fd00:ec2::254"} {
		if policy.cidrAllowed(netip.MustParseAddr(meta)) {
			t.Fatalf("cloud metadata IP %s must ALWAYS be blocked", meta)
		}
	}
	if !policy.cidrAllowed(netip.MustParseAddr("10.12.34.56")) {
		t.Fatal("expected 10.12.34.56 inside 10.0.0.0/8 to be allowed")
	}
	if policy.AllowsURL(context.Background(), "http://169.254.169.254/latest/meta-data/") {
		t.Fatal("IMDS URL must be refused")
	}
	if policy.AllowsURL(context.Background(), "https://evil.example.com/secret") {
		t.Fatal("unapproved public host must be refused")
	}
	if policy.AllowsURL(context.Background(), "https://user:pass@staging.internal.test/") {
		t.Fatal("userinfo URL must be refused")
	}
}

func TestAirGapProxyEnforcesHostsAndBlocksMetadata(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("internal-ok"))
	}))
	defer target.Close()

	policy := airGapPolicy{
		AllowedHosts: []string{"127.0.0.1"},
		AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
	}
	proxyAddr, stopProxy, err := startAirGapProxy(policy)
	if err != nil {
		t.Fatal(err)
	}
	defer stopProxy()

	proxyURL, _ := url.Parse("http://" + proxyAddr)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}

	// Allowed private target succeeds through the air-gap proxy.
	resp, err := client.Get(target.URL)
	if err != nil {
		t.Fatalf("allowed loopback target failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "internal-ok" {
		t.Fatalf("unexpected allowed response: status=%d body=%q", resp.StatusCode, body)
	}

	// Off-host, IMDS, and self-proxy targets are rejected by the proxy.
	for _, blocked := range []string{"http://169.254.169.254/latest/meta-data/", "http://evil.example.com/"} {
		res, err := client.Get(blocked)
		if err != nil {
			t.Fatalf("proxy request to %s errored: %v", blocked, err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for %s, got %d", blocked, res.StatusCode)
		}
	}
	if res, err := client.Get("http://" + proxyAddr + "/"); err == nil {
		_ = res.Body.Close()
		if res.StatusCode != http.StatusBadGateway && res.StatusCode != http.StatusForbidden {
			t.Fatalf("expected proxy self-dial to be refused, got %d", res.StatusCode)
		}
	}

	// Without explicit AllowedCIDRs, loopback and unspecified addresses must be refused.
	hostOnly := airGapPolicy{AllowedHosts: []string{"staging.internal.test"}}
	for _, blockedIP := range []string{"127.0.0.1", "::1", "0.0.0.0", "169.254.169.254"} {
		if hostOnly.AllowsAddr(netip.MustParseAddr(blockedIP)) {
			t.Fatalf("expected host-only policy to reject %s", blockedIP)
		}
	}
}

func TestParsePolicyFromEnvAndSendHeartbeatRevocation(t *testing.T) {
	t.Setenv("SHOTS_RUNNER_ALLOWED_HOSTS", "staging.internal,*.preview.internal")
	t.Setenv("SHOTS_RUNNER_ALLOWED_CIDRS", "10.20.0.0/16")
	pol, err := parsePolicyFromEnv()
	if err != nil || len(pol.AllowedHosts) != 2 || len(pol.AllowedCIDRs) != 1 {
		t.Fatalf("unexpected env policy: %+v err=%v", pol, err)
	}

	t.Setenv("SHOTS_RUNNER_ALLOWED_HOSTS", "*")
	if _, err := parsePolicyFromEnv(); err == nil {
		t.Fatal("bare wildcard * must be rejected")
	}

	t.Setenv("SHOTS_RUNNER_ALLOWED_HOSTS", "staging.internal")
	t.Setenv("SHOTS_RUNNER_ALLOWED_CIDRS", "not-a-cidr")
	if _, err := parsePolicyFromEnv(); err == nil {
		t.Fatal("invalid CIDR must be rejected")
	}

	// Revoked/unauthorized heartbeat returns errRunnerUnauthorized so runner stops.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer valid-tok" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"runner":{"status":"ONLINE"}}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	if err := sendHeartbeat(context.Background(), srv.Client(), srv.URL, "run_1", "valid-tok"); err != nil {
		t.Fatalf("valid heartbeat failed: %v", err)
	}
	if err := sendHeartbeat(context.Background(), srv.Client(), srv.URL, "run_1", "revoked-tok"); !errors.Is(err, errRunnerUnauthorized) {
		t.Fatalf("expected errRunnerUnauthorized on 403, got %v", err)
	}
}
