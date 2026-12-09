package probe

import (
	"fmt"
	"sort"
	"strings"
)

// AppendHTTPInputArgs emits ffmpeg input options for HTTP(S) sources: a
// User-Agent (-user_agent) and any additional request headers (-headers,
// CRLF-terminated per ffmpeg docs). Pass the returned args after the
// protocol whitelist and before -i. It returns args unchanged when no
// UA/headers are set.
//
// Header names/values should be validated with ValidateHTTPHeaders first
// (ops does this at its API boundary); this helper re-checks defensively
// and skips offending entries rather than emitting injectable argv.
func AppendHTTPInputArgs(args []string, userAgent string, headers map[string]string) []string {
	if userAgent != "" && !strings.ContainsAny(userAgent, "\r\n") {
		args = append(args, "-user_agent", userAgent)
	}
	if len(headers) == 0 {
		return args
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names) // deterministic argv
	var b strings.Builder
	for _, name := range names {
		value := headers[name]
		if !validHTTPHeaderName(name) || strings.ContainsAny(value, "\r\n") {
			continue
		}
		b.WriteString(name)
		b.WriteString(": ")
		b.WriteString(value)
		b.WriteString("\r\n")
	}
	if b.Len() > 0 {
		args = append(args, "-headers", b.String())
	}
	return args
}

// ValidateHTTPHeaders rejects header names/values that could inject extra
// HTTP headers or ffmpeg arguments. Names must be RFC 9110 tokens;
// values (and the user agent) must not contain CR, LF, or NUL.
func ValidateHTTPHeaders(userAgent string, headers map[string]string) error {
	if strings.ContainsAny(userAgent, "\r\n\x00") {
		return fmt.Errorf("invalid user agent: must not contain CR, LF, or NUL")
	}
	for name, value := range headers {
		if !validHTTPHeaderName(name) {
			return fmt.Errorf("invalid header name %q", name)
		}
		if strings.ContainsAny(value, "\r\n\x00") {
			return fmt.Errorf("invalid header value for %q: must not contain CR, LF, or NUL", name)
		}
	}
	return nil
}

// validHTTPHeaderName reports whether name is a valid HTTP token.
func validHTTPHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", r):
		default:
			return false
		}
	}
	return true
}
