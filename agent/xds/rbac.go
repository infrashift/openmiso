// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_rbac_v3 "github.com/envoyproxy/go-control-plane/envoy/config/rbac/v3"
	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_http_header_to_meta_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/header_to_metadata/v3"
	envoy_http_rbac_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/rbac/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	envoy_network_rbac_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/rbac/v3"
	envoy_matcher_v3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

func makeRBACNetworkFilter(
	intentions structs.SimplifiedIntentions,
	intentionDefaultAllow bool,
	localInfo rbacLocalInfo,
	peerTrustBundles []*pbpeering.PeeringTrustBundle,
) (*envoy_listener_v3.Filter, error) {
	rules, err := makeRBACRules(intentions, intentionDefaultAllow, localInfo, false, peerTrustBundles, nil)
	if err != nil {
		return nil, err
	}

	cfg := &envoy_network_rbac_v3.RBAC{
		StatPrefix: "connect_authz",
		Rules:      rules,
	}
	return makeFilter("envoy.filters.network.rbac", cfg)
}

func makeRBACHTTPFilter(
	intentions structs.SimplifiedIntentions,
	intentionDefaultAllow bool,
	localInfo rbacLocalInfo,
	peerTrustBundles []*pbpeering.PeeringTrustBundle,
	providerMap map[string]*structs.JWTProviderConfigEntry,
) (*envoy_http_v3.HttpFilter, error) {
	rules, err := makeRBACRules(intentions, intentionDefaultAllow, localInfo, true, peerTrustBundles, providerMap)
	if err != nil {
		return nil, err
	}

	cfg := &envoy_http_rbac_v3.RBAC{
		Rules: rules,
	}
	return makeEnvoyHTTPFilter("envoy.filters.http.rbac", cfg)
}

func intentionListToIntermediateRBACForm(
	intentions structs.SimplifiedIntentions,
	localInfo rbacLocalInfo,
	isHTTP bool,
	trustBundlesByPeer map[string]*pbpeering.PeeringTrustBundle,
	providerMap map[string]*structs.JWTProviderConfigEntry,
) ([]*rbacIntention, error) {
	sort.Sort(structs.IntentionPrecedenceSorter(intentions))

	// Omit any lower-precedence intentions that share the same source.
	intentions = removeSameSourceIntentions(intentions)

	rbacIxns := make([]*rbacIntention, 0, len(intentions))
	for _, ixn := range intentions {
		// trustBundle is only applicable to imported services
		trustBundle, ok := trustBundlesByPeer[ixn.SourcePeer]
		if ixn.SourcePeer != "" && !ok {
			// If the intention defines a source peer, we expect to
			// see a trust bundle. Otherwise the config snapshot may
			// not have yet received the bundles and we fail silently
			continue
		}

		rixn, err := intentionToIntermediateRBACForm(ixn, localInfo, isHTTP, trustBundle, providerMap)
		if err != nil {
			return nil, err
		}
		rbacIxns = append(rbacIxns, rixn)
	}
	return rbacIxns, nil
}

func removeSourcePrecedence(rbacIxns []*rbacIntention, intentionDefaultAction intentionAction, localInfo rbacLocalInfo) []*rbacIntention {
	if len(rbacIxns) == 0 {
		return nil
	}

	// Remove source precedence:
	//
	// First walk backwards and add each intention to all subsequent statements
	// (via AND NOT $x).
	//
	// If it is L4 and has the same action as the default intention action then
	// mark the rule itself for erasure.
	numRetained := 0
	for i := len(rbacIxns) - 1; i >= 0; i-- {
		distributeNotSource(rbacIxns, i)
		if rbacIxns[i].Action == intentionDefaultAction {
			// Skip the lower precedence intentions that have the default intention
			// action. The default catch-all rule handles them.
			rbacIxns[i].Skip = true // mark for deletion
		} else {
			numRetained++
		}
	}
	// At this point precedence doesn't matter for the source element.

	// Remove skipped intentions and also compute the final Principals for each
	// intention.
	out := make([]*rbacIntention, 0, numRetained)
	for _, rixn := range rbacIxns {
		if rixn.Skip {
			continue
		}

		rixn.ComputedPrincipal = rixn.FlattenPrincipal(localInfo)
		out = append(out, rixn)
	}

	return out
}

// distributeNotSource adds the source of intention i as a NOT source to each
// later intention that is not skipped and that the source matches.
func distributeNotSource(rbacIxns []*rbacIntention, i int) {
	for j := i + 1; j < len(rbacIxns); j++ {
		if rbacIxns[j].Skip {
			continue
		}
		// [i] is the intention to distribute.
		// [j] is the intention that can get NOT [i].
		if ixnSourceMatches(&rbacIxns[i].Source, &rbacIxns[j].Source) {
			rbacIxns[j].NotSources = append(rbacIxns[j].NotSources, rbacIxns[i].Source)
		}
	}
}

func removeIntentionPrecedence(rbacIxns []*rbacIntention, intentionDefaultAction intentionAction, localInfo rbacLocalInfo) []*rbacIntention {
	// Remove source precedence. After this completes precedence doesn't matter
	// between any two intentions.
	rbacIxns = removeSourcePrecedence(rbacIxns, intentionDefaultAction, localInfo)

	numRetained := 0
	for _, rbacIxn := range rbacIxns {
		// Remove permission precedence. After this completes precedence
		// doesn't matter between any two permissions on this intention.
		rbacIxn.Permissions = removePermissionPrecedence(rbacIxn.Permissions, intentionDefaultAction)
		if rbacIxn.Action == intentionActionLayer7 && len(rbacIxn.Permissions) == 0 {
			// All the permissions had the default action type, and the code removed
			// them. Mark the intention, so that the code below removes it.
			rbacIxn.Skip = true
		} else {
			numRetained++
		}
	}

	if numRetained == len(rbacIxns) {
		return rbacIxns
	}

	// Above, the code marked each intention without permissions. Now remove
	// the marked intentions.
	out := make([]*rbacIntention, 0, numRetained)
	for _, rixn := range rbacIxns {
		if !rixn.Skip {
			out = append(out, rixn)
		}
	}

	return out
}

