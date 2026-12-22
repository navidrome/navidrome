package plugins

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/netguard"
)

// dialResolver is nil in production (the system resolver); tests swap in a stub to avoid real DNS.
var dialResolver *net.Resolver

// hostLimit is the admin's cap on the hosts a plugin may reach, on top of its manifest. The zero value is no cap.
type hostLimit struct {
	restricted bool
	hosts      []string
}

func newHostLimit(hostsJSON string, restricted bool) (hostLimit, error) {
	limit := hostLimit{restricted: restricted}
	if hostsJSON != "" {
		if err := json.Unmarshal([]byte(hostsJSON), &limit.hosts); err != nil {
			return hostLimit{}, fmt.Errorf("parsing plugin allowed hosts: %w", err)
		}
	}
	return limit, nil
}

// check matches the host as written in the URL, not the IP it resolves to.
func (l hostLimit) check(hostStr string) error {
	if !l.restricted {
		return nil
	}
	hostname := strings.ToLower(extractHostname(hostStr))
	if strings.Contains(hostname, "%") || !isHostInAllowlist(l.hosts, hostname) {
		return fmt.Errorf("host %q is not in the plugin's allowed hosts", hostStr)
	}
	return nil
}

// allowedHostName accepts "_" because Docker service names use it.
var allowedHostName = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?)*\.?$`)

// normalizeAllowedHosts returns the JSON array to store, or a model.ErrValidation that names the bad entry.
func normalizeAllowedHosts(hostsJSON string) (string, error) {
	if hostsJSON == "" {
		return "[]", nil
	}
	var hosts []string
	if err := json.Unmarshal([]byte(hostsJSON), &hosts); err != nil || hosts == nil {
		return "", fmt.Errorf("%w: allowed hosts must be a JSON array of strings", model.ErrValidation)
	}
	for i, entry := range hosts {
		host := strings.ToLower(strings.TrimSpace(entry))
		if !isValidAllowedHost(host) {
			return "", fmt.Errorf("%w: invalid allowed host %q", model.ErrValidation, entry)
		}
		hosts[i] = host
	}
	b, err := json.Marshal(hosts)
	return string(b), err
}

func isValidAllowedHost(host string) bool {
	if _, _, err := net.ParseCIDR(host); err == nil || net.ParseIP(host) != nil {
		return true
	}
	name := strings.TrimPrefix(host, "*.")
	return len(name) <= 253 && allowedHostName.MatchString(name)
}

// checkPrivateDial runs at dial time on the resolved IP, so hostnames can't reach private addresses unless a
// literal IP/CIDR entry or a bare "*" (plugins targeting user-configured LAN services) allows it.
func checkPrivateDial(requiredHosts []string, address string) error {
	if slices.Contains(requiredHosts, "*") {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := parseHostIP(host)
	if ip == nil {
		return fmt.Errorf("dial to %q blocked: not a valid IP address", address)
	}
	if !netguard.IsPrivateIP(ip) {
		return nil
	}
	for _, entry := range requiredHosts {
		if ipMatchesEntry(entry, ip) {
			return nil
		}
	}
	return fmt.Errorf("dial to private/loopback address %q blocked: requires an explicit IP or CIDR in requiredHosts", address)
}

func isHostInAllowlist(requiredHosts []string, hostname string) bool {
	ip := parseHostIP(hostname)
	return slices.ContainsFunc(requiredHosts, func(entry string) bool {
		// A zone is free text, so "::1%x.example.com" would match the name pattern "*.example.com".
		if ip != nil && entry != "*" {
			return ipMatchesEntry(entry, ip)
		}
		return matchHostPattern(entry, hostname)
	})
}

// parseHostIP returns nil if host is not an IP. It drops the IPv6 zone, which net.ParseIP rejects but dialers accept.
func parseHostIP(host string) net.IP {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return nil
	}
	return addr.WithZone("").AsSlice()
}

// ipMatchesEntry reports whether a requiredHosts entry is a literal IP or CIDR that covers ip.
func ipMatchesEntry(entry string, ip net.IP) bool {
	if _, cidr, err := net.ParseCIDR(entry); err == nil {
		return cidr.Contains(ip)
	}
	if entryIP := parseHostIP(entry); entryIP != nil {
		return entryIP.Equal(ip)
	}
	return false
}
