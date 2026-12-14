// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package expose holds the "miso connect expose" command.
package expose

import (
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/intention"
)

// New returns the "miso connect expose" command. It writes to ui.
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
	ingressGateway string
	service        string
	port           int
	protocol       string
	hosts          flags.AppendSliceValue
}

// target is a service name with its namespace and its partition.
type target struct {
	name      string
	namespace string
	partition string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.ingressGateway, "ingress-gateway", "",
		"(Required) The name of the ingress gateway service to use. Namespace and partition "+
			"can optionally be specified as a prefix via the 'partition/namespace/service' format.")

	c.flags.StringVar(&c.service, "service", "",
		"(Required) The name of destination service to expose. Namespace and partition "+
			"can optionally be specified as a prefix via the 'partition/namespace/service' format.")

	c.flags.IntVar(&c.port, "port", 0,
		"(Required) The listener port to use for the service on the Ingress gateway.")

	c.flags.StringVar(&c.protocol, "protocol", "tcp",
		"The protocol for the service. Defaults to 'tcp'.")

	c.flags.Var(&c.hosts, "host", "Additional DNS hostname to use for routing to this service. "+
		"Can be specified multiple times.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run adds the service to a listener of the ingress gateway. Then it makes
// an intention from the gateway to the service.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		c.UI.Error(fmt.Sprintf("Failed to parse args: %v", err))
		return 1
	}

	// Set up a client.
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	svc, gateway, ok := c.parseTargets()
	if !ok {
		return 1
	}
	if !c.updateIngress(client, svc, gateway) {
		return 1
	}
	return c.upsertIntention(client, svc, gateway)
}

// parseTargets checks the flag values. It returns the service and the
// gateway. If a flag value is not correct, it shows an error and returns
// false.
func (c *cmd) parseTargets() (svc, gateway target, ok bool) {
	var err error
	if c.service == "" {
		c.UI.Error("A service name must be given via the -service flag.")
		return svc, gateway, false
	}
	svc.name, svc.namespace, svc.partition, err = intention.ParseIntentionTarget(c.service)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Invalid service name: %s", err))
		return svc, gateway, false
	}

	if c.ingressGateway == "" {
		c.UI.Error("An ingress gateway service must be given via the -ingress-gateway flag.")
		return svc, gateway, false
	}
	gateway.name, gateway.namespace, gateway.partition, err = intention.ParseIntentionTarget(c.ingressGateway)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Invalid ingress gateway name: %s", err))
		return svc, gateway, false
	}

	if c.port == 0 {
		c.UI.Error("A port must be provided via the -port flag.")
		return svc, gateway, false
	}
	return svc, gateway, true
}

// fetchIngress gets the config entry of the ingress gateway. If the entry
// does not exist, it returns a new empty entry. If an error occurs, it
// shows the error and returns nil.
func (c *cmd) fetchIngress(client *api.Client, gateway target) *api.IngressGatewayConfigEntry {
	conf, _, err := client.ConfigEntries().Get(
		api.IngressGateway, gateway.name,
		&api.QueryOptions{Partition: gateway.partition, Namespace: gateway.namespace},
	)
	// A "not found" error is not a failure. The command then makes a new entry.
	if err != nil && !strings.Contains(err.Error(), agent.ConfigEntryNotFoundErr) {
		c.UI.Error(fmt.Sprintf("Error fetching existing ingress gateway configuration: %s", err))
		return nil
	}
	if conf == nil {
		return &api.IngressGatewayConfigEntry{
			Kind:      api.IngressGateway,
			Name:      gateway.name,
			Namespace: gateway.namespace,
			Partition: gateway.partition,
		}
	}

	ingressConf, ok := conf.(*api.IngressGatewayConfigEntry)
	if !ok {
		// The server returns only this type for this kind.
		c.UI.Error(fmt.Sprintf("Config entry is an invalid type: %T", conf))
		return nil
	}
	return ingressConf
}

