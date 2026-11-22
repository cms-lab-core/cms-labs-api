package queries

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestNATAddressPairUsesOnlyReservedGroups(t *testing.T) {
	for _, tc := range []struct {
		vip string
		pat string
	}{
		{"10.40.83.4", "10.40.83.5"},
		{"10.40.83.244", "10.40.83.245"},
		{"10.40.83.5", ""},
		{"10.40.83.254", ""},
		{"10.40.84.4", ""},
		{"2001:db8::4", ""},
	} {
		t.Run(tc.vip, func(t *testing.T) {
			web, pat := natAddressPair([]corev1.LoadBalancerIngress{{IP: tc.vip}})
			if tc.pat == "" {
				if web.IsValid() || pat.IsValid() {
					t.Fatalf("got an address pair for %s", tc.vip)
				}
				return
			}
			if web.String() != tc.vip || pat.String() != tc.pat {
				t.Fatalf("got %s %s; expected %s %s", web, pat, tc.vip, tc.pat)
			}
		})
	}
}
