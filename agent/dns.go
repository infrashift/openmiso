// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/armon/go-radix"
	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/go-metrics/prometheus"
	"github.com/miekg/dns"

	"github.com/infrashift/openmiso/acl"
	cachetype "github.com/infrashift/openmiso/agent/cache-types"
	"github.com/infrashift/openmiso/agent/config"
	agentdns "github.com/infrashift/openmiso/agent/dns"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/ipaddr"
	"github.com/infrashift/openmiso/lib"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/logging"
)

// DNSCounters returns the Prometheus definitions of the DNS counters.
func DNSCounters() []prometheus.CounterDefinition {
	return []prometheus.CounterDefinition{
		{
			Name: []string{metricDNS, metricStaleQueries},
			Help: "Increments when an agent serves a query within the allowed stale threshold.",
		},
	}
}

// DNSSummaries returns the Prometheus definitions of the DNS summaries.
func DNSSummaries() []prometheus.SummaryDefinition {
	return []prometheus.SummaryDefinition{
		{
			Name: []string{metricDNS, metricPtrQuery},
			Help: "Measures the time spent handling a reverse DNS query for the given node.",
		},
		{
			Name: []string{metricDNS, metricDomainQuery},
			Help: "Measures the time spent handling a domain query for the given node.",
		},
	}
}

const (
	// A UDP response of 512 bytes holds about 25 A records or 14 AAAA
	// records. This lower limit stops a bad configuration that makes the
	// responses to the applications slow.
	maxUDPAnswerLimit        = 8
	maxRecurseRecords        = 5
	maxRecursionLevelDefault = 3

	// The agent increments a counter when it serves a response that is older
	// than this time.
	staleCounterThreshold = 5 * time.Second

	defaultMaxUDPSize = 512

	// The agent decreases a larger buffer size of a client to this size, so
	// that the response fits in one datagram. The IP header can have 60
	// bytes, and trimUDPResponse removes the 8 bytes of the UDP header. Before,
	// the agent sent no response to a client with a larger buffer, and the
	// client stopped the request after a timeout.
	maxUDPDatagramSize = math.MaxUint16 - 68

	// maxDNSTTL is the largest TTL in seconds. RFC 2181 section 8 tells a
	// client to read a TTL with the most significant bit set as zero.
	maxDNSTTL = math.MaxInt32

	// maxSRVHops is the largest number of CNAME records that syncExtra
	// follows from one SRV target.
	maxSRVHops = 64

	networkUDP = "udp"
	networkTCP = "tcp"

	metricDNS          = "dns"
	metricStaleQueries = "stale_queries"
	metricPtrQuery     = "ptr_query"
	metricDomainQuery  = "domain_query"
	metricLabelNode    = "node"

	// The kinds of query, from the label before the domain.
	queryKindService = "service"
	queryKindConnect = "connect"
	queryKindVirtual = "virtual"
	queryKindIngress = "ingress"
	queryKindNode    = "node"
	queryKindQuery   = "query"
	queryKindAddr    = "addr"
)

// ttlSeconds converts ttl to the seconds of a DNS TTL. It changes a negative
// value to 0 and a value that is too large to maxDNSTTL.
func ttlSeconds(ttl time.Duration) uint32 {
	secs := int64(ttl / time.Second)
	switch {
	case secs < 0:
		return 0
	case secs > maxDNSTTL:
		return maxDNSTTL
	default:
		return uint32(secs)
	}
}

// clampUint16 converts v to a 16-bit field of a DNS record, such as the port
// or the weight of an SRV record. It changes a value out of range to the
// nearest limit.
func clampUint16(v int) uint16 {
	switch {
	case v < 0:
		return 0
	case v > math.MaxUint16:
		return math.MaxUint16
	default:
		return uint16(v)
	}
}

type dnsSOAConfig struct {
	Refresh uint32 // 3600 by default
	Retry   uint32 // 600
	Expire  uint32 // 86400
	Minttl  uint32 // 0
}

type dnsConfig struct {
	AllowStale       bool
	Datacenter       string
	EnableTruncate   bool
	MaxStale         time.Duration
	UseCache         bool
	CacheMaxAge      time.Duration
	NodeName         string
	NodeTTL          time.Duration
	OnlyPassing      bool
	RecursorStrategy agentdns.RecursorStrategy
	RecursorTimeout  time.Duration
	Recursors        []string
	SegmentName      string
	UDPAnswerLimit   int
	ARecordLimit     int
	NodeMetaTXT      bool
	SOAConfig        dnsSOAConfig
	// TTLRadix sets service TTLs by prefix, eg: "database-*"
	TTLRadix *radix.Tree
	// TTLStict sets TTLs to service by full name match. It Has higher priority than TTLRadix
	TTLStrict          map[string]time.Duration
	DisableCompression bool

	enterpriseDNSConfig
}

type serviceLookup struct {
	PeerName   string
	Datacenter string
	Service    string
	Tag        string
	CNAMEs     cnameScope
	Connect    bool
	Ingress    bool
	acl.EnterpriseMeta
}

type nodeLookup struct {
	Datacenter string
	PeerName   string
	Node       string
	Tag        string
	CNAMEs     cnameScope
	acl.EnterpriseMeta
}

// DNSServer wraps an Agent. It gives the service discovery endpoints through
// a DNS interface.
type DNSServer struct {
	*dns.Server
	agent     *Agent
	mux       *dns.ServeMux
	domain    string
	altDomain string
	logger    *slog.Logger
	logCtx    context.Context // the context of the trace lines of the methods with no context

	// config holds the configuration as an atomic value, so that a reload can
	// change it. Its type is always *dnsConfig.
	config atomic.Value

	// recursorEnabled is an atomic flag. It tells if the recursor handler is
	// on. The handler is on only if the configuration has recursors. A reload
	// of the configuration reads and changes this flag.
	recursorEnabled uint32

	defaultEnterpriseMeta acl.EnterpriseMeta
}

// NewDNSServer returns a DNS server for the agent a.
func NewDNSServer(a *Agent) (*DNSServer, error) {
	// Make sure domains are FQDN, make them case insensitive for ServeMux
	domain := dns.Fqdn(strings.ToLower(a.config().DNSDomain))
	altDomain := dns.Fqdn(strings.ToLower(a.config().DNSAltDomain))
	srv := &DNSServer{
		agent:                 a,
		domain:                domain,
		altDomain:             altDomain,
		logger:                logging.Named(a.logger, logging.DNS),
		logCtx:                context.Background(),
		defaultEnterpriseMeta: *a.AgentEnterpriseMeta(),
		mux:                   dns.NewServeMux(),
	}
	cfg, err := GetDNSConfig(a.config())
	if err != nil {
		return nil, err
	}
	srv.config.Store(cfg)

	srv.mux.HandleFunc("arpa.", srv.handlePtr)
	srv.mux.HandleFunc(srv.domain, srv.handleQuery)
	// NewDNSServer changed the alternative domain to an FQDN, so the value
	// ends with ".". So the value "." tells that the configuration has no
	// alternative domain. The agent does not serve the root zone.
	if srv.altDomain != "." {
		srv.mux.HandleFunc(srv.altDomain, srv.handleQuery)
	}
	srv.toggleRecursorHandlerFromConfig(cfg)

	return srv, nil
}

// GetDNSConfig takes global config and creates the config used by DNS server
func GetDNSConfig(conf *config.RuntimeConfig) (*dnsConfig, error) {
	cfg := &dnsConfig{
		AllowStale:         conf.DNSAllowStale,
		ARecordLimit:       conf.DNSARecordLimit,
		Datacenter:         conf.Datacenter,
		EnableTruncate:     conf.DNSEnableTruncate,
		MaxStale:           conf.DNSMaxStale,
		NodeName:           conf.NodeName,
		NodeTTL:            conf.DNSNodeTTL,
		OnlyPassing:        conf.DNSOnlyPassing,
		RecursorStrategy:   conf.DNSRecursorStrategy,
		RecursorTimeout:    conf.DNSRecursorTimeout,
		SegmentName:        conf.SegmentName,
		UDPAnswerLimit:     conf.DNSUDPAnswerLimit,
		NodeMetaTXT:        conf.DNSNodeMetaTXT,
		DisableCompression: conf.DNSDisableCompression,
		UseCache:           conf.DNSUseCache,
		CacheMaxAge:        conf.DNSCacheMaxAge,
		SOAConfig: dnsSOAConfig{
			Expire:  conf.DNSSOA.Expire,
			Minttl:  conf.DNSSOA.Minttl,
			Refresh: conf.DNSSOA.Refresh,
			Retry:   conf.DNSSOA.Retry,
		},
		enterpriseDNSConfig: getEnterpriseDNSConfig(conf),
	}
	if conf.DNSServiceTTL != nil {
		cfg.TTLRadix = radix.New()
		cfg.TTLStrict = make(map[string]time.Duration)

		for key, ttl := range conf.DNSServiceTTL {
			// The radix tree gets each key that ends with '*'. This includes
			// the key '*', which matches all services.
			if strings.HasSuffix(key, "*") {
				cfg.TTLRadix.Insert(key[:len(key)-1], ttl)
			} else {
				cfg.TTLStrict[key] = ttl
			}
		}
	}
	for _, r := range conf.DNSRecursors {
		ra, err := recursorAddr(r)
		if err != nil {
			return nil, fmt.Errorf("invalid recursor address: %w", err)
		}
		cfg.Recursors = append(cfg.Recursors, ra)
	}

	return cfg, nil
}

// GetTTLForService Find the TTL for a given service.
// return ttl, true if found, 0, false otherwise
func (cfg *dnsConfig) GetTTLForService(service string) (time.Duration, bool) {
	if cfg.TTLStrict != nil {
		ttl, ok := cfg.TTLStrict[service]
		if ok {
			return ttl, true
		}
	}
	if cfg.TTLRadix != nil {
		_, ttlRaw, ok := cfg.TTLRadix.LongestPrefix(service)
		if ok {
			ttl, isTTL := ttlRaw.(time.Duration)
			return ttl, isTTL
		}
	}
	return 0, false
}

// serviceTTL returns the TTL of service, or 0 if the configuration has no
// TTL for service.
func (cfg *dnsConfig) serviceTTL(service string) time.Duration {
	ttl, ok := cfg.GetTTLForService(service)
	if !ok {
		return 0
	}
	return ttl
}

// currentConfig returns the current configuration of the DNS server.
func (d *DNSServer) currentConfig() *dnsConfig {
	cfg, ok := d.config.Load().(*dnsConfig)
	assert.That(ok && cfg != nil, "the DNS server must have a configuration")
	return cfg
}

