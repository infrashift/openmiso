// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

const (
	tableNodes             = "nodes"
	tableServices          = "services"
	tableChecks            = "checks"
	tableGatewayServices   = "gateway-services"
	tableServiceVirtualIPs = "service-virtual-ips"
	tableFreeVirtualIPs    = "free-virtual-ips"
	tableKindServiceNames  = "kind-service-names"

	indexID          = "id"
	indexService     = "service"
	indexConnect     = "connect"
	indexKind        = "kind"
	indexKindOnly    = "kind-only"
	indexStatus      = "status"
	indexNodeService = "node_service"
	indexNode        = "node"
	indexGateway     = "gateway"
	indexUUID        = "uuid"
	indexMeta        = "meta"
	indexCounterOnly = "counter"
	indexManualVIPs  = "manual-vips"
)

// nodesTableSchema gives the table schema of the nodes (structs.Node).
func nodesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableNodes,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[Query, *structs.Node, any]{
					readIndex:   indexWithNodePrefix(indexFromQuery),
					writeIndex:  indexWithNodePrefix(indexFromNode),
					prefixIndex: prefixIndexFromQueryWithPeer,
				},
			},
			indexUUID: {
				Name:         indexUUID,
				AllowMissing: true,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[Query, *structs.Node, Query]{
					readIndex:   indexWithNodePrefix(indexFromUUIDQuery),
					writeIndex:  indexWithNodePrefix(indexIDFromNode),
					prefixIndex: prefixIndexFromUUIDWithPeerQuery,
				},
			},
			indexMeta: {
				Name:         indexMeta,
				AllowMissing: true,
				Unique:       false,
				Indexer: indexerMulti[KeyValueQuery, *structs.Node]{
					readIndex:       indexWithNodePrefix(indexFromKeyValueQuery),
					writeIndexMulti: multiIndexWithNodePrefix(indexMetaFromNode),
				},
			},
		},
	}
}

func indexFromNode(n *structs.Node) ([]byte, error) {
	if n.Node == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(n.Node))
	return b.Bytes(), nil
}

func indexIDFromNode(n *structs.Node) ([]byte, error) {
	if n.ID == "" {
		return nil, errMissingValueForIndex
	}

	v, err := uuidStringToBytes(string(n.ID))
	if err != nil {
		return nil, err
	}

	return v, nil
}

func indexMetaFromNode(n *structs.Node) ([][]byte, error) {
	// NOTE: this is case-sensitive!

	vals := make([][]byte, 0, len(n.Meta))
	for key, val := range n.Meta {
		if key == "" {
			continue
		}

		var b indexBuilder
		b.String(key)
		b.String(val)
		vals = append(vals, b.Bytes())
	}
	if len(vals) == 0 {
		return nil, errMissingValueForIndex
	}

	return vals, nil
}

// servicesTableSchema gives the table schema of the services.
func servicesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableServices,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[NodeServiceQuery, *structs.ServiceNode, any]{
					readIndex:   indexWithNodePrefix(indexWithNamespace(indexFromNodeServiceQuery)),
					writeIndex:  indexWithNodePrefix(indexWithNamespace(indexFromServiceNode)),
					prefixIndex: prefixIndexFromQueryWithPeer,
				},
			},
			indexNode: {
				Name:         indexNode,
				AllowMissing: false,
				Unique:       false,
				Indexer: indexerSingle[Query, nodeIdentifier]{
					readIndex:  indexWithNodePrefix(indexFromQuery),
					writeIndex: indexWithNodePrefix(indexFromNodeIdentity),
				},
			},
			indexService: {
				Name:         indexService,
				AllowMissing: true,
				Unique:       false,
				Indexer: indexerSingle[Query, *structs.ServiceNode]{
					readIndex:  indexWithPeerName(indexWithNamespace(indexFromQuery)),
					writeIndex: indexWithPeerName(indexWithNamespace(indexServiceNameFromServiceNode)),
				},
			},
			indexConnect: {
				Name:         indexConnect,
				AllowMissing: true,
				Unique:       false,
				Indexer: indexerSingle[Query, *structs.ServiceNode]{
					readIndex:  indexWithPeerName(indexWithNamespace(indexFromQuery)),
					writeIndex: indexWithPeerName(indexWithNamespace(indexConnectNameFromServiceNode)),
				},
			},
			indexKind: {
				Name:         indexKind,
				AllowMissing: false,
				Unique:       false,
				Indexer: indexerSingle[Query, *structs.ServiceNode]{
					readIndex:  indexWithPeerName(indexWithNamespace(indexFromQuery)),
					writeIndex: indexWithPeerName(indexWithNamespace(indexKindFromServiceNode)),
				},
			},
		},
	}
}

