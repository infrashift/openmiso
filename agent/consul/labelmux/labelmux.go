// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package labelmux lets more than one memberlist pool use one network
// transport (ADR-0025 step 6). Each pool has a memberlist label. The Mux
// removes the label of each inbound packet and stream, and gives the packet
// or the stream to the Route of the label. The pools set
// SkipInboundLabelCheck, because the Mux does that check. Memberlist adds
// the label to each outbound packet and stream itself.
package labelmux

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/memberlist"

	"github.com/infrashift/openmiso/lib/assert"
)

const (
	// metricRoot and metricPrefix are the first parts of the name of each
	// metric of the Mux.
	metricRoot   = "memberlist"
	metricPrefix = "labelmux"
	// kindPacket and kindStream are the kinds of traffic in the metric
	// names.
	kindPacket = "packet"
	kindStream = "stream"
	// routePacketBuffer is the number of packets that wait for one route.
	// When the buffer is full, the Mux drops the packet, as UDP can.
	routePacketBuffer = 256
	// streamLabelTimeout is the maximum time to read the label of a
	// stream.
	streamLabelTimeout = 10 * time.Second
)

// ErrRouteExists is the error of a second route for one label.
//
// semscope: allow(NASA-P10-06) a sentinel error.
var ErrRouteExists = errors.New("the mux already has a route for the label")

// ErrMuxShutdown is the error of a route request after Shutdown.
//
// semscope: allow(NASA-P10-06) a sentinel error.
var ErrMuxShutdown = errors.New("the mux is shut down")

// countDrop counts one packet or stream that the Mux did not give to a
// route. reason is the cause of the drop.
func countDrop(kind, reason string) {
	metrics.IncrCounter([]string{metricRoot, metricPrefix, kind, reason}, 1)
}

// Mux routes the packets and the streams of one transport by label.
type Mux struct {
	parent memberlist.NodeAwareTransport
	logger *slog.Logger

	mu       sync.Mutex
	routes   map[string]*Route
	shutdown bool
	// pending has the streams that wait for their label. Shutdown closes
	// them, so that it does not wait for streamLabelTimeout.
	pending map[net.Conn]struct{}

	shutdownCh chan struct{}
	wg         sync.WaitGroup
}

// New returns a Mux for parent, and starts its loops. The Mux owns parent:
// Shutdown of the Mux shuts down parent.
func New(parent memberlist.NodeAwareTransport, logger *slog.Logger) *Mux {
	assert.That(parent != nil, "labelmux.New needs a parent transport")
	assert.That(logger != nil, "labelmux.New needs a logger")
	m := &Mux{
		parent:     parent,
		logger:     logger,
		routes:     make(map[string]*Route),
		pending:    make(map[net.Conn]struct{}),
		shutdownCh: make(chan struct{}),
	}
	m.wg.Add(2)
	go m.packetLoop()
	go m.streamLoop()
	return m
}

// Route returns a new transport for the pool with label. The label "" is
// the pool without a label.
func (m *Mux) Route(label string) (*Route, error) {
	if len(label) > memberlist.LabelMaxSize {
		return nil, fmt.Errorf("the label %q is too long", label)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shutdown {
		return nil, ErrMuxShutdown
	}
	if _, ok := m.routes[label]; ok {
		return nil, fmt.Errorf("%w %q", ErrRouteExists, label)
	}
	r := &Route{
		mux:      m,
		label:    label,
		packetCh: make(chan *memberlist.Packet, routePacketBuffer),
		streamCh: make(chan net.Conn),
		done:     make(chan struct{}),
	}
	m.routes[label] = r
	return r, nil
}

// Labels returns the labels of the routes.
func (m *Mux) Labels() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	labels := make([]string, 0, len(m.routes))
	for l := range m.routes {
		labels = append(labels, l)
	}
	return labels
}

// Shutdown closes each route, shuts down the parent transport and stops
// the loops. A second call does nothing. The loops run until Shutdown
// stops the parent transport, because the parent can wait for a send to
// its channels.
func (m *Mux) Shutdown() error {
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return nil
	}
	m.shutdown = true
	for label, r := range m.routes {
		r.closeLocked()
		delete(m.routes, label)
	}
	for conn := range m.pending {
		if err := conn.Close(); err != nil {
			m.logger.Debug("cannot close a gossip stream", "error", err)
		}
	}
	m.mu.Unlock()

	err := m.parent.Shutdown()
	close(m.shutdownCh)
	m.wg.Wait()
	return err
}

// addPending adds conn to the streams that wait for their label. It
// returns false after Shutdown.
func (m *Mux) addPending(conn net.Conn) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shutdown {
		return false
	}
	m.pending[conn] = struct{}{}
	return true
}

// removePending removes conn from the streams that wait for their label.
func (m *Mux) removePending(conn net.Conn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pending, conn)
}

// route returns the open route of label, or nil.
func (m *Mux) route(label string) *Route {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.routes[label]
}

// remove removes r when it is still the route of its label.
func (m *Mux) remove(r *Route) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.routes[r.label] == r {
		delete(m.routes, r.label)
	}
	r.closeLocked()
}

// packetLoop gives each inbound packet to the route of its label.
func (m *Mux) packetLoop() {
	defer m.wg.Done()
	// semscope: allow(NASA-P10-02) the loop runs until Shutdown stops the mux
	for {
		select {
		case <-m.shutdownCh:
			return
		case p := <-m.parent.PacketCh():
			m.routePacket(p)
		}
	}
}

