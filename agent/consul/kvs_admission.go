// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"
	"log/slog"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/acl/resolver"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/internal/admission"
)

// kvsCheckWrite checks the write access to one key. If the operation stores a
// value, the admission policies of the key rule also examine it (ADR-0030).
func kvsCheckWrite(logger *slog.Logger, authz resolver.Result, op api.KVOp, dirEnt *structs.DirEntry) error {
	var authzContext acl.AuthorizerContext
	dirEnt.FillAuthzContext(&authzContext)

	write := &acl.KVWrite{Write: admission.Write{Key: dirEnt.Key, Value: string(dirEnt.Value), Flags: dirEnt.Flags}}
	switch op {
	case api.KVDelete, api.KVDeleteCAS, api.KVCheckNotExists:
		// These operations store no value.
	default:
		authzContext.KV = write
	}

	err := authz.ToAllowAuthorizer().KeyWriteAllowed(dirEnt.Key, &authzContext)
	for _, warning := range write.Warnings {
		logger.Warn("An advisory admission policy does not agree with a KV write",
			"key", dirEnt.Key, "accessorID", authz.AccessorID(), "reason", warning)
	}
	if err != nil && write.Refused != nil {
		return acl.PermissionDeniedError{
			Cause: fmt.Sprintf("the admission policy refused the write to the key %q: %s", dirEnt.Key, write.Refused),
		}
	}
	return err
}
