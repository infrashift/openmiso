// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package envoy

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/agent/xds"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/sdk/testutil"
)

var update = flag.Bool("update", false, "update golden files")

func TestEnvoyCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New(nil).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestEnvoyGateway_Validation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		args   []string
		output string
	}{
		{
			"-register for non-gateway",
			[]string{"-register", "-proxy-id", "not-a-gateway"},
			"Auto-Registration can only be used for gateways",
		},
		{
			"-mesh-gateway and -gateway cannot be combined",
			[]string{"-register", "-mesh-gateway", "-gateway", "mesh"},
			"The mesh-gateway flag is deprecated and cannot be used alongside the gateway flag",
		},
		{
			"no proxy registration specified nor discovered",
			[]string{""},
			"No proxy ID specified",
		},
		{
			"-register with nodename",
			[]string{"-register", "-proxy-id", "gw-svc-id", "-node-name", "gw-node"},
			"'-register' cannot be used with '-node-name'",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ui := cli.NewMockUi()
			c := New(ui)
			c.init()

			code := c.Run(tc.args)
			if code == 0 {
				t.Errorf("%s: expected non-zero exit", tc.name)
			}

			output := ui.ErrorWriter.String()
			if !strings.Contains(output, tc.output) {
				t.Errorf("expected %q to contain %q", output, tc.output)
			}
		})
	}
}

// testSetAndResetEnv sets the environment variables in env. Each item has the
// form KEY=value. The returned function puts back the old values. Call it
// with defer at the end of the test.
func testSetAndResetEnv(t *testing.T, env []string) func() {
	old := make(map[string]*string)
	for _, e := range env {
		pair := strings.SplitN(e, "=", 2)
		current := os.Getenv(pair[0])
		if current != "" {
			old[pair[0]] = &current
		} else {
			// save it as a nil so we know to remove again
			old[pair[0]] = nil
		}
		require.NoError(t, os.Setenv(pair[0], pair[1]))
	}
	// Return a function that puts back the old values.
	return func() {
		for k, v := range old {
			if v == nil {
				require.NoError(t, os.Unsetenv(k))
			} else {
				require.NoError(t, os.Setenv(k, *v))
			}
		}
	}
}

type generateConfigTestCase struct {
	Name              string
	TLSServer         bool
	ACLEnabled        bool
	Flags             []string
	Env               []string
	Files             map[string]string
	ProxyConfig       map[string]interface{}
	ProxyDefaults     api.ProxyConfigEntry
	NamespacesEnabled bool
	XDSPorts          agent.GRPCPorts // used to mock an agent's configured gRPC ports. Plaintext defaults to 8502 and TLS defaults to 8503.
	AgentSelf110      bool            // fake the agent API from versions v1.10 and earlier
	GRPCDisabled      bool
	WantArgs          BootstrapTplArgs
	WantErr           string
	WantWarn          string
}

