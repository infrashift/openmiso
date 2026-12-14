// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package members contains the "miso members" command. It lists the members of the cluster.
package members

import (
	"flag"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/hashicorp/serf/serf"
	"github.com/ryanuber/columnize"

	"github.com/infrashift/openmiso/acl"
	consulapi "github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// cmd is the "miso members" command. It asks an agent for the current
// members of the cluster.
type cmd struct {
	UI    cli.Ui
	help  string
	flags *flag.FlagSet
	http  *flags.HTTPFlags

	// flags
	detailed     bool
	wan          bool
	statusFilter string
	segment      string
	filter       string
}

// New returns the "miso members" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.detailed, "detailed", false,
		"Provides detailed information about nodes.")
	c.flags.BoolVar(&c.wan, "wan", false,
		"If the agent is in server mode, this can be used to return the other "+
			"peers in the WAN pool.")
	c.flags.StringVar(&c.statusFilter, "status", ".*",
		"If provided, output is filtered to only nodes matching the regular "+
			"expression for status.")
	c.flags.StringVar(&c.segment, "segment", consulapi.AllSegments,
		"(Enterprise-only) If provided, output is filtered to only nodes in"+
			"the given segment.")
	c.flags.StringVar(&c.filter, "filter", "", "Filter to use with the request")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.PartitionFlag())
	c.help = flags.Usage(help, c.flags)
}

func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	// Compile the regexp.
	statusRe, err := regexp.Compile(c.statusFilter)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to compile status regexp: %v", err))
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	// Make the request.
	opts := consulapi.MembersOpts{
		Segment: c.segment,
		WAN:     c.wan,
		Filter:  c.filter,
	}
	members, err := client.Agent().MembersOpts(opts)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error retrieving members: %s", err))
		return 1
	}

	members = filterMembers(members, statusRe, c.segment)

	// No member matches.
	if len(members) == 0 {
		return 2
	}

	sort.Sort(ByMemberNamePartitionAndSegment(members))

	// Make the output.
	var result []string
	if c.detailed {
		result = c.detailedOutput(members)
	} else {
		result = c.standardOutput(members)
	}

	// Make the columns.
	output := columnize.Format(result, &columnize.Config{Delim: string([]byte{0x1f})})
	c.UI.Output(output)

	return 0
}

// filterMembers returns the members whose status matches statusRe. It also
// sets the partition tag and the segment tag that the output shows.
func filterMembers(members []*consulapi.AgentMember, statusRe *regexp.Regexp, segment string) []*consulapi.AgentMember {
	out := make([]*consulapi.AgentMember, 0, len(members))
	for _, member := range members {
		setDisplayTags(member, segment)
		if statusRe.MatchString(serf.MemberStatus(member.Status).String()) {
			out = append(out, member)
		}
	}
	return out
}

// setDisplayTags sets the partition tag and the segment tag of member for the
// output. segment is the value of the -segment flag.
func setDisplayTags(member *consulapi.AgentMember, segment string) {
	tags := member.Tags
	if tags[consulapi.MemberTagKeyPartition] == "" {
		tags[consulapi.MemberTagKeyPartition] = "default"
	}
	switch {
	case !acl.IsDefaultPartition(tags[consulapi.MemberTagKeyPartition]):
		tags[consulapi.MemberTagKeySegment] = ""
	case segment == consulapi.AllSegments && tags[consulapi.MemberTagKeyRole] == consulapi.MemberTagValueRoleServer:
		tags[consulapi.MemberTagKeySegment] = "<all>"
	case tags[consulapi.MemberTagKeySegment] == "":
		tags[consulapi.MemberTagKeySegment] = "<default>"
	}
}

// ByMemberNamePartitionAndSegment sorts members by name with a stable sort.
//
// 1. servers go at the top
// 2. members of the default partition go next, with their segments
// 3. members of partitions follow
type ByMemberNamePartitionAndSegment []*consulapi.AgentMember

