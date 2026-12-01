package gateway

import (
	"strconv"
	"strings"
)

// asksForHTML reports whether an Accept header names text/html itself, with a
// quality above zero. "*/*" and "text/*" do not count: curl and most API
// clients send them and must keep getting JSON. Only a browser that opens an
// address (it lists text/html) is meant.
func asksForHTML(accept string) bool {
	for _, rng := range strings.Split(accept, ",") {
		parts := strings.Split(rng, ";")
		if !strings.EqualFold(strings.TrimSpace(parts[0]), "text/html") {
			continue
		}
		q := 1.0
		for _, p := range parts[1:] {
			k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
			if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = f
				}
			}
		}
		if q > 0 {
			return true
		}
	}
	return false
}