// ListenAndServe starts the DNS server on addr. The server calls notif when it
// is ready.
func (d *DNSServer) ListenAndServe(network, addr string, notif func()) error { // semscope: allow(NASA-P10-09) the dns.Server field NotifyStartedFunc is a function.
	d.Server = &dns.Server{
		Addr:              addr,
		Net:               network,
		Handler:           d.mux,
		NotifyStartedFunc: notif,
	}
	if network == networkUDP {
		d.UDPSize = 65535
	}
	return d.Server.ListenAndServe()
}

// toggleRecursorHandlerFromConfig enables or disables the recursor handler based on config idempotently
func (d *DNSServer) toggleRecursorHandlerFromConfig(cfg *dnsConfig) {
	shouldEnable := len(cfg.Recursors) > 0

	if shouldEnable && atomic.CompareAndSwapUint32(&d.recursorEnabled, 0, 1) {
		d.mux.HandleFunc(".", d.handleRecurse)
		d.logger.Debug("recursor enabled")
		return
	}

	if !shouldEnable && atomic.CompareAndSwapUint32(&d.recursorEnabled, 1, 0) {
		d.mux.HandleRemove(".")
		d.logger.Debug("recursor disabled")
		return
	}
}

// ReloadConfig hot-reloads the server config with new parameters under config.RuntimeConfig.DNS*
func (d *DNSServer) ReloadConfig(newCfg *config.RuntimeConfig) error {
	cfg, err := GetDNSConfig(newCfg)
	if err != nil {
		return err
	}
	d.config.Store(cfg)
	d.toggleRecursorHandlerFromConfig(cfg)
	return nil
}

// setEDNS sets the EDNS size header of the response. If the request has an ECS
// option, it also sets the ECS option.
func setEDNS(request, response *dns.Msg, ecsGlobal bool) {
	edns := request.IsEdns0()
	if edns == nil {
		return
	}

	// SetEdns0 cannot add the ECS option, so make the OPT record here.
	ednsResp := new(dns.OPT)
	ednsResp.Hdr.Name = "."
	ednsResp.Hdr.Rrtype = dns.TypeOPT
	ednsResp.SetUDPSize(edns.UDPSize())

	// Setup the ECS option if present
	if subnet := ednsSubnetForRequest(request); subnet != nil {
		subOp := new(dns.EDNS0_SUBNET)
		subOp.Code = dns.EDNS0SUBNET
		subOp.Family = subnet.Family
		subOp.Address = subnet.Address
		subOp.SourceNetmask = subnet.SourceNetmask
		if c := response.Rcode; ecsGlobal || c == dns.RcodeNameError || c == dns.RcodeServerFailure || c == dns.RcodeRefused || c == dns.RcodeNotImplemented {
			// The response is correct for all subnets, and a cache can keep it
			// for all clients.
			subOp.SourceScope = 0
		} else {
			// The response is correct only for the subnet of the query.
			subOp.SourceScope = subnet.SourceNetmask
		}
		ednsResp.Option = append(ednsResp.Option, subOp)
	}

	response.Extra = append(response.Extra, ednsResp)
}

// recursorAddr adds the default DNS port to the address of a recursor if the
// address has no port.
func recursorAddr(recursor string) (string, error) {
	if needsDefaultPort(recursor) {
		recursor = ipaddr.FormatAddressPort(recursor, 53)
	}
	if _, _, err := net.SplitHostPort(recursor); err != nil {
		return "", err
	}

	addr, err := net.ResolveTCPAddr("tcp", recursor)
	if err != nil {
		return "", err
	}
	return addr.String(), nil
}

// needsDefaultPort tells if recursor is a host or an IPv6 address without a
// port.
func needsDefaultPort(recursor string) bool {
	_, _, err := net.SplitHostPort(recursor)
	var ae *net.AddrError
	if !errors.As(err, &ae) {
		return false
	}
	switch ae.Err {
	case "missing port in address":
		return true
	case "too many colons in address":
		ip := net.ParseIP(recursor)
		return ip != nil && ip.To4() == nil
	default:
		return false
	}
}

func serviceNodeCanonicalDNSName(sn *structs.ServiceNode, domain string) string {
	return serviceCanonicalDNSName(sn.ServiceName, sn.Datacenter, domain, &sn.EnterpriseMeta)
}

// getResponseDomain returns the alternative domain if the configuration has one
// and the query uses it. The compare ignores the case.
func (d *DNSServer) getResponseDomain(questionName string) string {
	labels := dns.SplitDomainName(questionName)
	domain := d.domain
	for i := len(labels) - 1; i >= 0; i-- {
		currentSuffix := strings.Join(labels[i:], ".") + "."
		if strings.EqualFold(currentSuffix, d.domain) || strings.EqualFold(currentSuffix, d.altDomain) {
			domain = currentSuffix
		}
	}
	return domain
}

// handlePtr answers a reverse DNS query.
func (d *DNSServer) handlePtr(resp dns.ResponseWriter, req *dns.Msg) {
	q := req.Question[0]
	defer func(s time.Time) {
		metrics.MeasureSinceWithLabels([]string{metricDNS, metricPtrQuery}, s,
			[]metrics.Label{{Name: metricLabelNode, Value: d.agent.config().NodeName}})
		d.logger.Debug("request served from client",
			"question", q,
			"latency", time.Since(s).String(),
			"client", resp.RemoteAddr().String(),
			"client_network", resp.RemoteAddr().Network(),
		)
	}(time.Now())

	cfg := d.currentConfig()
	m := newReply(cfg, req)

	// Add the SOA record only for an SOA query.
	if q.Qtype == dns.TypeSOA {
		d.addSOA(cfg, m, q.Name)
	}

	// The name of the query without the domain.
	qName := strings.ToLower(dns.Fqdn(q.Name))
	m.Answer = append(m.Answer, d.nodePTR(cfg, q.Name, qName)...)

	// Look at the services only if no node has the address.
	if len(m.Answer) == 0 {
		m.Answer = append(m.Answer, d.servicePTR(cfg, q.Name, qName)...)
	}

	// If the agent has no record, it sends the query to a recursor.
	if len(m.Answer) == 0 {
		if len(cfg.Recursors) > 0 {
			d.handleRecurse(resp, req)
			return
		}
		// Without a recursor, the name does not exist. A SERVFAIL tells the
		// client to try again, which is not correct.
		m.SetRcode(req, dns.RcodeNameError)
	}

	// A PTR response is correct for all client subnets.
	setEDNS(req, m, true)

	if err := resp.WriteMsg(m); err != nil {
		d.logger.Warn("failed to respond", "error", err)
	}
}

// nodePTR returns the PTR record of the node with the reverse name qName, or
// nil.
func (d *DNSServer) nodePTR(cfg *dnsConfig, name, qName string) []dns.RR {
	args := structs.DCSpecificRequest{
		Datacenter: d.agent.config().Datacenter,
		QueryOptions: structs.QueryOptions{
			Token:      d.agent.tokens.UserToken(),
			AllowStale: cfg.AllowStale,
		},
	}
	var out structs.IndexedNodes

	// TODO: An internal RPC that filters the nodes on the server is better.
	// Then the agent does not get the full list of nodes.
	if err := d.agent.RPC(context.Background(), "Catalog.ListNodes", &args, &out); err != nil {
		return nil
	}
	for _, n := range out.Nodes {
		arpa, err := dns.ReverseAddr(n.Address)
		if err != nil || arpa != qName {
			continue
		}
		// A PTR lookup of a peer is not available, so the name of the node
		// does not need the peer.
		lookup := serviceLookup{
			Datacenter:     n.Datacenter,
			EnterpriseMeta: *n.GetEnterpriseMeta(),
		}
		return []dns.RR{&dns.PTR{
			Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: 0},
			Ptr: nodeCanonicalDNSName(&lookup, n.Node, d.domain),
		}}
	}
	return nil
}

// servicePTR returns the PTR record of the service with the reverse name
// qName, or nil.
func (d *DNSServer) servicePTR(cfg *dnsConfig, name, qName string) []dns.RR {
	serviceAddress := addressFromReverse(qName)
	args := structs.ServiceSpecificRequest{
		Datacenter: d.agent.config().Datacenter,
		QueryOptions: structs.QueryOptions{
			Token:      d.agent.tokens.UserToken(),
			AllowStale: cfg.AllowStale,
		},
		ServiceAddress: serviceAddress,
		EnterpriseMeta: acl.EnterpriseMeta{Partition: d.defaultEnterpriseMeta.PartitionOrDefault(), Namespace: acl.WildcardName},
	}

	var out structs.IndexedServiceNodes
	if err := d.agent.RPC(context.Background(), "Catalog.ServiceNodes", &args, &out); err != nil {
		return nil
	}
	for _, n := range out.ServiceNodes {
		if n.ServiceAddress == serviceAddress {
			return []dns.RR{&dns.PTR{
				Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: 0},
				Ptr: serviceNodeCanonicalDNSName(n, d.domain),
			}}
		}
	}
	return nil
}

// handleQuery answers a DNS query in the domain of the agent.
func (d *DNSServer) handleQuery(resp dns.ResponseWriter, req *dns.Msg) {
	q := req.Question[0]
	defer func(s time.Time) {
		metrics.MeasureSinceWithLabels([]string{metricDNS, metricDomainQuery}, s,
			[]metrics.Label{{Name: metricLabelNode, Value: d.agent.config().NodeName}})
		d.logger.Debug("request served from client",
			"name", q.Name,
			"type", dns.Type(q.Qtype),
			"class", dns.Class(q.Qclass),
			"latency", time.Since(s).String(),
			"client", resp.RemoteAddr().String(),
			"client_network", resp.RemoteAddr().Network(),
		)
	}(time.Now())

	network := clientNetwork(resp)
	cfg := d.currentConfig()

	// The first run finds the internal CNAME lookups of the answer. If it
	// finds some, resolvePendingCNAMEs runs them, and a second run makes the
	// answer with their results.
	cache := newCNAMECache()
	cn := cnameScope{level: maxRecursionLevelDefault, cache: cache}
	m := newReply(cfg, req)
	err := d.answerQuery(cfg, resp.RemoteAddr(), req, m, cn)
	if cache.misses > 0 {
		d.resolvePendingCNAMEs(cache)
		m = newReply(cfg, req)
		err = d.answerQuery(cfg, resp.RemoteAddr(), req, m, cn)
	}

	setEDNS(req, m, !errors.Is(err, errECSNotGlobal))

	d.trimDNSResponse(cfg, network, req, m)

	if err := resp.WriteMsg(m); err != nil {
		d.logger.Warn("failed to respond", "error", err)
	}
}

// clientNetwork returns the network of the client: TCP or UDP.
func clientNetwork(resp dns.ResponseWriter) string {
	if _, ok := resp.RemoteAddr().(*net.TCPAddr); ok {
		return networkTCP
	}
	return networkUDP
}

