package gateway

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAsksForHTML(t *testing.T) {
	cases := []struct {
		accept string
		want   bool
	}{
		{"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", true},
		{"text/html", true},
		{"TEXT/HTML", true},
		{"text/html ; q=0.5", true},
		{"application/json, text/html", true},
		{"text/html;q=0", false},
		{"text/html;q=0.0", false},
		{"text/html ; q=0", false},
		{"text/html; Q=0", false},
		{"text/html;level=1;q=0", false},
		{"application/json;q=0, text/html", true},
		{"text/htmlx", false},
		{"text/*", false},
		{"*/*", false},
		{"application/json", false},
		{"", false},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, asksForHTML(tc.accept), "%q", tc.accept)
	}
}