func indexFromNodeServiceQuery(q NodeServiceQuery) ([]byte, error) { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	var b indexBuilder
	b.String(strings.ToLower(q.Node))
	b.String(strings.ToLower(q.Service))
	return b.Bytes(), nil
}

func indexFromServiceNode(n *structs.ServiceNode) ([]byte, error) {
	if n.Node == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(n.Node))
	b.String(strings.ToLower(n.ServiceID))
	return b.Bytes(), nil
}

type nodeIdentifier interface {
	partitionIndexable
	peerIndexable

	NodeIdentity() structs.Identity
}

func indexFromNodeIdentity(n nodeIdentifier) ([]byte, error) {
	id := n.NodeIdentity()
	if id.ID == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(id.ID))
	return b.Bytes(), nil
}

func indexServiceNameFromServiceNode(n *structs.ServiceNode) ([]byte, error) {
	if n.Node == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(n.ServiceName))
	return b.Bytes(), nil
}

func indexConnectNameFromServiceNode(n *structs.ServiceNode) ([]byte, error) {
	name, ok := connectNameFromServiceNode(n)
	if !ok {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(name))
	return b.Bytes(), nil
}

func connectNameFromServiceNode(sn *structs.ServiceNode) (string, bool) {
	switch {
	case sn.ServiceKind == structs.ServiceKindConnectProxy:
		// A proxy supports Connect for its destination service.
		return sn.ServiceProxy.DestinationServiceName, true

	case sn.ServiceConnect.Native:
		// A native service supports Connect itself.
		return sn.ServiceName, true

	default:
		// The service does not support Connect.
		return "", false
	}
}

func indexKindFromServiceNode(n *structs.ServiceNode) ([]byte, error) {
	var b indexBuilder
	b.String(strings.ToLower(string(n.ServiceKind)))
	return b.Bytes(), nil
}

// indexWithPeerName gives an index function that puts the peer name before
// the key of fn.
func indexWithPeerName[T peerIndexable](
	fn func(T) ([]byte, error), // semscope: allow(NASA-P10-09) each schema gives a named index function.
) func(T) ([]byte, error) { // semscope: allow(NASA-P10-09) the result is a writeIndex of a schema.
	return func(e T) ([]byte, error) {
		v, err := fn(e)
		if err != nil {
			return nil, err
		}

		peername := e.PeerOrEmpty()
		if peername == "" {
			peername = structs.LocalPeerKeyword
		}
		b := newIndexBuilder(len(v) + len(peername) + 1)
		b.String(strings.ToLower(peername))
		b.Raw(v)
		return b.Bytes(), nil
	}
}

// errNodeKeyWildcardPartition is the error of a query for a node with the
// wildcard partition. The partition comes before the node name in a node
// key, so the key cannot leave out the partition (ADR-0025).
// semscope: allow(NASA-P10-06) a sentinel error.
var errNodeKeyWildcardPartition = errors.New("a query for a node cannot use the wildcard partition")

// peerPartitionIndexable is the interface of a value with a peer name and a
// partition.
type peerPartitionIndexable interface {
	peerIndexable
	partitionIndexable
}

// addNodePrefix adds the peer name and the partition of a node key to b.
// A node is in a partition. So a key that starts with a node name gets the
// partition in front of the name. Then a query for a node or for its
// services finds only the values of the partition (ADR-0025).
func addNodePrefix(b *indexBuilder, peer, partition string) error {
	if peer == "" {
		peer = structs.LocalPeerKeyword
	}
	b.String(strings.ToLower(peer))
	return addNodePartition(b, partition)
}