// newReply returns an empty authoritative reply to req.
func newReply(cfg *dnsConfig, req *dns.Msg) *dns.Msg {
	m := new(dns.Msg)
	m.SetReply(req)
	m.Compress = !cfg.DisableCompression
	m.Authoritative = true
	m.RecursionAvailable = (len(cfg.Recursors) > 0)
	return m
}

// answerQuery adds the answer of req to m. It returns the error of the lookup.
func (d *DNSServer) answerQuery(cfg *dnsConfig, remoteAddr net.Addr, req, m *dns.Msg, cn cnameScope) error {
	q := req.Question[0]
	switch q.Qtype {
	case dns.TypeSOA:
		ns, glue := d.nameservers(q.Name, cfg, cn)
		m.Answer = append(m.Answer, d.soa(cfg, q.Name))
		m.Ns = append(m.Ns, ns...)
		m.Extra = append(m.Extra, glue...)
		m.SetRcode(req, dns.RcodeSuccess)
	case dns.TypeNS:
		ns, glue := d.nameservers(q.Name, cfg, cn)
		m.Answer = ns
		m.Extra = glue
		m.SetRcode(req, dns.RcodeSuccess)
	case dns.TypeAXFR:
		m.SetRcode(req, dns.RcodeNotImplemented)
	default:
		err := d.dispatch(remoteAddr, req, m, cn)
		rCode := rCodeFromError(err)
		if rCode == dns.RcodeNameError || errors.Is(err, errNoData) {
			d.addSOA(cfg, m, q.Name)
		}
		m.SetRcode(req, rCode)
		return err
	}
	return nil
}

func (d *DNSServer) soa(cfg *dnsConfig, questionName string) *dns.SOA {
	domain := d.domain
	if d.altDomain != "" && strings.HasSuffix(questionName, "."+d.altDomain) {
		domain = d.altDomain
	}

	return &dns.SOA{
		Hdr: dns.RR_Header{
			Name:   domain,
			Rrtype: dns.TypeSOA,
			Class:  dns.ClassINET,
			// The TTL must be the same as Minttl, so that a cache keeps the
			// record for the correct time.
			Ttl: cfg.SOAConfig.Minttl,
		},
		Ns:      "ns." + domain,
		Serial:  uint32(time.Now().Unix()), //nolint:gosec // G115: RFC 1982 serial numbers wrap, so the truncation is correct.
		Mbox:    "hostmaster." + domain,
		Refresh: cfg.SOAConfig.Refresh,
		Retry:   cfg.SOAConfig.Retry,
		Expire:  cfg.SOAConfig.Expire,
		Minttl:  cfg.SOAConfig.Minttl,
	}
}

// addSOA adds the SOA record of the domain of questionName to msg.
func (d *DNSServer) addSOA(cfg *dnsConfig, msg *dns.Msg, questionName string) {
	msg.Ns = append(msg.Ns, d.soa(cfg, questionName))
}

// nameservers returns the names and ip addresses of up to three random servers
// in the current cluster which serve as authoritative name servers for zone.

func (d *DNSServer) nameservers(questionName string, cfg *dnsConfig, cn cnameScope) (ns, extra []dns.RR) {
	out, err := d.lookupServiceNodes(cfg, &serviceLookup{
		Datacenter: d.agent.config().Datacenter,
		Service:    structs.ConsulServiceName,
		Connect:    false,
		Ingress:    false,
		// The servers are in the default partition (ADR-0025).
		EnterpriseMeta: structs.DefaultEnterpriseMetaInDefaultPartition().WithNames(),
	})
	if err != nil {
		d.logger.Warn("Unable to get list of servers", "error", err)
		return nil, nil
	}

	if len(out.Nodes) == 0 {
		d.logger.Warn("no servers found")
		return
	}

	// shuffle the nodes to randomize the output
	out.Nodes.Shuffle()

	for _, o := range out.Nodes {
		name, dc := o.Node.Node, o.Node.Datacenter

		if agentdns.HasInvalidNameChar(name) {
			d.logger.Warn("Skipping invalid node for NS records", "node", name)
			continue
		}
		respDomain := d.getResponseDomain(questionName)
		fqdn := name + ".node." + dc + "." + respDomain
		fqdn = dns.Fqdn(strings.ToLower(fqdn))

		// NS record
		nsrr := &dns.NS{
			Hdr: dns.RR_Header{
				Name:   respDomain,
				Rrtype: dns.TypeNS,
				Class:  dns.ClassINET,
				Ttl:    ttlSeconds(cfg.NodeTTL),
			},
			Ns: fqdn,
		}
		ns = append(ns, nsrr)

		extra = append(extra, d.makeRecordFromNode(o.Node, dns.TypeANY, fqdn, cfg.NodeTTL, cn)...)

		// Give a maximum of 3 servers.
		if len(ns) >= 3 {
			return
		}
	}

	return
}

func (d *DNSServer) parseDatacenter(labels []string, datacenter *string) bool {
	switch len(labels) {
	case 1:
		*datacenter = labels[0]
		return true
	case 0:
		return true
	default:
		return false
	}
}

var (
	// errECSNotGlobal marks a response that is correct only for the subnet of
	// the client.
	errECSNotGlobal = errors.New("ECS response is not global") // semscope: allow(NASA-P10-06) a sentinel error that errors.Is compares.
	// errNameNotFound tells that the DNS name does not exist.
	errNameNotFound = errors.New("DNS name not found") // semscope: allow(NASA-P10-06) a sentinel error that errors.Is compares.
	// errNoData tells that the name has no records of the query type. RFC 2308
	// section 2.2 recommends a NODATA response of type 2. In this response,
	// the RCODE is NOERROR and the answer section is empty. The authority
	// section has the SOA record.
	errNoData = errors.New("no DNS Answer") // semscope: allow(NASA-P10-06) a sentinel error that errors.Is compares.
)

// ecsNotGlobalError wraps an error or nil. It shows that the EDNS client subnet
// source scope is not global.
type ecsNotGlobalError struct {
	error
}

func (e ecsNotGlobalError) Error() string {
	if e.error == nil {
		return ""
	}
	return e.error.Error()
}

func (e ecsNotGlobalError) Is(other error) bool {
	return other == errECSNotGlobal
}

func (e ecsNotGlobalError) Unwrap() error {
	return e.error
}

type queryLocality struct {
	// datacenter is the datacenter parsed from a label that has an explicit datacenter part.
	// Example query: <service>.virtual.<namespace>.ns.<partition>.ap.<datacenter>.dc.consul
	datacenter string

	// peer is the peer name parsed from a label that has explicit parts.
	// Example query: <service>.virtual.<namespace>.ns.<peer>.peer.<partition>.ap.consul
	peer string

	// peerOrDatacenter comes from a DNS query that has the datacenter or the
	// peer name in the same part.
	// Example query: <service>.virtual.<peerOrDatacenter>.consul
	//
	// Only a virtual query can use this field as a peer, because two
	// datacenters must not share a virtual IP. All other queries use it as a
	// datacenter.
	peerOrDatacenter string

	acl.EnterpriseMeta
}

func (l *queryLocality) effectiveDatacenter(defaultDC string) string {
	// Prefer the value parsed from a query with explicit parts: <namespace>.ns.<partition>.ap.<datacenter>.dc
	if l.datacenter != "" {
		return l.datacenter
	}
	// Fall back to the ambiguously parsed DC or Peer.
	if l.peerOrDatacenter != "" {
		return l.peerOrDatacenter
	}
	// If all are empty, use a default value.
	return defaultDC
}

// dnsQuery is a DNS query, parsed into its labels.
type dnsQuery struct {
	// name is the lower case name of the query without the domain.
	name string
	// respDomain is the domain of the response.
	respDomain string
	// kind is the label that gives the kind of query, for example "service".
	kind string
	// parts are the labels before the kind.
	parts []string
	// suffixes are the labels after the kind.
	suffixes []string
}

// parseQueryLabels finds the kind of the query from the labels of the name,
// from right to left.
func parseQueryLabels(labels []string, qType uint16) (kind string, parts, suffixes []string) {
	for i := len(labels) - 1; i >= 0; i-- {
		switch labels[i] {
		case queryKindService, queryKindConnect, queryKindVirtual, queryKindIngress, queryKindNode, queryKindQuery, queryKindAddr:
			return labels[i], labels[:i], labels[i+1:]
		default:
			// The "service" label is optional for an SRV query. The
			// function adds it, so that the service code path applies.
			if qType == dns.TypeSRV && strings.HasPrefix(labels[i], "_") {
				return queryKindService, labels[:i+1], labels[i+1:]
			}
		}
	}
	return "", nil, nil
}

// invalidName logs that the name of the query is not valid and returns
// errNameNotFound.
func (d *DNSServer) invalidName(qName string) error {
	d.logger.Warn("QName invalid", "qname", qName)
	return errNameNotFound
}

// dispatch parses a request and calls the applicable handler. cn gives the
// CNAME level of the lookup and the CNAME cache of the query.
func (d *DNSServer) dispatch(remoteAddr net.Addr, req, resp *dns.Msg, cn cnameScope) error {
	q := &dnsQuery{respDomain: d.getResponseDomain(req.Question[0].Name)}
	q.name = d.trimDomain(strings.ToLower(dns.Fqdn(req.Question[0].Name)))
	q.kind, q.parts, q.suffixes = parseQueryLabels(dns.SplitDomainName(q.name), req.Question[0].Qtype)
	if q.kind != queryKindAddr && len(q.parts) < 1 {
		return d.invalidName(q.name)
	}

	cfg := d.currentConfig()
	switch q.kind {
	case queryKindService:
		return d.dispatchService(cfg, q, req, resp, cn)
	case queryKindConnect, queryKindIngress:
		return d.dispatchGatewayService(cfg, q, req, resp, cn)
	case queryKindVirtual:
		return d.dispatchVirtual(cfg, q, resp)
	case queryKindNode:
		return d.dispatchNode(cfg, q, req, resp, cn)
	case queryKindQuery:
		return d.dispatchPreparedQuery(cfg, q, remoteAddr, req, resp, cn)
	case queryKindAddr:
		return d.dispatchAddr(cfg, q, req, resp)
	default:
		return d.invalidName(q.name)
	}
}

