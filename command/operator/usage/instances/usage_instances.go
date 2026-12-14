// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package instances contains the "miso operator usage instances" command. It
// shows the counts of service instances and nodes.
package instances

import (
	"bytes"
	"flag"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// showPartitionNamespace adds the partition and namespace columns to the
// service tables. TODO(ADR-0013): Phase 7 adds the partitions and the
// namespaces.
const showPartitionNamespace = false

// New returns the "miso operator usage instances" command. It writes its
// output to ui.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

// cmd is the "miso operator usage instances" command.
type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	// flags
	onlyBillable   bool
	onlyConnect    bool
	allDatacenters bool
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.onlyBillable, "billable", false, "Display only billable service info. "+
		"Cannot be used with -connect.")
	c.flags.BoolVar(&c.onlyConnect, "connect", false, "Display only Connect service info. "+
		"Cannot be used with -billable.")
	c.flags.BoolVar(&c.allDatacenters, "all-datacenters", false, "Display service counts from "+
		"all datacenters.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run shows the usage data. It returns 0 on success and 1 on an error.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if l := len(c.flags.Args()); l > 0 {
		c.UI.Error(fmt.Sprintf("Too many arguments (expected 0, got %d)", l))
		return 1
	}

	if c.onlyBillable && c.onlyConnect {
		c.UI.Error("Cannot specify both -billable and -connect flags")
		return 1
	}

	// Create and test the HTTP client
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	usage, _, err := client.Operator().Usage(&api.QueryOptions{Global: c.allDatacenters})
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error fetching usage information: %s", err))
		return 1
	}

	if !c.onlyConnect && !c.outputBillable(usage.Usage) {
		return 1
	}
	if !c.onlyBillable && !c.outputConnect(usage.Usage) {
		return 1
	}
	return 0
}

// outputBillable shows the billable service counts and the node counts. It
// shows an error and returns false if it cannot make a table.
func (c *cmd) outputBillable(usageStats map[string]api.ServiceUsage) bool {
	billableTotal := 0
	datacenterBillableTotals := make([]string, 0, len(usageStats))
	for dc, dcUsage := range usageStats {
		billableTotal += dcUsage.BillableServiceInstances
		datacenterBillableTotals = append(datacenterBillableTotals,
			fmt.Sprintf("%s Billable Service Instances: %d", dc, dcUsage.BillableServiceInstances))
	}

	c.UI.Output(fmt.Sprintf("Billable Service Instances Total: %d", billableTotal))
	sort.Strings(datacenterBillableTotals)
	for _, datacenterTotal := range datacenterBillableTotals {
		c.UI.Output(datacenterTotal)
	}

	c.UI.Output("\nBillable Services")
	billableOutput, err := formatServiceCounts(usageStats, true, c.allDatacenters)
	if err != nil {
		c.UI.Error(err.Error())
		return false
	}
	c.UI.Output(billableOutput + "\n")

	c.UI.Output("\nNodes")
	nodesOutput, err := formatNodesCounts(usageStats)
	if err != nil {
		c.UI.Error(err.Error())
		return false
	}
	c.UI.Output(nodesOutput + "\n\n")
	return true
}

// outputConnect shows the Connect service counts. It shows an error and
// returns false if it cannot make a table.
func (c *cmd) outputConnect(usageStats map[string]api.ServiceUsage) bool {
	c.UI.Output("Connect Services")
	connectOutput, err := formatServiceCounts(usageStats, false, c.allDatacenters)
	if err != nil {
		c.UI.Error(err.Error())
		return false
	}
	c.UI.Output(connectOutput)
	return true
}

// tabulate aligns the tab-separated cells of text. It removes the white
// space at the start and at the end of the result.
func tabulate(text []byte) (string, error) {
	var output bytes.Buffer
	tw := tabwriter.NewWriter(&output, 0, 2, 6, ' ', 0)
	if _, err := tw.Write(text); err != nil {
		return "", fmt.Errorf("error writing tabwriter: %w", err)
	}
	if err := tw.Flush(); err != nil {
		return "", fmt.Errorf("error flushing tabwriter: %w", err)
	}
	return strings.TrimSpace(output.String()), nil
}

func formatNodesCounts(usageStats map[string]api.ServiceUsage) (string, error) {
	var text bytes.Buffer
	nodesTotal := 0

	text.WriteString("Datacenter\t")
	text.WriteString("Count\t")
	text.WriteString("\t\n")

	// Print the datacenters in name order. The order of a map is random.
	for _, dc := range slices.Sorted(maps.Keys(usageStats)) {
		usage := usageStats[dc]
		nodesTotal += usage.Nodes
		fmt.Fprintf(&text, "%s\t%d\n", dc, usage.Nodes)
	}

	text.WriteString("\t\n")
	text.WriteString("Total")
	fmt.Fprintf(&text, "\t%d", nodesTotal)

	return tabulate(text.Bytes())
}

func formatServiceCounts(usageStats map[string]api.ServiceUsage, billable, showDatacenter bool) (string, error) {
	serviceCounts := collectServiceCounts(usageStats, billable)
	sortServiceCounts(serviceCounts)

	var text bytes.Buffer
	writeServiceHeader(&text, billable, showDatacenter)

	serviceTotal := 0
	instanceTotal := 0
	for i := range serviceCounts {
		writeServiceRow(&text, &serviceCounts[i], billable, showDatacenter)
		serviceTotal += serviceCounts[i].services
		instanceTotal += serviceCounts[i].instanceCount
	}

	writeServiceTotals(&text, billable, showDatacenter, serviceTotal, instanceTotal)
	return tabulate(text.Bytes())
}