// addNodePartition adds the partition of a node key to b. The wildcard
// partition gives errNodeKeyWildcardPartition.
func addNodePartition(b *indexBuilder, partition string) error {
	partition = strings.ToLower(acl.PartitionOrDefault(partition))
	if partition == acl.WildcardPartitionName {
		return errNodeKeyWildcardPartition
	}
	b.String(partition)
	return nil
}

// indexWithNodePrefix gives an index function that puts the peer name and
// the partition before the key of fn. See addNodePrefix.
func indexWithNodePrefix[T peerPartitionIndexable](
	fn func(T) ([]byte, error), // semscope: allow(NASA-P10-09) each schema gives a named index function.
) func(T) ([]byte, error) { // semscope: allow(NASA-P10-09) the result is an index function of a schema.
	return func(e T) ([]byte, error) {
		v, err := fn(e)
		if err != nil {
			return nil, err
		}
		b := newIndexBuilder(len(v) + 64)
		if err := addNodePrefix(b, e.PeerOrEmpty(), e.PartitionOrDefault()); err != nil {
			return nil, err
		}
		b.Raw(v)
		return b.Bytes(), nil
	}
}

// indexWithNodePartition gives an index function that puts the partition
// before the key of fn, for a node table without peers. See addNodePrefix.
func indexWithNodePartition[T partitionIndexable](
	fn func(T) ([]byte, error), // semscope: allow(NASA-P10-09) each schema gives a named index function.
) func(T) ([]byte, error) { // semscope: allow(NASA-P10-09) the result is an index function of a schema.
	return func(e T) ([]byte, error) {
		v, err := fn(e)
		if err != nil {
			return nil, err
		}
		b := newIndexBuilder(len(v) + 32)
		if err := addNodePartition(b, e.PartitionOrDefault()); err != nil {
			return nil, err
		}
		b.Raw(v)
		return b.Bytes(), nil
	}
}

// multiIndexWithNodePrefix gives an index function that puts the peer name
// and the partition before each key of fn. See addNodePrefix.
func multiIndexWithNodePrefix[T peerPartitionIndexable](
	fn func(T) ([][]byte, error), // semscope: allow(NASA-P10-09) each schema gives a named index function.
) func(T) ([][]byte, error) { // semscope: allow(NASA-P10-09) the result is a writeIndexMulti of a schema.
	return func(e T) ([][]byte, error) {
		results, err := fn(e)
		if err != nil {
			return nil, err
		}
		for i, v := range results {
			b := newIndexBuilder(len(v) + 64)
			if err := addNodePrefix(b, e.PeerOrEmpty(), e.PartitionOrDefault()); err != nil {
				return nil, err
			}
			b.Raw(v)
			results[i] = b.Bytes()
		}
		return results, nil
	}
}

// checksTableSchema gives the table schema of the health checks. The
// queries filter the checks on many fields, so the table has many indexes.
func checksTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableChecks,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[NodeCheckQuery, *structs.HealthCheck, any]{
					readIndex:   indexWithNodePrefix(indexWithNamespace(indexFromNodeCheckQuery)),
					writeIndex:  indexWithNodePrefix(indexWithNamespace(indexFromHealthCheck)),
					prefixIndex: prefixIndexFromQueryWithPeer,
				},
			},
			indexStatus: {
				Name:         indexStatus,
				AllowMissing: false,
				Unique:       false,
				Indexer: indexerSingle[Query, *structs.HealthCheck]{
					readIndex:  indexWithPeerName(indexWithNamespace(indexFromQuery)),
					writeIndex: indexWithPeerName(indexWithNamespace(indexStatusFromHealthCheck)),
				},
			},
			indexService: {
				Name:         indexService,
				AllowMissing: true,
				Unique:       false,
				Indexer: indexerSingle[Query, *structs.HealthCheck]{
					readIndex:  indexWithPeerName(indexWithNamespace(indexFromQuery)),
					writeIndex: indexWithPeerName(indexWithNamespace(indexServiceNameFromHealthCheck)),
				},
			},
			indexNode: {
				Name:         indexNode,
				AllowMissing: true,
				Unique:       false,
				Indexer: indexerSingle[Query, nodeIdentifier]{
					readIndex:  indexWithNodePrefix(indexFromQuery),
					writeIndex: indexWithNodePrefix(indexFromNodeIdentity),
				},
			},
			indexNodeService: {
				Name:         indexNodeService,
				AllowMissing: true,
				Unique:       false,
				Indexer: indexerSingle[NodeServiceQuery, *structs.HealthCheck]{
					readIndex:  indexWithPeerName(indexWithNamespace(indexFromNodeServiceQuery)),
					writeIndex: indexWithPeerName(indexWithNamespace(indexNodeServiceFromHealthCheck)),
				},
			},
		},
	}
}

