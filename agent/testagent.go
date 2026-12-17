// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"context"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"testing"
	"text/template"
	"time"

	metrics "github.com/hashicorp/go-metrics"
	uuid "github.com/hashicorp/go-uuid"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/config"
	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/consul"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/lib"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/freeport"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/tlsutil"
)

// TestAgent encapsulates an Agent with a default configuration and
// startup procedure suitable for testing. It panics if there are errors
// during creation or startup instead of returning errors. It manages a
// temporary data directory which is removed after shutdown.
type TestAgent struct {
	// Name is an optional name of the agent.
	Name string

	configFiles []string
	// CUE is the CUE text of the agent configuration of the test.
	CUE string

	// Config is the agent configuration. If Config is nil then
	// TestConfig() is used. If Config.DataDir is set then it is
	// the callers responsibility to clean up the data directory.
	// Otherwise, a temporary data directory is created and removed
	// when Shutdown() is called.
	Config *config.RuntimeConfig

	// LogOutput is the sink for the logs. If nil, logs are written to os.Stderr.
	// The io.Writer must allow concurrent reads and writes. Note that
	// bytes.Buffer is not safe for concurrent reads and writes.
	LogOutput io.Writer
	LogLevel  slog.Leveler

	// DataDir may be set to a directory which exists. If is it not set,
	// TestAgent.Start will create one and set DataDir to the directory path.
	// In all cases the agent will be configured to use this path as the data directory,
	// and the directory will be removed once the test ends.
	DataDir string

	// UseHTTPS, if true, will disable the HTTP port and enable the HTTPS
	// one.
	UseHTTPS bool

	// UseGRPCTLS, if true, will disable the GRPC port and enable the GRPC+TLS
	// one.
	UseGRPCTLS bool

	// dns is a reference to the first started DNS endpoint.
	// It is valid after Start().
	dns *DNSServer

	// srv is an HTTPHandlers that may be used to test http endpoints.
	srv *HTTPHandlers

	// overrides is a CUE config source to use to override otherwise
	// non-user settable configurations
	Overrides string

	// allows the BaseDeps to be modified before starting the embedded agent
	OverrideDeps func(deps *BaseDeps)

	// Agent is the embedded consul agent.
	// It is valid after Start().
	*Agent
}

// NewTestAgent returns a started agent with the given configuration. It fails
// the test if the Agent could not be started.
func NewTestAgent(t *testing.T, cue string) *TestAgent {
	a := StartTestAgent(t, TestAgent{CUE: cue})
	t.Cleanup(func() { a.Shutdown() })
	return a
}

// NewTestAgent returns a started agent with the given configuration. It fails
// the test if the Agent could not be started.
// The caller is responsible for calling Shutdown() to stop the agent and remove
// temporary directories.
func NewTestAgentWithConfigFile(t *testing.T, cue string, configFiles []string) *TestAgent {
	a := StartTestAgent(t, TestAgent{configFiles: configFiles, CUE: cue})
	t.Cleanup(func() { a.Shutdown() })
	return a
}

// StartTestAgent and wait for it to become available. If the agent fails to
// start the test will be marked failed and execution will stop.
//
// The caller is responsible for calling Shutdown() to stop the agent and remove
// temporary directories.
func StartTestAgent(t *testing.T, a TestAgent) *TestAgent {
	t.Helper()
	// Each try starts from the values of the caller. Start sets a new data
	// directory when DataDir is empty. A failed try leaves Raft data for a
	// server with a different node ID, and a retry on that data gets no leader.
	dataDir, cfg := a.DataDir, a.Config
	retry.RunWith(retry.ThreeTimes(), t, func(r *retry.R) {
		t.Helper()
		a.DataDir, a.Config = dataDir, cfg
		if err := a.Start(t); err != nil {
			r.Fatal(err)
		}
	})

	return &a
}

// TestConfigCUE returns the CUE text of the base configuration of a test
// agent with the node ID.
func TestConfigCUE(nodeID string) string {
	return fmt.Sprintf(`
		bind_addr:      "127.0.0.1"
		advertise_addr: "127.0.0.1"
		datacenter:     "dc1"
		bootstrap:      true
		server:         true
		node_id:        %[1]q
		node_name:      "Node-%[1]s"
		connect: {
			enabled: true
			ca_config: cluster_id: %[2]q
		}
		performance: raft_multiplier: 1
		peering: enabled: true
	`, nodeID, connect.TestClusterID,
	)
}