// collectServiceCounts returns the billable or the Connect service counts
// of each datacenter, in no specific order.
func collectServiceCounts(usageStats map[string]api.ServiceUsage, billable bool) []serviceCount {
	serviceCounts := make([]serviceCount, 0, len(usageStats))
	for datacenter, usage := range usageStats {
		if billable {
			serviceCounts = append(serviceCounts, getBillableInstanceCounts(usage, datacenter)...)
		} else {
			serviceCounts = append(serviceCounts, getConnectInstanceCounts(usage, datacenter)...)
		}
	}
	return serviceCounts
}

// writeServiceHeader writes the header line of the service table to text.
func writeServiceHeader(text *bytes.Buffer, billable, showDatacenter bool) {
	if showDatacenter {
		text.WriteString("Datacenter\t")
	}
	if showPartitionNamespace {
		text.WriteString("Partition\tNamespace\t")
	}
	if !billable {
		text.WriteString("Type\t")
	} else {
		text.WriteString("Services\t")
	}
	text.WriteString("Service instances\n")
}

// writeServiceRow writes the line of one service count to text.
func writeServiceRow(text *bytes.Buffer, c *serviceCount, billable, showDatacenter bool) {
	if showDatacenter {
		fmt.Fprintf(text, "%s\t", c.datacenter)
	}
	if showPartitionNamespace {
		fmt.Fprintf(text, "%s\t%s\t", c.partition, c.namespace)
	}
	if !billable {
		fmt.Fprintf(text, "%s\t", c.serviceType)
	} else {
		fmt.Fprintf(text, "%d\t", c.services)
	}
	fmt.Fprintf(text, "%d\n", c.instanceCount)
}

// writeServiceTotals writes an empty line and the total line to text. The
// table has a total only if it has a datacenter, partition or namespace
// column, because only then does it have more than one row.
func writeServiceTotals(text *bytes.Buffer, billable, showDatacenter bool, serviceTotal, instanceTotal int) {
	if !showDatacenter && !showPartitionNamespace {
		return
	}

	if showDatacenter {
		text.WriteString("\t")
	}
	if showPartitionNamespace {
		text.WriteString("\t\t")
	}
	text.WriteString("\t\n")
	text.WriteString("Total")
	if showPartitionNamespace {
		text.WriteString("\t")
		if showDatacenter {
			text.WriteString("\t")
		}
	}

	if billable {
		fmt.Fprintf(text, "\t%d\t%d\n", serviceTotal, instanceTotal)
	} else {
		fmt.Fprintf(text, "\t\t%d\n", instanceTotal)
	}
}

// getBillableInstanceCounts returns the billable service count of one
// datacenter. TODO(ADR-0013): Phase 7 adds a count for each partition and
// namespace.
func getBillableInstanceCounts(usage api.ServiceUsage, datacenter string) []serviceCount {
	return []serviceCount{
		{
			datacenter:    datacenter,
			partition:     acl.DefaultPartitionName,
			namespace:     acl.DefaultNamespaceName,
			instanceCount: usage.BillableServiceInstances,
			services:      usage.Services,
		},
	}
}

// getConnectInstanceCounts returns a count for each Connect service type of
// one datacenter. TODO(ADR-0013): Phase 7 adds a count for each partition and
// namespace.
func getConnectInstanceCounts(usage api.ServiceUsage, datacenter string) []serviceCount {
	counts := make([]serviceCount, 0, len(usage.ConnectServiceInstances))
	for serviceType, instanceCount := range usage.ConnectServiceInstances {
		counts = append(counts, serviceCount{
			datacenter:    datacenter,
			partition:     acl.DefaultPartitionName,
			namespace:     acl.DefaultNamespaceName,
			serviceType:   serviceType,
			instanceCount: instanceCount,
		})
	}

	return counts
}

type serviceCount struct {
	datacenter    string
	partition     string
	namespace     string
	serviceType   string
	instanceCount int
	services      int
}

// Sort entries by datacenter > partition > namespace
func sortServiceCounts(counts []serviceCount) {
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].datacenter != counts[j].datacenter {
			return counts[i].datacenter < counts[j].datacenter
		}
		if counts[i].partition != counts[j].partition {
			return counts[i].partition < counts[j].partition
		}
		if counts[i].namespace != counts[j].namespace {
			return counts[i].namespace < counts[j].namespace
		}
		return counts[i].serviceType < counts[j].serviceType
	})
}

// Synopsis returns a short description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Display service instance usage information"
	help     = `
Usage: miso operator usage instances [options]

  Retrieves usage information about the number of services registered in a given
  datacenter. By default, the datacenter of the local agent is queried.

  To retrieve the service usage data:

      $ miso operator usage instances

  To show only billable service instance counts:

      $ miso operator usage instances -billable

  To show only connect service instance counts:

      $ miso operator usage instances -connect

  For a full list of options and examples, please see the OpenMiso documentation.
`
)
