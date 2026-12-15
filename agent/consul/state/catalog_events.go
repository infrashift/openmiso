// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	memdb "github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/stream"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbcommon"
	"github.com/infrashift/openmiso/proto/private/pbservice"
	"github.com/infrashift/openmiso/proto/private/pbsubscribe"
)

// EventSubjectService is the stream.Subject of the events of one service.
type EventSubjectService struct {
	Key            string
	EnterpriseMeta acl.EnterpriseMeta
	PeerName       string

	overrideKey       string
	overrideNamespace string
	overridePartition string
}

// EventPayloadCheckServiceNode is the Payload of a stream.Event for a
// change of a CheckServiceNode of the service health.
//
// Its stream.Payload methods do not change the payload, so an Event that
// stream.EventPublisher.Publish sends can hold it safely.
type EventPayloadCheckServiceNode struct {
	Op    pbsubscribe.CatalogOp
	Value *structs.CheckServiceNode
	// overrideKey replaces the key that filters the payload. The events of
	// the Connect topic for a sidecar or a gateway set it to the name of
	// the related service.
	overrideKey       string
	overrideNamespace string
	overridePartition string
}

// HasReadPermission reports whether authz can read the service instance.
func (e EventPayloadCheckServiceNode) HasReadPermission(authz acl.Authorizer) bool {
	return e.Value.CanRead(authz) == acl.Allow
}

// Subject gives the subject of the event, with the override values.
func (e EventPayloadCheckServiceNode) Subject() stream.Subject {
	return EventSubjectService{
		Key:            e.Value.Service.Service,
		EnterpriseMeta: e.Value.Service.EnterpriseMeta,
		PeerName:       e.Value.Service.PeerName,

		overrideKey:       e.overrideKey,
		overrideNamespace: e.overrideNamespace,
		overridePartition: e.overridePartition,
	}
}

// ToSubscriptionEvent gives the payload as a pbsubscribe.Event.
func (e EventPayloadCheckServiceNode) ToSubscriptionEvent(idx uint64) *pbsubscribe.Event {
	return &pbsubscribe.Event{
		Index: idx,
		Payload: &pbsubscribe.Event_ServiceHealth{
			ServiceHealth: &pbsubscribe.ServiceHealthUpdate{
				Op:               e.Op,
				CheckServiceNode: pbservice.NewCheckServiceNodeFromStructs(e.Value),
			},
		},
	}
}

// EventPayloadServiceListUpdate is the Payload of a stream.Event for the
// register or the deregister of a service name (not of a service
// instance). The subscribers make the list of the services of a datacenter
// from these events.
type EventPayloadServiceListUpdate struct {
	Op pbsubscribe.CatalogOp

	Name           string
	EnterpriseMeta acl.EnterpriseMeta
	PeerName       string
}

// ToSubscriptionEvent gives the payload as a pbsubscribe.Event.
func (e *EventPayloadServiceListUpdate) ToSubscriptionEvent(idx uint64) *pbsubscribe.Event {
	return &pbsubscribe.Event{
		Index: idx,
		Payload: &pbsubscribe.Event_Service{
			Service: &pbsubscribe.ServiceListUpdate{
				Op:             e.Op,
				Name:           e.Name,
				EnterpriseMeta: pbcommon.NewEnterpriseMetaFromStructs(e.EnterpriseMeta),
				PeerName:       e.PeerName,
			},
		},
	}
}

// Subject gives stream.SubjectNone: the events have no subject.
func (e *EventPayloadServiceListUpdate) Subject() stream.Subject { return stream.SubjectNone }

// HasReadPermission reports whether authz can read the service name.
func (e *EventPayloadServiceListUpdate) HasReadPermission(authz acl.Authorizer) bool {
	var authzContext acl.AuthorizerContext
	e.EnterpriseMeta.FillAuthzContext(&authzContext)
	return authz.ServiceRead(e.Name, &authzContext) == acl.Allow
}