// TestGenerateConfig examines the template args directly. The args contain
// the result of all the argument and default logic, which is the most
// important logic. The test can also write golden files, but only for the
// cases whose template args are correct.
func TestGenerateConfig(t *testing.T) {
	cases := []generateConfigTestCase{
		{
			Name:    "no-args",
			Flags:   []string{},
			Env:     []string{},
			WantErr: "No proxy ID specified",
		},
		{
			Name:    "node-name without proxy-id",
			Flags:   []string{"-node-name", "test-node"},
			WantErr: "'-node-name' requires '-proxy-id'",
		},
		{
			Name:         "gRPC disabled",
			Flags:        []string{"-proxy-id", "test-proxy"},
			GRPCDisabled: true,
			WantErr:      "agent has grpc disabled",
		},
		{
			Name:  "defaults",
			Flags: []string{"-proxy-id", "test-proxy"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "",
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "defaults-nodemeta",
			Flags: []string{"-proxy-id", "test-proxy", "-node-name", "test-node"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				NodeName:     "test-node",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "",
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "telemetry-collector",
			Flags: []string{"-proxy-id", "test-proxy"},
			ProxyConfig: map[string]interface{}{
				"envoy_telemetry_collector_bind_socket_dir": "/tmp/consul/telemetry-collector",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name: "prometheus-metrics",
			Flags: []string{
				"-proxy-id", "test-proxy",
				"-prometheus-backend-port", "20100", "-prometheus-scrape-path", "/scrape-path",
			},
			ProxyConfig: map[string]interface{}{
				// When the config sets envoy_prometheus_bind_addr and
				// PrometheusBackendPort, the Envoy configuration has a
				// "prometheus_backend" cluster.
				"envoy_prometheus_bind_addr": "0.0.0.0:9000",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "20100",
				PrometheusScrapePath:  "/scrape-path",
			},
		},
		{
			Name: "prometheus-metrics-tls-ca-file",
			Flags: []string{
				"-proxy-id", "test-proxy",
				"-prometheus-backend-port", "20100", "-prometheus-scrape-path", "/scrape-path",
				"-prometheus-ca-file", "../../../test/key/ourdomain.cer", "-prometheus-cert-file", "../../../test/key/ourdomain_server.cer",
				"-prometheus-key-file", "../../../test/key/ourdomain_server.key",
			},
			ProxyConfig: map[string]interface{}{
				// When the config sets envoy_prometheus_bind_addr and
				// PrometheusBackendPort, the Envoy configuration has a
				// "prometheus_backend" cluster.
				"envoy_prometheus_bind_addr": "0.0.0.0:9000",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "20100",
				PrometheusScrapePath:  "/scrape-path",
				PrometheusCAFile:      "../../../test/key/ourdomain.cer",
				PrometheusCertFile:    "../../../test/key/ourdomain_server.cer",
				PrometheusKeyFile:     "../../../test/key/ourdomain_server.key",
			},
		},
		{
			Name: "prometheus-metrics-tls-ca-path",
			Flags: []string{
				"-proxy-id", "test-proxy",
				"-prometheus-backend-port", "20100", "-prometheus-scrape-path", "/scrape-path",
				"-prometheus-ca-path", "../../../test/ca_path", "-prometheus-cert-file", "../../../test/key/ourdomain_server.cer",
				"-prometheus-key-file", "../../../test/key/ourdomain_server.key",
			},
			ProxyConfig: map[string]interface{}{
				// When the config sets envoy_prometheus_bind_addr and
				// PrometheusBackendPort, the Envoy configuration has a
				// "prometheus_backend" cluster.
				"envoy_prometheus_bind_addr": "0.0.0.0:9000",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "20100",
				PrometheusScrapePath:  "/scrape-path",
				PrometheusCAPath:      "../../../test/ca_path",
				PrometheusCertFile:    "../../../test/key/ourdomain_server.cer",
				PrometheusKeyFile:     "../../../test/key/ourdomain_server.key",
			},
		},
		{
			Name: "token-arg",
			Flags: []string{
				"-proxy-id", "test-proxy",
				"-token", "c9a52720-bf6c-4aa6-b8bc-66881a5ade95",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				Token:                 "c9a52720-bf6c-4aa6-b8bc-66881a5ade95",
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "token-env",
			Flags: []string{"-proxy-id", "test-proxy"},
			Env: []string{
				"MISO_HTTP_TOKEN=c9a52720-bf6c-4aa6-b8bc-66881a5ade95",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				Token:                 "c9a52720-bf6c-4aa6-b8bc-66881a5ade95",
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name: "token-file-arg",
			Flags: []string{
				"-proxy-id", "test-proxy",
				"-token-file", "@@TEMPDIR@@token.txt",
			},
			Files: map[string]string{
				"token.txt": "c9a52720-bf6c-4aa6-b8bc-66881a5ade95",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				Token:                 "c9a52720-bf6c-4aa6-b8bc-66881a5ade95",
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "token-file-env",
			Flags: []string{"-proxy-id", "test-proxy"},
			Env: []string{
				"MISO_HTTP_TOKEN_FILE=@@TEMPDIR@@token.txt",
			},
			Files: map[string]string{
				"token.txt": "c9a52720-bf6c-4aa6-b8bc-66881a5ade95",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				Token:                 "c9a52720-bf6c-4aa6-b8bc-66881a5ade95",
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name: "grpc-addr-flag",
			Flags: []string{
				"-proxy-id", "test-proxy",
				"-grpc-addr", "localhost:9999",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "9999",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "grpc-addr-env",
			Flags: []string{"-proxy-id", "test-proxy"},
			Env: []string{
				"MISO_GRPC_ADDR=localhost:9999",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "9999",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name: "grpc-addr-unix",
			Flags: []string{
				"-proxy-id", "test-proxy",
				"-grpc-addr", "unix:///var/run/consul.sock",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentSocket: "/var/run/consul.sock",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name: "grpc-addr-unix-with-tls",
			Flags: []string{
				"-proxy-id", "test-proxy",
				"-grpc-ca-file", "../../../test/ca/root.cer",
				"-grpc-addr", "unix:///var/run/consul.sock",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				GRPC: GRPC{
					AgentSocket: "/var/run/consul.sock",
					AgentTLS:    true,
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				AgentCAPEM:            `-----BEGIN CERTIFICATE-----\nMIIEuTCCA6GgAwIBAgIJAIewRMI8OnvTMA0GCSqGSIb3DQEBCwUAMIGYMQswCQYD\nVQQGEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAa\nBgNVBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UE\nAxMNdGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5j\nb20wIBcNMjYxMjEwMTcxMDE5WhgPMjEyNjExMTYxNzEwMTlaMIGYMQswCQYDVQQG\nEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAaBgNV\nBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UEAxMN\ndGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5jb20w\nggEiMA0GCSqGSIb3DQEBAQUAA4IBDwAwggEKAoIBAQDGuzokrg2mI4i3Guk1H/Wm\nlRSYfunYGAsIFnp4d1yWV70nnqLrxp23wnznNqqmEJ/PpUM/nwOwXH43nQ9nKNBo\nOxR3Qd6NGp8dEy2DY75RCS/hnrr5Wj6Bzq4a4A2LbEy1JgNVMCqrMXjw449AOBiT\nNwbFwVnNNEUVm3a8+fIePxwdxoWj80w1WHsLfJNd69EY2b27aatvEIR6IfMULZZS\ne+BTaNC4LsWGeXfdl3cHp3eZAfo7bedybDFNw9Ql7rFlohGsO7PBRzKEuPlnd9pq\nD9+kUghwdKIdF+iocsawaD7ezAh3/NUlJIMevuklS7sKt769lrrcWoNqiiq+eKyt\nAgMBAAGjggEAMIH9MB0GA1UdDgQWBBSj+es5+q9t57ZWSVUogWXJARu4lTCBzQYD\nVR0jBIHFMIHCgBSj+es5+q9t57ZWSVUogWXJARu4laGBnqSBmzCBmDELMAkGA1UE\nBhMCVVMxCzAJBgNVBAgTAkNBMRYwFAYDVQQHEw1TYW4gRnJhbmNpc2NvMRwwGgYD\nVQQKExNIYXNoaUNvcnAgVGVzdCBDZXJ0MQwwCgYDVQQLEwNEZXYxFjAUBgNVBAMT\nDXRlc3QuaW50ZXJuYWwxIDAeBgkqhkiG9w0BCQEWEXRlc3RAaW50ZXJuYWwuY29t\nggkAh7BEwjw6e9MwDAYDVR0TBAUwAwEB/zANBgkqhkiG9w0BAQsFAAOCAQEAmqMW\np6f4i1NbFF8ZHaYQ3mCY1occc43sVSqSYIOrPrgh17NHdOK9o+FObevVFenmpV1F\np7Yets+5ElUOU9jVJ+uiuIrZDVvxMR7g48GJ8O5q/G9NH5yMcbIq2Um7/M4gWR3c\nnsXdCVoNKI7IZ7yyvCbzb5T9NKok9n94W90/r5izJvtCEICXjzR8r2uAA4u7SRd/\n3/JT99CQlZukWbJxHG7X1VA4KOjViZ3rzo3Sz7LxUjEiis/JL3hC9PdiThhmJxQl\nI/FtgQ7HHdGnaxJEdUeNXeg91SHeGh1CQAXrAFav4m80SJVyPwGsuUNykIZYuzDj\n6tZqDUsa8vjzO/QRqA==\n-----END CERTIFICATE-----\n`,
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:     "xds-addr-config",
			Flags:    []string{"-proxy-id", "test-proxy"},
			XDSPorts: agent.GRPCPorts{Plaintext: 9999, TLS: 0},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "9999",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:     "grpc-tls-addr-config",
			Flags:    []string{"-proxy-id", "test-proxy"},
			XDSPorts: agent.GRPCPorts{Plaintext: 9997, TLS: 9998},
			WantErr:  "the gRPC connection to the agent uses TLS, but there is no CA to verify the agent",
		},
		{
			Name:         "deprecated-grpc-addr-config",
			Flags:        []string{"-proxy-id", "test-proxy"},
			XDSPorts:     agent.GRPCPorts{Plaintext: 9999, TLS: 0},
			AgentSelf110: true,
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "9999",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:     "access-log-path",
			Flags:    []string{"-proxy-id", "test-proxy", "-admin-access-log-path", "/some/path/access.log"},
			WantWarn: "-admin-access-log-path is deprecated",
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/some/path/access.log",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:    "missing-ca-file",
			Flags:   []string{"-proxy-id", "test-proxy", "-ca-file", "some/path"},
			WantErr: "Error loading CA File: open some/path: no such file or directory",
		},
		{
			Name:      "existing-ca-file",
			TLSServer: true,
			Flags:     []string{"-proxy-id", "test-proxy", "-grpc-ca-file", "../../../test/ca/root.cer"},
			Env:       []string{"MISO_GRPC_ADDR=https://127.0.0.1:8502"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
					AgentTLS:     true,
				},
				AgentCAPEM:            `-----BEGIN CERTIFICATE-----\nMIIEuTCCA6GgAwIBAgIJAIewRMI8OnvTMA0GCSqGSIb3DQEBCwUAMIGYMQswCQYD\nVQQGEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAa\nBgNVBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UE\nAxMNdGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5j\nb20wIBcNMjYxMjEwMTcxMDE5WhgPMjEyNjExMTYxNzEwMTlaMIGYMQswCQYDVQQG\nEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAaBgNV\nBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UEAxMN\ndGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5jb20w\nggEiMA0GCSqGSIb3DQEBAQUAA4IBDwAwggEKAoIBAQDGuzokrg2mI4i3Guk1H/Wm\nlRSYfunYGAsIFnp4d1yWV70nnqLrxp23wnznNqqmEJ/PpUM/nwOwXH43nQ9nKNBo\nOxR3Qd6NGp8dEy2DY75RCS/hnrr5Wj6Bzq4a4A2LbEy1JgNVMCqrMXjw449AOBiT\nNwbFwVnNNEUVm3a8+fIePxwdxoWj80w1WHsLfJNd69EY2b27aatvEIR6IfMULZZS\ne+BTaNC4LsWGeXfdl3cHp3eZAfo7bedybDFNw9Ql7rFlohGsO7PBRzKEuPlnd9pq\nD9+kUghwdKIdF+iocsawaD7ezAh3/NUlJIMevuklS7sKt769lrrcWoNqiiq+eKyt\nAgMBAAGjggEAMIH9MB0GA1UdDgQWBBSj+es5+q9t57ZWSVUogWXJARu4lTCBzQYD\nVR0jBIHFMIHCgBSj+es5+q9t57ZWSVUogWXJARu4laGBnqSBmzCBmDELMAkGA1UE\nBhMCVVMxCzAJBgNVBAgTAkNBMRYwFAYDVQQHEw1TYW4gRnJhbmNpc2NvMRwwGgYD\nVQQKExNIYXNoaUNvcnAgVGVzdCBDZXJ0MQwwCgYDVQQLEwNEZXYxFjAUBgNVBAMT\nDXRlc3QuaW50ZXJuYWwxIDAeBgkqhkiG9w0BCQEWEXRlc3RAaW50ZXJuYWwuY29t\nggkAh7BEwjw6e9MwDAYDVR0TBAUwAwEB/zANBgkqhkiG9w0BAQsFAAOCAQEAmqMW\np6f4i1NbFF8ZHaYQ3mCY1occc43sVSqSYIOrPrgh17NHdOK9o+FObevVFenmpV1F\np7Yets+5ElUOU9jVJ+uiuIrZDVvxMR7g48GJ8O5q/G9NH5yMcbIq2Um7/M4gWR3c\nnsXdCVoNKI7IZ7yyvCbzb5T9NKok9n94W90/r5izJvtCEICXjzR8r2uAA4u7SRd/\n3/JT99CQlZukWbJxHG7X1VA4KOjViZ3rzo3Sz7LxUjEiis/JL3hC9PdiThhmJxQl\nI/FtgQ7HHdGnaxJEdUeNXeg91SHeGh1CQAXrAFav4m80SJVyPwGsuUNykIZYuzDj\n6tZqDUsa8vjzO/QRqA==\n-----END CERTIFICATE-----\n`,
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:    "missing-ca-path",
			Flags:   []string{"-proxy-id", "test-proxy", "-ca-path", "some/path"},
			WantErr: "lstat some/path: no such file or directory",
		},
		{
			Name:      "existing-ca-path",
			TLSServer: true,
			Flags:     []string{"-proxy-id", "test-proxy", "-grpc-ca-path", "../../../test/ca_path/"},
			Env:       []string{"MISO_GRPC_ADDR=https://127.0.0.1:8502"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
					AgentTLS:     true,
				},
				AgentCAPEM:            `-----BEGIN CERTIFICATE-----\nMIIFADCCAuqgAwIBAgIBATALBgkqhkiG9w0BAQswEzERMA8GA1UEAxMIQ2VydEF1\ndGgwHhcNMTUwNTExMjI0NjQzWhcNMjUwNTExMjI0NjU0WjATMREwDwYDVQQDEwhD\nZXJ0QXV0aDCCAiIwDQYJKoZIhvcNAQEBBQADggIPADCCAgoCggIBALcMByyynHsA\n+K4PJwo5+XHygaEZAhPGvHiKQK2Cbc9NDm0ZTzx0rA/dRTZlvouhDyzcJHm+6R1F\nj6zQv7iaSC3qQtJiPnPsfZ+/0XhFZ3fQWMnfDiGbZpF1kJF01ofB6vnsuocFC0zG\naGC+SZiLAzs+QMP3Bebw1elCBIeoN+8NWnRYmLsYIaYGJGBSbNo/lCpLTuinofUn\nL3ehWEGv1INwpHnSVeN0Ml2GFe23d7PUlj/wNIHgUdpUR+KEJxIP3klwtsI3QpSH\nc4VjWdf4aIcka6K3IFuw+K0PUh3xAAPnMpAQOtCZk0AhF5rlvUbevC6jADxpKxLp\nOONmvCTer4LtyNURAoBH52vbK0r/DNcTpPEFV0IP66nXUFgkk0mRKsu8HTb4IOkC\nX3K4mp18EiWUUtrHZAnNct0iIniDBqKK0yhSNhztG6VakVt/1WdQY9Ey3mNtxN1O\nthqWFKdpKUzPKYC3P6PfVpiE7+VbWTLLXba+8BPe8BxWPsVkjJqGSGnCte4COusz\nM8/7bbTgifwJfsepwFtZG53tvwjWlO46Exl30VoDNTaIGvs1fO0GqJlh2A7FN5F2\nS1rS5VYHtPK8QdmUSvyq+7JDBc1HNT5I2zsIQbNcLwDTZ5EsbU6QR7NHDJKxjv/w\nbs3eTXJSSNcFD74wRU10pXjgE5wOFu9TAgMBAAGjYzBhMA4GA1UdDwEB/wQEAwIA\nBjAPBgNVHRMBAf8EBTADAQH/MB0GA1UdDgQWBBQHazgZ3Puiuc6K2LzgcX5b6fAC\nPzAfBgNVHSMEGDAWgBQHazgZ3Puiuc6K2LzgcX5b6fACPzALBgkqhkiG9w0BAQsD\nggIBAEmeNrSUhpHg1I8dtfqu9hCU/6IZThjtcFA+QcPkkMa+Z1k0SOtsgW8MdlcA\ngCf5g5yQZ0DdpWM9nDB6xDIhQdccm91idHgf8wmpEHUj0an4uyn2ESCt8eqrAWf7\nAClYORCASTYfguJCxcfvwtI1uqaOeCxSOdmFay79UVitVsWeonbCRGsVgBDifJxw\nG2oCQqoYAmXPM4J6syk5GHhB1O9MMq+g1+hOx9s+XHyTui9FL4V+IUO1ygVqEQB5\nPSiRBvcIsajSGVao+vK0gf2XfcXzqr3y3NhBky9rFMp1g+ykb2yWekV4WiROJlCj\nTsWwWZDRyjiGahDbho/XW8JciouHZhJdjhmO31rqW3HdFviCTdXMiGk3GQIzz/Jg\nP+enOaHXoY9lcxzDvY9z1BysWBgNvNrMnVge/fLP9o+a0a0PRIIVl8T0Ef3zeg1O\nCLCSy/1Vae5Tx63ZTFvGFdOSusYkG9rlAUHXZE364JRCKzM9Bz0bM+t+LaO0MaEb\nYoxcXEPU+gB2IvmARpInN3oHexR6ekuYHVTRGdWrdmuHFzc7eFwygRqTFdoCCU+G\nQZEkd+lOEyv0zvQqYg+Jp0AEGz2B2zB53uBVECtn0EqrSdPtRzUBSByXVs6QhSXn\neVmy+z3U3MecP63X6oSPXekqSyZFuegXpNNuHkjNoL4ep2ix\n-----END CERTIFICATE-----\n-----BEGIN CERTIFICATE-----\nMIIEuTCCA6GgAwIBAgIJAIewRMI8OnvTMA0GCSqGSIb3DQEBCwUAMIGYMQswCQYD\nVQQGEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAa\nBgNVBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UE\nAxMNdGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5j\nb20wIBcNMjYxMjEwMTcxMDE5WhgPMjEyNjExMTYxNzEwMTlaMIGYMQswCQYDVQQG\nEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAaBgNV\nBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UEAxMN\ndGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5jb20w\nggEiMA0GCSqGSIb3DQEBAQUAA4IBDwAwggEKAoIBAQDGuzokrg2mI4i3Guk1H/Wm\nlRSYfunYGAsIFnp4d1yWV70nnqLrxp23wnznNqqmEJ/PpUM/nwOwXH43nQ9nKNBo\nOxR3Qd6NGp8dEy2DY75RCS/hnrr5Wj6Bzq4a4A2LbEy1JgNVMCqrMXjw449AOBiT\nNwbFwVnNNEUVm3a8+fIePxwdxoWj80w1WHsLfJNd69EY2b27aatvEIR6IfMULZZS\ne+BTaNC4LsWGeXfdl3cHp3eZAfo7bedybDFNw9Ql7rFlohGsO7PBRzKEuPlnd9pq\nD9+kUghwdKIdF+iocsawaD7ezAh3/NUlJIMevuklS7sKt769lrrcWoNqiiq+eKyt\nAgMBAAGjggEAMIH9MB0GA1UdDgQWBBSj+es5+q9t57ZWSVUogWXJARu4lTCBzQYD\nVR0jBIHFMIHCgBSj+es5+q9t57ZWSVUogWXJARu4laGBnqSBmzCBmDELMAkGA1UE\nBhMCVVMxCzAJBgNVBAgTAkNBMRYwFAYDVQQHEw1TYW4gRnJhbmNpc2NvMRwwGgYD\nVQQKExNIYXNoaUNvcnAgVGVzdCBDZXJ0MQwwCgYDVQQLEwNEZXYxFjAUBgNVBAMT\nDXRlc3QuaW50ZXJuYWwxIDAeBgkqhkiG9w0BCQEWEXRlc3RAaW50ZXJuYWwuY29t\nggkAh7BEwjw6e9MwDAYDVR0TBAUwAwEB/zANBgkqhkiG9w0BAQsFAAOCAQEAmqMW\np6f4i1NbFF8ZHaYQ3mCY1occc43sVSqSYIOrPrgh17NHdOK9o+FObevVFenmpV1F\np7Yets+5ElUOU9jVJ+uiuIrZDVvxMR7g48GJ8O5q/G9NH5yMcbIq2Um7/M4gWR3c\nnsXdCVoNKI7IZ7yyvCbzb5T9NKok9n94W90/r5izJvtCEICXjzR8r2uAA4u7SRd/\n3/JT99CQlZukWbJxHG7X1VA4KOjViZ3rzo3Sz7LxUjEiis/JL3hC9PdiThhmJxQl\nI/FtgQ7HHdGnaxJEdUeNXeg91SHeGh1CQAXrAFav4m80SJVyPwGsuUNykIZYuzDj\n6tZqDUsa8vjzO/QRqA==\n-----END CERTIFICATE-----\n`,
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "custom-bootstrap",
			Flags: []string{"-proxy-id", "test-proxy"},
			ProxyConfig: map[string]interface{}{
				// Add a fully custom bootstrap template. The Envoy config can be
				// incorrect. The test examines only that the template gets the
				// variables.
				"envoy_bootstrap_json_tpl": `
				{
					"admin": {
						"access_log_path": "/dev/null",
						"address": {
							"socket_address": {
								"address": "{{ .AdminBindAddress }}",
								"port_value": {{ .AdminBindPort }}
							}
						}
					},
					"node": {
						"cluster": "{{ .ProxyCluster }}",
						"id": "{{ .ProxyID }}"
					},
					"custom_field": "foo"
				}`,
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "extra_-single",
			Flags: []string{"-proxy-id", "test-proxy"},
			ProxyConfig: map[string]interface{}{
				// Add custom sections with template variables. The config syntax
				// is not correct. The test examines only the effect of the sections.
				"envoy_extra_static_clusters_json": `
				{
					"name": "fake_cluster_1"
				}`,
				"envoy_extra_static_listeners_json": `
				{
					"name": "fake_listener_1"
				}`,
				"envoy_extra_stats_sinks_json": `
				{
					"name": "fake_sink_1"
				}`,
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "extra_-multiple",
			Flags: []string{"-proxy-id", "test-proxy"},
			ProxyConfig: map[string]interface{}{
				// Add custom sections with template variables. The config syntax
				// is not correct. The test examines only the effect of the sections.
				"envoy_extra_static_clusters_json": `
				{
					"name": "fake_cluster_1"
				},
				{
					"name": "fake_cluster_2"
				}`,
				"envoy_extra_static_listeners_json": `
				{
					"name": "fake_listener_1"
				},{
					"name": "fake_listener_2"
				}`,
				"envoy_extra_stats_sinks_json": `
				{
					"name": "fake_sink_1"
				} , { "name": "fake_sink_2" }`,
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "stats-config-override",
			Flags: []string{"-proxy-id", "test-proxy"},
			ProxyConfig: map[string]interface{}{
				// Add custom sections with template variables. The config syntax
				// is not correct. The test examines only the effect of the sections.
				"envoy_stats_config_json": `
				{
					"name": "fake_config"
				}`,
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "zipkin-tracing-config",
			Flags: []string{"-proxy-id", "test-proxy"},
			ProxyConfig: map[string]interface{}{
				// Add custom sections with template variables. The config syntax
				// is not correct. The test examines only the effect of the sections.
				"envoy_tracing_json": `{
					"http": {
						"name": "envoy.zipkin",
						"config": {
							"collector_cluster": "zipkin",
							"collector_endpoint": "/api/v1/spans"
						}
					}
				}`,
				// Need to setup the cluster to send that too as well
				"envoy_extra_static_clusters_json": `{
					"name": "zipkin",
					"type": "STRICT_DNS",
					"connect_timeout": "5s",
					"load_assignment": {
						"cluster_name": "zipkin",
						"endpoints": [
							{
								"lb_endpoints": [
									{
										"endpoint": {
											"address": {
												"socket_address": {
													"address": "zipkin.service.miso",
													"port_value": 9411
												}
											}
										}
									}
								]
							}
						]
					}
				}`,
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "MISO_HTTP_ADDR-with-https-scheme-does-not-affect-grpc-tls",
			Flags: []string{"-proxy-id", "test-proxy", "-ca-file", "../../../test/ca/root.cer"},
			Env:   []string{"MISO_HTTP_ADDR=https://127.0.0.1:8500"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
					AgentTLS:     false,
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "MISO_GRPC_ADDR-with-https-scheme-enables-tls",
			Flags: []string{"-proxy-id", "test-proxy", "-ca-file", "../../../test/ca/root.cer"},
			Env:   []string{"MISO_GRPC_ADDR=https://127.0.0.1:8502"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
					AgentTLS:     true,
				},
				AgentCAPEM:            `-----BEGIN CERTIFICATE-----\nMIIEuTCCA6GgAwIBAgIJAIewRMI8OnvTMA0GCSqGSIb3DQEBCwUAMIGYMQswCQYD\nVQQGEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAa\nBgNVBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UE\nAxMNdGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5j\nb20wIBcNMjYxMjEwMTcxMDE5WhgPMjEyNjExMTYxNzEwMTlaMIGYMQswCQYDVQQG\nEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAaBgNV\nBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UEAxMN\ndGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5jb20w\nggEiMA0GCSqGSIb3DQEBAQUAA4IBDwAwggEKAoIBAQDGuzokrg2mI4i3Guk1H/Wm\nlRSYfunYGAsIFnp4d1yWV70nnqLrxp23wnznNqqmEJ/PpUM/nwOwXH43nQ9nKNBo\nOxR3Qd6NGp8dEy2DY75RCS/hnrr5Wj6Bzq4a4A2LbEy1JgNVMCqrMXjw449AOBiT\nNwbFwVnNNEUVm3a8+fIePxwdxoWj80w1WHsLfJNd69EY2b27aatvEIR6IfMULZZS\ne+BTaNC4LsWGeXfdl3cHp3eZAfo7bedybDFNw9Ql7rFlohGsO7PBRzKEuPlnd9pq\nD9+kUghwdKIdF+iocsawaD7ezAh3/NUlJIMevuklS7sKt769lrrcWoNqiiq+eKyt\nAgMBAAGjggEAMIH9MB0GA1UdDgQWBBSj+es5+q9t57ZWSVUogWXJARu4lTCBzQYD\nVR0jBIHFMIHCgBSj+es5+q9t57ZWSVUogWXJARu4laGBnqSBmzCBmDELMAkGA1UE\nBhMCVVMxCzAJBgNVBAgTAkNBMRYwFAYDVQQHEw1TYW4gRnJhbmNpc2NvMRwwGgYD\nVQQKExNIYXNoaUNvcnAgVGVzdCBDZXJ0MQwwCgYDVQQLEwNEZXYxFjAUBgNVBAMT\nDXRlc3QuaW50ZXJuYWwxIDAeBgkqhkiG9w0BCQEWEXRlc3RAaW50ZXJuYWwuY29t\nggkAh7BEwjw6e9MwDAYDVR0TBAUwAwEB/zANBgkqhkiG9w0BAQsFAAOCAQEAmqMW\np6f4i1NbFF8ZHaYQ3mCY1occc43sVSqSYIOrPrgh17NHdOK9o+FObevVFenmpV1F\np7Yets+5ElUOU9jVJ+uiuIrZDVvxMR7g48GJ8O5q/G9NH5yMcbIq2Um7/M4gWR3c\nnsXdCVoNKI7IZ7yyvCbzb5T9NKok9n94W90/r5izJvtCEICXjzR8r2uAA4u7SRd/\n3/JT99CQlZukWbJxHG7X1VA4KOjViZ3rzo3Sz7LxUjEiis/JL3hC9PdiThhmJxQl\nI/FtgQ7HHdGnaxJEdUeNXeg91SHeGh1CQAXrAFav4m80SJVyPwGsuUNykIZYuzDj\n6tZqDUsa8vjzO/QRqA==\n-----END CERTIFICATE-----\n`,
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "both-MISO_HTTP_ADDR-TLS-and-MISO_GRPC_ADDR-PLAIN-is-plain",
			Flags: []string{"-proxy-id", "test-proxy", "-ca-file", "../../../test/ca/root.cer"},
			Env: []string{
				"MISO_HTTP_ADDR=https://127.0.0.1:8500",
				"MISO_GRPC_ADDR=http://127.0.0.1:8502",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
					AgentTLS:     false,
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "both-MISO_HTTP_ADDR-PLAIN-and-MISO_GRPC_ADDR-TLS-is-tls",
			Flags: []string{"-proxy-id", "test-proxy", "-ca-file", "../../../test/ca/root.cer"},
			Env: []string{
				"MISO_HTTP_ADDR=http://127.0.0.1:8500",
				"MISO_GRPC_ADDR=https://127.0.0.1:8502",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				// The command resolves the IP address. The result can be different
				// on a different host. So the test can fail there.
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
					AgentTLS:     true,
				},
				AgentCAPEM:            `-----BEGIN CERTIFICATE-----\nMIIEuTCCA6GgAwIBAgIJAIewRMI8OnvTMA0GCSqGSIb3DQEBCwUAMIGYMQswCQYD\nVQQGEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAa\nBgNVBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UE\nAxMNdGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5j\nb20wIBcNMjYxMjEwMTcxMDE5WhgPMjEyNjExMTYxNzEwMTlaMIGYMQswCQYDVQQG\nEwJVUzELMAkGA1UECBMCQ0ExFjAUBgNVBAcTDVNhbiBGcmFuY2lzY28xHDAaBgNV\nBAoTE0hhc2hpQ29ycCBUZXN0IENlcnQxDDAKBgNVBAsTA0RldjEWMBQGA1UEAxMN\ndGVzdC5pbnRlcm5hbDEgMB4GCSqGSIb3DQEJARYRdGVzdEBpbnRlcm5hbC5jb20w\nggEiMA0GCSqGSIb3DQEBAQUAA4IBDwAwggEKAoIBAQDGuzokrg2mI4i3Guk1H/Wm\nlRSYfunYGAsIFnp4d1yWV70nnqLrxp23wnznNqqmEJ/PpUM/nwOwXH43nQ9nKNBo\nOxR3Qd6NGp8dEy2DY75RCS/hnrr5Wj6Bzq4a4A2LbEy1JgNVMCqrMXjw449AOBiT\nNwbFwVnNNEUVm3a8+fIePxwdxoWj80w1WHsLfJNd69EY2b27aatvEIR6IfMULZZS\ne+BTaNC4LsWGeXfdl3cHp3eZAfo7bedybDFNw9Ql7rFlohGsO7PBRzKEuPlnd9pq\nD9+kUghwdKIdF+iocsawaD7ezAh3/NUlJIMevuklS7sKt769lrrcWoNqiiq+eKyt\nAgMBAAGjggEAMIH9MB0GA1UdDgQWBBSj+es5+q9t57ZWSVUogWXJARu4lTCBzQYD\nVR0jBIHFMIHCgBSj+es5+q9t57ZWSVUogWXJARu4laGBnqSBmzCBmDELMAkGA1UE\nBhMCVVMxCzAJBgNVBAgTAkNBMRYwFAYDVQQHEw1TYW4gRnJhbmNpc2NvMRwwGgYD\nVQQKExNIYXNoaUNvcnAgVGVzdCBDZXJ0MQwwCgYDVQQLEwNEZXYxFjAUBgNVBAMT\nDXRlc3QuaW50ZXJuYWwxIDAeBgkqhkiG9w0BCQEWEXRlc3RAaW50ZXJuYWwuY29t\nggkAh7BEwjw6e9MwDAYDVR0TBAUwAwEB/zANBgkqhkiG9w0BAQsFAAOCAQEAmqMW\np6f4i1NbFF8ZHaYQ3mCY1occc43sVSqSYIOrPrgh17NHdOK9o+FObevVFenmpV1F\np7Yets+5ElUOU9jVJ+uiuIrZDVvxMR7g48GJ8O5q/G9NH5yMcbIq2Um7/M4gWR3c\nnsXdCVoNKI7IZ7yyvCbzb5T9NKok9n94W90/r5izJvtCEICXjzR8r2uAA4u7SRd/\n3/JT99CQlZukWbJxHG7X1VA4KOjViZ3rzo3Sz7LxUjEiis/JL3hC9PdiThhmJxQl\nI/FtgQ7HHdGnaxJEdUeNXeg91SHeGh1CQAXrAFav4m80SJVyPwGsuUNykIZYuzDj\n6tZqDUsa8vjzO/QRqA==\n-----END CERTIFICATE-----\n`,
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "ingress-gateway",
			Flags: []string{"-proxy-id", "ingress-gateway-1", "-gateway", "ingress"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster:       "ingress-gateway",
				ProxyID:            "ingress-gateway-1",
				ProxySourceService: "ingress-gateway",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "ingress-gateway-nodemeta",
			Flags: []string{"-proxy-id", "ingress-gateway-1", "-node-name", "test-node"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "ingress-gateway-1",
				ProxyID:      "ingress-gateway-1",
				NodeName:     "test-node",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name: "envoy-readiness-probe",
			Flags: []string{
				"-proxy-id", "test-proxy",
				"-envoy-ready-bind-address", "127.0.0.1", "-envoy-ready-bind-port", "21000",
			},
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "",
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "ingress-gateway-address-specified",
			Flags: []string{"-proxy-id", "ingress-gateway", "-gateway", "ingress", "-address", "1.2.3.4:7777"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster:       "ingress-gateway",
				ProxyID:            "ingress-gateway",
				ProxySourceService: "ingress-gateway",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "ingress-gateway-register-with-service-without-proxy-id",
			Flags: []string{"-gateway", "ingress", "-register", "-service", "my-gateway", "-address", "127.0.0.1:7777"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster:       "my-gateway",
				ProxyID:            "my-gateway",
				ProxySourceService: "my-gateway",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "ingress-gateway-register-with-service-and-proxy-id",
			Flags: []string{"-gateway", "ingress", "-register", "-service", "my-gateway", "-proxy-id", "my-gateway-123", "-address", "127.0.0.1:7777"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster:       "my-gateway",
				ProxyID:            "my-gateway-123",
				ProxySourceService: "my-gateway",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "ingress-gateway-no-auto-register",
			Flags: []string{"-gateway", "ingress", "-address", "127.0.0.1:7777"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster:       "ingress-gateway",
				ProxyID:            "ingress-gateway",
				ProxySourceService: "ingress-gateway",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:  "access-logs-enabled",
			Flags: []string{"-proxy-id", "test-proxy"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster:       "test-proxy",
				ProxyID:            "test-proxy",
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "",
				PrometheusScrapePath:  "/metrics",
			},
			ProxyDefaults: api.ProxyConfigEntry{
				AccessLogs: &api.AccessLogsConfig{
					Enabled: true,
				},
			},
		},
		{
			Name:  "access-logs-enabled-custom",
			Flags: []string{"-proxy-id", "test-proxy"},
			WantArgs: BootstrapTplArgs{
				ProxyCluster:       "test-proxy",
				ProxyID:            "test-proxy",
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502",
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "",
				PrometheusScrapePath:  "/metrics",
			},
			ProxyDefaults: api.ProxyConfigEntry{
				AccessLogs: &api.AccessLogsConfig{
					Enabled:             true,
					DisableListenerLogs: true, // This has no effect here.
					Type:                api.FileLogSinkType,
					Path:                "/var/log/consul.log",
					TextFormat:          "MY START TIME %START_TIME%",
				},
			},
		},
		{
			Name:       "acl-enabled-but-no-token",
			Flags:      []string{"-proxy-id", "test-proxy"},
			ACLEnabled: true,
			WantWarn:   "No ACL token was provided to Envoy.",
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "",
				PrometheusScrapePath:  "/metrics",
			},
		},
		{
			Name:       "acl-enabled-and-token",
			Flags:      []string{"-proxy-id", "test-proxy", "-token", "foo"},
			ACLEnabled: true,
			WantArgs: BootstrapTplArgs{
				ProxyCluster: "test-proxy",
				ProxyID:      "test-proxy",
				// The test does not know this value before the lookup. So it is
				// empty in the first args call that this test examines.
				ProxySourceService: "",
				GRPC: GRPC{
					AgentAddress: "127.0.0.1",
					AgentPort:    "8502", // Note this is the gRPC port
				},
				AdminAccessLogPath:    "/dev/null",
				AdminBindAddress:      "127.0.0.1",
				AdminBindPort:         "19000",
				Token:                 "foo",
				LocalAgentClusterName: xds.LocalAgentClusterName,
				PrometheusBackendPort: "",
				PrometheusScrapePath:  "/metrics",
			},
		},
	}

	cases = slices.Concat(cases, enterpriseGenerateConfigTestCases())

	copyAndReplaceAll := func(s []string, old, new string) []string {
		out := make([]string, len(s))
		for i, v := range s {
			out[i] = strings.ReplaceAll(v, old, new)
		}
		return out
	}

	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			testDir := testutil.TempDir(t, "envoytest")

			if len(tc.Files) > 0 {
				for fn, fv := range tc.Files {
					fullname := filepath.Join(testDir, fn)
					require.NoError(t, os.WriteFile(fullname, []byte(fv), 0o600))
				}
			}

			// Default the ports
			if tc.XDSPorts.TLS == 0 && tc.XDSPorts.Plaintext == 0 {
				tc.XDSPorts.Plaintext = 8502
			}

			// Run a mock agent API. It always returns the proxy config of the
			// test case.
			var srv *httptest.Server
			if tc.TLSServer {
				srv = httptest.NewTLSServer(testMockAgent(&tc))
			} else {
				srv = httptest.NewServer(testMockAgent(&tc))
			}
			defer srv.Close()

			testDirPrefix := testDir + string(filepath.Separator)
			myEnv := copyAndReplaceAll(tc.Env, "@@TEMPDIR@@", testDirPrefix)
			defer testSetAndResetEnv(t, myEnv)()

			client, err := api.NewClient(&api.Config{Address: srv.URL, TLSConfig: api.TLSConfig{InsecureSkipVerify: true}})
			require.NoError(t, err)

			ui := cli.NewMockUi()
			c := New(ui)
			// explicitly set the client to one which can connect to the httptest.Server
			c.client = client

			c.dialer = nopDialer{}

			// Run the command
			myFlags := copyAndReplaceAll(tc.Flags, "@@TEMPDIR@@", testDirPrefix)
			args := append([]string{"-bootstrap"}, myFlags...)

			require.NoError(t, c.flags.Parse(args))
			code := c.run(c.flags.Args())
			switch {
			case tc.WantErr != "":
				require.Equal(t, 1, code, ui.ErrorWriter.String())
				require.Contains(t, ui.ErrorWriter.String(), tc.WantErr)
				return
			case tc.WantWarn != "":
				require.Equal(t, 0, code, ui.ErrorWriter.String())
				require.Contains(t, ui.ErrorWriter.String(), tc.WantWarn)
			default:
				require.Equal(t, 0, code, ui.ErrorWriter.String())
				require.Empty(t, ui.ErrorWriter.String())
			}

			// Verify we handled the env and flags right first to get correct template
			// args.
			got, err := c.templateArgs()
			require.NoError(t, err) // The error cases returned above.
			require.Equal(t, &tc.WantArgs, got)

			actual := ui.OutputWriter.Bytes()

			// The args are correct. Now examine the output.
			golden := filepath.Join("testdata", tc.Name+".golden")
			if *update {
				require.NoError(t, os.WriteFile(golden, actual, 0o644)) //nolint:gosec // G306: the golden files are test data in the repository.
			}

			expected, err := os.ReadFile(golden) //nolint:gosec // G304: the path is a golden file of the test.
			require.NoError(t, err)
			require.Equal(t, string(expected), string(actual))
		})
	}
}

func TestEnvoy_GatewayRegistration(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	client := a.Client()

	tt := []struct {
		name    string
		args    []string
		kind    api.ServiceKind
		id      string
		service string
	}{
		{
			name: "register gateway with proxy-id and name",
			args: []string{
				"-http-addr=" + a.HTTPAddr(),
				"-register",
				"-bootstrap",
				"-gateway", "ingress",
				"-service", "us-ingress",
				"-proxy-id", "us-ingress-1",
			},
			kind:    api.ServiceKindIngressGateway,
			id:      "us-ingress-1",
			service: "us-ingress",
		},
		{
			name: "register gateway without proxy-id with name",
			args: []string{
				"-http-addr=" + a.HTTPAddr(),
				"-register",
				"-bootstrap",
				"-gateway", "ingress",
				"-service", "us-ingress",
			},
			kind:    api.ServiceKindIngressGateway,
			id:      "us-ingress",
			service: "us-ingress",
		},
		{
			name: "register gateway without proxy-id and without name",
			args: []string{
				"-http-addr=" + a.HTTPAddr(),
				"-register",
				"-bootstrap",
				"-gateway", "ingress",
			},
			kind:    api.ServiceKindIngressGateway,
			id:      "ingress-gateway",
			service: "ingress-gateway",
		},
		{
			name: "register gateway with proxy-id without name",
			args: []string{
				"-http-addr=" + a.HTTPAddr(),
				"-register",
				"-bootstrap",
				"-gateway", "ingress",
				"-proxy-id", "us-ingress-1",
			},
			kind:    api.ServiceKindIngressGateway,
			id:      "us-ingress-1",
			service: "ingress-gateway",
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			ui := cli.NewMockUi()
			c := New(ui)

			code := c.Run(tc.args)
			if code != 0 {
				t.Fatalf("bad exit code: %d. %#v", code, ui.ErrorWriter.String())
			}

			data, _, err := client.Agent().Service(tc.id, nil)
			assert.NoError(t, err)

			assert.NotNil(t, data)
			assert.Equal(t, tc.kind, data.Kind)
			assert.Equal(t, tc.id, data.ID)
			assert.Equal(t, tc.service, data.Service)
			assert.Equal(t, defaultGatewayPort, data.Port)
		})
	}
}

// TestEnvoy_GatewayRegistrationSidecarLocality checks that the gateway
// registration gets the locality of the sidecar proxy that the command finds
// from -sidecar-for. An old fault lost this locality.
func TestEnvoy_GatewayRegistrationSidecarLocality(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	client := a.Client()

	locality := &api.Locality{Region: "us-east-1", Zone: "us-east-1a"}
	require.NoError(t, client.Agent().ServiceRegister(&api.AgentServiceRegistration{
		Kind: api.ServiceKindConnectProxy,
		ID:   "web-sidecar-proxy",
		Name: "web-sidecar-proxy",
		Port: 21000,
		Proxy: &api.AgentServiceConnectProxyConfig{
			DestinationServiceName: "web",
			DestinationServiceID:   "web",
		},
		Locality: locality,
	}))

	ui := cli.NewMockUi()
	c := New(ui)
	code := c.Run([]string{
		"-http-addr=" + a.HTTPAddr(),
		"-register",
		"-bootstrap",
		"-gateway", "mesh",
		"-sidecar-for", "web",
	})
	require.Equal(t, 0, code, ui.ErrorWriter.String())

	svc, _, err := client.Agent().Service("web-sidecar-proxy", nil)
	require.NoError(t, err)
	require.Equal(t, api.ServiceKindMeshGateway, svc.Kind)
	require.Equal(t, locality, svc.Locality)
}

func TestEnvoy_proxyRegistration(t *testing.T) {
	t.Parallel()

	type args struct {
		svcForProxy api.AgentService
		cmdFn       func(*cmd)
	}

	cases := []struct {
		name   string
		args   args
		testFn func(*testing.T, args, *api.AgentServiceRegistration)
	}{
		{
			"locality is inherited from proxied service if configured and using sidecarFor",
			args{
				svcForProxy: api.AgentService{
					ID: "my-svc",
					Locality: &api.Locality{
						Region: "us-east-1",
						Zone:   "us-east-1a",
					},
				},
				cmdFn: func(c *cmd) {
					c.sidecarFor = "my-svc"
				},
			},
			func(t *testing.T, args args, r *api.AgentServiceRegistration) {
				assert.NotNil(t, r.Locality)
				assert.Equal(t, args.svcForProxy.Locality, r.Locality)
			},
		},
		{
			"locality is not inherited if not using sidecarFor",
			args{
				svcForProxy: api.AgentService{
					ID: "my-svc",
					Locality: &api.Locality{
						Region: "us-east-1",
						Zone:   "us-east-1a",
					},
				},
			},
			func(t *testing.T, _ args, r *api.AgentServiceRegistration) {
				assert.Nil(t, r.Locality)
			},
		},
		{
			"locality is not set if not configured for proxied service",
			args{
				svcForProxy: api.AgentService{},
				cmdFn: func(c *cmd) {
					c.sidecarFor = "my-svc"
				},
			},
			func(t *testing.T, _ args, r *api.AgentServiceRegistration) {
				assert.Nil(t, r.Locality)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ui := cli.NewMockUi()
			c := New(ui)

			if tc.args.cmdFn != nil {
				tc.args.cmdFn(c)
			}

			result, err := c.proxyRegistration(&tc.args.svcForProxy)
			assert.NoError(t, err)
			tc.testFn(t, tc.args, result)
		})
	}
}

// testMockAgent combines testMockAgentProxyConfig and testMockAgentSelf,
// routing /agent/service/... requests to testMockAgentProxyConfig,
// routing /catalog/node-services/... requests to testMockCatalogNodeServiceList
// routing /agent/self requests to testMockAgentSelf.
// nopDialer is a contextDialer that opens no connection and gives no error.
type nopDialer struct{}

func (nopDialer) DialContext(_ context.Context, _, _ string) (net.Conn, error) {
	return nil, nil
}

func testMockAgent(tc *generateConfigTestCase) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/agent/services"):
			testMockAgentGatewayConfig(tc.NamespacesEnabled)(w, r)
		case strings.Contains(r.URL.Path, "/agent/service"):
			testMockAgentProxyConfig(tc.ProxyConfig, tc.NamespacesEnabled)(w, r)
		case strings.Contains(r.URL.Path, "/agent/self"):
			testMockAgentSelf(tc.XDSPorts, tc.AgentSelf110, tc.GRPCDisabled)(w, r)
		case strings.Contains(r.URL.Path, "/catalog/node-services"):
			testMockCatalogNodeServiceList()(w, r)
		case strings.Contains(r.URL.Path, "/config/proxy-defaults/global"):
			testMockConfigProxyDefaults(&tc.ProxyDefaults)(w, r)
		case strings.Contains(r.URL.Path, "/acl/token/self"):
			testMockTokenReadSelf(tc.ACLEnabled, tc.Flags)(w, r)
		default:
			http.NotFound(w, r)
		}
	}
}

func testMockAgentGatewayConfig(namespacesEnabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Get the proxy-id from the end of the URL. The mock does not
		// examine the format.
		params := r.URL.Query()
		filter := params["filter"][0]

		var kind api.ServiceKind
		switch {
		case strings.Contains(filter, string(api.ServiceKindTerminatingGateway)):
			kind = api.ServiceKindTerminatingGateway
		case strings.Contains(filter, string(api.ServiceKindIngressGateway)):
			kind = api.ServiceKindIngressGateway
		}

		svc := map[string]*api.AgentService{
			string(kind): {
				Kind:       kind,
				ID:         string(kind),
				Service:    string(kind),
				Datacenter: "dc1",
			},
		}

		if namespacesEnabled {
			svc[string(kind)].Namespace = namespaceFromQuery(r)
			svc[string(kind)].Partition = partitionFromQuery(r)
		}

		writeMockJSON(w, svc)
	}
}

func namespaceFromQuery(r *http.Request) string {
	// Use the namespace in the request if there is one, otherwise
	// use-default.
	if queryNamespace := r.URL.Query().Get("namespace"); queryNamespace != "" {
		return queryNamespace
	}
	if queryNs := r.URL.Query().Get("ns"); queryNs != "" {
		return queryNs
	}
	return "default"
}

func partitionFromQuery(r *http.Request) string {
	// Use the partition in the request if there is one, otherwise
	// use-default.
	if queryPartition := r.URL.Query().Get("partition"); queryPartition != "" {
		return queryPartition
	}
	if queryAp := r.URL.Query().Get("ap"); queryAp != "" {
		return queryAp
	}
	return "default"
}

func testMockAgentProxyConfig(cfg map[string]interface{}, namespacesEnabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Get the proxy-id from the end of the URL. The mock does not
		// examine the format.
		proxyID := strings.TrimPrefix(r.URL.Path, "/v1/agent/service/")
		serviceID := strings.TrimSuffix(proxyID, "-proxy")

		svc := api.AgentService{
			Kind:    api.ServiceKindConnectProxy,
			ID:      proxyID,
			Service: proxyID,
			Proxy: &api.AgentServiceConnectProxyConfig{
				DestinationServiceName: serviceID,
				DestinationServiceID:   serviceID,
				Config:                 cfg,
			},
			Datacenter: "dc1",
		}

		if namespacesEnabled {
			svc.Namespace = namespaceFromQuery(r)
			svc.Partition = partitionFromQuery(r)
		}

		writeMockJSON(w, svc)
	}
}

func testMockCatalogNodeServiceList() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		quotedProxyID := strings.TrimPrefix(r.URL.Query().Get("filter"), "ID == ")
		proxyID := quotedProxyID[1 : len(quotedProxyID)-1]
		serviceID := strings.TrimSuffix(proxyID, "-proxy")

		var svcKind api.ServiceKind
		if strings.Contains(proxyID, "ingress-gateway") {
			svcKind = api.ServiceKindIngressGateway
		} else {
			svcKind = api.ServiceKindConnectProxy
		}

		var svcProxy api.AgentServiceConnectProxyConfig
		if svcKind == api.ServiceKindConnectProxy {
			svcProxy = api.AgentServiceConnectProxyConfig{
				DestinationServiceName: serviceID,
				DestinationServiceID:   serviceID,
			}
		}
		svc := api.AgentService{
			Kind:    svcKind,
			ID:      proxyID,
			Service: proxyID,
			Proxy:   &svcProxy,
		}

		nodeSvc := api.CatalogNodeServiceList{
			Node:     &api.Node{Datacenter: "dc1"},
			Services: []*api.AgentService{&svc},
		}

		writeMockJSON(w, nodeSvc)
	}
}

func testMockConfigProxyDefaults(entry *api.ProxyConfigEntry) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeMockJSON(w, entry)
	}
}

func testMockTokenReadSelf(aclEnabled bool, flags []string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if aclEnabled {
			for _, f := range flags {
				if f == "-token" {
					w.WriteHeader(http.StatusOK)
					return
				}
			}
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(acl.ErrNotFound.Error())) //nolint:errcheck // a short response makes the test fail. semscope: allow(NASA-P10-07) a short response makes the test fail.
			return
		}
	}
}

// writeMockJSON writes v as JSON to w. When the encode fails, it writes a
// 500 response.
func writeMockJSON(w http.ResponseWriter, v interface{}) {
	out, err := json.Marshal(v)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(err.Error())) //nolint:errcheck // a short response makes the test fail. semscope: allow(NASA-P10-07) a short response makes the test fail.
		return
	}
	_, _ = w.Write(out) //nolint:errcheck // a short response makes the test fail. semscope: allow(NASA-P10-07) a short response makes the test fail.
}

func TestEnvoyCommand_canBindInternal(t *testing.T) {
	t.Parallel()
	type testCheck struct {
		expected bool
		addr     string
	}

	type testCase struct {
		ifAddrs []net.Addr
		checks  map[string]testCheck
	}

	parseIPNets := func(t *testing.T, in ...string) []net.Addr {
		out := make([]net.Addr, 0, len(in))
		for _, addr := range in {
			ip := net.ParseIP(addr)
			require.NotNil(t, ip)
			out = append(out, &net.IPNet{IP: ip})
		}
		return out
	}

	parseIPs := func(t *testing.T, in ...string) []net.Addr {
		out := make([]net.Addr, 0, len(in))
		for _, addr := range in {
			ip := net.ParseIP(addr)
			require.NotNil(t, ip)
			out = append(out, &net.IPAddr{IP: ip})
		}
		return out
	}

	cases := map[string]testCase{
		"IPNet": {
			parseIPNets(t, "10.3.0.2", "198.18.0.1", "2001:db8:a0b:12f0::1"),
			map[string]testCheck{
				"ipv4": {
					true,
					"10.3.0.2",
				},
				"secondary ipv4": {
					true,
					"198.18.0.1",
				},
				"ipv6": {
					true,
					"2001:db8:a0b:12f0::1",
				},
				"ipv4 not found": {
					false,
					"1.2.3.4",
				},
				"ipv6 not found": {
					false,
					"::ffff:192.168.0.1",
				},
			},
		},
		"IPAddr": {
			parseIPs(t, "10.3.0.2", "198.18.0.1", "2001:db8:a0b:12f0::1"),
			map[string]testCheck{
				"ipv4": {
					true,
					"10.3.0.2",
				},
				"secondary ipv4": {
					true,
					"198.18.0.1",
				},
				"ipv6": {
					true,
					"2001:db8:a0b:12f0::1",
				},
				"ipv4 not found": {
					false,
					"1.2.3.4",
				},
				"ipv6 not found": {
					false,
					"::ffff:192.168.0.1",
				},
			},
		},
	}

	for name, tcase := range cases {
		t.Run(name, func(t *testing.T) {
			for checkName, check := range tcase.checks {
				t.Run(checkName, func(t *testing.T) {
					require.Equal(t, check.expected, canBindInternal(check.addr, tcase.ifAddrs))
				})
			}
		})
	}
}

// testMockAgentSelf returns an empty /v1/agent/self response. Only the gRPC
// port has the value of the wantXDSPorts argument.
func testMockAgentSelf(
	wantXDSPorts agent.GRPCPorts,
	agentSelf110 bool,
	grpcDisabled bool,
) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		resp := agent.Self{
			Config: map[string]interface{}{
				"Datacenter": "dc1",
			},
		}

		switch {
		case agentSelf110:
			resp.DebugConfig = map[string]interface{}{
				"GRPCPort": wantXDSPorts.Plaintext,
			}
		case grpcDisabled:
			resp.DebugConfig = map[string]interface{}{
				"GRPCPort": -1,
			}
			// The real agent does not set XDS when the grpc or grpc-tls
			// port is less than 0.
		default:
			resp.XDS = &agent.XDSSelf{
				// The default of the deprecated Port field is the TLS port, when
				// there is a TLS port.
				Port:  wantXDSPorts.TLS,
				Ports: wantXDSPorts,
			}
			if wantXDSPorts.TLS <= 0 {
				resp.XDS.Port = wantXDSPorts.Plaintext
			}
		}

		writeMockJSON(w, resp)
	}
}

func TestCheckEnvoyVersionCompatibility(t *testing.T) {
	tests := []struct {
		name            string
		envoyVersion    string
		unsupportedList []string
		expectedCompat  envoyCompat
		isErrorExpected bool
	}{
		{
			name:            "supported-using-proxy-support-defined",
			envoyVersion:    xdscommon.EnvoyVersions()[1],
			unsupportedList: xdscommon.UnsupportedEnvoyVersions,
			expectedCompat: envoyCompat{
				isCompatible: true,
			},
		},
		{
			name:            "supported-at-max",
			envoyVersion:    xdscommon.GetMaxEnvoyMinorVersion(),
			unsupportedList: xdscommon.UnsupportedEnvoyVersions,
			expectedCompat: envoyCompat{
				isCompatible: true,
			},
		},
		{
			name:            "supported-patch-higher",
			envoyVersion:    addPatchVersion(t, xdscommon.EnvoyVersions()[0]),
			unsupportedList: xdscommon.UnsupportedEnvoyVersions,
			expectedCompat: envoyCompat{
				isCompatible: true,
			},
		},
		{
			name:            "not-supported-minor-higher",
			envoyVersion:    addNMinorVersion(t, xdscommon.EnvoyVersions()[0], 1),
			unsupportedList: xdscommon.UnsupportedEnvoyVersions,
			expectedCompat: envoyCompat{
				isCompatible:        false,
				versionIncompatible: replacePatchVersionWithX(addNMinorVersion(t, xdscommon.EnvoyVersions()[0], 1)),
			},
		},
		{
			name:            "not-supported-minor-lower",
			envoyVersion:    addNMinorVersion(t, xdscommon.EnvoyVersions()[len(xdscommon.EnvoyVersions())-1], -1),
			unsupportedList: xdscommon.UnsupportedEnvoyVersions,
			expectedCompat: envoyCompat{
				isCompatible:        false,
				versionIncompatible: replacePatchVersionWithX(addNMinorVersion(t, xdscommon.EnvoyVersions()[len(xdscommon.EnvoyVersions())-1], -1)),
			},
		},
		{
			name:            "not-supported-explicitly-unsupported-version",
			envoyVersion:    addPatchVersion(t, xdscommon.EnvoyVersions()[0]),
			unsupportedList: []string{"1.23.1", addPatchVersion(t, xdscommon.EnvoyVersions()[0])},
			expectedCompat: envoyCompat{
				isCompatible:        false,
				versionIncompatible: addPatchVersion(t, xdscommon.EnvoyVersions()[0]),
			},
		},
		{
			name:            "error-bad-input",
			envoyVersion:    "1.abc.3",
			unsupportedList: xdscommon.UnsupportedEnvoyVersions,
			expectedCompat:  envoyCompat{},
			isErrorExpected: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := checkEnvoyVersionCompatibility(tc.envoyVersion, tc.unsupportedList)
			if tc.isErrorExpected {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tc.expectedCompat, actual)
		})
	}
}

// addPatchVersion adds 1 to the patch number of the version s.
func addPatchVersion(t *testing.T, s string) string {
	t.Helper()
	splitS := strings.Split(s, ".")
	require.Len(t, splitS, 3)
	patch, err := strconv.Atoi(splitS[2])
	require.NoError(t, err)
	return fmt.Sprintf("%s.%s.%d", splitS[0], splitS[1], patch+1)
}

// addNMinorVersion adds n to the minor number of the version s.
func addNMinorVersion(t *testing.T, s string, n int) string {
	t.Helper()
	splitS := strings.Split(s, ".")
	require.Len(t, splitS, 3)
	minor, err := strconv.Atoi(splitS[1])
	require.NoError(t, err)
	return fmt.Sprintf("%s.%d.%s", splitS[0], minor+n, splitS[2])
}