// routePacket removes the label of p and gives p to the route of the
// label. It drops a packet without a route, or when the route is busy.
func (m *Mux) routePacket(p *memberlist.Packet) {
	if p == nil {
		return
	}
	buf, label, err := memberlist.RemoveLabelHeaderFromPacket(p.Buf)
	if err != nil {
		m.logger.Debug("dropped a gossip packet with a bad label", "from", p.From, "error", err)
		countDrop(kindPacket, "bad_label")
		return
	}
	r := m.route(label)
	if r == nil {
		m.logger.Debug("dropped a gossip packet with an unknown label", "from", p.From, "label", label)
		countDrop(kindPacket, "unknown_label")
		return
	}
	p.Buf = buf
	select {
	case r.packetCh <- p:
	case <-r.done:
	default:
		countDrop(kindPacket, "dropped")
	}
}

// streamLoop gives each inbound stream to the route of its label. It reads
// each label in a new goroutine, so a slow peer does not stop the loop.
func (m *Mux) streamLoop() {
	defer m.wg.Done()
	// semscope: allow(NASA-P10-02) the loop runs until Shutdown stops the mux
	for {
		select {
		case <-m.shutdownCh:
			return
		case conn := <-m.parent.StreamCh():
			if conn == nil {
				continue
			}
			m.wg.Add(1)
			go m.routeStream(conn)
		}
	}
}

// routeStream reads the label of conn and gives conn to the route of the
// label. It closes conn when the label is bad or has no route.
func (m *Mux) routeStream(conn net.Conn) {
	defer m.wg.Done()
	if !m.addPending(conn) {
		m.closeStream(conn, "closed a gossip stream at shutdown", nil)
		return
	}
	if err := conn.SetReadDeadline(time.Now().Add(streamLabelTimeout)); err != nil {
		m.removePending(conn)
		m.closeStream(conn, "cannot set the read deadline", err)
		return
	}
	labeled, label, err := memberlist.RemoveLabelHeaderFromStream(conn)
	m.removePending(conn)
	if err != nil {
		m.closeStream(conn, "cannot read the label of a gossip stream", err)
		return
	}
	if err := labeled.SetReadDeadline(time.Time{}); err != nil {
		m.closeStream(labeled, "cannot clear the read deadline", err)
		return
	}
	r := m.route(label)
	if r == nil {
		countDrop(kindStream, "unknown_label")
		m.closeStream(labeled, "closed a gossip stream with an unknown label", fmt.Errorf("label %q", label))
		return
	}
	select {
	case r.streamCh <- labeled:
	case <-r.done:
		m.closeStream(labeled, "closed a gossip stream of a closed route", nil)
	case <-m.shutdownCh:
		m.closeStream(labeled, "closed a gossip stream at shutdown", nil)
	}
}

// closeStream closes conn and writes a debug line.
func (m *Mux) closeStream(conn net.Conn, msg string, err error) {
	m.logger.Debug(msg, "from", conn.RemoteAddr(), "error", err)
	if closeErr := conn.Close(); closeErr != nil {
		m.logger.Debug("cannot close a gossip stream", "error", closeErr)
	}
}

// Route is the transport of one pool. It sends through the parent
// transport of the Mux, and gets the packets and the streams of its label.
type Route struct {
	mux      *Mux
	label    string
	packetCh chan *memberlist.Packet
	streamCh chan net.Conn

	// done closes when the route closes. The Mux holds its lock to close
	// it.
	done   chan struct{}
	closed bool
}

var _ memberlist.NodeAwareTransport = (*Route)(nil) // semscope: allow(NASA-P10-06) a compile-time check of the interface.

// Label returns the label of the route.
func (r *Route) Label() string {
	return r.label
}

// closeLocked closes done once. The caller holds the lock of the Mux.
func (r *Route) closeLocked() {
	if !r.closed {
		r.closed = true
		close(r.done)
	}
}

// FinalAdvertiseAddr gives the advertise address of the parent transport.
func (r *Route) FinalAdvertiseAddr(ip string, port int) (net.IP, int, error) {
	return r.mux.parent.FinalAdvertiseAddr(ip, port)
}

// WriteTo sends b through the parent transport.
func (r *Route) WriteTo(b []byte, addr string) (time.Time, error) {
	return r.mux.parent.WriteTo(b, addr)
}

// WriteToAddress sends b through the parent transport.
func (r *Route) WriteToAddress(b []byte, addr memberlist.Address) (time.Time, error) {
	return r.mux.parent.WriteToAddress(b, addr)
}

// PacketCh returns the packets of the label of the route.
func (r *Route) PacketCh() <-chan *memberlist.Packet {
	return r.packetCh
}

// DialTimeout opens a stream through the parent transport.
func (r *Route) DialTimeout(addr string, timeout time.Duration) (net.Conn, error) {
	return r.mux.parent.DialTimeout(addr, timeout)
}

// DialAddressTimeout opens a stream through the parent transport.
func (r *Route) DialAddressTimeout(addr memberlist.Address, timeout time.Duration) (net.Conn, error) {
	return r.mux.parent.DialAddressTimeout(addr, timeout)
}

// StreamCh returns the streams of the label of the route.
func (r *Route) StreamCh() <-chan net.Conn {
	return r.streamCh
}

// Shutdown removes the route from the Mux. It does not shut down the
// parent transport, because the other routes use it.
func (r *Route) Shutdown() error {
	r.mux.remove(r)
	return nil
}