func removePermissionPrecedence(perms []*rbacPermission, intentionDefaultAction intentionAction) []*rbacPermission {
	if len(perms) == 0 {
		return nil
	}

	// First walk backwards and add each permission to all subsequent
	// statements (via AND NOT $x).
	//
	// If it has the same action as the default intention action then mark the
	// permission itself for erasure.
	numRetained := 0
	for i := len(perms) - 1; i >= 0; i-- {
		for j := i + 1; j < len(perms); j++ {
			if perms[j].Skip {
				continue
			}
			// [i] is the permission to distribute.
			// [j] is the permission that can get NOT [i].
			perms[j].NotPerms = append(
				perms[j].NotPerms,
				perms[i].Perm,
			)
		}
		if perms[i].Action == intentionDefaultAction {
			// Skip the lower precedence permissions that have the default intention
			// action. The default catch-all rule handles them.
			perms[i].Skip = true // mark for deletion
		} else {
			numRetained++
		}
	}

	// Remove skipped permissions and also compute the final Permissions for each item.
	out := make([]*rbacPermission, 0, numRetained)
	for _, perm := range perms {
		if perm.Skip {
			continue
		}

		perm.ComputedPermission = perm.Flatten()
		out = append(out, perm)
	}

	return out
}

func intentionToIntermediateRBACForm(
	ixn *structs.Intention,
	localInfo rbacLocalInfo,
	isHTTP bool,
	bundle *pbpeering.PeeringTrustBundle,
	providerMap map[string]*structs.JWTProviderConfigEntry,
) (*rbacIntention, error) {
	rixn := &rbacIntention{
		Source: rbacService{
			ServiceName: ixn.SourceServiceName(),
			Peer:        ixn.SourcePeer,
			TrustDomain: localInfo.trustDomain,
		},
		Precedence: ixn.Precedence,
	}

	// Imported services have more metadata. It changes the SPIFFE ID.
	if bundle != nil {
		rixn.Source.ExportedPartition = bundle.ExportedPartition
		rixn.Source.TrustDomain = bundle.TrustDomain
	}

	if isHTTP && ixn.JWT != nil {
		jwts, err := jwtInfosForProviders(ixn.JWT.Providers, providerMap)
		if err != nil {
			return nil, err
		}
		rixn.jwtInfos = jwts
	}

	switch {
	case len(ixn.Permissions) == 0:
		rixn.Action = intentionActionFromString(ixn.Action)
	case isHTTP:
		rixn.Action = intentionActionLayer7
		perms, err := makeRBACPermissions(ixn.Permissions, providerMap)
		if err != nil {
			return nil, err
		}
		rixn.Permissions = perms
	default:
		// In case L7 intentions slip through to here, treat them as deny intentions.
		rixn.Action = intentionActionDeny
	}

	return rixn, nil
}

// makeRBACPermissions returns the intermediate form of the L7 permissions of
// an intention.
func makeRBACPermissions(
	perms []*structs.IntentionPermission,
	providerMap map[string]*structs.JWTProviderConfigEntry,
) ([]*rbacPermission, error) {
	out := make([]*rbacPermission, 0, len(perms))
	for _, perm := range perms {
		rbacPerm := &rbacPermission{
			Definition: perm,
			Action:     intentionActionFromString(perm.Action),
			Perm:       convertPermission(perm),
		}

		if perm.JWT != nil {
			jwts, err := jwtInfosForProviders(perm.JWT.Providers, providerMap)
			if err != nil {
				return nil, err
			}
			if len(jwts) > 0 {
				rbacPerm.jwtInfos = jwts
			}
		}
		out = append(out, rbacPerm)
	}
	return out, nil
}

// jwtInfosForProviders returns the JWT data of each provider. Each provider
// must have a config entry in providerMap.
func jwtInfosForProviders(
	providers []*structs.IntentionJWTProvider,
	providerMap map[string]*structs.JWTProviderConfigEntry,
) ([]*JWTInfo, error) {
	var jwts []*JWTInfo
	for _, prov := range providers {
		jwtProvider, ok := providerMap[prov.Name]
		if !ok {
			return nil, fmt.Errorf("provider specified in intention does not exist. Provider name: %s", prov.Name)
		}
		jwts = append(jwts, newJWTInfo(prov, jwtProvider))
	}
	return jwts, nil
}

func newJWTInfo(p *structs.IntentionJWTProvider, ce *structs.JWTProviderConfigEntry) *JWTInfo {
	return &JWTInfo{
		Provider: p,
		Issuer:   ce.Issuer,
	}
}

type intentionAction int

// JWTInfo is the JWT data of an intention or a permission.
type JWTInfo struct {
	// Issuer is the issuer of the provider. It comes from the config entry.
	Issuer string
	// Provider is the intention provider
	Provider *structs.IntentionJWTProvider
}

const (
	intentionActionDeny intentionAction = iota
	intentionActionAllow
	intentionActionLayer7
)

func intentionActionFromBool(v bool) intentionAction {
	if v {
		return intentionActionAllow
	}
	return intentionActionDeny
}

func intentionActionFromString(s structs.IntentionAction) intentionAction {
	if s == structs.IntentionActionAllow {
		return intentionActionAllow
	}
	return intentionActionDeny
}

type rbacService struct {
	structs.ServiceName

	// Peer, ExportedPartition and TrustDomain apply only to imported
	// services. They change fields of the SPIFFE ID.
	Peer              string
	ExportedPartition string
	TrustDomain       string
}

type rbacIntention struct {
	Source      rbacService
	NotSources  []rbacService
	Action      intentionAction
	Permissions []*rbacPermission
	Precedence  int

	// jwtInfos keep the JWT data of the intention. The code uses them to
	// update the HTTP filters that verify the JWT payload and claims.
	jwtInfos []*JWTInfo

	// Skip shows that the final pass can delete this intention. A true value
	// usually does not leave the method that set it.
	Skip bool

	ComputedPrincipal *envoy_rbac_v3.Principal
}