// ServiceHealthSnapshot gives the stream events for the current state of a
// service health query. It is a stream.SnapshotFunc.
func (s *Store) ServiceHealthSnapshot(req stream.SubscribeRequest, buf stream.SnapshotAppender) (index uint64, err error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	connect := req.Topic == EventTopicServiceHealthConnect

	subject, ok := req.Subject.(EventSubjectService)
	if !ok {
		return 0, fmt.Errorf("expected SubscribeRequest.Subject to be a: state.EventSubjectService, was a: %T", req.Subject)
	}

	idx, nodes, err := checkServiceNodesTxn(tx, nil, subject.Key, connect, &subject.EnterpriseMeta, subject.PeerName)
	if err != nil {
		return 0, err
	}

	for i := range nodes {
		n := nodes[i]
		event := stream.Event{
			Index: idx,
			Topic: req.Topic,
			Payload: EventPayloadCheckServiceNode{
				Op:    pbsubscribe.CatalogOp_Register,
				Value: &n,
			},
		}

		if !connect {
			// Append each event as a separate item, so that the encoder
			// does not make one large message.
			buf.Append([]stream.Event{event})
			continue
		}

		var events []stream.Event
		events, err = connectEventsByServiceKind(tx, event)
		if err != nil {
			return idx, err
		}
		buf.Append(events)
	}

	return idx, err
}

// nodeServiceTuple identifies a service instance on a node.
type nodeServiceTuple struct {
	Node      string
	ServiceID string
	EntMeta   acl.EnterpriseMeta
	PeerName  string
}

// newNodeServiceTupleFromServiceNode gives the tuple of a service instance.
func newNodeServiceTupleFromServiceNode(sn *structs.ServiceNode) nodeServiceTuple {
	return nodeServiceTuple{
		Node:      strings.ToLower(sn.Node),
		ServiceID: sn.ServiceID,
		EntMeta:   sn.EnterpriseMeta,
		PeerName:  sn.PeerName,
	}
}

// newNodeServiceTupleFromServiceHealthCheck gives the tuple of the service
// instance of a check.
func newNodeServiceTupleFromServiceHealthCheck(hc *structs.HealthCheck) nodeServiceTuple {
	return nodeServiceTuple{
		Node:      strings.ToLower(hc.Node),
		ServiceID: hc.ServiceID,
		EntMeta:   hc.EnterpriseMeta,
		PeerName:  hc.PeerName,
	}
}

// serviceChange is a change of a service instance, with its memdb change.
type serviceChange struct {
	changeType changeType
	change     memdb.Change
}

// nodeTuple identifies a node.
type nodeTuple struct {
	Node      string
	Partition string
	PeerName  string
}

// ServiceListUpdateEventsFromChanges gives the events for the changes of
// the list of service names.
func ServiceListUpdateEventsFromChanges(_ ReadTxn, changes Changes) ([]stream.Event, error) {
	var events []stream.Event
	for _, change := range changes.Changes {
		if change.Table != tableKindServiceNames {
			continue
		}

		kindName := asType[*KindServiceName](changeObject(change))

		// The table has no peer names, so the events have none.
		payload := &EventPayloadServiceListUpdate{
			Name:           kindName.Service.Name,
			EnterpriseMeta: kindName.Service.EnterpriseMeta,
		}

		payload.Op = pbsubscribe.CatalogOp_Register
		if change.Deleted() {
			payload.Op = pbsubscribe.CatalogOp_Deregister
		}

		events = append(events, stream.Event{
			Topic:   EventTopicServiceList,
			Index:   changes.Index,
			Payload: payload,
		})
	}
	return events, nil
}

// ServiceListSnapshot gives the events for all the service names. It is a
// stream.SnapshotFunc.
func (s *Store) ServiceListSnapshot(_ stream.SubscribeRequest, buf stream.SnapshotAppender) (uint64, error) {
	index, names, err := s.ServiceNamesOfKind(nil, "")
	if err != nil {
		return 0, err
	}

	if l := len(names); l > 0 {
		events := make([]stream.Event, l)
		for idx, name := range names {
			events[idx] = stream.Event{
				Topic: EventTopicServiceList,
				Index: index,
				Payload: &EventPayloadServiceListUpdate{
					Op:             pbsubscribe.CatalogOp_Register,
					Name:           name.Service.Name,
					EnterpriseMeta: name.Service.EnterpriseMeta,
				},
			}
		}
		buf.Append(events)
	}

	return index, nil
}

