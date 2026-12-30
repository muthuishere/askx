package askx

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// originList are the addresses a browser may use the server from besides a loopback one, each as
// scheme://host[:port], the way a browser writes an Origin header.
type originList []string

// parseOrigin checks an address given with --origin. Plain HTTP is for this machine only: anywhere
// else it would show the sign-in to the network.
func parseOrigin(s string) (string, error) {
	u, err := url.Parse(strings.ToLower(strings.TrimSpace(s)))
	if err != nil || u.Host == "" || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("--origin %q is not an address such as https://name.example", s)
	}
	if u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("--origin %q: give only the scheme and the host, such as https://name.example", s)
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Host) {
		return "", fmt.Errorf("--origin %q: an address that is not on this machine must be https", s)
	}
	host := u.Host
	if u.Scheme == "https" {
		host = strings.TrimSuffix(host, ":443")
	} else {
		host = strings.TrimSuffix(host, ":80")
	}
	return u.Scheme + "://" + host, nil
}

// isLoopbackHost says whether a Host header, with or without a port, names this machine.
func isLoopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// cgnat is the range Tailscale and other private networks give their machines.
var cgnat = net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

func isPrivateIP(ip net.IP) bool { return ip != nil && (ip.IsPrivate() || cgnat.Contains(ip)) }

// isPrivateHost says whether a Host header is the number of a machine on a private network.
func isPrivateHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return isPrivateIP(net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")))
}

// privateAddrs are the IPv4 addresses other machines on a private network can reach addr at.
func privateAddrs(addr string) []string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		if isPrivateIP(ip) {
			return []string{net.JoinHostPort(host, port)}
		}
		return nil
	}
	var out []string
	all, _ := net.InterfaceAddrs()
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && isPrivateIP(n.IP) {
			out = append(out, net.JoinHostPort(n.IP.String(), port))
		}
	}
	return out
}

// own is the origin of the address a request was sent to, and whether that address is one the
// server answers for. A name that only resolves to this machine (DNS rebinding) is not.
func (c *chatServer) own(r *http.Request) (string, bool) {
	host := strings.ToLower(r.Host)
	for _, o := range c.origins {
		if _, h, _ := strings.Cut(o, "://"); h == host {
			return o, true
		}
	}
	// An IP address cannot be rebound, so on a private network the number itself is safe to answer for.
	if isLoopbackHost(host) || c.lan && isPrivateHost(host) {
		return "http://" + strings.TrimSuffix(host, ":80"), true
	}
	return "", false
}

// allows says whether a request that changes something comes from a page of this server: it must
// say its origin, and that must be the address the request was sent to.
func (c *chatServer) allows(r *http.Request) bool {
	own, ok := c.own(r)
	return ok && strings.EqualFold(r.Header.Get("Origin"), own)
}