func (r *rbacIntention) FlattenPrincipal(localInfo rbacLocalInfo) *envoy_rbac_v3.Principal {
	var principal *envoy_rbac_v3.Principal
	switch {
	case !localInfo.expectXFCC:
		principal = r.flattenPrincipalFromCert()
	case r.Source.Peer == "":
		// NOTE: ixnSourceMatches makes sure that Source and all NotSources are
		// all peered or all not peered. So only the Source element is necessary.
		principal = r.flattenPrincipalFromCert() // intention is not relevant to peering
	default:
		// Only XFCC can resolve an L7 peered intention. The TLS SAN field
		// cannot.
		fromXFCC := r.flattenPrincipalFromXFCC()

		// Use the XFCC principal only for traffic from our own gateways.
		gwIDPattern := makeSpiffeMeshGatewayPattern(localInfo.trustDomain, localInfo.partition)

		principal = andPrincipals([]*envoy_rbac_v3.Principal{
			authenticatedPatternPrincipal(gwIDPattern),
			fromXFCC,
		})
	}

	if len(r.jwtInfos) == 0 {
		return principal
	}

	return addJWTPrincipal(principal, r.jwtInfos)
}

func (r *rbacIntention) flattenPrincipalFromCert() *envoy_rbac_v3.Principal {
	r.NotSources = simplifyNotSourceSlice(r.NotSources)

	if len(r.NotSources) == 0 {
		return idPrincipal(&r.Source)
	}

	andIDs := make([]*envoy_rbac_v3.Principal, 0, len(r.NotSources)+1)
	andIDs = append(andIDs, idPrincipal(&r.Source))
	for _, src := range r.NotSources {
		andIDs = append(andIDs, notPrincipal(
			idPrincipal(&src),
		))
	}
	return andPrincipals(andIDs)
}

func (r *rbacIntention) flattenPrincipalFromXFCC() *envoy_rbac_v3.Principal {
	r.NotSources = simplifyNotSourceSlice(r.NotSources)

	if len(r.NotSources) == 0 {
		return xfccPrincipal(&r.Source)
	}

	andIDs := make([]*envoy_rbac_v3.Principal, 0, len(r.NotSources)+1)
	andIDs = append(andIDs, xfccPrincipal(&r.Source))
	for _, src := range r.NotSources {
		andIDs = append(andIDs, notPrincipal(
			xfccPrincipal(&src),
		))
	}
	return andPrincipals(andIDs)
}

type rbacPermission struct {
	Definition *structs.IntentionPermission

	Action   intentionAction
	Perm     *envoy_rbac_v3.Permission
	NotPerms []*envoy_rbac_v3.Permission

	// jwtInfos keep the JWT data of the permission. The code uses them to
	// update the HTTP filters that verify the JWT payload and claims.
	jwtInfos []*JWTInfo

	// Skip shows that the final pass can delete this permission. A true value
	// usually does not leave the method that set it.
	Skip bool

	ComputedPermission *envoy_rbac_v3.Permission
}

// Flatten merges the permission rules, the NOT rules and the JWT validation
// rules into one computed permission.
//
// The JWTInfo part: for each JWTInfo (a required provider), Flatten makes one
// permission. It verifies the issuer (`iss`) field and the claims (if any) of
// the JWT.
//
// Then Flatten combines the permissions of all the infos into one OR
// permission. It adds the OR permission to the computed permission, to
// verify the JWT payload and claims.
func (p *rbacPermission) Flatten() *envoy_rbac_v3.Permission {
	computedPermission := p.Perm
	if len(p.NotPerms) == 0 && len(p.jwtInfos) == 0 {
		return computedPermission
	}

	if len(p.NotPerms) != 0 {
		parts := make([]*envoy_rbac_v3.Permission, 0, len(p.NotPerms)+1)
		parts = append(parts, p.Perm)
		for _, notPerm := range p.NotPerms {
			parts = append(parts, notPermission(notPerm))
		}
		computedPermission = andPermissions(parts)
	}

	if len(p.jwtInfos) == 0 {
		return computedPermission
	}

	var jwtPerms []*envoy_rbac_v3.Permission
	for _, info := range p.jwtInfos {
		payloadKey := buildPayloadInMetadataKey(info.Provider.Name)
		claimsPermission := jwtInfosToPermission(info.Provider.VerifyClaims, payloadKey)
		issuerPermission := segmentToPermission(pathToSegments([]string{"iss"}, payloadKey), info.Issuer)

		perm := andPermissions([]*envoy_rbac_v3.Permission{
			issuerPermission, claimsPermission,
		})
		jwtPerms = append(jwtPerms, perm)
	}

	jwtPerm := orPermissions(jwtPerms)
	return andPermissions([]*envoy_rbac_v3.Permission{computedPermission, jwtPerm})
}

// simplifyNotSourceSlice combines the NotSources elements when an element is
// a subset of another element.
// For example, "default/web" is a subset of "default/*": the wildcard covers it.
func simplifyNotSourceSlice(notSources []rbacService) []rbacService {
	if len(notSources) <= 1 {
		return notSources
	}

	// Sort, with the elements with the fewest wildcards first. The more specific
	// elements have a higher precedence than the elements with more wildcards.
	sort.SliceStable(notSources, func(i, j int) bool {
		return countWild(&notSources[i]) < countWild(&notSources[j])
	})

	keep := make([]rbacService, 0, len(notSources))
	for i := 0; i < len(notSources); i++ {
		si := notSources[i]
		remove := false
		for j := i + 1; j < len(notSources); j++ {
			sj := notSources[j]

			if ixnSourceMatches(&si, &sj) {
				remove = true
				break
			}
		}
		if !remove {
			keep = append(keep, si)
		}
	}

	return keep
}

type rbacLocalInfo struct {
	trustDomain string
	datacenter  string
	partition   string
	expectXFCC  bool
}