// Start starts a test agent. It returns an error if the agent could not be started.
// If no error is returned, the caller must call Shutdown() when finished.
func (a *TestAgent) Start(t *testing.T) error {
	t.Helper()
	if a.Agent != nil {
		return fmt.Errorf("TestAgent already started")
	}

	name := a.Name
	if name == "" {
		name = "TestAgent"
	}

	if a.DataDir == "" {
		dirname := name + "-agent"
		a.DataDir = testutil.TempDir(t, dirname)
	}
	cueDataDir := fmt.Sprintf(`data_dir: %q`, a.DataDir)

	logOutput := a.LogOutput
	if logOutput == nil {
		logOutput = testutil.NewLogBuffer(t)
	}

	level := new(slog.LevelVar)
	level.Set(testutil.TestLogLevel)
	if a.LogLevel != nil {
		level.Set(a.LogLevel.Level())
	}
	logger := slog.New(logging.NewHandler(logOutput, &logging.HandlerOptions{
		Level:      level,
		TimeFormat: "04:05.000",
		Name:       name,
	}))

	portsConfig := randomPortsSource(t, a.UseHTTPS)

	// Create NodeID outside the closure, so that it does not change
	testCUEConfig := TestConfigCUE(NodeID())
	loader := func(source config.Source) (config.LoadResult, error) {
		opts := config.LoadOpts{
			DefaultConfig: source,
			Defaults: []config.Source{
				config.FileSource{Name: "test-base.cue", Format: config.FormatCUE, Data: testCUEConfig},
				config.FileSource{Name: "test-ports.cue", Format: config.FormatCUE, Data: portsConfig},
				config.FileSource{Name: "test-data-dir.cue", Format: config.FormatCUE, Data: cueDataDir},
			},
			CUE: []string{a.CUE},
			Overrides: []config.Source{
				config.FileSource{
					Name:   "test-overrides",
					Format: config.FormatCUE,
					Data:   a.Overrides,
				},
				config.DefaultConsulSource(),
				config.DevConsulSource(),
			},
			ConfigFiles: a.configFiles,
		}
		result, err := config.Load(opts)
		if result.RuntimeConfig != nil {
			// If prom metrics need to be enabled, do not disable telemetry
			if result.RuntimeConfig.Telemetry.PrometheusOpts.Expiration > 0 {
				result.RuntimeConfig.Telemetry.Disable = false
			} else {
				result.RuntimeConfig.Telemetry.Disable = true
			}

			// Lower the resync interval for tests.
			result.RuntimeConfig.LocalProxyConfigResyncInterval = 250 * time.Millisecond
		}
		return result, err
	}
	bd, err := NewBaseDeps(loader, logOutput, logger)
	if err != nil {
		return fmt.Errorf("failed to create base deps: %w", err)
	}

	bd.Logger = logger
	// if we are not testing telemetry things, let's use a "mock" sink for metrics
	if bd.RuntimeConfig.Telemetry.Disable {
		bd.MetricsConfig = &lib.MetricsConfig{
			Handler: metrics.NewInmemSink(1*time.Second, time.Minute),
		}
	}

	if a.Config != nil && bd.RuntimeConfig.AutoReloadConfigCoalesceInterval == 0 {
		bd.RuntimeConfig.AutoReloadConfigCoalesceInterval = a.Config.AutoReloadConfigCoalesceInterval
	}
	a.Config = bd.RuntimeConfig

	if a.OverrideDeps != nil {
		a.OverrideDeps(&bd)
	}

	agent, err := New(bd)
	if err != nil {
		return fmt.Errorf("Error creating agent: %s", err)
	}

	id := string(a.Config.NodeID)
	if err := agent.Start(context.Background()); err != nil {
		agent.ShutdownAgent()
		agent.ShutdownEndpoints()

		return fmt.Errorf("%s %s Error starting agent: %s", id, name, err)
	}

	a.Agent = agent

	// Start the anti-entropy syncer
	a.Agent.StartSync()

	a.srv = a.Agent.httpHandlers

	if err := a.waitForUp(); err != nil {
		a.Shutdown()
		a.Agent = nil
		return fmt.Errorf("error waiting for test agent to start: %w", err)
	}

	a.dns = a.dnsServers[0]
	return nil
}