// findListener returns the index of the listener on the port and the index
// of the service in that listener. Each index is -1 if there is no match.
// If the listener has a different protocol, it shows an error and returns
// false.
func (c *cmd) findListener(ingressConf *api.IngressGatewayConfigEntry, svc target) (listenerIdx, serviceIdx int, ok bool) {
	listenerIdx = -1
	serviceIdx = -1
	for i := range ingressConf.Listeners {
		listener := &ingressConf.Listeners[i]
		if listener.Port != c.port {
			continue
		}

		// The given protocol must agree with the protocol of the listener.
		listenerIdx = i
		if listener.Protocol != c.protocol {
			c.UI.Error(fmt.Sprintf("Listener on port %d already configured with conflicting protocol %q", listener.Port, listener.Protocol))
			return listenerIdx, serviceIdx, false
		}

		// Find the service if the gateway already exposes it.
		for j := range listener.Services {
			service := &listener.Services[j]
			if service.Name == svc.name && entMetaMatch(service.Namespace, service.Partition, svc.namespace, svc.partition) {
				serviceIdx = j
				c.UI.Output(fmt.Sprintf("Updating service definition for %q on listener with port %d", c.service, listener.Port))
				break
			}
		}
	}
	return listenerIdx, serviceIdx, true
}

// updateIngress adds the service to the config entry of the ingress
// gateway and writes the entry. If an error occurs, it shows the error and
// returns false.
func (c *cmd) updateIngress(client *api.Client, svc, gateway target) bool {
	ingressConf := c.fetchIngress(client, gateway)
	if ingressConf == nil {
		return false
	}
	listenerIdx, serviceIdx, ok := c.findListener(ingressConf, svc)
	if !ok {
		return false
	}

	newService := api.IngressService{
		Name:      svc.name,
		Namespace: svc.namespace,
		Partition: svc.partition,
		Hosts:     c.hosts,
	}
	// Add the service to the listener on the port, or make a new listener.
	switch {
	case listenerIdx >= 0 && serviceIdx >= 0:
		ingressConf.Listeners[listenerIdx].Services[serviceIdx] = newService
	case listenerIdx >= 0:
		ingressConf.Listeners[listenerIdx].Services = append(ingressConf.Listeners[listenerIdx].Services, newService)
	default:
		ingressConf.Listeners = append(ingressConf.Listeners, api.IngressListener{
			Port:     c.port,
			Protocol: c.protocol,
			Services: []api.IngressService{newService},
		})
	}

	// Write the config entry with a check-and-set operation. The write fails
	// if a different client changed the entry after the lookup.
	succeeded, _, err := client.ConfigEntries().CAS(ingressConf, ingressConf.GetModifyIndex(),
		&api.WriteOptions{Partition: gateway.partition, Namespace: gateway.namespace})
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error writing ingress config entry: %v", err))
		return false
	}
	if !succeeded {
		c.UI.Error("Ingress config entry was changed while attempting to update, please try again.")
		return false
	}
	c.UI.Output(fmt.Sprintf("Successfully updated config entry for ingress service %q", gateway.name))
	return true
}

// upsertIntention makes an intention that lets the gateway connect to the
// service. It returns the exit code of the command.
func (c *cmd) upsertIntention(client *api.Client, svc, gateway target) int {
	// Look for an intention that exists.
	existing, _, err := client.Connect().IntentionGetExact(c.ingressGateway, c.service, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error looking up existing intention: %s", err))
		return 1
	}
	if existing != nil && existing.Action == api.IntentionActionAllow {
		c.UI.Output(fmt.Sprintf("Intention already exists for %q -> %q", c.ingressGateway, c.service))
		return 0
	}

	// Add the intention between the gateway service and the destination.
	ixn := &api.Intention{
		SourceName:           gateway.name,
		SourceNS:             gateway.namespace,
		SourcePartition:      gateway.partition,
		DestinationName:      svc.name,
		DestinationNS:        svc.namespace,
		DestinationPartition: svc.partition,
		SourceType:           api.IntentionSourceConsul,
		Action:               api.IntentionActionAllow,
	}
	if _, err = client.Connect().IntentionUpsert(ixn, nil); err != nil {
		c.UI.Error(fmt.Sprintf("Error upserting intention: %s", err))
		return 1
	}

	c.UI.Output(fmt.Sprintf("Successfully set up intention for %q -> %q", c.ingressGateway, c.service))
	return 0
}

func entMetaMatch(nsA, partitionA, nsB, partitionB string) bool {
	if nsA == "" {
		nsA = api.IntentionDefaultNamespace
	}
	if partitionA == "" {
		partitionA = api.PartitionDefaultName
	}
	if nsB == "" {
		nsB = api.IntentionDefaultNamespace
	}
	if partitionB == "" {
		partitionB = api.PartitionDefaultName
	}

	return strings.EqualFold(partitionA, partitionB) && strings.EqualFold(nsA, nsB)
}

// Synopsis returns the short description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the full help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Expose a Connect-enabled service through an Ingress gateway"
	help     = `
Usage: miso connect expose [options]

  Exposes a Connect-enabled service through the given ingress gateway, using the
  given protocol and port.
`
)