// makeRBACRules translates Consul intentions into RBAC Policies for Envoy.
//
// Consul has up to 9 kinds of intentions with different levels of precedence.
// Without Consul Enterprise, there are 4 kinds. Each intention in this flat list
// (in the order of precedence) is an allow rule or a deny rule. An example:
//
//	intern/trusted-app => billing/payment-svc : ALLOW (prec=9)
//	intern/*           => billing/payment-svc : DENY  (prec=8)
//	*/*                => billing/payment-svc : ALLOW (prec=7)
//	::: ACL default policy :::                : DENY  (prec=N/A)
//
// Envoy has a different model. The action attribute of the RBAC rules struct
// makes a filter an allow-list or a deny-list.
//
// The two models look incompatible. For a destination service, the Consul
// model reads a list of rules and stops at the first rule that matches. That
// rule gives allow or deny. Envoy needs rules that give all the conditions to
// allow access, or all the conditions to deny access.
//
// But it is possible to join the two models. The example intentions in a
// short form:
//
//	A         : ALLOW
//	B         : DENY
//	C         : ALLOW
//	<default> : DENY
//
//	 1. The intention default is deny. Thus make an allow-list in Envoy.
//	 2. Read the list in the order of precedence (from the top). Combine each
//	    DENY intention with the later intentions with logical operations.
//	 3. Now all the intentions have the same action (allow). The precedence is
//	    gone, and a set of Envoy RBAC policies can express the rules.
//
// After this, the A/B/C/default list becomes:
//
//	A            : ALLOW
//	C AND NOT(B) : ALLOW
//	<default>    : DENY
//
// This is an allow-list of [A, C AND NOT(B)].
func makeRBACRules(
	intentions structs.SimplifiedIntentions,
	intentionDefaultAllow bool,
	localInfo rbacLocalInfo,
	isHTTP bool,
	peerTrustBundles []*pbpeering.PeeringTrustBundle,
	providerMap map[string]*structs.JWTProviderConfigEntry,
) (*envoy_rbac_v3.RBAC, error) {
	// TODO(banks,rb): check the list of revoked certificates?

	trustBundlesByPeer := trustBundlesByPeerName(peerTrustBundles)

	localInfo.expectXFCC = expectPeeredXFCC(intentions, isHTTP, peerTrustBundles)

	// First, make only the basic principal matches.
	rbacIxns, err := intentionListToIntermediateRBACForm(intentions, localInfo, isHTTP, trustBundlesByPeer, providerMap)
	if err != nil {
		return nil, err
	}

	// Normalize: if we are in default-deny then all intentions must be allows and vice versa
	intentionDefaultAction := intentionActionFromBool(intentionDefaultAllow)

	// Remove source and permissions precedence.
	rbacIxns = removeIntentionPrecedence(rbacIxns, intentionDefaultAction, localInfo)

	// For L4: make one large policy with all the principals.
	// For L7: make one policy for each principal, with all the permissions.
	rbac := &envoy_rbac_v3.RBAC{
		Action:   rbacActionForDefault(intentionDefaultAllow),
		Policies: make(map[string]*envoy_rbac_v3.Policy),
	}

	var principalsL4 []*envoy_rbac_v3.Principal
	for i, rbacIxn := range rbacIxns {
		if rbacIxn.Action != intentionActionLayer7 {
			// For L4: make one large policy with all the principals.
			principalsL4 = append(principalsL4, rbacIxn.ComputedPrincipal)
			continue
		}
		assert.That(len(rbacIxn.Permissions) > 0, "invalid state: L7 intention has no permissions")
		assert.That(isHTTP, "invalid state: L7 permissions present for TCP service")
		rbac.Policies[fmt.Sprintf("consul-intentions-layer7-%d", i)] = makeL7Policy(rbacIxn)
	}
	if len(principalsL4) > 0 {
		rbac.Policies["consul-intentions-layer4"] = &envoy_rbac_v3.Policy{
			Principals:  optimizePrincipals(principalsL4),
			Permissions: []*envoy_rbac_v3.Permission{anyPermission()},
		}
	}

	if len(rbac.Policies) == 0 {
		rbac.Policies = nil
	}
	return rbac, nil
}

// trustBundlesByPeerName returns the trust bundles by the name of the peer.
func trustBundlesByPeerName(peerTrustBundles []*pbpeering.PeeringTrustBundle) map[string]*pbpeering.PeeringTrustBundle {
	// TODO(peering): mkeeler asked that proxycfg supplies these maps, not xds.
	// Then xds allocates less memory, and the GC has less work. Low priority.
	trustBundlesByPeer := make(map[string]*pbpeering.PeeringTrustBundle, len(peerTrustBundles))
	for _, ptb := range peerTrustBundles {
		trustBundlesByPeer[ptb.PeerName] = ptb
	}
	return trustBundlesByPeer
}

// rbacActionForDefault returns the RBAC action for the default intention
// action.
func rbacActionForDefault(intentionDefaultAllow bool) envoy_rbac_v3.RBAC_Action {
	if intentionDefaultAllow {
		// The RBAC policies deny access to principals. They allow the rest.
		// This is the deny-list type of access control.
		return envoy_rbac_v3.RBAC_DENY
	}
	// The RBAC policies grant access to principals. They deny the rest.
	// This is the allow-list type of access control. It is the default type.
	return envoy_rbac_v3.RBAC_ALLOW
}

// makeL7Policy returns the policy of an L7 intention: one policy for the
// principal, with all the permissions.
func makeL7Policy(rbacIxn *rbacIntention) *envoy_rbac_v3.Policy {
	rbacPrincipals := optimizePrincipals([]*envoy_rbac_v3.Principal{rbacIxn.ComputedPrincipal})
	policy := &envoy_rbac_v3.Policy{
		Principals:  rbacPrincipals,
		Permissions: make([]*envoy_rbac_v3.Permission, 0, len(rbacIxn.Permissions)),
	}
	for _, perm := range rbacIxn.Permissions {
		policy.Permissions = append(policy.Permissions, perm.ComputedPermission)
	}
	return policy
}