// dispatchService answers a service query. It tries the localities in their
// order and stops at the first lookup without an error.
func (d *DNSServer) dispatchService(cfg *dnsConfig, q *dnsQuery, req, resp *dns.Msg, cn cnameScope) error {
	localities, ok := d.parseSamenessGroupLocality(cfg, q.suffixes)
	if !ok {
		return d.invalidName(q.name)
	}
	service, tag := parseServiceLabels(q.parts)

	var err error
	for _, locality := range localities {
		d.logger.Debug("labels", "querySuffixes", q.suffixes)

		lookup := serviceLookup{
			Datacenter:     locality.effectiveDatacenter(d.agent.config().Datacenter),
			PeerName:       locality.peer,
			Service:        service,
			Tag:            tag,
			CNAMEs:         cn,
			EnterpriseMeta: locality.WithNames(),
		}
		// A lookup can use a datacenter or a peer, but not the two.
		if lookup.PeerName != "" {
			lookup.Datacenter = ""
		}

		err = d.serviceLookup(cfg, &lookup, req, resp)
		if err == nil {
			return nil
		}
	}

	// No locality gave an answer.
	return err
}

// parseServiceLabels returns the service and the tag of a service query.
func parseServiceLabels(parts []string) (service, tag string) {
	n := len(parts)
	assert.That(n > 0, "a service query must have a service label")

	// The RFC 2782 form: _name._tag.service.consul
	if n == 2 && strings.HasPrefix(parts[1], "_") && strings.HasPrefix(parts[0], "_") {
		tag = parts[1][1:]
		// _name._tcp.service.consul is the default form. It does not filter
		// on a tag.
		if tag == networkTCP {
			tag = ""
		}
		return parts[0][1:], tag
	}

	// The form of Consul 0.3 and before: tag[.tag].name.service.consul. The
	// tag can have a ".", so the function joins the parts again.
	if n >= 2 {
		tag = strings.Join(parts[:n-1], ".")
	}
	return parts[n-1], tag
}

// dispatchGatewayService answers a connect or an ingress query:
// name.connect.consul or name.ingress.consul. These queries do not
// support peers. A peer lookup must know the TLS, SNI and mesh gateway
// details, and an ingress gateway must not send a chained request to a peer.
func (d *DNSServer) dispatchGatewayService(cfg *dnsConfig, q *dnsQuery, req, resp *dns.Msg, cn cnameScope) error {
	locality, ok := d.parseLocality(q.suffixes, cfg)
	if !ok {
		return d.invalidName(q.name)
	}

	lookup := serviceLookup{
		Datacenter:     locality.effectiveDatacenter(d.agent.config().Datacenter),
		Service:        q.parts[len(q.parts)-1],
		Connect:        q.kind == queryKindConnect,
		Ingress:        q.kind == queryKindIngress,
		CNAMEs:         cn,
		EnterpriseMeta: locality.WithNames(),
	}
	return d.serviceLookup(cfg, &lookup, req, resp)
}

// dispatchVirtual answers a query for the virtual IP of a service.
func (d *DNSServer) dispatchVirtual(cfg *dnsConfig, q *dnsQuery, resp *dns.Msg) error {
	locality, ok := d.parseLocality(q.suffixes, cfg)
	if !ok {
		return d.invalidName(q.name)
	}

	args := structs.ServiceSpecificRequest{
		// The request has no datacenter, because a virtual IP query across
		// datacenters is not supported. Each datacenter allocates its virtual
		// IPs, so a virtual IP is not unique across all datacenters.
		PeerName:       locality.peer,
		ServiceName:    q.parts[len(q.parts)-1],
		EnterpriseMeta: locality.WithNames(),
		QueryOptions: structs.QueryOptions{
			Token: d.agent.tokens.UserToken(),
		},
	}
	if args.PeerName == "" {
		// The query has no explicit peer, so use the label that can be a
		// peer or a datacenter.
		args.PeerName = locality.peerOrDatacenter
	}

	var out string
	if err := d.agent.RPC(context.Background(), "Catalog.VirtualIPForService", &args, &out); err != nil {
		return err
	}
	if out != "" {
		resp.Answer = append(resp.Answer, &dns.A{
			Hdr: dns.RR_Header{
				Name:   q.name + q.respDomain,
				Rrtype: dns.TypeA,
				Class:  dns.ClassINET,
				Ttl:    ttlSeconds(cfg.NodeTTL),
			},
			A: net.ParseIP(out),
		})
	}
	return nil
}

// dispatchNode answers a node query.
func (d *DNSServer) dispatchNode(cfg *dnsConfig, q *dnsQuery, req, resp *dns.Msg, cn cnameScope) error {
	locality, ok := d.parseLocality(q.suffixes, cfg)
	if !ok {
		return d.invalidName(q.name)
	}

	// The catalog registers a node only in the default namespace, so the
	// query must not have a different namespace.
	if !locality.InDefaultNamespace() {
		return d.invalidName(q.name)
	}

	lookup := nodeLookup{
		Datacenter: locality.effectiveDatacenter(d.agent.config().Datacenter),
		PeerName:   locality.peer,
		// The node name can have a ".", so join all the parts.
		Node:           strings.Join(q.parts, "."),
		CNAMEs:         cn,
		EnterpriseMeta: locality.WithNames(),
	}
	// A lookup can use a datacenter or a peer, but not the two.
	if lookup.PeerName != "" {
		lookup.Datacenter = ""
	}
	return d.nodeLookup(cfg, &lookup, req, resp)
}

// dispatchPreparedQuery answers a prepared query. The response is correct only
// for the subnet of the client.
func (d *DNSServer) dispatchPreparedQuery(cfg *dnsConfig, q *dnsQuery, remoteAddr net.Addr, req, resp *dns.Msg, cn cnameScope) error {
	datacenter := d.agent.config().Datacenter
	if !d.parseDatacenter(q.suffixes, &datacenter) {
		return d.invalidName(q.name)
	}

	// If the first and the last parts start with "_", the query has the
	// RFC 2782 SRV form. Then the name of the prepared query can have a ".".
	var query string
	n := len(q.parts)
	if n >= 2 && strings.HasPrefix(q.parts[0], "_") && strings.HasPrefix(q.parts[n-1], "_") {
		// The last part is the protocol, which the agent ignores. The parts
		// before it are the name or the ID of the prepared query, after the
		// "_" prefix.
		query = strings.Join(q.parts[:n-1], ".")[1:]
	} else {
		// The name of the query can have a ".", so join all the parts.
		query = strings.Join(q.parts, ".")
	}

	err := d.preparedQueryLookup(cfg, datacenter, query, remoteAddr, req, resp, cn)
	return ecsNotGlobalError{error: err}
}

// dispatchAddr answers an addr query: <address>.addr.<suffixes>.<domain>. The
// address must be the label before "addr". The datacenter is optional.
func (d *DNSServer) dispatchAddr(cfg *dnsConfig, q *dnsQuery, req, resp *dns.Msg) error {
	if len(q.parts) != 1 {
		return d.invalidName(q.name)
	}
	// Only a label of an IPv4 or an IPv6 address in hex gives a record.
	if n := len(q.parts[0]) / 2; n != net.IPv4len && n != net.IPv6len {
		return nil
	}
	ip, err := hex.DecodeString(q.parts[0])
	if err != nil {
		return d.invalidName(q.name)
	}

	hdr := dns.RR_Header{
		Name:  q.name + q.respDomain,
		Class: dns.ClassINET,
		Ttl:   ttlSeconds(cfg.NodeTTL),
	}
	var rr dns.RR
	var wantType uint16
	switch len(ip) {
	case net.IPv4len:
		hdr.Rrtype = dns.TypeA
		rr = &dns.A{Hdr: hdr, A: ip}
		wantType = dns.TypeA
	case net.IPv6len:
		hdr.Rrtype = dns.TypeAAAA
		rr = &dns.AAAA{Hdr: hdr, AAAA: ip}
		wantType = dns.TypeAAAA
	default:
		return nil
	}

	// The record goes in the answer for a query of its type or of type ANY.
	// For other types, it goes in the extra records.
	if qType := req.Question[0].Qtype; qType == wantType || qType == dns.TypeANY {
		resp.Answer = append(resp.Answer, rr)
	} else {
		resp.Extra = append(resp.Extra, rr)
	}
	return nil
}

// trimDomain removes the domain or the alternative domain from query.
func (d *DNSServer) trimDomain(query string) string {
	longer := d.domain
	shorter := d.altDomain

	if len(shorter) > len(longer) {
		longer, shorter = shorter, longer
	}

	if strings.HasSuffix(query, "."+strings.TrimLeft(longer, ".")) {
		return strings.TrimSuffix(query, longer)
	}
	return strings.TrimSuffix(query, shorter)
}

// rCodeFromError return the appropriate DNS response code for a given error
func rCodeFromError(err error) int {
	// The ECS marker of dispatch wraps the error of the lookup. The response
	// code comes from the wrapped error.
	var ecs ecsNotGlobalError
	if errors.As(err, &ecs) {
		err = ecs.error
	}

	switch {
	case err == nil:
		return dns.RcodeSuccess
	case errors.Is(err, errNoData):
		return dns.RcodeSuccess
	case errors.Is(err, errNameNotFound):
		return dns.RcodeNameError
	case structs.IsErrNoDCPath(err) || structs.IsErrQueryNotFound(err):
		return dns.RcodeNameError
	default:
		return dns.RcodeServerFailure
	}
}

// nodeLookup answers a node query.
func (d *DNSServer) nodeLookup(cfg *dnsConfig, lookup *nodeLookup, req, resp *dns.Msg) error {
	// Only handle ANY, A, AAAA, and TXT type requests
	qType := req.Question[0].Qtype
	if qType != dns.TypeANY && qType != dns.TypeA && qType != dns.TypeAAAA && qType != dns.TypeTXT {
		return nil
	}

	// Make an RPC request
	args := &structs.NodeSpecificRequest{
		Datacenter: lookup.Datacenter,
		PeerName:   lookup.PeerName,
		Node:       lookup.Node,
		QueryOptions: structs.QueryOptions{
			Token:      d.agent.tokens.UserToken(),
			AllowStale: cfg.AllowStale,
		},
		EnterpriseMeta: lookup.EnterpriseMeta,
	}
	out, err := d.lookupNode(cfg, args)
	if err != nil {
		return fmt.Errorf("failed rpc request: %w", err)
	}

	// If we have no out.NodeServices.Nodeaddress, return not found!
	if out.NodeServices == nil {
		return errNameNotFound
	}

	// Add the node record
	n := out.NodeServices.Node

	metaTarget := &resp.Extra
	if qType == dns.TypeTXT || qType == dns.TypeANY {
		metaTarget = &resp.Answer
	}

	q := req.Question[0]
	// Only compute A and CNAME record if query is not TXT type
	if qType != dns.TypeTXT {
		records := d.makeRecordFromNode(n, q.Qtype, q.Name, cfg.NodeTTL, lookup.CNAMEs)
		resp.Answer = append(resp.Answer, records...)
	}

	if cfg.NodeMetaTXT || qType == dns.TypeTXT || qType == dns.TypeANY {
		metas := d.generateMeta(q.Name, n, cfg.NodeTTL)
		*metaTarget = append(*metaTarget, metas...)
	}
	return nil
}

