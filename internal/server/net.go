package server

import (
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/rhisijmuiden/portwell/internal/protocols"
)

// ParseCIDRs parses addresses or CIDR ranges; invalid entries are skipped.
func ParseCIDRs(list []string) []*net.IPNet {
	var out []*net.IPNet
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			if ip := net.ParseIP(s); ip != nil {
				bits := 32
				if ip.To4() == nil {
					bits = 128
				}
				s = ip.String() + "/" + strconv.Itoa(bits)
			}
		}
		if _, n, err := net.ParseCIDR(s); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func remoteHost(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

func (s *Server) trustedIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if len(s.trusted) == 0 {
		// No list configured: trust proxies on this machine or the LAN
		// (Zoraxy usually runs next to Portwell).
		return ip.IsLoopback() || ip.IsPrivate()
	}
	for _, n := range s.trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// fromProxy reports whether the request came through a trusted proxy.
func (s *Server) fromProxy(r *http.Request) bool {
	return s.trustedIP(net.ParseIP(remoteHost(r)))
}

// clientIP returns the real client address: the right-most untrusted
// entry of X-Forwarded-For when the request came through a trusted proxy.
func (s *Server) clientIP(r *http.Request) string {
	host := remoteHost(r)
	if !s.fromProxy(r) {
		return host
	}
	xff := r.Header.Values("X-Forwarded-For")
	var hops []string
	for _, v := range xff {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				hops = append(hops, p)
			}
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(hops[i])
		if ip == nil {
			continue
		}
		if !s.trustedIP(ip) || i == 0 {
			return ip.String()
		}
	}
	if rip := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); rip != nil {
		return rip.String()
	}
	return host
}

func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return s.fromProxy(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// baseURL is the external URL of the web UI.
func (s *Server) baseURL(r *http.Request) string {
	if u := strings.TrimRight(s.cfg.HTTP.PublicURL, "/"); u != "" {
		return u
	}
	scheme := "http"
	if s.isHTTPS(r) {
		scheme = "https"
	}
	host := r.Host
	if s.fromProxy(r) {
		if h := r.Header.Get("X-Forwarded-Host"); h != "" {
			host = strings.TrimSpace(strings.Split(h, ",")[0])
		}
	}
	return scheme + "://" + host
}

func (s *Server) davHandler() *protocols.WebDAV {
	if s.protocols == nil {
		return nil
	}
	return s.protocols.WebDAV()
}