// addJWTPrincipal adds a JWT principal to the RBAC or network principal, when
// the intention needs JWT validation.
//
// For each jwtInfo, it makes a principal that verifies the issuer (`iss`) of
// the JWT. It combines all the claim principals into one principal with
// jwtClaimsToPrincipals. Then it combines the issuer principal and the claims
// principal into one principal.
//
// Then it combines the principals of all the infos into one JWT OR principal.
// It adds the OR principal to the RBAC or network principal, to verify the
// JWT payload.
func addJWTPrincipal(principal *envoy_rbac_v3.Principal, infos []*JWTInfo) *envoy_rbac_v3.Principal {
	if len(infos) == 0 {
		return principal
	}
	jwtPrincipals := make([]*envoy_rbac_v3.Principal, 0, len(infos))
	for _, info := range infos {
		payloadKey := buildPayloadInMetadataKey(info.Provider.Name)

		// build jwt provider issuer principal
		segments := pathToSegments([]string{"iss"}, payloadKey)
		p := segmentToPrincipal(segments, info.Issuer)

		// add jwt provider claims principal if any
		if cp := jwtClaimsToPrincipals(info.Provider.VerifyClaims, payloadKey); cp != nil {
			p = andPrincipals([]*envoy_rbac_v3.Principal{p, cp})
		}
		jwtPrincipals = append(jwtPrincipals, p)
	}

	// make jwt principals into 1 single principal
	jwtFinalPrincipal := orPrincipals(jwtPrincipals)

	if principal == nil {
		return jwtFinalPrincipal
	}

	return andPrincipals([]*envoy_rbac_v3.Principal{principal, jwtFinalPrincipal})
}

func jwtClaimsToPrincipals(claims []*structs.IntentionJWTClaimVerification, payloadkey string) *envoy_rbac_v3.Principal {
	ps := make([]*envoy_rbac_v3.Principal, 0, len(claims))

	for _, claim := range claims {
		ps = append(ps, jwtClaimToPrincipal(claim, payloadkey))
	}
	switch len(ps) {
	case 0:
		return nil
	case 1:
		return ps[0]
	default:
		return andPrincipals(ps)
	}
}

// jwtClaimToPrincipal gets a payloadKey, which is the metadata key. The key
// has the provider name and a jwt_payload prefix. Refer to
// buildPayloadInMetadataKey in agent/xds/jwt_authn.go.
//
// The unique payloadKey is the first segment of the path that validates the
// JWT claims. The other segments come from the Path of the
// IntentionJWTClaimVerification parameter.
func jwtClaimToPrincipal(c *structs.IntentionJWTClaimVerification, payloadKey string) *envoy_rbac_v3.Principal {
	segments := pathToSegments(c.Path, payloadKey)
	return segmentToPrincipal(segments, c.Value)
}

func segmentToPrincipal(segments []*envoy_matcher_v3.MetadataMatcher_PathSegment, v string) *envoy_rbac_v3.Principal {
	return &envoy_rbac_v3.Principal{
		//nolint:staticcheck // SA1019: SourcedMetadata changes the golden files and needs a newer Envoy.
		Identifier: &envoy_rbac_v3.Principal_Metadata{
			Metadata: &envoy_matcher_v3.MetadataMatcher{
				Filter: jwtEnvoyFilter,
				Path:   segments,
				Value: &envoy_matcher_v3.ValueMatcher{
					MatchPattern: &envoy_matcher_v3.ValueMatcher_StringMatch{
						StringMatch: &envoy_matcher_v3.StringMatcher{
							MatchPattern: &envoy_matcher_v3.StringMatcher_Exact{
								Exact: v,
							},
						},
					},
				},
			},
		},
	}
}

func jwtInfosToPermission(claims []*structs.IntentionJWTClaimVerification, payloadkey string) *envoy_rbac_v3.Permission {
	ps := make([]*envoy_rbac_v3.Permission, 0, len(claims))

	for _, claim := range claims {
		ps = append(ps, jwtClaimToPermission(claim, payloadkey))
	}
	return andPermissions(ps)
}

func jwtClaimToPermission(c *structs.IntentionJWTClaimVerification, payloadKey string) *envoy_rbac_v3.Permission {
	segments := pathToSegments(c.Path, payloadKey)
	return segmentToPermission(segments, c.Value)
}

func segmentToPermission(segments []*envoy_matcher_v3.MetadataMatcher_PathSegment, v string) *envoy_rbac_v3.Permission {
	return &envoy_rbac_v3.Permission{
		//nolint:staticcheck // SA1019: SourcedMetadata changes the golden files and needs a newer Envoy.
		Rule: &envoy_rbac_v3.Permission_Metadata{
			Metadata: &envoy_matcher_v3.MetadataMatcher{
				Filter: jwtEnvoyFilter,
				Path:   segments,
				Value: &envoy_matcher_v3.ValueMatcher{
					MatchPattern: &envoy_matcher_v3.ValueMatcher_StringMatch{
						StringMatch: &envoy_matcher_v3.StringMatcher{
							MatchPattern: &envoy_matcher_v3.StringMatcher_Exact{
								Exact: v,
							},
						},
					},
				},
			},
		},
	}
}

// pathToSegments returns an array of MetadataMatcher_PathSegment. The first
// segment is the payloadKey. The strings of the path come after it.
//
// For example, pathToSegments([]string{"perms", "roles"}, "jwt_payload_okta") returns:
//
//	[]*envoy_matcher_v3.MetadataMatcher_PathSegment{
//		{
//			Segment: &envoy_matcher_v3.MetadataMatcher_PathSegment_Key{Key: "jwt_payload_okta"},
//		},
//		{
//			Segment: &envoy_matcher_v3.MetadataMatcher_PathSegment_Key{Key: "perms"},
//		},
//		{
//			Segment: &envoy_matcher_v3.MetadataMatcher_PathSegment_Key{Key: "roles"},
//		},
//	},
func pathToSegments(paths []string, payloadKey string) []*envoy_matcher_v3.MetadataMatcher_PathSegment {
	segments := make([]*envoy_matcher_v3.MetadataMatcher_PathSegment, 0, len(paths))
	segments = append(segments, makeSegment(payloadKey))

	for _, p := range paths {
		segments = append(segments, makeSegment(p))
	}

	return segments
}

func makeSegment(key string) *envoy_matcher_v3.MetadataMatcher_PathSegment {
	return &envoy_matcher_v3.MetadataMatcher_PathSegment{
		Segment: &envoy_matcher_v3.MetadataMatcher_PathSegment_Key{Key: key},
	}
}

func optimizePrincipals(orig []*envoy_rbac_v3.Principal) []*envoy_rbac_v3.Principal {
	// If they are all ORs, then OR them together.
	var orIDs []*envoy_rbac_v3.Principal
	for _, p := range orig {
		or, ok := p.Identifier.(*envoy_rbac_v3.Principal_OrIds)
		if !ok {
			return orig
		}
		orIDs = append(orIDs, or.OrIds.Ids...)
	}

	return []*envoy_rbac_v3.Principal{orPrincipals(orIDs)}
}