// checkInitialManagementToken returns an error until the leader stores the
// initial management token. Without this check, a test that uses the token
// right after the start can get an error that the ACL system has no bootstrap
// yet. The check applies only to a server in the primary datacenter with ACLs
// enabled.
func (a *TestAgent) checkInitialManagementToken() error {
	cfg := a.Config
	mgmt := cfg.ACLInitialManagementToken
	if !cfg.ACLsEnabled || mgmt == "" || cfg.PrimaryDatacenter != cfg.Datacenter {
		return nil
	}
	// ACL.TokenRead reads by the secret ID when the ID type is not accessor.
	args := &structs.ACLTokenGetRequest{Datacenter: cfg.Datacenter, TokenID: mgmt}
	args.Token = mgmt
	var reply structs.ACLTokenResponse
	if err := a.RPC(context.Background(), "ACL.TokenRead", args, &reply); err != nil {
		return fmt.Errorf("ACL.TokenRead failed: %w", err)
	}
	if reply.Token == nil {
		return fmt.Errorf("the leader did not store the initial management token yet")
	}
	return nil
}

// waitForUp waits for leader election, or waits for the agent HTTP
// endpoint to start responding, depending on the agent config.
func (a *TestAgent) waitForUp() error {
	// On a loaded machine, a server can need more than 2 seconds to elect a
	// leader and to store the initial management token. The loop returns at
	// the first success, so a longer limit does not slow down a normal start.
	timer := &retry.Timer{Timeout: 15 * time.Second, Wait: 25 * time.Millisecond}
	deadline := time.Now().Add(timer.Timeout)

	var retErr error
	var out structs.IndexedNodes
	for ; !time.Now().After(deadline); time.Sleep(timer.Wait) {
		if len(a.apiServers.servers) == 0 {
			retErr = fmt.Errorf("waiting for server")
			continue // fail, try again
		}
		if a.Config.Bootstrap && a.Config.ServerMode {
			// Ensure we have a leader and a node registration.
			args := &structs.DCSpecificRequest{
				Datacenter: a.Config.Datacenter,
				QueryOptions: structs.QueryOptions{
					MinQueryIndex: out.Index,
					MaxQueryTime:  25 * time.Millisecond,
				},
			}
			if err := a.RPC(context.Background(), "Catalog.ListNodes", args, &out); err != nil {
				retErr = fmt.Errorf("Catalog.ListNodes failed: %v", err)
				continue // fail, try again
			}
			if !out.QueryMeta.KnownLeader {
				retErr = fmt.Errorf("No leader")
				continue // fail, try again
			}
			if out.Index == 0 {
				retErr = fmt.Errorf("OpenMiso index is 0")
				continue // fail, try again
			}
			if err := a.checkInitialManagementToken(); err != nil {
				retErr = err
				continue // fail, try again
			}
			return nil // success
		} else {
			req := httptest.NewRequest("GET", "/v1/agent/self", nil)
			resp := httptest.NewRecorder()
			_, err := a.srv.AgentSelf(resp, req)
			if acl.IsErrPermissionDenied(err) || resp.Code == 403 {
				// permission denied is enough to show that the client is
				// connected to the servers as it would get a 503 if
				// it couldn't connect to them.
			} else if err != nil && resp.Code != 200 {
				retErr = fmt.Errorf("failed OK response: %v", err)
				continue
			}
			return nil // success
		}
	}

	return fmt.Errorf("unavailable. last error: %v", retErr)
}

// Shutdown stops the agent and removes the data directory if it is
// managed by the test agent.
func (a *TestAgent) Shutdown() error {
	if a.Agent == nil {
		return nil
	}

	// shutdown agent before endpoints
	defer a.Agent.ShutdownEndpoints()
	if err := a.Agent.ShutdownAgent(); err != nil {
		return err
	}
	<-a.Agent.ShutdownCh()
	return nil
}

func (a *TestAgent) DNSAddr() string {
	if a.dns == nil {
		return ""
	}
	return a.dns.Addr
}

func (a *TestAgent) HTTPAddr() string {
	addr, err := firstAddr(a.Agent.apiServers, "http")
	if err != nil {
		// TODO: t.Fatal instead of panic
		panic("no http server registered")
	}
	return addr.String()
}

// firstAddr is used by tests to look up the address for the first server which
// matches the protocol
func firstAddr(s *apiServers, protocol string) (net.Addr, error) {
	for _, srv := range s.servers {
		if srv.Protocol == protocol {
			return srv.Addr, nil
		}
	}
	return nil, fmt.Errorf("no server registered with protocol %v", protocol)
}

func (a *TestAgent) SegmentAddr(name string) string {
	if server, ok := a.Agent.delegate.(*consul.Server); ok {
		return server.LANSegmentAddr(name)
	}
	return ""
}

func (a *TestAgent) Client() *api.Client {
	conf := api.DefaultConfig()
	conf.Address = a.HTTPAddr()
	c, err := api.NewClient(conf)
	if err != nil {
		panic(fmt.Sprintf("Error creating consul API client: %s", err))
	}
	return c
}