func indexFromNodeCheckQuery(q NodeCheckQuery) ([]byte, error) { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	if q.Node == "" || q.CheckID == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(q.Node))
	b.String(strings.ToLower(q.CheckID))
	return b.Bytes(), nil
}

func indexFromHealthCheck(hc *structs.HealthCheck) ([]byte, error) {
	if hc.Node == "" || hc.CheckID == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(hc.Node))
	b.String(strings.ToLower(string(hc.CheckID)))
	return b.Bytes(), nil
}

func indexNodeServiceFromHealthCheck(hc *structs.HealthCheck) ([]byte, error) {
	if hc.Node == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(hc.Node))
	b.String(strings.ToLower(hc.ServiceID))
	return b.Bytes(), nil
}

func indexStatusFromHealthCheck(hc *structs.HealthCheck) ([]byte, error) {
	if hc.Status == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(hc.Status))
	return b.Bytes(), nil
}

func indexServiceNameFromHealthCheck(hc *structs.HealthCheck) ([]byte, error) {
	if hc.ServiceName == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(hc.ServiceName))
	return b.Bytes(), nil
}

// gatewayServicesTableSchema gives the table schema of the services that
// link to a gateway.
func gatewayServicesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableGatewayServices,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.CompoundIndex{
					Indexes: []memdb.Indexer{
						&ServiceNameIndex{
							Field: "Gateway",
						},
						&ServiceNameIndex{
							Field: "Service",
						},
						&memdb.IntFieldIndex{
							Field: "Port",
						},
					},
				},
			},
			indexGateway: {
				Name:         indexGateway,
				AllowMissing: false,
				Unique:       false,
				Indexer: &ServiceNameIndex{
					Field: "Gateway",
				},
			},
			indexService: {
				Name:         indexService,
				AllowMissing: true,
				Unique:       false,
				Indexer: &ServiceNameIndex{
					Field: "Service",
				},
			},
		},
	}
}

// ServiceNameIndex is the index of a structs.ServiceName field of an object.
type ServiceNameIndex struct {
	Field string
}

// FromObject gives the lowercase key of the service name field of obj.
func (index *ServiceNameIndex) FromObject(obj interface{}) (ok bool, key []byte, err error) {
	v := reflect.ValueOf(obj)
	v = reflect.Indirect(v) // Follow the pointer, if obj is a pointer.

	fv := v.FieldByName(index.Field)
	isPtr := fv.Kind() == reflect.Pointer
	fv = reflect.Indirect(fv)
	if !isPtr && !fv.IsValid() || !fv.CanInterface() {
		return false, nil,
			fmt.Errorf("field '%s' for %#v is invalid %v ", index.Field, obj, isPtr)
	}

	name, ok := fv.Interface().(structs.ServiceName)
	if !ok {
		return false, nil, fmt.Errorf("field 'ServiceName' is not of type structs.ServiceName")
	}
	return true, serviceNameKey(&name), nil
}

// serviceNameKey gives the lowercase name and the namespace of a service,
// each with a null terminator (ADR-0024).
func serviceNameKey(name *structs.ServiceName) []byte {
	var b indexBuilder
	b.String(strings.ToLower(name.Name))
	addTenancy(&b, name.PartitionOrDefault(), name.NamespaceOrDefault())
	return b.Bytes()
}

