// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package rtt contains the "miso rtt" command. It estimates the network round trip time between two nodes.
package rtt

import (
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/hashicorp/serf/coordinate"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/lib"
)

// TODO(partitions): find how this command gets the RTT between a client in a
// partition and a server in the default partition.

// New returns the "miso rtt" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	// flags
	wan bool
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.wan, "wan", false,
		"Use WAN coordinates instead of LAN coordinates.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run writes the estimated round trip time between two nodes. It returns the
// exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	// The user must give one or two nodes.
	nodes := c.flags.Args()
	if len(nodes) < 1 || len(nodes) > 2 {
		c.UI.Error("One or two node names must be specified")
		c.UI.Error("")
		c.UI.Error(c.Help())
		return 1
	}

	// Make the HTTP client and test it.
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	source := "LAN"
	coordinates := c.lanCoordinates
	if c.wan {
		source = "WAN"
		coordinates = c.wanCoordinates
	}
	nodes, coord1, coord2, ok := coordinates(client, nodes)
	if !ok {
		return 1
	}

	// Make sure that the command found both coordinates.
	if coord1 == nil {
		c.UI.Error(fmt.Sprintf("Could not find a coordinate for node %q", nodes[0]))
		return 1
	}
	if coord2 == nil {
		c.UI.Error(fmt.Sprintf("Could not find a coordinate for node %q", nodes[1]))
		return 1
	}

	// Write the round trip time.
	dist := fmt.Sprintf("%.3f ms", coord1.DistanceTo(coord2).Seconds()*1000.0)
	c.UI.Output(fmt.Sprintf("Estimated %s <-> %s rtt: %s (using %s coordinates)", nodes[0], nodes[1], dist, source))
	return 0
}

// wanCoordinates returns the two nodes and their WAN coordinates. If the user
// gave one node, the second node is the agent. The coordinates are nil if
// the nodes are not in the same network area. If an error occurs, it shows
// the error and returns false.
func (c *cmd) wanCoordinates(client *api.Client, nodes []string) (pair []string, coord1, coord2 *coordinate.Coordinate, ok bool) {
	// If the user gave no second node, use the agent.
	if len(nodes) < 2 {
		self, err := client.Agent().Self()
		if err != nil {
			c.UI.Error(fmt.Sprintf("Unable to look up agent info: %s", err))
			return nil, nil, nil, false
		}

		node, dc := self["Config"]["NodeName"], self["Config"]["Datacenter"]
		nodes = append(nodes, fmt.Sprintf("%s.%s", node, dc))
	}

	// Parse the nodes.
	parts1 := strings.Split(nodes[0], ".")
	parts2 := strings.Split(nodes[1], ".")
	if len(parts1) != 2 || len(parts2) != 2 {
		c.UI.Error("Node names must be specified as <node name>.<datacenter> with -wan")
		return nil, nil, nil, false
	}

	// Get all the WAN coordinates.
	dcs, err := client.Coordinate().Datacenters()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error getting coordinates: %s", err))
		return nil, nil, nil, false
	}

	coord1, coord2 = findWANCoordinates(dcs, parts1[0], parts1[1], parts2[0], parts2[1])
	return nodes, coord1, coord2, true
}

// findWANCoordinates returns the coordinates of node1 in dc1 and of node2 in
// dc2. It compares only the coordinates in the same network area. If it
// finds no such pair, it returns nil coordinates.
func findWANCoordinates(dcs []*api.CoordinateDatacenterMap, node1, dc1, node2, dc2 string) (coord1, coord2 *coordinate.Coordinate) {
	var area1, area2 string
	for _, dc := range dcs {
		for _, entry := range dc.Coordinates {
			if dc.Datacenter == dc1 && strings.EqualFold(entry.Node, node1) {
				area1 = dc.AreaID
				coord1 = entry.Coord
			}
			if dc.Datacenter == dc2 && strings.EqualFold(entry.Node, node2) {
				area2 = dc.AreaID
				coord2 = entry.Coord
			}

			if area1 == area2 && coord1 != nil && coord2 != nil {
				return coord1, coord2
			}
		}
	}
	return nil, nil
}

// lanCoordinates returns the two nodes and their LAN coordinates in a
// segment that they share. If the user gave one node, the second node is
// the agent. If an error occurs, it shows the error and returns false.
func (c *cmd) lanCoordinates(client *api.Client, nodes []string) (pair []string, coord1, coord2 *coordinate.Coordinate, ok bool) {
	// If the user gave no second node, use the agent.
	if len(nodes) < 2 {
		node, err := client.Agent().NodeName()
		if err != nil {
			c.UI.Error(fmt.Sprintf("Unable to look up agent info: %s", err))
			return nil, nil, nil, false
		}
		nodes = append(nodes, node)
	}

	// Get all the LAN coordinates.
	entries, _, err := client.Coordinate().Nodes(nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error getting coordinates: %s", err))
		return nil, nil, nil, false
	}

	// Index all the coordinates by segment.
	cs1, cs2 := make(lib.CoordinateSet), make(lib.CoordinateSet)
	for _, entry := range entries {
		if strings.EqualFold(entry.Node, nodes[0]) {
			cs1[entry.Segment] = entry.Coord
		}
		if strings.EqualFold(entry.Node, nodes[1]) {
			cs2[entry.Segment] = entry.Coord
		}
	}

	// Find a pair of coordinates in the same segment.
	coord1, coord2 = cs1.Intersect(cs2)
	return nodes, coord1, coord2, true
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Estimates network round trip time between nodes"
	help     = `
Usage: miso rtt [options] node1 [node2]

  Estimates the round trip time between two nodes using OpenMiso's network
  coordinate model of the cluster.

  At least one node name is required. If the second node name isn't given, it
  is set to the agent's node name. Note that these are node names as known to
  OpenMiso as "miso members" would show, not IP addresses.

  By default, the two nodes are assumed to be nodes in the local datacenter
  and the LAN coordinates are used. If the -wan option is given, then the WAN
  coordinates are used, and the node names must be suffixed by a period and
  the datacenter (eg. "myserver.dc1").

  It is not possible to measure between LAN coordinates and WAN coordinates
  because they are maintained by independent Serf gossip areas, so they are
  not compatible.
`
)
