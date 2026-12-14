// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"context"

	"github.com/hashicorp/serf/coordinate"
)

// CoordinateEntry is a node and its network coordinate.
type CoordinateEntry struct {
	Node      string
	Segment   string
	Partition string `json:",omitempty"`
	Coord     *coordinate.Coordinate
}

// CoordinateDatacenterMap has the coordinates for the servers in a given
// datacenter and area. You can compare network coordinates only in the same
// area.
type CoordinateDatacenterMap struct {
	Datacenter  string
	AreaID      string
	Coordinates []CoordinateEntry
}

// Coordinate gives access to the coordinate endpoints.
type Coordinate struct {
	c *Client
}

// Coordinate returns a handle to the coordinate endpoints.
func (c *Client) Coordinate() *Coordinate {
	return &Coordinate{c}
}

// Datacenters returns the coordinates of all the servers in the WAN pool.
func (c *Coordinate) Datacenters() ([]*CoordinateDatacenterMap, error) {
	out, _, err := queryValue[[]*CoordinateDatacenterMap](context.Background(), c.c, "/v1/coordinate/datacenters", nil, nil)
	return out, err
}

// Nodes returns the coordinates of all the nodes in the LAN pool.
func (c *Coordinate) Nodes(q *QueryOptions) ([]*CoordinateEntry, *QueryMeta, error) {
	return queryValue[[]*CoordinateEntry](q.Context(), c.c, "/v1/coordinate/nodes", nil, q)
}

// Update adds or changes the LAN coordinate of a node.
func (c *Coordinate) Update(coord *CoordinateEntry, q *WriteOptions) (*WriteMeta, error) {
	return c.c.write("/v1/coordinate/update", coord, nil, q)
}

// Node returns the coordinates of a single node in the LAN pool.
func (c *Coordinate) Node(node string, q *QueryOptions) ([]*CoordinateEntry, *QueryMeta, error) {
	return queryValue[[]*CoordinateEntry](q.Context(), c.c, "/v1/coordinate/node/"+node, nil, q)
}
