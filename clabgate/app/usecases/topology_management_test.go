package usecases

import (
	"strings"
	"testing"
)

func TestStudentNATTopologyHidesManagement(t *testing.T) {
	const topology = `name: lab
mgmt:
  ipv4-subnet: 192.0.2.0/24
topology:
  nodes:
    isp:
      kind: linux
      mgmt-ipv4: 192.0.2.2
  links:
    - endpoints: ["isp:eth1", "r1:e0/2"]
`
	got := topologyWithoutManagement(topology)
	if strings.Contains(got, "192.0.2") || strings.Contains(got, "mgmt") {
		t.Fatal("topology contains management data")
	}
	if !strings.Contains(got, "isp:eth1") || !strings.Contains(got, "r1:e0/2") {
		t.Fatal("topology lost the lab link")
	}
}
