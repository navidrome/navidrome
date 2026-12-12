package conf

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// PluginHTTPHostRestriction caps outbound HTTP access for an installed plugin.
type PluginHTTPHostRestriction struct {
	PluginID     string
	AllowedHosts []string
}

// HTTPHostsFor returns nil when the plugin has no operator policy. An empty non-nil list denies all HTTP.
func (c pluginsOptions) HTTPHostsFor(pluginID string) []string {
	for _, rule := range c.HTTPHostRestrictions {
		if rule.PluginID == pluginID {
			return rule.AllowedHosts
		}
	}
	return nil
}

var httpHostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*\.?$`)

func (c pluginsOptions) validateHTTPHostRestrictions() error {
	seen := make(map[string]bool, len(c.HTTPHostRestrictions))
	for _, rule := range c.HTTPHostRestrictions {
		if strings.TrimSpace(rule.PluginID) == "" {
			return errors.New("Plugins.HTTPHostRestrictions: PluginID is required")
		}
		if seen[rule.PluginID] {
			return fmt.Errorf("Plugins.HTTPHostRestrictions: duplicate PluginID %q", rule.PluginID)
		}
		seen[rule.PluginID] = true
		if rule.AllowedHosts == nil {
			return fmt.Errorf("Plugins.HTTPHostRestrictions: AllowedHosts is required for %q", rule.PluginID)
		}
		for i, host := range rule.AllowedHosts {
			normalized := strings.ToLower(host)
			name := strings.TrimPrefix(normalized, "*.")
			_, _, cidrErr := net.ParseCIDR(normalized)
			if net.ParseIP(normalized) == nil && cidrErr != nil &&
				(len(name) > 253 || !httpHostName.MatchString(name)) {
				return fmt.Errorf("Plugins.HTTPHostRestrictions: invalid host %q for %q", host, rule.PluginID)
			}
			rule.AllowedHosts[i] = normalized
		}
	}
	return nil
}
