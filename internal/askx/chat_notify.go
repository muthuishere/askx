package askx

import (
	"net"
	"strings"
)

// pageURL is the address of the chat page on this computer.
func pageURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port) + "/chat/"
}

// noticeLine is text as a notification shows it.
func noticeLine(s string) string { return firstLine(strings.Join(strings.Fields(s), " "), 200) }