// healthChanges holds the nodes, the service instances and the terminating
// gateway links that the changes of a transaction mark.
type healthChanges struct {
	nodes        map[nodeTuple]changeType
	services     map[nodeServiceTuple]serviceChange
	termGateways map[structs.ServiceName]map[structs.ServiceName]serviceChange
}

// newHealthChanges gives an empty healthChanges.
func newHealthChanges() *healthChanges {
	return &healthChanges{
		nodes:        make(map[nodeTuple]changeType),
		services:     make(map[nodeServiceTuple]serviceChange),
		termGateways: make(map[structs.ServiceName]map[structs.ServiceName]serviceChange),
	}
}

// markNode marks a node. A direct change of the node replaces a mark, but
// an indirect mark does not replace a direct change.
func (h *healthChanges) markNode(node nodeTuple, typ changeType) {
	if h.nodes[node] == changeIndirect {
		h.nodes[node] = typ
	}
}

// markService marks a service instance. A direct change of the instance
// replaces a mark, but an indirect mark does not replace a direct change.
func (h *healthChanges) markService(key *nodeServiceTuple, svcChange *serviceChange) {
	if h.services[*key].changeType == changeIndirect {
		h.services[*key] = *svcChange
	}
}

// add marks the nodes, the service instances and the gateway links of one
// memdb change.
func (h *healthChanges) add(change memdb.Change) {
	switch change.Table {
	case tableNodes:
		// Mark the node for each change. For a delete, the mark prevents
		// events for the node when its node checks mark it later.
		n := asType[*structs.Node](changeObject(change))
		h.markNode(newNodeTupleFromNode(n), changeTypeFromChange(change))

	case tableServices:
		sn := asType[*structs.ServiceNode](changeObject(change))
		srvChange := serviceChange{changeType: changeTypeFromChange(change), change: change}
		key := newNodeServiceTupleFromServiceNode(sn)
		h.markService(&key, &srvChange)

	case tableChecks:
		h.addCheck(change)

	case tableGatewayServices:
		h.addGatewayService(change)
	}
}

// addCheck marks the node or the service instance of a check change. A node
// check changes all the services of the node. A check that changes between
// node scope and service scope also changes all the services of the node.
func (h *healthChanges) addCheck(change memdb.Change) {
	indirect := serviceChange{changeType: changeIndirect}
	if !change.Updated() {
		obj := asType[*structs.HealthCheck](changeObject(change))
		if obj.ServiceID == "" {
			h.markNode(newNodeTupleFromHealthCheck(obj), changeIndirect)
			return
		}
		key := newNodeServiceTupleFromServiceHealthCheck(obj)
		h.markService(&key, &indirect)
		return
	}

	before := asType[*structs.HealthCheck](change.Before)
	after := asType[*structs.HealthCheck](change.After)
	if after.ServiceID == "" || before.ServiceID == "" {
		h.markNode(newNodeTupleFromHealthCheck(after), changeIndirect)
		return
	}
	afterKey := newNodeServiceTupleFromServiceHealthCheck(after)
	h.markService(&afterKey, &indirect)

	// A check that moved to a different service ID removes a check from
	// the old service instance, so that instance changes too.
	if before.ServiceID != after.ServiceID {
		beforeKey := newNodeServiceTupleFromServiceHealthCheck(before)
		h.markService(&beforeKey, &indirect)
	}
}

// addGatewayService records a change of a link between a terminating
// gateway and a service. An update that does not change the link is not
// recorded.
func (h *healthChanges) addGatewayService(change memdb.Change) {
	gs := asType[*structs.GatewayService](changeObject(change))
	if gs.GatewayKind != structs.ServiceKindTerminatingGateway {
		return
	}

	if _, ok := h.termGateways[gs.Gateway]; !ok {
		h.termGateways[gs.Gateway] = map[structs.ServiceName]serviceChange{}
	}

	gsChange := serviceChange{changeType: changeTypeFromChange(change), change: change}
	if gsChange.changeType == changeUpdate {
		before := asType[*structs.GatewayService](change.Before)
		if before.IsSame(asType[*structs.GatewayService](change.After)) {
			return
		}
	}
	h.termGateways[gs.Gateway][gs.Service] = gsChange
}