// removeSameSourceIntentions removes the lower precedence intentions that
// have the same source. The intentions are in the order of precedence, from
// high to low. So after the first intention of a source, the function can
// drop the other intentions of that source.
//
// Example for the default/web service:
// input: [(backend/* -> default/web), (backend/* -> default/*)]
// output: [(backend/* -> default/web)]
//
// The function dropped (backend/* -> default/*): all the services of the
// backend namespace can already send to default/web.
func removeSameSourceIntentions(intentions structs.SimplifiedIntentions) structs.SimplifiedIntentions {
	if len(intentions) < 2 {
		return intentions
	}

	var (
		out        = make(structs.SimplifiedIntentions, 0, len(intentions))
		changed    = false
		seenSource = make(map[structs.PeeredServiceName]struct{})
	)
	for _, ixn := range intentions {
		psn := structs.PeeredServiceName{
			ServiceName: ixn.SourceServiceName(),
			Peer:        ixn.SourcePeer,
		}
		if _, ok := seenSource[psn]; ok {
			// A higher precedence intention already used this exact source
			// definition with a different destination.
			changed = true
			continue
		}
		seenSource[psn] = struct{}{}
		out = append(out, ixn)
	}

	if !changed {
		return intentions
	}
	return out
}

// ixnSourceMatches tells if the 'against' service name matches the 'tester'
// service name with the wildcard rules.
//
// For instance:
// - (web, api)               		=> false, because these have no wildcards
// - (web, *)                 		=> true,  because "all services" includes "web"
// - (default/web, default/*) 		=> true,  because "all services in the default NS" includes "default/web"
// - (default/*, */*)         		=> true,  "any service in any NS" includes "all services in the default NS"
// - (default/default/*, other/*/*) => false, "any service in "other" partition" does NOT include services in the default partition"
//
// Peer and partition must be exact names. Wildcards do not apply to them.
func ixnSourceMatches(tester, against *rbacService) bool {
	// The same intention cannot occur two times here.
	numWildTester := countWild(tester)
	numWildAgainst := countWild(against)

	if numWildTester == numWildAgainst {
		return false
	} else if numWildTester > numWildAgainst {
		return false
	}

	matchesAP := tester.PartitionOrDefault() == against.PartitionOrDefault()
	matchesPeer := tester.Peer == against.Peer
	matchesNS := tester.NamespaceOrDefault() == against.NamespaceOrDefault() || against.NamespaceOrDefault() == structs.WildcardSpecifier
	matchesName := tester.Name == against.Name || against.Name == structs.WildcardSpecifier
	return matchesAP && matchesPeer && matchesNS && matchesName
}

// countWild counts the number of wildcard values in the given namespace and name.
func countWild(src *rbacService) int {
	// If Partition is wildcard, panic because it's not supported
	assert.That(src.PartitionOrDefault() != structs.WildcardSpecifier, "invalid state: intention references wildcard partition")
	assert.That(src.Peer != structs.WildcardSpecifier, "invalid state: intention references wildcard peer")

	// If NS is wildcard, it must be 2 since wildcards only follow exact
	if src.NamespaceOrDefault() == structs.WildcardSpecifier {
		return 2
	}

	// For the same reason, a wildcard can only follow an exact value, and an
	// exact value cannot follow a wildcard. So a wildcard name gives exactly
	// one.
	if src.Name == structs.WildcardSpecifier {
		return 1
	}

	return 0
}

func andPrincipals(ids []*envoy_rbac_v3.Principal) *envoy_rbac_v3.Principal {
	switch len(ids) {
	case 1:
		return ids[0]
	default:
		return &envoy_rbac_v3.Principal{
			Identifier: &envoy_rbac_v3.Principal_AndIds{
				AndIds: &envoy_rbac_v3.Principal_Set{
					Ids: ids,
				},
			},
		}
	}
}

func orPrincipals(ids []*envoy_rbac_v3.Principal) *envoy_rbac_v3.Principal {
	switch len(ids) {
	case 1:
		return ids[0]
	default:
		return &envoy_rbac_v3.Principal{
			Identifier: &envoy_rbac_v3.Principal_OrIds{
				OrIds: &envoy_rbac_v3.Principal_Set{
					Ids: ids,
				},
			},
		}
	}
}

func notPrincipal(id *envoy_rbac_v3.Principal) *envoy_rbac_v3.Principal {
	return &envoy_rbac_v3.Principal{
		Identifier: &envoy_rbac_v3.Principal_NotId{
			NotId: id,
		},
	}
}

func idPrincipal(src *rbacService) *envoy_rbac_v3.Principal {
	pattern := makeSpiffePattern(src)
	return authenticatedPatternPrincipal(pattern)
}

func authenticatedPatternPrincipal(pattern string) *envoy_rbac_v3.Principal {
	return &envoy_rbac_v3.Principal{
		Identifier: &envoy_rbac_v3.Principal_Authenticated_{
			Authenticated: &envoy_rbac_v3.Principal_Authenticated{
				PrincipalName: &envoy_matcher_v3.StringMatcher{
					MatchPattern: &envoy_matcher_v3.StringMatcher_SafeRegex{
						SafeRegex: makeEnvoyRegexMatch(pattern),
					},
				},
			},
		},
	}
}