// FromArgs gives the lowercase key of one structs.ServiceName argument.
func (index *ServiceNameIndex) FromArgs(args ...interface{}) ([]byte, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("must provide only a single argument")
	}
	name, ok := args[0].(structs.ServiceName)
	if !ok {
		return nil, fmt.Errorf("argument must be of type structs.ServiceName: %#v", args[0])
	}
	return serviceNameKey(&name), nil
}

// PrefixFromArgs gives the key of FromArgs without the null terminator.
func (index *ServiceNameIndex) PrefixFromArgs(args ...interface{}) ([]byte, error) {
	val, err := index.FromArgs(args...)
	if err != nil {
		return nil, err
	}

	// Remove the null terminator. The rest is the prefix.
	n := len(val)
	if n > 0 {
		return val[:n-1], nil
	}
	return val, nil
}

// NodeCheckQuery is a query for the ID index of the checks table.
type NodeCheckQuery struct {
	Node     string
	CheckID  string
	PeerName string
	acl.EnterpriseMeta
}

// peerIndexable is the interface of a value with a peer name.
type peerIndexable interface {
	PeerOrEmpty() string
}

// PeerOrEmpty gives the peer name, or "" for the local cluster.
func (q NodeCheckQuery) PeerOrEmpty() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.PeerName
}

// NamespaceOrDefault gives the namespace. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q NodeCheckQuery) NamespaceOrDefault() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q NodeCheckQuery) PartitionOrDefault() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.EnterpriseMeta.PartitionOrDefault()
}

// ServiceVirtualIP is the virtual IP of a service. A snapshot also holds the
// virtual IPs in this form.
type ServiceVirtualIP struct {
	Service   structs.PeeredServiceName
	IP        net.IP
	ManualIPs []string

	structs.RaftIndex
}

// IPWithOffset gives the virtual IP, offset from the start of the virtual IP
// range.
func (s *ServiceVirtualIP) IPWithOffset() (string, error) {
	result, err := addIPOffset(startingVirtualIP(), s.IP)
	if err != nil {
		return "", err
	}
	return result.String(), nil
}

// FreeVirtualIP is a virtual IP that a service deregistration released. A
// snapshot also holds the free virtual IPs in this form.
type FreeVirtualIP struct {
	IP        net.IP
	IsCounter bool
}

// counterIndex reports whether a free virtual IP entry is the counter.
func counterIndex(obj interface{}) (bool, error) {
	if vip, ok := obj.(FreeVirtualIP); ok {
		return vip.IsCounter, nil
	}
	return false, fmt.Errorf("object is not a virtual IP entry")
}

// ServiceManualVIPIndex is the partition part of the index of the manual
// virtual IPs.
type ServiceManualVIPIndex struct{}

// FromObject gives the lowercase partition key of a ServiceVirtualIP.
func (index *ServiceManualVIPIndex) FromObject(obj interface{}) (ok bool, key []byte, err error) {
	entry, ok := obj.(ServiceVirtualIP)
	if !ok {
		return false, nil, fmt.Errorf("object is not a ServiceVirtualIP")
	}

	// Use the lowercase partition and a null terminator.
	id := strings.ToLower(entry.Service.ServiceName.PartitionOrDefault()) + "\x00"

	return true, []byte(id), nil
}

// FromArgs gives the lowercase key of one partition argument.
func (index *ServiceManualVIPIndex) FromArgs(args ...interface{}) ([]byte, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("must provide only a single argument")
	}
	arg, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("argument must be a string: %#v", args[0])
	}

	id := strings.ToLower(arg) + "\x00"
	return []byte(id), nil
}

// serviceVirtualIPTableSchema gives the table schema of the service virtual
// IPs.
func serviceVirtualIPTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableServiceVirtualIPs,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[structs.PeeredServiceName, any, Query]{
					readIndex:  indexFromPeeredServiceName,
					writeIndex: indexFromServiceVirtualIP,
					// Read all the peers in a cluster or a partition.
					prefixIndex: prefixIndexFromQueryWithPeerWildcardable,
				},
			},
			indexManualVIPs: {
				Name:         indexManualVIPs,
				AllowMissing: true,
				Unique:       false,
				Indexer: &memdb.CompoundMultiIndex{
					Indexes: []memdb.Indexer{
						&ServiceManualVIPIndex{},
						&memdb.StringSliceFieldIndex{
							Field: "ManualIPs",
						},
					},
				},
			},
		},
	}
}