// ServiceHealthEventsFromChanges gives all the service health and Connect
// health events for the changes of a transaction.
func ServiceHealthEventsFromChanges(tx ReadTxn, changes Changes) ([]stream.Event, error) {
	h := newHealthChanges()
	for _, change := range changes.Changes {
		h.add(change)
	}

	events, err := h.nodeEvents(tx, changes.Index)
	if err != nil {
		return nil, err
	}
	serviceEvents, err := h.serviceEvents(tx, changes.Index)
	if err != nil {
		return nil, err
	}
	events = append(events, serviceEvents...)
	gatewayEvents, err := h.termGatewayEvents(tx, changes.Index)
	if err != nil {
		return nil, err
	}
	events = append(events, gatewayEvents...)

	// Copy the events of Connect instances (proxies and native services)
	// to the Connect topic.
	connectEvents, err := serviceHealthToConnectEvents(tx, events...)
	if err != nil {
		return nil, err
	}
	events = append(events, connectEvents...)

	return events, nil
}

// nodeEvents gives the events for all the services of each marked node.
// A node delete gives no events here: the transaction also deleted the
// service instances, and serviceEvents gives their events.
func (h *healthChanges) nodeEvents(tx ReadTxn, idx uint64) ([]stream.Event, error) {
	var events []stream.Event
	for node, typ := range h.nodes {
		if typ == changeDelete {
			continue
		}
		es, err := newServiceHealthEventsForNode(tx, idx, node.Node,
			structs.WildcardEnterpriseMetaInPartition(node.Partition), node.PeerName)
		if err != nil {
			return nil, err
		}
		events = append(events, es...)
	}
	return events, nil
}