func xfccPrincipal(src *rbacService) *envoy_rbac_v3.Principal {
	// This is the usual match.
	idPattern := makeSpiffePattern(src)

	// Remove the first ^ and the last $.
	idPattern = idPattern[1 : len(idPattern)-1]

	// Anchor to the first XFCC component. Envoy can add more fields, such as
	// DNS, after the URI field of the component.
	pattern := `^[^,]+;URI=` + idPattern + `(?:;[^,]*)?(?:,.*)?$`

	// By=spiffe://8c7db6d3-e4ee-aa8c-488c-dbedd3772b78.consul/gateway/mesh/dc/dc2;
	// Hash=2a2db78ac351a05854a0abd350631bf98cc0eb827d21f4ed5935ccd287779eb6;
	// Cert="-----BEGIN%20CERTIFICATE-----<SNIP>";
	// Chain="-----BEGIN%20CERTIFICATE-----<SNIP>";
	// Subject="";
	// URI=spiffe://5583c38e-c1c0-fd1e-2079-170bb2f396ad.consul/ns/default/dc/dc1/svc/pong,

	return &envoy_rbac_v3.Principal{
		Identifier: &envoy_rbac_v3.Principal_Header{
			Header: &envoy_route_v3.HeaderMatcher{
				Name: "x-forwarded-client-cert",
				HeaderMatchSpecifier: &envoy_route_v3.HeaderMatcher_StringMatch{
					StringMatch: &envoy_matcher_v3.StringMatcher{
						MatchPattern: &envoy_matcher_v3.StringMatcher_SafeRegex{
							SafeRegex: makeEnvoyRegexMatch(pattern),
						},
					},
				},
			},
		},
	}
}

const (
	anyPath     = `[^/]+`
	trustDomain = anyPath + "." + anyPath
)

// downstreamServiceIdentityMatcher must match XFCC headers in two cases:
// 1. Requests to cluster peered services through a mesh gateway.
//
// The XFCC header is as follows (with a new line after each ; for clarity):
// By=spiffe://950df996-caef-ddef-ec5f-8d18a153b7b2.consul/gateway/mesh/dc/alpha;
// Hash=...;
// Cert=...;
// Chain=...;
// Subject="";
// URI=spiffe://c7e1d24a-eed8-10a3-286a-52bdb6b6a6fd.consul/ns/default/dc/primary/svc/s1,By=spiffe://950df996-caef-ddef-ec5f-8d18a153b7b2.consul/ns/default/dc/alpha/svc/s2;
// Hash=...;
// Cert=...;
// Chain=...;
// Subject="";
// URI=spiffe://950df996-caef-ddef-ec5f-8d18a153b7b2.consul/gateway/mesh/dc/alpha
//
// 2. Requests directly to another service
// By=spiffe://ae9dbea8-c1dd-7356-b211-c564f7917100.consul/ns/default/dc/primary/svc/s2;
// Hash=396218588ebc1655d32a49b68cedd6b66b9de7b3d69d0c0451bc5818132377d0;
// Cert=...;
// Chain=...;
// Subject="";
// URI=spiffe://ae9dbea8-c1dd-7356-b211-c564f7917100.consul/ns/default/dc/primary/svc/s1
//
// In the two cases, the regex matches the SPIFFE ID of the downstream service, because mesh gateways use a different SPIFFE ID format.
// Envoy needs the .* at the start and at the end, to extract the submatch correctly.
const downstreamServiceIdentityMatcher = ".*URI=spiffe://(" + trustDomain +
	")(?:/ap/(" + anyPath +
	"))?/ns/(" + anyPath +
	")/dc/(" + anyPath +
	")/svc/([^/;,]+).*"

func parseXFCCToDynamicMetaHTTPFilter() (*envoy_http_v3.HttpFilter, error) {
	fields := []struct {
		name string
		sub  string
	}{
		{
			name: "trust-domain",
			sub:  `\1`,
		},
		{
			name: "partition",
			sub:  `\2`,
		},
		{
			name: "namespace",
			sub:  `\3`,
		},
		{
			name: "datacenter",
			sub:  `\4`,
		},
		{
			name: "service",
			sub:  `\5`,
		},
	}

	rules := make([]*envoy_http_header_to_meta_v3.Config_Rule, 0, len(fields))
	for _, f := range fields {
		rules = append(rules, &envoy_http_header_to_meta_v3.Config_Rule{
			Header: "x-forwarded-client-cert",
			OnHeaderPresent: &envoy_http_header_to_meta_v3.Config_KeyValuePair{
				MetadataNamespace: "miso",
				Key:               f.name,
				RegexValueRewrite: &envoy_matcher_v3.RegexMatchAndSubstitute{
					Pattern: &envoy_matcher_v3.RegexMatcher{
						Regex: downstreamServiceIdentityMatcher,
						//nolint:staticcheck // SA1019: a removal changes the golden files. Envoy uses RE2 also without it.
						EngineType: &envoy_matcher_v3.RegexMatcher_GoogleRe2{
							GoogleRe2: &envoy_matcher_v3.RegexMatcher_GoogleRE2{},
						},
					},
					Substitution: f.sub,
				},
			},
		})
	}

	cfg := &envoy_http_header_to_meta_v3.Config{RequestRules: rules}

	return makeEnvoyHTTPFilter("envoy.filters.http.header_to_metadata", cfg)
}

func makeSpiffePattern(src *rbacService) string {
	var (
		host = src.TrustDomain
		ap   = src.PartitionOrDefault()
		ns   = src.NamespaceOrDefault()
		svc  = src.Name
	)

	// Verify the wildcards.
	assert.That(ns != structs.WildcardSpecifier || svc == structs.WildcardSpecifier,
		"not possible to have a wildcarded namespace but an exact service")
	assert.That(ap != structs.WildcardSpecifier, "not possible to have a wildcarded source partition")
	assert.That(src.Peer != structs.WildcardSpecifier, "not possible to have a wildcarded source peer")

	// When the service comes from a peer, the SPIFFE ID must have the
	// remote partition and trust domain.
	if src.Peer != "" {
		ap = src.ExportedPartition
		host = src.TrustDomain
	}

	// Escape each literal value, so that a character such as "." in a name
	// matches only itself (CVE-2026-88021). Match on any namespace or service
	// if it is a wildcard.
	host = regexp.QuoteMeta(host)
	ap = regexp.QuoteMeta(ap)
	if ns == structs.WildcardSpecifier {
		ns = anyPath
	} else {
		ns = regexp.QuoteMeta(ns)
	}
	if svc == structs.WildcardSpecifier {
		svc = anyPath
	} else {
		svc = regexp.QuoteMeta(svc)
	}

	id := connect.SpiffeIDService{
		Namespace: ns,
		Service:   svc,
		Host:      host,

		// Datacenter is not verified by RBAC, so we match on any value.
		Datacenter: anyPath,

		// Partition can only ever be an exact value.
		Partition: ap,
	}

	return fmt.Sprintf(`^%s://%s%s$`, id.URI().Scheme, id.Host, id.URI().Path)
}