// DNSDisableCompression disables compression for all started DNS servers.
func (a *TestAgent) DNSDisableCompression(b bool) {
	for _, srv := range a.dnsServers {
		a.config().DNSDisableCompression = b
		if err := srv.ReloadConfig(a.config()); err != nil {
			a.logger.Warn("failed to reload the DNS server configuration", "error", err)
		}
	}
}

// FIXME: this should t.Fatal on error, not panic.
// TODO: rename to newConsulConfig
// TODO: remove TestAgent receiver, accept a.Agent.config() as an arg
func (a *TestAgent) consulConfig() *consul.Config {
	c, err := newConsulConfig(a.config(), a.logger)
	if err != nil {
		panic(err)
	}
	return c
}

// pickRandomPorts selects random ports from fixed size random blocks of
// ports. This does not eliminate the chance for port conflict but
// reduces it significantly with little overhead. Furthermore, asking
// the kernel for a random port by binding to port 0 prolongs the test
// execution (in our case +20sec) while also not fully eliminating the
// chance of port conflicts for concurrently executed test binaries.
// Instead of relying on one set of ports to be sufficient we retry
// starting the agent with different ports on port conflict.
func randomPortsSource(t *testing.T, useHTTPS bool) string {
	ports := freeport.GetN(t, 8)

	var http, https int
	if useHTTPS {
		http = -1
		https = ports[2]
	} else {
		http = ports[1]
		https = -1
	}

	return fmt.Sprintf(`
		ports: {
			dns:      %d
			http:     %d
			https:    %d
			serf_lan: %d
			serf_wan: %d
			server:   %d
			grpc:     %d
			grpc_tls: %d
		}
	`, ports[0], http, https, ports[3], ports[4], ports[5], ports[6], ports[7])
}

func NodeID() string {
	id, err := uuid.GenerateUUID()
	if err != nil {
		panic(err)
	}
	return id
}

// TestConfig returns a unique default configuration for testing an agent.
func TestConfig(logger *slog.Logger, sources ...config.Source) *config.RuntimeConfig {
	nodeID := NodeID()
	testsrc := config.FileSource{
		Name:   "test",
		Format: config.FormatCUE,
		Data: fmt.Sprintf(`
			bind_addr:      "127.0.0.1"
			advertise_addr: "127.0.0.1"
			datacenter:     "dc1"
			bootstrap:      true
			server:         true
			node_id:        %[1]q
			node_name:      "Node-%[1]s"
			connect: {
				enabled: true
				ca_config: cluster_id: %[2]q
			}
			performance: raft_multiplier: 1
		`, nodeID, connect.TestClusterID),
	}

	opts := config.LoadOpts{
		DefaultConfig: testsrc,
		Overrides:     sources,
	}
	r, err := config.Load(opts)
	if err != nil {
		panic("config.Load failed: " + err.Error())
	}
	for _, w := range r.Warnings {
		logger.Warn(w)
	}

	cfg := r.RuntimeConfig
	// Effectively disables the delay after root rotation before requesting CSRs
	// to make test deterministic. 0 results in default jitter being applied but a
	// tiny delay is effectively thre same.
	cfg.ConnectTestCALeafRootChangeSpread = 1 * time.Nanosecond

	// allows registering objects with the PeerName
	cfg.PeeringTestAllowPeerRegistrations = true

	return cfg
}

// TestACLConfig returns a default configuration for testing an agent
// with ACLs. It writes the tokens to files (ADR-0008).
func TestACLConfig(t testing.TB) string {
	return `
		primary_datacenter: "dc1"
		acl: {
			enabled:        true
			default_policy: "deny"
			tokens: {
				initial_management_file: "` + testutil.SecretFile(t, "root") + `"
				agent_file:              "` + testutil.SecretFile(t, "root") + `"
				agent_recovery_file:     "` + testutil.SecretFile(t, "towel") + `"
			}
		}
	`
}

const (
	TestDefaultInitialManagementToken = "d9f05e83-a7ae-47ce-839e-c0d53a68c00a"
	TestDefaultAgentRecoveryToken     = "bca580d4-db07-4074-b766-48acc9676955'"
)

type TestACLConfigParams struct {
	PrimaryDatacenter      string
	DefaultPolicy          string
	InitialManagementToken string
	AgentToken             string
	DefaultToken           string
	AgentRecoveryToken     string
	ReplicationToken       string
	EnableTokenReplication bool
}

