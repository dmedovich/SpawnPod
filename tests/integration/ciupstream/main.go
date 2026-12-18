// Command ciupstream pins a public Forgejo HTTPS control for the disposable
// upgrade VM. The proxy and workload Pods never resolve destination names.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"time"

	"github.com/dmedovich/spawnpod/internal/sourceproxy"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	host, ip, err := selectUpstream(ctx,
		os.Getenv("SPAWNPOD_SOURCE_UPSTREAM_HOST"), os.Getenv("SPAWNPOD_SOURCE_UPSTREAM_IP"),
		net.DefaultResolver.LookupNetIP, probe)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(host, ip)
}

func selectUpstream(ctx context.Context, host, ip string,
	lookup func(context.Context, string, string) ([]netip.Addr, error),
	check func(context.Context, string, netip.Addr) error,
) (string, netip.Addr, error) {
	if (host == "") != (ip == "") {
		return "", netip.Addr{}, errors.New("set SPAWNPOD_SOURCE_UPSTREAM_HOST and SPAWNPOD_SOURCE_UPSTREAM_IP together")
	}
	// Apply the proxy's actual public-route checks before any dial.
	try := func(name string, addr netip.Addr) error {
		if !addr.Is4() {
			return errors.New("expected an IPv4 address")
		}
		p, err := sourceproxy.New([]sourceproxy.Route{{Host: name, Address: addr.String(), Port: 443}})
		if err != nil {
			return err
		}
		_ = p.Close()
		return check(ctx, name, addr)
	}
	if host != "" {
		// An operator-supplied pin is authoritative, even on failure.
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return "", netip.Addr{}, err
		}
		return host, addr, try(host, addr)
	}
	// Use the two Forgejo installations already serving the CI images.
	failures := []error{errors.New("no reachable public Forgejo HTTPS control")}
	for _, name := range []string{"data.forgejo.org", "codeberg.org"} {
		resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		addresses, err := lookup(resolveCtx, "ip4", name)
		cancel()
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
			continue
		}
		for _, answer := range addresses {
			addr := answer.Unmap()
			if err := try(name, addr); err != nil {
				failures = append(failures, fmt.Errorf("%s (%s): %w", name, addr, err))
				continue
			}
			return name, addr, nil
		}
	}
	return "", netip.Addr{}, errors.Join(failures...)
}

func probe(ctx context.Context, host string, ip netip.Addr) error {
	// Dial exactly the candidate IP while verifying the original hostname.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+ip.String()+"/api/v1/version", nil)
	if err != nil {
		return err
	}
	req.Host = host
	client := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{ServerName: host},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var body struct{ Version string }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) != nil || body.Version == "" {
		return fmt.Errorf("expected a Forgejo version from /api/v1/version, got %s", resp.Status)
	}
	return nil
}