// indexFromServiceVirtualIP gives the index key of the service of a
// ServiceVirtualIP. The argument is an interface, so that the call does not
// copy the large value.
func indexFromServiceVirtualIP(raw any) ([]byte, error) {
	vip, ok := raw.(ServiceVirtualIP)
	if !ok {
		return nil, fmt.Errorf("unexpected type %T, want ServiceVirtualIP", raw)
	}
	if vip.Service.ServiceName.Name == "" {
		return nil, errMissingValueForIndex
	}
	return indexFromPeeredServiceName(vip.Service)
}

// freeVirtualIPTableSchema gives the table schema of the free virtual IPs.
func freeVirtualIPTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableFreeVirtualIPs,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.CompoundIndex{
					Indexes: []memdb.Indexer{
						&memdb.StringFieldIndex{
							Field: "IP",
						},
						&memdb.ConditionalIndex{
							Conditional: counterIndex,
						},
					},
				},
			},
			indexCounterOnly: {
				Name:         indexCounterOnly,
				AllowMissing: false,
				Unique:       false,
				Indexer: &memdb.ConditionalIndex{
					Conditional: counterIndex,
				},
			},
		},
	}
}

// KindServiceName is a service name with its kind.
type KindServiceName struct {
	Kind    structs.ServiceKind
	Service structs.ServiceName

	structs.RaftIndex
}

// PartitionOrDefault gives the partition of the service.
func (n *KindServiceName) PartitionOrDefault() string {
	return n.Service.PartitionOrDefault()
}

// NamespaceOrDefault gives the namespace of the service.
func (n *KindServiceName) NamespaceOrDefault() string {
	return n.Service.NamespaceOrDefault()
}

// kindServiceNameTableSchema gives the table schema of the service names
// with their kinds. The table has no peer names.
func kindServiceNameTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableKindServiceNames,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingle[any, any]{
					readIndex:  indexFromKindServiceName,
					writeIndex: indexFromKindServiceName,
				},
			},
			indexKind: {
				Name:         indexKind,
				AllowMissing: false,
				Unique:       false,
				Indexer: indexerSingle[enterpriseIndexable, enterpriseIndexable]{
					readIndex:  indexFromKindServiceNameKindOnly,
					writeIndex: indexFromKindServiceNameKindOnly,
				},
			},
		},
	}
}

// KindServiceNameQuery is a query for the service names of a kind, with the
// enterprise data.
type KindServiceNameQuery struct {
	Kind structs.ServiceKind
	Name string
	acl.EnterpriseMeta
}

// NamespaceOrDefault gives the namespace. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q KindServiceNameQuery) NamespaceOrDefault() string {
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q KindServiceNameQuery) PartitionOrDefault() string {
	return q.EnterpriseMeta.PartitionOrDefault()
}

func indexFromKindServiceNameKindOnly(raw enterpriseIndexable) ([]byte, error) {
	switch x := raw.(type) {
	case *KindServiceName:
		var b indexBuilder
		b.String(strings.ToLower(string(x.Kind)))
		addTenancy(&b, x.PartitionOrDefault(), x.NamespaceOrDefault())
		return b.Bytes(), nil

	case Query:
		var b indexBuilder
		b.String(strings.ToLower(x.Value))
		addTenancy(&b, x.PartitionOrDefault(), x.NamespaceOrDefault())
		return b.Bytes(), nil

	default:
		return nil, fmt.Errorf("type must be *KindServiceName or Query: %T", raw)
	}
}

func kindServiceNamesMaxIndex(tx ReadTxn, ws memdb.WatchSet, kind string) uint64 {
	return maxIndexWatchTxn(tx, ws, kindServiceNameIndexName(kind))
}

func kindServiceNameIndexName(kind string) string {
	return "kind_service_names." + kind
}