func makeSpiffeMeshGatewayPattern(gwTrustDomain, gwPartition string) string {
	id := connect.SpiffeIDMeshGateway{
		Host:      regexp.QuoteMeta(gwTrustDomain),
		Partition: regexp.QuoteMeta(gwPartition),
		// Datacenter is not verified by RBAC, so we match on any value.
		Datacenter: anyPath,
	}

	return fmt.Sprintf(`^%s://%s%s$`, id.URI().Scheme, id.Host, id.URI().Path)
}

func anyPermission() *envoy_rbac_v3.Permission {
	return &envoy_rbac_v3.Permission{
		Rule: &envoy_rbac_v3.Permission_Any{Any: true},
	}
}

func convertPermission(perm *structs.IntentionPermission) *envoy_rbac_v3.Permission {
	// NOTE: this does not do anything with perm.Action
	if perm.HTTP == nil {
		return anyPermission()
	}

	var parts []*envoy_rbac_v3.Permission

	if pathPerm := makePathPermission(perm.HTTP); pathPerm != nil {
		parts = append(parts, pathPerm)
	}

	for i := range perm.HTTP.Header {
		if hdrPerm := makeHeaderPermission(&perm.HTTP.Header[i]); hdrPerm != nil {
			parts = append(parts, hdrPerm)
		}
	}

	if len(perm.HTTP.Methods) > 0 {
		methodHeaderRegex := strings.Join(perm.HTTP.Methods, "|")

		eh := &envoy_route_v3.HeaderMatcher{
			Name: ":method",
			//nolint:staticcheck // SA1019: StringMatch changes the golden files.
			HeaderMatchSpecifier: &envoy_route_v3.HeaderMatcher_SafeRegexMatch{
				SafeRegexMatch: makeEnvoyRegexMatch(methodHeaderRegex),
			},
		}

		parts = append(parts, &envoy_rbac_v3.Permission{
			Rule: &envoy_rbac_v3.Permission_Header{
				Header: eh,
			},
		})
	}

	// NOTE: if a permission has the body "http{}" by error, this code
	// handles it as "ANY".
	return andPermissions(parts)
}

// makePathPermission returns the permission of the path match of an HTTP
// permission. It returns nil when the permission has no path match.
func makePathPermission(http *structs.IntentionHTTPPermission) *envoy_rbac_v3.Permission {
	var sm *envoy_matcher_v3.StringMatcher
	switch {
	case http.PathExact != "":
		sm = &envoy_matcher_v3.StringMatcher{
			MatchPattern: &envoy_matcher_v3.StringMatcher_Exact{
				Exact: http.PathExact,
			},
		}
	case http.PathPrefix != "":
		sm = &envoy_matcher_v3.StringMatcher{
			MatchPattern: &envoy_matcher_v3.StringMatcher_Prefix{
				Prefix: http.PathPrefix,
			},
		}
	case http.PathRegex != "":
		sm = &envoy_matcher_v3.StringMatcher{
			MatchPattern: &envoy_matcher_v3.StringMatcher_SafeRegex{
				SafeRegex: makeEnvoyRegexMatch(http.PathRegex),
			},
		}
	default:
		return nil
	}
	return &envoy_rbac_v3.Permission{
		Rule: &envoy_rbac_v3.Permission_UrlPath{
			UrlPath: &envoy_matcher_v3.PathMatcher{
				Rule: &envoy_matcher_v3.PathMatcher_Path{
					Path: sm,
				},
			},
		},
	}
}

// makeHeaderPermission returns the permission of a header match. It returns
// nil when the match has no condition.
func makeHeaderPermission(hdr *structs.IntentionHTTPHeaderPermission) *envoy_rbac_v3.Permission {
	eh := &envoy_route_v3.HeaderMatcher{
		Name:        hdr.Name,
		InvertMatch: hdr.Invert,
	}

	//nolint:staticcheck // SA1019: StringMatch changes the golden files.
	switch {
	case hdr.Contains != "" || hdr.IgnoreCase:
		sm := makeHeaderStringMatcher(hdr)
		if sm == nil {
			return nil // The config entry check does not let this occur.
		}
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_StringMatch{StringMatch: sm}
	case hdr.Exact != "":
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_ExactMatch{
			ExactMatch: hdr.Exact,
		}
	case hdr.Regex != "":
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_SafeRegexMatch{
			SafeRegexMatch: makeEnvoyRegexMatch(hdr.Regex),
		}
	case hdr.Prefix != "":
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_PrefixMatch{
			PrefixMatch: hdr.Prefix,
		}
	case hdr.Suffix != "":
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_SuffixMatch{
			SuffixMatch: hdr.Suffix,
		}
	case hdr.Present:
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_PresentMatch{
			PresentMatch: true,
		}
	default:
		return nil // This cannot occur. Skip it.
	}

	return &envoy_rbac_v3.Permission{
		Rule: &envoy_rbac_v3.Permission_Header{
			Header: eh,
		},
	}
}

func notPermission(perm *envoy_rbac_v3.Permission) *envoy_rbac_v3.Permission {
	return &envoy_rbac_v3.Permission{
		Rule: &envoy_rbac_v3.Permission_NotRule{NotRule: perm},
	}
}

func andPermissions(perms []*envoy_rbac_v3.Permission) *envoy_rbac_v3.Permission {
	switch len(perms) {
	case 0:
		return anyPermission()
	case 1:
		return perms[0]
	default:
		return &envoy_rbac_v3.Permission{
			Rule: &envoy_rbac_v3.Permission_AndRules{
				AndRules: &envoy_rbac_v3.Permission_Set{
					Rules: perms,
				},
			},
		}
	}
}

func orPermissions(perms []*envoy_rbac_v3.Permission) *envoy_rbac_v3.Permission {
	switch len(perms) {
	case 0:
		return anyPermission()
	case 1:
		return perms[0]
	default:
		return &envoy_rbac_v3.Permission{
			Rule: &envoy_rbac_v3.Permission_OrRules{
				OrRules: &envoy_rbac_v3.Permission_Set{
					Rules: perms,
				},
			},
		}
	}
}