func (m ByMemberNamePartitionAndSegment) Len() int      { return len(m) }
func (m ByMemberNamePartitionAndSegment) Swap(i, j int) { m[i], m[j] = m[j], m[i] }
func (m ByMemberNamePartitionAndSegment) Less(i, j int) bool {
	tagsI := parseTags(m[i].Tags)
	tagsJ := parseTags(m[j].Tags)

	// put role=consul first
	switch {
	case tagsI.role == consulapi.MemberTagValueRoleServer && tagsJ.role != consulapi.MemberTagValueRoleServer:
		return true
	case tagsI.role != consulapi.MemberTagValueRoleServer && tagsJ.role == consulapi.MemberTagValueRoleServer:
		return false
	}

	// then the default partitions
	switch {
	case isDefault(tagsI.partition) && !isDefault(tagsJ.partition):
		return true
	case !isDefault(tagsI.partition) && isDefault(tagsJ.partition):
		return false
	}

	// then by segments within the default
	switch {
	case tagsI.segment < tagsJ.segment:
		return true
	case tagsI.segment > tagsJ.segment:
		return false
	}

	// then by partitions
	switch {
	case tagsI.partition < tagsJ.partition:
		return true
	case tagsI.partition > tagsJ.partition:
		return false
	}

	// finally by name
	return m[i].Name < m[j].Name
}

func isDefault(s string) bool {
	// NOTE: we can't use structs.IsDefaultPartition since that discards the input
	return s == "" || s == "default"
}

// standardOutput returns the most useful information about the members in a
// format that is easy to read.
func (c *cmd) standardOutput(members []*consulapi.AgentMember) []string {
	result := make([]string, 0, len(members))
	header := "Node\x1fAddress\x1fStatus\x1fType\x1fBuild\x1fProtocol\x1fDC\x1fPartition\x1fSegment"
	result = append(result, header)
	for _, member := range members {
		tags := parseTags(member.Tags)

		addr := net.TCPAddr{IP: net.ParseIP(member.Addr), Port: int(member.Port)}
		protocol := member.Tags["vsn"]
		build := member.Tags["build"]
		if build == "" {
			build = "< 0.3"
		} else if idx := strings.Index(build, ":"); idx != -1 {
			build = build[:idx]
		}

		statusString := serf.MemberStatus(member.Status).String()
		switch tags.role {
		case consulapi.MemberTagValueRoleClient:
			line := fmt.Sprintf("%s\x1f%s\x1f%s\x1fclient\x1f%s\x1f%s\x1f%s\x1f%s\x1f%s",
				member.Name, addr.String(), statusString, build, protocol, tags.datacenter, tags.partition, tags.segment)
			result = append(result, line)

		case consulapi.MemberTagValueRoleServer:
			line := fmt.Sprintf("%s\x1f%s\x1f%s\x1fserver\x1f%s\x1f%s\x1f%s\x1f%s\x1f%s",
				member.Name, addr.String(), statusString, build, protocol, tags.datacenter, tags.partition, tags.segment)
			result = append(result, line)

		default:
			line := fmt.Sprintf("%s\x1f%s\x1f%s\x1funknown\x1f\x1f\x1f\x1f\x1f",
				member.Name, addr.String(), statusString)
			result = append(result, line)
		}
	}
	return result
}

type decodedTags struct {
	role       string
	segment    string
	partition  string
	datacenter string
}

func parseTags(tags map[string]string) decodedTags {
	return decodedTags{
		role:       tags[consulapi.MemberTagKeyRole],
		segment:    tags[consulapi.MemberTagKeySegment],
		partition:  tags[consulapi.MemberTagKeyPartition],
		datacenter: tags[consulapi.MemberTagKeyDatacenter],
	}
}

// detailedOutput returns all the known information about the members in
// their raw format.
func (c *cmd) detailedOutput(members []*consulapi.AgentMember) []string {
	result := make([]string, 0, len(members))
	header := "Node\x1fAddress\x1fStatus\x1fTags"
	result = append(result, header)
	for _, member := range members {
		// Get the tags sorted by key
		tagKeys := make([]string, 0, len(member.Tags))
		for key := range member.Tags {
			tagKeys = append(tagKeys, key)
		}
		sort.Strings(tagKeys)

		// Format the tags as tag1=v1,tag2=v2,...
		tagPairs := make([]string, 0, len(tagKeys))
		for _, key := range tagKeys {
			tagPairs = append(tagPairs, fmt.Sprintf("%s=%s", key, member.Tags[key]))
		}

		tags := strings.Join(tagPairs, ",")

		addr := net.TCPAddr{IP: net.ParseIP(member.Addr), Port: int(member.Port)}
		line := fmt.Sprintf("%s\x1f%s\x1f%s\x1f%s",
			member.Name, addr.String(), serf.MemberStatus(member.Status).String(), tags)
		result = append(result, line)
	}
	return result
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Lists the members of an OpenMiso cluster"

const help = `
Usage: miso members [options]

  Outputs the members of a running OpenMiso agent.
`
