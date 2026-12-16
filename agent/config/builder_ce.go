// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"errors"
	"fmt"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// validateEnterpriseConfig is a function to validate the enterprise specific
// configuration items after Parsing but before merging into the overall
// configuration. The original intent is to use it to ensure that we warn
// for enterprise configurations used in CE.
func validateEnterpriseConfigKeys(config *Config) []error {
	var result []error
	add := func(k string) {
		result = append(result, enterpriseConfigKeyError{key: k})
	}

	if stringVal(config.SegmentName) != "" {
		add("segment")
	}
	if len(config.Segments) > 0 {
		add("segments")
	}
	if stringVal(config.Autopilot.RedundancyZoneTag) != "" {
		add("autopilot.redundancy_zone_tag")
	}
	if stringVal(config.Autopilot.UpgradeVersionTag) != "" {
		add("autopilot.upgrade_version_tag")
	}
	if config.Autopilot.DisableUpgradeMigration != nil {
		add("autopilot.disable_upgrade_migration")
	}
	if config.DNS.PreferNamespace != nil {
		add("dns_config.prefer_namespace")
		config.DNS.PreferNamespace = nil
	}
	if config.ACL.MSPDisableBootstrap != nil {
		add("acl.msp_disable_bootstrap")
		config.ACL.MSPDisableBootstrap = nil
	}
	if len(config.ACL.Tokens.ManagedServiceProvider) > 0 {
		add("acl.tokens.managed_service_provider")
		config.ACL.Tokens.ManagedServiceProvider = nil
	}
	if len(config.Secrets.ManagedServiceProvider) > 0 {
		add("acl.tokens.managed_service_provider")
		config.Secrets.ManagedServiceProvider = nil
	}
	if config.Audit.RPCEnabled != nil {
		add("audit.rpc_enabled")
		config.Audit.RPCEnabled = nil
	}
	if config.LicensePath != nil {
		add("license_path")
		config.LicensePath = nil
	}
	if config.Reporting.License.Enabled != nil {
		add("reporting.license.enabled")
		config.Reporting.License.Enabled = nil
	}

	return result
}

type enterpriseConfigKeyError struct {
	key string
}

func (e enterpriseConfigKeyError) Error() string {
	return fmt.Sprintf("%q is not supported yet and has no effect", e.key)
}

// BuildEnterpriseRuntimeConfig sets the audit log (ADR-0026) and the partition
// of the agent (ADR-0025 step 6). The ACL resolver of the agent uses the
// partition for the tokens of the agent.
func (*builder) BuildEnterpriseRuntimeConfig(rt *RuntimeConfig, c *Config) error {
	sinks, err := buildAuditSinks(&c.Audit)
	if err != nil {
		return err
	}
	rt.AuditSinks = sinks
	rt.Partition = acl.NormalizePartition(stringVal(c.Partition))
	rt.ACLResolverSettings.EnterpriseMeta = *structs.NodeEnterpriseMetaInPartition(rt.Partition)
	return nil
}

// checkReadReplica refuses a read replica that cannot operate. A read replica
// cannot be the first server of a cluster, because it does not vote (ADR-0027).
func checkReadReplica(rt *RuntimeConfig) error {
	switch {
	case !rt.ReadReplica:
		return nil
	case !rt.ServerMode:
		return errors.New("read_replica: only a server can be a read replica")
	case rt.DevMode:
		return errors.New("read_replica: a server in dev mode cannot be a read replica")
	case rt.Bootstrap:
		return errors.New("read_replica: a read replica cannot bootstrap a cluster, so remove bootstrap or bootstrap_expect")
	default:
		return nil
	}
}

// validateEnterpriseConfig refuses an audit log without ACLs and a read replica
// that cannot operate. It also refuses a partition name that is not valid, and a
// partition other than default on a server.
func (*builder) validateEnterpriseConfig(rt *RuntimeConfig) error {
	if len(rt.AuditSinks) > 0 && !rt.ACLsEnabled {
		return errors.New("audit: the audit log needs acl.enabled, because it records the token of each request")
	}
	if err := checkReadReplica(rt); err != nil {
		return err
	}
	partition := rt.Partition
	if partition == "" {
		return nil
	}
	if err := acl.ValidatePartitionName(partition); err != nil {
		return fmt.Errorf("partition: %w", err)
	}
	if rt.ServerMode {
		return fmt.Errorf("partition: a server is always in the default partition, not in the partition %q", partition)
	}
	return nil
}
