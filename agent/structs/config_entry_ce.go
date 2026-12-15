// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-multierror"

	"github.com/infrashift/openmiso/acl"
)

// requireDefaultNamespace gives an error when the entry of kind is not in
// the default namespace. The proxy-defaults, mesh and jwt-provider entries
// apply to each namespace, so they are only in the default namespace
// (ADR-0024).
func requireDefaultNamespace(kind string, entMeta *acl.EnterpriseMeta) error {
	if entMeta.InDefaultNamespace() {
		return nil
	}
	return fmt.Errorf("a %s config entry must be in the default namespace, not %q", kind, entMeta.NamespaceOrDefault())
}

// validateEnterpriseMeta refuses a namespace other than default.
func (e *ProxyConfigEntry) validateEnterpriseMeta() error {
	return requireDefaultNamespace(ProxyDefaults, &e.EnterpriseMeta)
}

func validateUnusedKeys(unused []string) error {
	var err error

	for _, k := range unused {
		switch {
		case k == "CreateIndex" || k == "ModifyIndex":
		case k == "kind" || k == "Kind":
			// The kind field is used to determine the target, but doesn't need
			// to exist on the target.
		case strings.HasSuffix(strings.ToLower(k), "namespace"):
			err = multierror.Append(err, fmt.Errorf("invalid config key %q: set the namespace of the entry with the Namespace field", k))
		default:
			err = multierror.Append(err, fmt.Errorf("invalid config key %q", k))
		}
	}
	return err
}

func validateInnerEnterpriseMeta(_, _ *acl.EnterpriseMeta) error {
	return nil
}

func validateExportedServicesName(name string) error {
	if err := acl.ValidatePartitionName(name); err != nil {
		return fmt.Errorf("exported-services Name must be the name of the partition: %w", err)
	}
	return nil
}

func makeEnterpriseConfigEntry(kind, name string) ConfigEntry {
	return nil
}
