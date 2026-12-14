// Package export holds the "miso services export" command.
package export

import (
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso services export" command.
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

	serviceName    string
	peerNames      string
	partitionNames string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

	c.flags.StringVar(&c.serviceName, "name", "", "(Required) Specify the name of the service you want to export.")
	c.flags.StringVar(&c.peerNames, "consumer-peers", "", "(Required) A comma-separated list of cluster peers to export the service to. In OpenMiso Enterprise, this flag is optional if -consumer-partitions is specified.")
	c.flags.StringVar(&c.partitionNames, "consumer-partitions", "", "(Enterprise only) A comma-separated list of admin partitions within the same datacenter to export the service to. This flag is optional if -consumer-peers is specified.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)
}

func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if !c.validateFlags() {
		return 1
	}

	peerNames, ok := c.splitNames(c.peerNames, "peer")
	if !ok {
		return 1
	}

	partitionNames, ok := c.splitNames(c.partitionNames, "partition")
	if !ok {
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	cfg, ok := c.configEntry(client, peerNames, partitionNames)
	if !ok {
		return 1
	}

	ok, _, err = client.ConfigEntries().CAS(cfg, cfg.GetModifyIndex(), nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error writing config entry: %s", err))
		return 1
	} else if !ok {
		c.UI.Error("Config entry was changed during update. Please try again")
		return 1
	}

	c.showResult()
	return 0
}

// validateFlags makes sure that the user gave the required flags. When the
// user did not give a required flag, it shows the error and returns false.
func (c *cmd) validateFlags() bool {
	if c.serviceName == "" {
		c.UI.Error("Missing the required -name flag")
		return false
	}

	if c.peerNames == "" && c.partitionNames == "" {
		c.UI.Error("Missing the required -consumer-peers or -consumer-partitions flag")
		return false
	}

	return true
}

// splitNames splits the comma-separated list of names. The noun names the
// type of the names in the error. When a name is empty, it shows the error
// and returns false.
func (c *cmd) splitNames(list, noun string) ([]string, bool) {
	if list == "" {
		return nil, true
	}
	names := strings.Split(list, ",")
	for _, name := range names {
		if name == "" {
			c.UI.Error(fmt.Sprintf("Invalid %s %q", noun, name))
			return nil, false
		}
	}
	return names, true
}

// configEntry reads the exported-services config entry of the partition and
// adds the consumers to it. When there is no entry, it makes a new entry. When
// the read fails, it shows the error and returns false.
func (c *cmd) configEntry(client *api.Client, peerNames, partitionNames []string) (*api.ExportedServicesConfigEntry, bool) {
	// Name matches partition, so "default" if none specified
	cfgName := "default"
	if c.http.Partition() != "" {
		cfgName = c.http.Partition()
	}

	entry, _, err := client.ConfigEntries().Get(api.ExportedServices, cfgName, &api.QueryOptions{Namespace: ""})
	if err != nil && !strings.Contains(err.Error(), agent.ConfigEntryNotFoundErr) {
		c.UI.Error(fmt.Sprintf("Error reading config entry %s/%s: %v", api.ExportedServices, cfgName, err))
		return nil, false
	}

	if entry == nil {
		return c.initializeConfigEntry(cfgName, peerNames, partitionNames), true
	}

	existingCfg, ok := entry.(*api.ExportedServicesConfigEntry)
	if !ok {
		c.UI.Error(fmt.Sprintf("Existing config entry has incorrect type: %T", entry))
		return nil, false
	}

	return c.updateConfigEntry(existingCfg, peerNames, partitionNames), true
}

// showResult shows the peers and the partitions that get the service.
func (c *cmd) showResult() {
	switch {
	case c.peerNames != "" && c.partitionNames != "":
		c.UI.Info(fmt.Sprintf("Successfully exported service %q to cluster peers %q and to partitions %q", c.serviceName, c.peerNames, c.partitionNames))
	case c.peerNames != "":
		c.UI.Info(fmt.Sprintf("Successfully exported service %q to cluster peers %q", c.serviceName, c.peerNames))
	case c.partitionNames != "":
		c.UI.Info(fmt.Sprintf("Successfully exported service %q to partitions %q", c.serviceName, c.partitionNames))
	}
}

func (c *cmd) initializeConfigEntry(cfgName string, peerNames, partitionNames []string) *api.ExportedServicesConfigEntry {
	return &api.ExportedServicesConfigEntry{
		Name: cfgName,
		Services: []api.ExportedService{
			{
				Name:      c.serviceName,
				Namespace: c.http.Namespace(),
				Consumers: buildConsumers(peerNames, partitionNames),
			},
		},
	}
}

// updateConfigEntry adds the consumers to each entry of the service in cfg.
// When cfg has no entry for the service, it adds a new entry.
func (c *cmd) updateConfigEntry(cfg *api.ExportedServicesConfigEntry, peerNames, partitionNames []string) *api.ExportedServicesConfigEntry {
	serviceExists := false

	for i := range cfg.Services {
		service := &cfg.Services[i]
		if service.Name != c.serviceName || service.Namespace != c.http.Namespace() {
			continue
		}
		serviceExists = true
		service.Consumers = addConsumers(service.Consumers, peerNames, partitionNames)
	}

	if !serviceExists {
		cfg.Services = append(cfg.Services, api.ExportedService{
			Name:      c.serviceName,
			Namespace: c.http.Namespace(),
			Consumers: buildConsumers(peerNames, partitionNames),
		})
	}

	return cfg
}

// buildConsumers returns one consumer for each peer and for each partition.
func buildConsumers(peerNames, partitionNames []string) []api.ServiceConsumer {
	consumers := make([]api.ServiceConsumer, 0, len(peerNames)+len(partitionNames))
	return addConsumers(consumers, peerNames, partitionNames)
}

// addConsumers adds a consumer for each peer and for each partition that is
// not already in consumers. It returns the new list.
func addConsumers(consumers []api.ServiceConsumer, peerNames, partitionNames []string) []api.ServiceConsumer {
	for _, peerName := range peerNames {
		if !hasPeer(consumers, peerName) {
			consumers = append(consumers, api.ServiceConsumer{Peer: peerName})
		}
	}
	for _, partitionName := range partitionNames {
		if !hasPartition(consumers, partitionName) {
			consumers = append(consumers, api.ServiceConsumer{Partition: partitionName})
		}
	}
	return consumers
}

// hasPeer reports whether a consumer in the list is the peer.
func hasPeer(consumers []api.ServiceConsumer, peerName string) bool {
	for _, consumer := range consumers {
		if consumer.Peer == peerName {
			return true
		}
	}
	return false
}

// hasPartition reports whether a consumer in the list is the partition.
func hasPartition(consumers []api.ServiceConsumer, partitionName string) bool {
	for _, consumer := range consumers {
		if consumer.Partition == partitionName {
			return true
		}
	}
	return false
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	synopsis = "Export a service from one peer or admin partition to another"
	help     = `
Usage: miso services export [options] -name <service name> -consumer-peers <other cluster name>

  Export a service to a peered cluster.

      $ miso services export -name=web -consumer-peers=other-cluster

  Use the -consumer-partitions flag instead of -consumer-peers to export to a different partition in the same cluster.

      $ miso services export -name=web -consumer-partitions=other-partition

  Additional flags and more advanced use cases are detailed below.
`
)