// serviceEvents gives the events for each marked service instance. It does
// not give a register event for an instance on a marked node, because
// nodeEvents gives it.
func (h *healthChanges) serviceEvents(tx ReadTxn, idx uint64) ([]stream.Event, error) {
	var events []stream.Event
	for tuple, srvChange := range h.services {
		if srvChange.changeType == changeDelete {
			sn := asType[*structs.ServiceNode](srvChange.change.Before)
			events = append(events, newServiceHealthEventDeregister(idx, sn))
			continue
		}

		if srvChange.changeType == changeUpdate {
			events = append(events, serviceUpdateEvents(idx, srvChange.change)...)
		}

		if _, ok := h.nodes[tuple.nodeTuple()]; ok {
			continue
		}
		e, err := newServiceHealthEventForService(tx, idx, &tuple)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// serviceUpdateEvents gives the extra events of a service update. A new
// service name needs a deregister event for the subscribers of the old
// name. A proxy with a new destination needs a deregister event on the
// Connect topic of the old destination.
func serviceUpdateEvents(idx uint64, change memdb.Change) []stream.Event {
	before := asType[*structs.ServiceNode](change.Before)
	after := asType[*structs.ServiceNode](change.After)

	var events []stream.Event
	if before.ServiceName != after.ServiceName {
		events = append(events, newServiceHealthEventDeregister(idx, before))
	}
	if e, ok := isConnectProxyDestinationServiceChange(idx, before, after); ok {
		events = append(events, e)
	}
	return events
}

// termGatewayEvents gives the Connect events of the instances of each
// terminating gateway with a changed link. An update or a delete gives a
// deregister event for each instance. A create or an update gives a
// register event for each instance that serviceEvents does not give.
func (h *healthChanges) termGatewayEvents(tx ReadTxn, idx uint64) ([]stream.Event, error) {
	var events []stream.Event
	for gatewayName, svcChanges := range h.termGateways {
		for serviceName, gsChange := range svcChanges {
			es, err := h.termGatewayServiceEvents(tx, idx, gatewayName, serviceName, &gsChange)
			if err != nil {
				return nil, err
			}
			events = append(events, es...)
		}
	}
	return events, nil
}

// termGatewayServiceEvents gives the Connect events for one changed link
// between a terminating gateway and a service.
func (h *healthChanges) termGatewayServiceEvents(
	tx ReadTxn, idx uint64, gatewayName, serviceName structs.ServiceName, gsChange *serviceChange,
) ([]stream.Event, error) {
	gs := asType[*structs.GatewayService](changeObject(gsChange.change))
	q := Query{
		Value:          gs.Gateway.Name,
		EnterpriseMeta: gatewayName.EnterpriseMeta,
		PeerName:       structs.TODOPeerKeyword,
	}
	_, nodes, err := serviceNodesTxn(tx, nil, indexService, q)
	if err != nil {
		return nil, err
	}

	var events []stream.Event
	if gsChange.changeType != changeCreate {
		for _, sn := range nodes {
			e := newServiceHealthEventDeregister(idx, sn)
			events = append(events, withGatewayServiceSubject(e, &gatewayName, &serviceName))
		}
	}
	if gsChange.changeType == changeDelete {
		return events, nil
	}

	for _, sn := range nodes {
		tuple := newNodeServiceTupleFromServiceNode(sn)
		if _, ok := h.services[tuple]; ok {
			continue
		}
		e, err := newServiceHealthEventForService(tx, idx, &tuple)
		if err != nil {
			return nil, err
		}
		events = append(events, withGatewayServiceSubject(e, &gatewayName, &serviceName))
	}
	return events, nil
}

// withGatewayServiceSubject puts the event of a gateway instance on the
// Connect topic, with the subject of the linked service.
func withGatewayServiceSubject(e stream.Event, gatewayName, serviceName *structs.ServiceName) stream.Event {
	e.Topic = EventTopicServiceHealthConnect
	payload := asType[EventPayloadCheckServiceNode](e.Payload)
	payload.overrideKey = serviceName.Name
	if gatewayName.NamespaceOrDefault() != serviceName.NamespaceOrDefault() {
		payload.overrideNamespace = serviceName.NamespaceOrDefault()
	}
	if gatewayName.PartitionOrDefault() != serviceName.PartitionOrDefault() {
		payload.overridePartition = serviceName.PartitionOrDefault()
	}
	e.Payload = payload
	return e
}

// isConnectProxyDestinationServiceChange gives a deregister event on the
// Connect topic of the old destination, when a Connect proxy changed its
// destination service. The proxy itself stays registered with the same
// name, so it needs no deregister event of its own.
func isConnectProxyDestinationServiceChange(idx uint64, before, after *structs.ServiceNode) (stream.Event, bool) {
	if before.ServiceKind != structs.ServiceKindConnectProxy ||
		before.ServiceProxy.DestinationServiceName == after.ServiceProxy.DestinationServiceName {
		return stream.Event{}, false
	}

	e := newServiceHealthEventDeregister(idx, before)
	e.Topic = EventTopicServiceHealthConnect
	payload := asType[EventPayloadCheckServiceNode](e.Payload)
	payload.overrideKey = payload.Value.Service.Proxy.DestinationServiceName
	e.Payload = payload
	return e, true
}

// changeType is the kind of a change of an object.
type changeType uint8

const (
	// changeIndirect tells that a different object changed, and the change
	// has an effect on this object.
	changeIndirect changeType = iota
	changeDelete
	changeCreate
	changeUpdate
)

// changeTypeFromChange gives the changeType of a memdb change.
func changeTypeFromChange(change memdb.Change) changeType {
	switch {
	case change.Deleted():
		return changeDelete
	case change.Created():
		return changeCreate
	default:
		return changeUpdate
	}
}

// serviceHealthToConnectEvents gives the Connect topic events for the
// service health register events. It removes the instances that do not use
// Connect. For a sidecar, the event has the subject of the destination
// service.
func serviceHealthToConnectEvents(tx ReadTxn, events ...stream.Event) ([]stream.Event, error) {
	var result []stream.Event
	for _, event := range events {
		// Skip the events of other topics, and the events that are on the
		// Connect topic already.
		if event.Topic != EventTopicServiceHealth {
			continue
		}

		connectEvents, err := connectEventsByServiceKind(tx, event)
		if err != nil {
			return nil, err
		}

		result = append(result, connectEvents...)
	}

	return result, nil
}

// connectEventsByServiceKind gives the Connect topic events for one service
// health event. A native service gives the same event. A proxy gives an
// event for its destination. A terminating gateway gives an event for each
// linked service. Other kinds give no events.
func connectEventsByServiceKind(tx ReadTxn, origEvent stream.Event) ([]stream.Event, error) {
	node := getPayloadCheckServiceNode(origEvent.Payload)
	if node.Service == nil {
		return nil, nil
	}

	event := origEvent // A shallow copy of the event.
	event.Topic = EventTopicServiceHealthConnect

	if node.Service.Connect.Native {
		return []stream.Event{event}, nil
	}

	switch node.Service.Kind {
	case structs.ServiceKindConnectProxy:
		payload := asType[EventPayloadCheckServiceNode](event.Payload)
		payload.overrideKey = node.Service.Proxy.DestinationServiceName
		event.Payload = payload
		return []stream.Event{event}, nil

	case structs.ServiceKindTerminatingGateway:
		// The gateway links have no peer names.
		sn := structs.ServiceName{
			Name:           node.Service.Service,
			EnterpriseMeta: node.Service.EnterpriseMeta,
		}
		iter, err := tx.Get(tableGatewayServices, indexGateway, sn)
		if err != nil {
			return nil, err
		}

		// This is like serviceGatewayNodes of checkServiceNodesTxn.
		var result []stream.Event
		for obj := iter.Next(); obj != nil; obj = iter.Next() {
			result = append(result, copyEventForService(event, asType[*structs.GatewayService](obj).Service))
		}
		return result, nil
	default:
		// Other kinds have no Connect events.
	}
	return nil, nil
}

// copyEventForService gives a copy of the event on the Connect topic, with
// the subject of the service.
func copyEventForService(event stream.Event, service structs.ServiceName) stream.Event {
	event.Topic = EventTopicServiceHealthConnect
	payload := asType[EventPayloadCheckServiceNode](event.Payload)
	payload.overrideKey = service.Name
	if payload.Value.Service.NamespaceOrDefault() != service.NamespaceOrDefault() {
		payload.overrideNamespace = service.NamespaceOrDefault()
	}
	if payload.Value.Service.PartitionOrDefault() != service.PartitionOrDefault() {
		payload.overridePartition = service.PartitionOrDefault()
	}

	event.Payload = payload
	return event
}

// getPayloadCheckServiceNode gives the CheckServiceNode of a service health
// payload, or nil for a different payload.
func getPayloadCheckServiceNode(payload stream.Payload) *structs.CheckServiceNode {
	ep, ok := payload.(EventPayloadCheckServiceNode)
	if !ok {
		return nil
	}
	return ep.Value
}

// newServiceHealthEventsForNode gives the health events of all the services
// of a node. It is like parseCheckServiceNodes, but faster, because all the
// services are on one node.
func newServiceHealthEventsForNode(tx ReadTxn, idx uint64, node string, entMeta *acl.EnterpriseMeta, peerName string) ([]stream.Event, error) {
	services, err := tx.Get(tableServices, indexNode, Query{
		Value:          node,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return nil, err
	}

	n, checks, err := getNodeAndChecks(tx, node, entMeta, peerName)
	if err != nil {
		return nil, err
	}

	var events []stream.Event
	for service := services.Next(); service != nil; service = services.Next() {
		sn := asType[*structs.ServiceNode](service)

		event := newServiceHealthEventRegister(idx, n, sn, checks.forService(sn.ServiceID))
		events = append(events, event)
	}

	return events, nil
}

// nodeChecks holds the checks of a node: the node checks, and the service
// checks by service ID.
type nodeChecks struct {
	node     structs.HealthChecks
	services map[string]structs.HealthChecks
}

// forService gives the node checks and the checks of the service, in a new
// slice.
func (c *nodeChecks) forService(serviceID string) structs.HealthChecks {
	svcChecks := c.services[serviceID]
	// Make a new slice, so that append does not change the array of the
	// node checks.
	result := make(structs.HealthChecks, 0, len(c.node)+len(svcChecks))
	result = append(result, c.node...)
	result = append(result, svcChecks...)
	return result
}

// getNodeAndChecks gives the node and all its checks.
func getNodeAndChecks(tx ReadTxn, node string, entMeta *acl.EnterpriseMeta, peerName string) (*structs.Node, *nodeChecks, error) {
	nodeRaw, err := tx.First(tableNodes, indexID, Query{
		Value:          node,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return nil, nil, err
	}
	if nodeRaw == nil {
		return nil, nil, ErrMissingNode
	}
	n := asType[*structs.Node](nodeRaw)

	iter, err := tx.Get(tableChecks, indexNode, Query{
		Value:          node,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return nil, nil, err
	}

	checks := &nodeChecks{services: make(map[string]structs.HealthChecks)}
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		check := asType[*structs.HealthCheck](raw)
		if check.ServiceID == "" {
			checks.node = append(checks.node, check)
			continue
		}
		checks.services[check.ServiceID] = append(checks.services[check.ServiceID], check)
	}
	return n, checks, nil
}

// newServiceHealthEventForService gives the register event of one service
// instance.
func newServiceHealthEventForService(tx ReadTxn, idx uint64, tuple *nodeServiceTuple) (stream.Event, error) {
	n, checks, err := getNodeAndChecks(tx, tuple.Node, &tuple.EntMeta, tuple.PeerName)
	if err != nil {
		return stream.Event{}, err
	}

	svc, err := tx.Get(tableServices, indexID, NodeServiceQuery{
		EnterpriseMeta: tuple.EntMeta,
		Node:           tuple.Node,
		Service:        tuple.ServiceID,
		PeerName:       tuple.PeerName,
	})
	if err != nil {
		return stream.Event{}, err
	}

	raw := svc.Next()
	if raw == nil {
		return stream.Event{}, ErrMissingService
	}

	sn := asType[*structs.ServiceNode](raw)
	return newServiceHealthEventRegister(idx, n, sn, checks.forService(sn.ServiceID)), nil
}

// newServiceHealthEventRegister gives a register event of a service
// instance with its node and checks.
func newServiceHealthEventRegister(
	idx uint64,
	node *structs.Node,
	sn *structs.ServiceNode,
	checks structs.HealthChecks,
) stream.Event {
	csn := &structs.CheckServiceNode{
		Node:    node,
		Service: sn.ToNodeService(),
		Checks:  checks,
	}
	return stream.Event{
		Topic: EventTopicServiceHealth,
		Index: idx,
		Payload: EventPayloadCheckServiceNode{
			Op:    pbsubscribe.CatalogOp_Register,
			Value: csn,
		},
	}
}

// newServiceHealthEventDeregister gives a deregister event of a service
// instance.
//
// The node part has only the node name, because the subscribers use it as
// a key only. The ServiceNode in memdb has no NodeID or other node fields.
// The store fills them only in the copies it gives to users. Also, when a
// node deregisters, the node record does not exist any more.
func newServiceHealthEventDeregister(idx uint64, sn *structs.ServiceNode) stream.Event {
	entMeta := sn.EnterpriseMeta
	entMeta.Normalize()

	csn := &structs.CheckServiceNode{
		Node: &structs.Node{
			Node:      sn.Node,
			Partition: entMeta.PartitionOrEmpty(),
			PeerName:  sn.PeerName,
		},
		Service: sn.ToNodeService(),
	}

	return stream.Event{
		Topic: EventTopicServiceHealth,
		Index: idx,
		Payload: EventPayloadCheckServiceNode{
			Op:    pbsubscribe.CatalogOp_Deregister,
			Value: csn,
		},
	}
}