// lookupNode gets the services of a node. If the result is too old, it gets
// the result again from the leader.
func (d *DNSServer) lookupNode(cfg *dnsConfig, args *structs.NodeSpecificRequest) (*structs.IndexedNodeServices, error) {
	out, err := d.fetchNodeServices(cfg.UseCache, args)
	if err != nil {
		return nil, err
	}
	if !d.tooStale(cfg, args.AllowStale, out.LastContact) {
		return out, nil
	}
	args.AllowStale = false
	return d.fetchNodeServices(false, args)
}

// fetchNodeServices gets the services of a node from the cache or with an RPC.
func (d *DNSServer) fetchNodeServices(useCache bool, args *structs.NodeSpecificRequest) (*structs.IndexedNodeServices, error) {
	if !useCache {
		var out structs.IndexedNodeServices
		if err := d.agent.RPC(context.Background(), "Catalog.NodeServices", args, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}

	raw, _, err := d.agent.cache.Get(context.TODO(), cachetype.NodeServicesName, args)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(*structs.IndexedNodeServices)
	if !ok {
		// This must not occur. The check prevents a panic.
		return nil, errors.New("internal error: response type not correct")
	}
	out := *reply
	return &out, nil
}

// tooStale tells if a result with the age lastContact is too old. Then the
// caller must get the result again without a stale read. If the result is
// old but not too old, it increments the stale counter.
func (d *DNSServer) tooStale(cfg *dnsConfig, allowStale bool, lastContact time.Duration) bool {
	if !allowStale {
		return false
	}
	if lastContact > cfg.MaxStale {
		d.logger.Warn("Query results too stale, re-requesting")
		return true
	}
	if lastContact > staleCounterThreshold {
		metrics.IncrCounter([]string{metricDNS, metricStaleQueries}, 1)
	}
	return false
}

// encodeKVasRFC1464 encodes a key-value pair as RFC 1464 specifies.
func encodeKVasRFC1464(key, value string) (txt string) {
	// For details on these replacements c.f. https://www.ietf.org/rfc/rfc1464.txt
	key = strings.ReplaceAll(key, "`", "``")
	key = strings.ReplaceAll(key, "=", "`=")

	// Put a backquote before each space at the start.
	leadingSpacesRE := regexp.MustCompile("^ +")
	numLeadingSpaces := len(leadingSpacesRE.FindString(key))
	key = leadingSpacesRE.ReplaceAllString(key, strings.Repeat("` ", numLeadingSpaces))

	// Put a backquote before each space at the end.
	trailingSpacesRE := regexp.MustCompile(" +$")
	numTrailingSpaces := len(trailingSpacesRE.FindString(key))
	key = trailingSpacesRE.ReplaceAllString(key, strings.Repeat("` ", numTrailingSpaces))

	value = strings.ReplaceAll(value, "`", "``")

	return key + "=" + value
}

// indexRRs populates a map which indexes a given list of RRs by name. NOTE that
// the names are all squashed to lower case so we can perform case-insensitive
// lookups; the RRs are not modified.
func indexRRs(rrs []dns.RR, index map[string]dns.RR) {
	for _, rr := range rrs {
		name := strings.ToLower(rr.Header().Name)
		if _, ok := index[name]; !ok {
			index[name] = rr
		}
	}
}

// syncExtra sets the extra records of resp to the smallest set that the answers
// need. The caller gives an index of the records, so that more than one call
// can use the same index. The function removes all other extra records, so use
// it only if the extra records are for SRV records.
func syncExtra(index map[string]dns.RR, resp *dns.Msg) {
	extra := make([]dns.RR, 0, len(resp.Answer))
	resolved := make(map[string]struct{}, len(resp.Answer))
	for _, ansRR := range resp.Answer {
		srv, ok := ansRR.(*dns.SRV)
		if !ok {
			continue
		}
		extra = appendSRVTarget(extra, index, resolved, srv.Target)
	}
	resp.Extra = extra
}

// appendSRVTarget appends the extra records of the SRV target to extra. It
// follows the CNAME records of the target for at most maxSRVHops records,
// and it does not add a name that is in resolved.
//
// The index has lower case names, so the compare ignores the case. The
// function does not change the records that it adds.
func appendSRVTarget(extra []dns.RR, index map[string]dns.RR, resolved map[string]struct{}, target string) []dns.RR {
	name := strings.ToLower(target)
	for hop := 0; hop < maxSRVHops; hop++ {
		if _, done := resolved[name]; done {
			return extra
		}
		resolved[name] = struct{}{}

		extraRR, found := index[name]
		if !found {
			return extra
		}
		extra = append(extra, extraRR)

		cname, isCNAME := extraRR.(*dns.CNAME)
		if !isCNAME {
			return extra
		}
		name = strings.ToLower(cname.Target)
	}
	return extra
}

// dnsBinaryTruncate finds the largest number of records that keeps the answer
// smaller than maxSize. It uses a binary search.
func dnsBinaryTruncate(resp *dns.Msg, maxSize int, index map[string]dns.RR, hasExtra bool) int {
	originalAnswser := resp.Answer
	startIndex := 0
	endIndex := len(resp.Answer) + 1
	for endIndex-startIndex > 1 {
		median := startIndex + (endIndex-startIndex)/2

		resp.Answer = originalAnswser[:median]
		if hasExtra {
			syncExtra(index, resp)
		}
		aLen := resp.Len()
		if aLen <= maxSize {
			if maxSize-aLen < 10 {
				// This size is correct. More records make the response too
				// large.
				return median
			}
			startIndex = median
		} else {
			endIndex = median
		}
	}
	return startIndex
}

// trimTCPResponse limit the MaximumSize of messages to 64k as it is the limit
// of DNS responses
func trimTCPResponse(req, resp *dns.Msg) (trimmed bool) {
	hasExtra := len(resp.Extra) > 0
	// There is some overhead, 65535 does not work
	maxSize := 65523 // 64k - 12 bytes DNS raw overhead

	// Use the extra records only when necessary. This prevents some function
	// calls and allocations.
	var index map[string]dns.RR

	// A response cannot have more than 4k records, also when the agent
	// compresses it. The binary search finds the size, but this limit makes
	// it faster.
	truncateAt := 4096
	if req.Question[0].Qtype == dns.TypeSRV {
		// More than 1024 SRV records do not fit in 64k
		truncateAt = 1024
	}
	if len(resp.Answer) > truncateAt {
		resp.Answer = resp.Answer[:truncateAt]
	}
	if hasExtra {
		index = make(map[string]dns.RR, len(resp.Extra))
		indexRRs(resp.Extra, index)
	}
	// Keep the response in 64k, the maximum size of a DNS message.
	return shrinkAnswers(resp, maxSize, maxSize, index, hasExtra)
}

// shrinkAnswers removes answers from resp until the size of resp is limit
// bytes or less, or one answer stays. It first removes the NS records. If the
// response is more than 100 bytes too large, a binary search finds the number
// of answers that fit in maxSize. It returns true if it removed records.
func shrinkAnswers(resp *dns.Msg, limit, maxSize int, index map[string]dns.RR, hasExtra bool) bool {
	shrunk := false
	// Each pass removes at least one answer, so the original number of
	// answers is a bound.
	for passes := len(resp.Answer); passes > 0 && len(resp.Answer) > 1 && resp.Len() > limit; passes-- {
		shrunk = true
		if len(resp.Ns) != 0 {
			resp.Ns = []dns.RR{}
		}
		if resp.Len()-maxSize > 100 {
			bestIndex := dnsBinaryTruncate(resp, maxSize, index, hasExtra)
			resp.Answer = resp.Answer[:bestIndex]
		} else {
			resp.Answer = resp.Answer[:len(resp.Answer)-1]
		}
		if hasExtra {
			syncExtra(index, resp)
		}
	}
	return shrunk
}

// udpMaxSize returns the largest size of the UDP response to req: 512 bytes,
// or the EDNS size of the client up to maxUDPDatagramSize. Above that size,
// UDP is not reliable.
func udpMaxSize(req *dns.Msg) int {
	maxSize := defaultMaxUDPSize
	if edns := req.IsEdns0(); edns != nil {
		maxSize = max(maxSize, int(edns.UDPSize()))
	}
	return min(maxSize, maxUDPDatagramSize)
}

// trimUDPResponse keeps a UDP response in the size limit of RFC 1035. It
// applies a fixed limit on the number of answers, which the configuration can
// decrease. Then it keeps the response in the size limit. It removes the
// extra records together with their answers.
func trimUDPResponse(req, resp *dns.Msg, udpAnswerLimit int) (trimmed bool) {
	numAnswers := len(resp.Answer)
	hasExtra := len(resp.Extra) > 0
	maxSize := udpMaxSize(req)

	// Use the extra records only when necessary. This prevents some function
	// calls and allocations.
	var index map[string]dns.RR
	if hasExtra {
		index = make(map[string]dns.RR, len(resp.Extra))
		indexRRs(resp.Extra, index)
	}

	// This cuts UDP responses to a useful but limited number of responses.
	maxAnswers := lib.MinInt(maxUDPAnswerLimit, udpAnswerLimit)
	compress := resp.Compress
	if maxSize == defaultMaxUDPSize && numAnswers > maxAnswers {
		// For a request without EDNS (512 bytes), Len calculates the size of
		// the response before the agent compresses it.
		resp.Compress = false
		resp.Answer = resp.Answer[:maxAnswers]
		if hasExtra {
			syncExtra(index, resp)
		}
	}

	// Keep the response in the size limit. RFC 1035 sets 512 bytes, and EDNS0
	// lets the client set a larger size. The size check uses the response
	// before the agent compresses it. Then the response stays in the limit
	// also if a server on the path expands it. If one record is too large,
	// the agent sends it. The limit removes 8 bytes for the UDP header.
	shrinkAnswers(resp, maxSize-8, maxSize, index, hasExtra)
	// For 512 non-eDNS responses, while we compute size non-compressed,
	// we send result compressed
	resp.Compress = compress
	return len(resp.Answer) < numAnswers
}

// trimDNSResponse trims the response for UDP or TCP.
func (d *DNSServer) trimDNSResponse(cfg *dnsConfig, network string, req, resp *dns.Msg) {
	var trimmed bool
	originalSize := resp.Len()
	originalNumRecords := len(resp.Answer)
	if network != networkTCP {
		trimmed = trimUDPResponse(req, resp, cfg.UDPAnswerLimit)
	} else {
		trimmed = trimTCPResponse(req, resp)
	}
	// Flag that there are more records to return in the UDP response
	if trimmed {
		if cfg.EnableTruncate {
			resp.Truncated = true
		}
		d.logger.Debug("DNS response too large, truncated",
			"protocol", network,
			"question", req.Question,
			"records", fmt.Sprintf("%d/%d", len(resp.Answer), originalNumRecords),
			"size", fmt.Sprintf("%d/%d", resp.Len(), originalSize),
		)
	}
}

// lookupServiceNodes returns nodes with a given service.
func (d *DNSServer) lookupServiceNodes(cfg *dnsConfig, lookup *serviceLookup) (structs.IndexedCheckServiceNodes, error) {
	serviceTags := []string{}
	if lookup.Tag != "" {
		serviceTags = []string{lookup.Tag}
	}
	args := structs.ServiceSpecificRequest{
		PeerName:    lookup.PeerName,
		Connect:     lookup.Connect,
		Ingress:     lookup.Ingress,
		Datacenter:  lookup.Datacenter,
		ServiceName: lookup.Service,
		ServiceTags: serviceTags,
		TagFilter:   lookup.Tag != "",
		QueryOptions: structs.QueryOptions{
			Token:            d.agent.tokens.UserToken(),
			AllowStale:       cfg.AllowStale,
			MaxAge:           cfg.CacheMaxAge,
			UseCache:         cfg.UseCache,
			MaxStaleDuration: cfg.MaxStale,
		},
		EnterpriseMeta: lookup.EnterpriseMeta,
	}

	out, _, err := d.agent.rpcClientHealth.ServiceNodes(context.TODO(), args)
	if err != nil {
		return out, err
	}

	// Remove the service nodes that fail the health checks. Copy the slice
	// first, because the result can come from the cache, and the cache must
	// not change.
	nodes := make(structs.CheckServiceNodes, len(out.Nodes))
	copy(nodes, out.Nodes)
	out.Nodes = nodes.Filter(cfg.OnlyPassing)
	return out, nil
}

// serviceLookup answers a service query.
func (d *DNSServer) serviceLookup(cfg *dnsConfig, lookup *serviceLookup, req, resp *dns.Msg) error {
	out, err := d.lookupServiceNodes(cfg, lookup)
	if err != nil {
		return fmt.Errorf("rpc request failed: %w", err)
	}

	// If we have no nodes, return not found!
	if len(out.Nodes) == 0 {
		return errNameNotFound
	}

	// Perform a random shuffle
	out.Nodes.Shuffle()

	ttl := cfg.serviceTTL(lookup.Service)
	d.serviceRecords(cfg, lookup, out.Nodes, req, resp, ttl)

	if len(resp.Answer) == 0 {
		return errNoData
	}
	return nil
}

func ednsSubnetForRequest(req *dns.Msg) *dns.EDNS0_SUBNET {
	// IsEdns0 returns the EDNS RR if present or nil otherwise
	edns := req.IsEdns0()

	if edns == nil {
		return nil
	}

	for _, o := range edns.Option {
		if subnet, ok := o.(*dns.EDNS0_SUBNET); ok {
			return subnet
		}
	}

	return nil
}

// preparedQueryLookup answers a prepared query.
func (d *DNSServer) preparedQueryLookup(cfg *dnsConfig, datacenter, query string, remoteAddr net.Addr, req, resp *dns.Msg, cn cnameScope) error {
	args := d.preparedQueryArgs(cfg, datacenter, query, remoteAddr, req)
	out, err := d.lookupPreparedQuery(cfg, args)
	if err != nil {
		return err
	}

	// TODO (slackpad): The agent gets the full response, because it removes
	// the duplicates. Find a safe limit. For example, 10*maxUDPAnswerLimit
	// can decrease the bandwidth when thousands of nodes are available.
	ttl := d.preparedQueryTTL(cfg, out, query)

	if len(out.Nodes) == 0 {
		return errNameNotFound
	}

	// The lookup needs only the datacenter, because a prepared query does
	// not support peers.
	lookup := serviceLookup{Datacenter: out.Datacenter, CNAMEs: cn}
	d.serviceRecords(cfg, &lookup, out.Nodes, req, resp, ttl)

	if len(resp.Answer) == 0 {
		return errNoData
	}
	return nil
}

// preparedQueryArgs returns the request that runs a prepared query.
func (d *DNSServer) preparedQueryArgs(cfg *dnsConfig, datacenter, query string, remoteAddr net.Addr, req *dns.Msg) *structs.PreparedQueryExecuteRequest {
	args := &structs.PreparedQueryExecuteRequest{
		Datacenter:    datacenter,
		QueryIDOrName: query,
		QueryOptions: structs.QueryOptions{
			Token:      d.agent.tokens.UserToken(),
			AllowStale: cfg.AllowStale,
			MaxAge:     cfg.CacheMaxAge,
		},

		// The DNS interface cannot send more query parameters. So the request
		// always has the data of the local agent, and the server can sort
		// the results by the distance from the agent.
		Agent: structs.QuerySource{
			Datacenter:    d.agent.config().Datacenter,
			Segment:       d.agent.config().SegmentName,
			Node:          d.agent.config().NodeName,
			NodePartition: d.agent.config().PartitionOrEmpty(),
		},
	}

	if subnet := ednsSubnetForRequest(req); subnet != nil {
		args.Source.Ip = subnet.Address.String()
		return args
	}
	switch v := remoteAddr.(type) {
	case *net.UDPAddr:
		args.Source.Ip = v.IP.String()
	case *net.TCPAddr:
		args.Source.Ip = v.IP.String()
	case *net.IPAddr:
		args.Source.Ip = v.IP.String()
	}
	return args
}

// preparedQueryTTL returns the TTL of the result of a prepared query. The
// server examines the TTL when it creates the query, but the function
// examines it again. If the query has no TTL, the function uses the TTL of
// the service from the agent configuration.
func (d *DNSServer) preparedQueryTTL(cfg *dnsConfig, out *structs.PreparedQueryExecuteResponse, query string) time.Duration {
	if out.DNS.TTL == "" {
		return cfg.serviceTTL(out.Service)
	}
	ttl, err := time.ParseDuration(out.DNS.TTL)
	if err != nil {
		d.logger.Warn("Failed to parse TTL for prepared query , ignoring",
			"ttl", out.DNS.TTL,
			"prepared_query", query,
		)
	}
	return ttl
}

// lookupPreparedQuery runs a prepared query. If the result is too old, it runs
// the query again on the leader.
func (d *DNSServer) lookupPreparedQuery(cfg *dnsConfig, args *structs.PreparedQueryExecuteRequest) (*structs.PreparedQueryExecuteResponse, error) {
	out, err := d.fetchPreparedQuery(cfg.UseCache, args)
	if err != nil {
		return nil, err
	}
	if !d.tooStale(cfg, args.AllowStale, out.LastContact) {
		return out, nil
	}
	args.AllowStale = false
	return d.fetchPreparedQuery(cfg.UseCache, args)
}

// fetchPreparedQuery runs a prepared query from the cache or with an RPC.
func (d *DNSServer) fetchPreparedQuery(useCache bool, args *structs.PreparedQueryExecuteRequest) (*structs.PreparedQueryExecuteResponse, error) {
	if !useCache {
		var out structs.PreparedQueryExecuteResponse
		if err := d.agent.RPC(context.Background(), "PreparedQuery.Execute", args, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}

	raw, m, err := d.agent.cache.Get(context.TODO(), cachetype.PreparedQueryName, args)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(*structs.PreparedQueryExecuteResponse)
	if !ok {
		// This must not occur. The check prevents a panic.
		return nil, errors.New("internal error: response type not correct")
	}

	logging.Trace(d.logCtx, d.logger, "cache results for prepared query",
		"cache_hit", m.Hit,
		"prepared_query", args.QueryIDOrName,
	)
	out := *reply
	return &out, nil
}

// serviceRecords adds the records of the nodes of a service lookup to resp.
func (d *DNSServer) serviceRecords(cfg *dnsConfig, lookup *serviceLookup, nodes structs.CheckServiceNodes, req, resp *dns.Msg, ttl time.Duration) {
	if req.Question[0].Qtype == dns.TypeSRV {
		d.serviceSRVRecords(cfg, lookup, nodes, req, resp, ttl)
		return
	}
	d.serviceNodeRecords(cfg, lookup, nodes, req, resp, ttl)
}

// serviceNodeRecords adds the node records of a service lookup to resp.
func (d *DNSServer) serviceNodeRecords(cfg *dnsConfig, lookup *serviceLookup, nodes structs.CheckServiceNodes, req, resp *dns.Msg, ttl time.Duration) {
	handled := make(map[string]struct{})
	var answerCNAME []dns.RR

	count := 0
	for _, node := range nodes {
		records, extra := d.nodeServiceRecords(cfg, lookup, node, req, ttl)
		assert.That(len(extra) == 0, "only an SRV lookup gives extra records")
		if len(records) == 0 {
			continue
		}

		// Do not add a record two times. This can occur if a node has the
		// same service on more than one port.
		key := records[0].String()
		if _, ok := handled[key]; ok {
			continue
		}
		handled[key] = struct{}{}

		// Keep the first CNAME and its records, but do not add them to the
		// answer yet. The function adds them only if it finds no other
		// record.
		if _, isCNAME := records[0].(*dns.CNAME); isCNAME {
			if len(answerCNAME) == 0 {
				answerCNAME = records
			}
			continue
		}

		resp.Answer = append(resp.Answer, records...)
		count++
		if count == cfg.ARecordLimit {
			// Stop at the limit. A limit of 0 has no effect.
			return
		}
	}

	if len(resp.Answer) == 0 && len(answerCNAME) > 0 {
		resp.Answer = answerCNAME
	}
}

func findWeight(node structs.CheckServiceNode) int {
	// If only_passing is false, the lookup returns the nodes with the warning
	// status and the healthy nodes. These default weights apply when the
	// client supports weights but the server does not.
	weightPassing := 1
	weightWarning := 1
	if node.Service.Weights != nil {
		weightPassing = node.Service.Weights.Passing
		weightWarning = node.Service.Weights.Warning
	}
	serviceChecks := make(api.HealthChecks, 0)
	for _, c := range node.Checks {
		if c.ServiceName == node.Service.Service || c.ServiceName == "" {
			healthCheck := &api.HealthCheck{
				Node:        c.Node,
				CheckID:     string(c.CheckID),
				Name:        c.Name,
				Status:      c.Status,
				Notes:       c.Notes,
				Output:      c.Output,
				ServiceID:   c.ServiceID,
				ServiceName: c.ServiceName,
				ServiceTags: c.ServiceTags,
			}
			serviceChecks = append(serviceChecks, healthCheck)
		}
	}
	status := serviceChecks.AggregatedStatus()
	switch status {
	case api.HealthWarning:
		return weightWarning
	case api.HealthPassing:
		return weightPassing
	case api.HealthMaint:
		// This value is not used.
		return 0
	case api.HealthCritical:
		// This must not occur, because the lookup removed these nodes.
		return 0
	default:
		// When non-standard status, return 1
		return 1
	}
}

func (d *DNSServer) encodeIPAsFqdn(questionName string, lookup *serviceLookup, ip net.IP) string {
	ipv4 := ip.To4()
	respDomain := d.getResponseDomain(questionName)
	ipStr := hex.EncodeToString(ip)
	if ipv4 != nil {
		ipStr = ipStr[len(ipStr)-(net.IPv4len*2):]
	}
	if lookup.PeerName != "" {
		// For a peer, the addr FQDN has no datacenter. The addr endpoint
		// ignores the datacenter, but the name without it is clearer.
		return fmt.Sprintf("%s.addr.%s", ipStr, respDomain)
	}
	return fmt.Sprintf("%s.addr.%s.%s", ipStr, lookup.Datacenter, respDomain)
}

func makeARecord(qType uint16, ip net.IP, ttl time.Duration) dns.RR {
	var ipRecord dns.RR
	ipv4 := ip.To4()
	if ipv4 != nil {
		if qType == dns.TypeSRV || qType == dns.TypeA || qType == dns.TypeANY || qType == dns.TypeNS || qType == dns.TypeTXT {
			ipRecord = &dns.A{
				Hdr: dns.RR_Header{
					Rrtype: dns.TypeA,
					Class:  dns.ClassINET,
					Ttl:    ttlSeconds(ttl),
				},
				A: ipv4,
			}
		}
	} else if qType == dns.TypeSRV || qType == dns.TypeAAAA || qType == dns.TypeANY || qType == dns.TypeNS || qType == dns.TypeTXT {
		ipRecord = &dns.AAAA{
			Hdr: dns.RR_Header{
				Rrtype: dns.TypeAAAA,
				Class:  dns.ClassINET,
				Ttl:    ttlSeconds(ttl),
			},
			AAAA: ip,
		}
	}
	return ipRecord
}

// addrTranslateFor returns the address types that a query of type qType
// accepts.
func addrTranslateFor(qType uint16) TranslateAddressAccept {
	switch qType {
	case dns.TypeA:
		return TranslateAddressAcceptDomain | TranslateAddressAcceptIPv4
	case dns.TypeAAAA:
		return TranslateAddressAcceptDomain | TranslateAddressAcceptIPv6
	default:
		return TranslateAddressAcceptDomain | TranslateAddressAcceptAny
	}
}

// srvRecord returns an SRV record for the service of node with the target
// name target.
func (d *DNSServer) srvRecord(lookup *serviceLookup, node structs.CheckServiceNode, name, target string, ttl time.Duration) *dns.SRV {
	port := d.agent.TranslateServicePort(lookup.Datacenter, node.Service.Port, node.Service.TaggedAddresses)
	return &dns.SRV{
		Hdr: dns.RR_Header{
			Name:   name,
			Rrtype: dns.TypeSRV,
			Class:  dns.ClassINET,
			Ttl:    ttlSeconds(ttl),
		},
		Priority: 1,
		Weight:   clampUint16(findWeight(node)),
		Port:     clampUint16(port),
		Target:   target,
	}
}

// makeRecordFromNode returns the A or AAAA record of a node. If the address of
// the node is a name, it returns a CNAME record and the records of the target.
func (d *DNSServer) makeRecordFromNode(node *structs.Node, qType uint16, qName string, ttl time.Duration, cn cnameScope) []dns.RR {
	addr := d.agent.TranslateAddress(node.Datacenter, node.Address, node.TaggedAddresses, addrTranslateFor(qType))
	ip := net.ParseIP(addr)

	var res []dns.RR

	if ip == nil {
		res = append(res, &dns.CNAME{
			Hdr: dns.RR_Header{
				Name:   qName,
				Rrtype: dns.TypeCNAME,
				Class:  dns.ClassINET,
				Ttl:    ttlSeconds(ttl),
			},
			Target: dns.Fqdn(node.Address),
		})

		res = append(res, d.resolveCNAME(d.currentConfig(), dns.Fqdn(node.Address), cn)...)

		return res
	}

	ipRecord := makeARecord(qType, ip, ttl)
	if ipRecord == nil {
		return nil
	}

	ipRecord.Header().Name = qName
	return []dns.RR{ipRecord}
}

// makeRecordFromServiceNode returns the records of a service on a node. For an
// SRV query, the answer is an SRV record, and the extra records have the A
// record of the node IP. For other queries, the answer is an A record.
func (d *DNSServer) makeRecordFromServiceNode(lookup *serviceLookup, serviceNode structs.CheckServiceNode, addr net.IP, req *dns.Msg, ttl time.Duration) (answers, extra []dns.RR) {
	q := req.Question[0]
	ipRecord := makeARecord(q.Qtype, addr, ttl)
	if ipRecord == nil {
		return nil, nil
	}

	if q.Qtype == dns.TypeSRV {
		respDomain := d.getResponseDomain(q.Name)
		nodeFQDN := nodeCanonicalDNSName(lookup, serviceNode.Node.Node, respDomain)
		answers = []dns.RR{d.srvRecord(lookup, serviceNode, q.Name, nodeFQDN, ttl)}

		ipRecord.Header().Name = nodeFQDN
		return answers, []dns.RR{ipRecord}
	}

	ipRecord.Header().Name = q.Name
	return []dns.RR{ipRecord}, nil
}

// makeRecordFromIP returns the records of a service with an IP address. For an
// SRV query, the answer is an SRV record, and the extra records have the A
// record of the IP. For other queries, the answer is an A record.
func (d *DNSServer) makeRecordFromIP(lookup *serviceLookup, addr net.IP, serviceNode structs.CheckServiceNode, req *dns.Msg, ttl time.Duration) (answers, extra []dns.RR) {
	q := req.Question[0]
	ipRecord := makeARecord(q.Qtype, addr, ttl)
	if ipRecord == nil {
		return nil, nil
	}

	if q.Qtype == dns.TypeSRV {
		ipFQDN := d.encodeIPAsFqdn(q.Name, lookup, addr)
		answers = []dns.RR{d.srvRecord(lookup, serviceNode, q.Name, ipFQDN, ttl)}

		ipRecord.Header().Name = ipFQDN
		return answers, []dns.RR{ipRecord}
	}

	ipRecord.Header().Name = q.Name
	return []dns.RR{ipRecord}, nil
}

// makeRecordFromFQDN returns the records of a service with a name as its
// address. For an SRV query, the answer is an SRV record, and the extra
// records have the records of the name. For other queries, the answer is a
// CNAME record and the records of the name.
func (d *DNSServer) makeRecordFromFQDN(cfg *dnsConfig, lookup *serviceLookup, fqdn string, serviceNode structs.CheckServiceNode, req *dns.Msg, ttl time.Duration) (answers, extra []dns.RR) {
	edns := req.IsEdns0() != nil
	q := req.Question[0]

	additional := cnameAddresses(d.resolveCNAME(cfg, dns.Fqdn(fqdn), lookup.CNAMEs), ttl, edns)

	if q.Qtype == dns.TypeSRV {
		answers = []dns.RR{d.srvRecord(lookup, serviceNode, q.Name, dns.Fqdn(fqdn), ttl)}
		return answers, additional
	}

	answers = make([]dns.RR, 0, 1+len(additional))
	answers = append(answers, &dns.CNAME{
		Hdr: dns.RR_Header{
			Name:   q.Name,
			Rrtype: dns.TypeCNAME,
			Class:  dns.ClassINET,
			Ttl:    ttlSeconds(ttl),
		},
		Target: dns.Fqdn(fqdn),
	})
	answers = append(answers, additional...)

	return answers, nil
}

// cnameAddresses returns the CNAME, A and AAAA records of rrs with the TTL
// ttl. Without EDNS, it returns at most maxRecurseRecords records.
func cnameAddresses(rrs []dns.RR, ttl time.Duration, edns bool) []dns.RR {
	var out []dns.RR
	for _, rr := range rrs {
		switch rr.Header().Rrtype {
		case dns.TypeCNAME, dns.TypeA, dns.TypeAAAA:
			// Set the TTL of the record.
			rr.Header().Ttl = ttlSeconds(ttl)
			out = append(out, rr)
			if len(out) == maxRecurseRecords && !edns {
				return out
			}
		}
	}
	return out
}

// nodeServiceRecords returns the answers and the extra records of the service
// of node.
func (d *DNSServer) nodeServiceRecords(cfg *dnsConfig, lookup *serviceLookup, node structs.CheckServiceNode, req *dns.Msg, ttl time.Duration) (answers, extra []dns.RR) {
	addrTranslate := addrTranslateFor(req.Question[0].Qtype)

	// For a peering lookup, the datacenter is empty when the agent translates
	// the address. This is correct, because the agent always prefers the WAN
	// address.
	serviceAddr := d.agent.TranslateServiceAddress(lookup.Datacenter, node.Service.Address, node.Service.TaggedAddresses, addrTranslate)
	nodeAddr := d.agent.TranslateAddress(node.Node.Datacenter, node.Node.Address, node.Node.TaggedAddresses, addrTranslate)
	if serviceAddr == "" && nodeAddr == "" {
		return nil, nil
	}

	nodeIPAddr := net.ParseIP(nodeAddr)
	serviceIPAddr := net.ParseIP(serviceAddr)

	// There is no service address and the node address is an IP
	if serviceAddr == "" && nodeIPAddr != nil {
		if node.Node.Address != nodeAddr {
			// Do not CNAME node address in case of WAN address
			return d.makeRecordFromIP(lookup, nodeIPAddr, node, req, ttl)
		}

		return d.makeRecordFromServiceNode(lookup, node, nodeIPAddr, req, ttl)
	}

	// There is no service address and the node address is a FQDN (external service)
	if serviceAddr == "" {
		return d.makeRecordFromFQDN(cfg, lookup, nodeAddr, node, req, ttl)
	}

	// The service address is an IP
	if serviceIPAddr != nil {
		return d.makeRecordFromIP(lookup, serviceIPAddr, node, req, ttl)
	}

	// If the service address is a CNAME for the service of the query, use the
	// node address.
	if dns.Fqdn(serviceAddr) == req.Question[0].Name && nodeIPAddr != nil {
		return d.makeRecordFromServiceNode(lookup, node, nodeIPAddr, req, ttl)
	}

	// The service address is a FQDN (external service)
	return d.makeRecordFromFQDN(cfg, lookup, serviceAddr, node, req, ttl)
}

func (d *DNSServer) generateMeta(qName string, node *structs.Node, ttl time.Duration) []dns.RR {
	extra := make([]dns.RR, 0, len(node.Meta))
	for key, value := range node.Meta {
		txt := value
		if !strings.HasPrefix(strings.ToLower(key), "rfc1035-") {
			txt = encodeKVasRFC1464(key, value)
		}

		extra = append(extra, &dns.TXT{
			Hdr: dns.RR_Header{
				Name:   qName,
				Rrtype: dns.TypeTXT,
				Class:  dns.ClassINET,
				Ttl:    ttlSeconds(ttl),
			},
			Txt: []string{txt},
		})
	}
	return extra
}

// serviceSRVRecords adds the SRV records of a service lookup to resp.
func (d *DNSServer) serviceSRVRecords(cfg *dnsConfig, lookup *serviceLookup, nodes structs.CheckServiceNodes, req, resp *dns.Msg, ttl time.Duration) {
	handled := make(map[string]struct{})

	for _, node := range nodes {
		// Avoid duplicate entries, possible if a node has
		// the same service the same port, etc.

		// For a peering lookup, the datacenter is empty when the agent
		// translates the address. This is correct, because the agent always
		// prefers the WAN address.
		serviceAddress := d.agent.TranslateServiceAddress(lookup.Datacenter, node.Service.Address, node.Service.TaggedAddresses, TranslateAddressAcceptAny)
		servicePort := d.agent.TranslateServicePort(lookup.Datacenter, node.Service.Port, node.Service.TaggedAddresses)
		tuple := fmt.Sprintf("%s:%s:%d", node.Node.Node, serviceAddress, servicePort)
		if _, ok := handled[tuple]; ok {
			continue
		}
		handled[tuple] = struct{}{}

		answers, extra := d.nodeServiceRecords(cfg, lookup, node, req, ttl)

		respDomain := d.getResponseDomain(req.Question[0].Name)
		resp.Answer = append(resp.Answer, answers...)
		resp.Extra = append(resp.Extra, extra...)

		if cfg.NodeMetaTXT {
			resp.Extra = append(resp.Extra, d.generateMeta(nodeCanonicalDNSName(lookup, node.Node.Node, respDomain), node.Node, ttl)...)
		}
	}
}

// handleRecurse sends a query to the recursors and writes the first
// applicable response.
func (d *DNSServer) handleRecurse(resp dns.ResponseWriter, req *dns.Msg) {
	cfg := d.currentConfig()

	q := req.Question[0]
	network := clientNetwork(resp)
	defer func(s time.Time) {
		d.logger.Debug("request served from client",
			"question", q,
			"network", network,
			"latency", time.Since(s).String(),
			"client", resp.RemoteAddr().String(),
			"client_network", resp.RemoteAddr().Network(),
		)
	}(time.Now())

	c := &dns.Client{Net: network, Timeout: cfg.RecursorTimeout}
	for _, idx := range cfg.RecursorStrategy.Indexes(len(cfg.Recursors)) {
		recursor := cfg.Recursors[idx]
		r, rtt, err := c.Exchange(req, recursor)
		// A response with a code other than success or name error is not
		// applicable. Try the next recursor, if there is one.
		if r != nil && (r.Rcode != dns.RcodeSuccess && r.Rcode != dns.RcodeNameError) {
			d.logger.Debug("recurse failed for question",
				"question", q,
				"rtt", rtt,
				"recursor", recursor,
				"rcode", dns.RcodeToString[r.Rcode],
			)
			continue
		}
		if err == nil || (r != nil && r.Truncated) {
			// The agent does not know if the recursor compressed the
			// response. A response that is not compressed can be too large
			// for the packet, so compress it again.
			r.Compress = !cfg.DisableCompression

			d.logger.Debug("recurse succeeded for question",
				"question", q,
				"rtt", rtt,
				"recursor", recursor,
			)
			if werr := resp.WriteMsg(r); werr != nil {
				d.logger.Warn("failed to respond", "error", werr)
			}
			return
		}
		d.logger.Error("recurse failed", "error", err)
	}

	d.recurseFailed(cfg, resp, req)
}

// recurseFailed sends SERVFAIL, because all the recursors failed.
func (d *DNSServer) recurseFailed(cfg *dnsConfig, resp dns.ResponseWriter, req *dns.Msg) {
	d.logger.Error("all resolvers failed for question from client",
		"question", req.Question[0],
		"client", resp.RemoteAddr().String(),
		"client_network", resp.RemoteAddr().Network(),
	)
	m := &dns.Msg{}
	m.SetReply(req)
	m.Compress = !cfg.DisableCompression
	m.RecursionAvailable = true
	m.SetRcode(req, dns.RcodeServerFailure)
	if edns := req.IsEdns0(); edns != nil {
		setEDNS(req, m, true)
	}
	if err := resp.WriteMsg(m); err != nil {
		d.logger.Warn("failed to respond", "error", err)
	}
}

// resolveCNAME returns the records of name, the target of a CNAME record. For
// a name in the domain of the agent, it reads the result of an internal lookup
// from the cache of the query. If the cache has no result, it records the
// lookup as pending. resolvePendingCNAMEs runs the pending lookups later, so
// this function does not call dispatch, and the code has no recursion.
func (d *DNSServer) resolveCNAME(cfg *dnsConfig, name string, cn cnameScope) []dns.RR {
	assert.That(cn.cache != nil, "a CNAME lookup must have a cache")

	// If the CNAME target is in the domain of the agent, resolve it here. DNS
	// names ignore the case, so compare in lower case. d.domain and
	// d.altDomain are already in lower case.
	if ln := strings.ToLower(name); strings.HasSuffix(ln, "."+d.domain) || strings.HasSuffix(ln, "."+d.altDomain) {
		if cn.level < 1 {
			d.logger.Error("Infinite recursion detected for name, won't perform any CNAME resolution.", "name", name)
			return nil
		}
		return cn.cache.internalRecords(cnameKey{name: name, level: cn.level})
	}

	if rrs, ok := cn.cache.external[name]; ok {
		return copyRecords(rrs)
	}
	rrs := d.recurseCNAME(cfg, name)
	cn.cache.external[name] = rrs
	return copyRecords(rrs)
}

// recurseCNAME asks the recursors for the A records of name.
func (d *DNSServer) recurseCNAME(cfg *dnsConfig, name string) []dns.RR {
	// Do nothing if we don't have a recursor
	if len(cfg.Recursors) == 0 {
		return nil
	}

	// Ask for any A records
	m := new(dns.Msg)
	m.SetQuestion(name, dns.TypeA)

	// Make a DNS lookup request
	c := &dns.Client{Net: "udp", Timeout: cfg.RecursorTimeout}
	var r *dns.Msg
	var rtt time.Duration
	var err error
	for _, idx := range cfg.RecursorStrategy.Indexes(len(cfg.Recursors)) {
		recursor := cfg.Recursors[idx]
		r, rtt, err = c.Exchange(m, recursor)
		if err == nil {
			d.logger.Debug("cname recurse RTT for name",
				"name", name,
				"rtt", rtt,
			)
			return r.Answer
		}
		d.logger.Error("cname recurse failed for name",
			"name", name,
			"error", err,
		)
	}
	d.logger.Error("all resolvers failed for name", "name", name)
	return nil
}

// cnameKey names an internal CNAME lookup: the target name and the CNAME level
// of the lookup.
type cnameKey struct {
	name  string
	level int
}

// cnameCache holds the results of the CNAME lookups of one DNS query.
// dispatch does not resolve an internal CNAME itself, because that is
// recursion. It reads the result here, or it records the lookup as pending.
type cnameCache struct {
	internal map[cnameKey][]dns.RR
	external map[string][]dns.RR
	pending  map[cnameKey]struct{}
	queue    []cnameKey
	// misses counts the internal lookups that found no result.
	misses int
}

// cnameScope is the CNAME level of a lookup and the cache of its query. A
// lookup at level 0 does not resolve an internal CNAME.
type cnameScope struct {
	level int
	cache *cnameCache
}

// newCNAMECache returns an empty CNAME cache.
func newCNAMECache() *cnameCache {
	return &cnameCache{
		internal: make(map[cnameKey][]dns.RR),
		external: make(map[string][]dns.RR),
		pending:  make(map[cnameKey]struct{}),
	}
}

// internalRecords returns a copy of the result of the lookup k. If the cache
// has no result, it records k as pending and returns nil.
func (c *cnameCache) internalRecords(k cnameKey) []dns.RR {
	rrs, ok := c.internal[k]
	if !ok {
		c.misses++
		c.addPending(k)
		return nil
	}
	return copyRecords(rrs)
}

// addPending adds k to the pending lookups one time.
func (c *cnameCache) addPending(k cnameKey) {
	if _, ok := c.pending[k]; ok {
		return
	}
	c.pending[k] = struct{}{}
	c.queue = append(c.queue, k)
}

// takePending returns the pending lookups, lowest level first, and clears the
// queue.
func (c *cnameCache) takePending() []cnameKey {
	todo := c.queue
	c.queue = nil
	clear(c.pending)
	slices.SortStableFunc(todo, compareCNAMELevel)
	return todo
}

// compareCNAMELevel orders two lookups by their level.
func compareCNAMELevel(a, b cnameKey) int {
	return a.level - b.level
}

// copyRecords returns a deep copy of rrs. The callers change the TTL of the
// records, so two answers must not share a record.
func copyRecords(rrs []dns.RR) []dns.RR {
	if rrs == nil {
		return nil
	}
	out := make([]dns.RR, len(rrs))
	for i, rr := range rrs {
		out[i] = dns.Copy(rr)
	}
	return out
}

// resolvePendingCNAMEs runs the pending internal CNAME lookups of cache. A
// lookup of level L needs only lookups of level L-1, and each round runs the
// lowest levels first. So maxRecursionLevelDefault rounds give a result to
// each lookup.
func (d *DNSServer) resolvePendingCNAMEs(cache *cnameCache) {
	assert.That(cache != nil, "the CNAME cache must be set")
	for round := 0; round < maxRecursionLevelDefault && len(cache.queue) > 0; round++ {
		for _, k := range cache.takePending() {
			d.runCNAMELookup(k, cache)
		}
	}
}

// runCNAMELookup runs the lookup k with dispatch at the next lower level, and
// keeps its answer in the cache. If the lookup needs a result that the cache
// does not have yet, k stays pending for the next round.
func (d *DNSServer) runCNAMELookup(k cnameKey, cache *cnameCache) {
	assert.That(k.level >= 1, "an internal CNAME lookup must have a level of 1 or more")
	req := &dns.Msg{}
	resp := &dns.Msg{}
	req.SetQuestion(k.name, dns.TypeANY)

	misses := cache.misses
	err := d.dispatch(nil, req, resp, cnameScope{level: k.level - 1, cache: cache})
	if cache.misses > misses {
		cache.addPending(k)
		return
	}
	if err != nil {
		d.logger.Debug("internal CNAME lookup failed", "name", k.name, "error", err)
	}
	cache.internal[k] = resp.Answer
}