func DefaultTestACLConfigParams() *TestACLConfigParams {
	return &TestACLConfigParams{
		PrimaryDatacenter:      "dc1",
		DefaultPolicy:          "deny",
		InitialManagementToken: TestDefaultInitialManagementToken,
		AgentToken:             TestDefaultInitialManagementToken,
		AgentRecoveryToken:     TestDefaultAgentRecoveryToken,
	}
}

func (p *TestACLConfigParams) HasConfiguredTokens() bool {
	return p.InitialManagementToken != "" ||
		p.AgentToken != "" ||
		p.DefaultToken != "" ||
		p.AgentRecoveryToken != "" ||
		p.ReplicationToken != ""
}

// TestACLConfigNew returns an ACL configuration for a test agent with the
// tokens "root" and "towel". It writes the tokens to files (ADR-0008).
func TestACLConfigNew(t testing.TB) string {
	return TestACLConfigWithParams(t, &TestACLConfigParams{
		PrimaryDatacenter:      "dc1",
		DefaultPolicy:          "deny",
		InitialManagementToken: "root",
		AgentToken:             "root",
		AgentRecoveryToken:     "towel",
	})
}

// aclConfigText is the template of TestACLConfigWithParams.
const aclConfigText = `
   {{- if ne .PrimaryDatacenter "" -}}
	primary_datacenter: {{ printf "%q" .PrimaryDatacenter }}
	{{end -}}
	acl: {
		enabled: true
		{{- if ne .DefaultPolicy ""}}
		default_policy: {{ printf "%q" .DefaultPolicy }}
		{{- end}}
		enable_token_replication: {{printf "%t" .EnableTokenReplication }}
		{{- if .HasConfiguredTokens}}
		tokens: {
			{{- if ne .InitialManagementToken ""}}
			initial_management_file: {{ printf "%q" (index $.Files "InitialManagementToken") }}
			{{- end}}
			{{- if ne .AgentToken ""}}
			agent_file: {{ printf "%q" (index $.Files "AgentToken") }}
			{{- end}}
			{{- if ne .AgentRecoveryToken "" }}
			agent_recovery_file: {{ printf "%q" (index $.Files "AgentRecoveryToken") }}
			{{- end}}
			{{- if ne .DefaultToken "" }}
			default_file: {{ printf "%q" (index $.Files "DefaultToken") }}
			{{- end}}
			{{- if ne .ReplicationToken ""  }}
			replication_file: {{ printf "%q" (index $.Files "ReplicationToken") }}
			{{- end}}
		}
		{{- end}}
	}
`

// aclConfigData is the data of the aclConfigText template. Files maps the
// name of a token field to the path of the file with the token.
type aclConfigData struct {
	*TestACLConfigParams
	Files map[string]string
}

// TestACLConfigWithParams returns an ACL configuration for a test agent. It
// writes each token to a file (ADR-0008).
func TestACLConfigWithParams(t testing.TB, params *TestACLConfigParams) string {
	var buf bytes.Buffer

	cfg := params
	if params == nil {
		cfg = DefaultTestACLConfigParams()
	}
	data := aclConfigData{TestACLConfigParams: cfg, Files: map[string]string{}}
	for name, token := range map[string]string{
		"InitialManagementToken": cfg.InitialManagementToken,
		"AgentToken":             cfg.AgentToken,
		"AgentRecoveryToken":     cfg.AgentRecoveryToken,
		"DefaultToken":           cfg.DefaultToken,
		"ReplicationToken":       cfg.ReplicationToken,
	} {
		if token != "" {
			data.Files[name] = testutil.SecretFile(t, token)
		}
	}

	tpl := template.Must(template.New("ACL Config").Parse(aclConfigText))
	err := tpl.Execute(&buf, &data)
	if err != nil {
		panic(fmt.Sprintf("Failed to generate test ACL config: %v", err))
	}

	return buf.String()
}

// testTLSCertificates Generates a TLS CA and server key/cert and returns them
// in PEM encoded form.
func testTLSCertificates(serverName string) (cert string, key string, cacert string, err error) {
	signer, _, err := tlsutil.GeneratePrivateKey()
	if err != nil {
		return "", "", "", err
	}

	ca, _, err := tlsutil.GenerateCA(&tlsutil.CAOpts{Signer: signer})
	if err != nil {
		return "", "", "", err
	}

	cert, privateKey, err := tlsutil.GenerateCert(&tlsutil.CertOpts{
		Signer:      signer,
		CA:          ca,
		Name:        "Test Cert Name",
		Days:        365,
		DNSNames:    []string{serverName},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		return "", "", "", err
	}

	return cert, privateKey, ca, nil
}
