// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"errors"

	"github.com/infrashift/openmiso/agent/cache"
	cachetype "github.com/infrashift/openmiso/agent/cache-types"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// unexpectedReplyTypeMsg is the error message for a cache value of the wrong
// type.
const unexpectedReplyTypeMsg = "internal error: response type not correct"

// fetchCARoots gets the CA roots for GET /v1/agent/connect/ca/roots.
//
// The roots are public and the same for each token. The cache key held the
// token and the datacenter of the request. Each new token or datacenter made
// a new cache entry with its own refresh goroutine (CVE-2026-19015).
// Now the cache keeps one entry, for the local datacenter and with no token.
// A request for a different datacenter, or an agent with
// http_config.use_cache = false, sends the RPC directly.
func (a *Agent) fetchCARoots(ctx context.Context, args *structs.DCSpecificRequest) (*structs.IndexedCARoots, cache.ResultMeta, error) {
	assert.That(args != nil, "the request must not be nil")
	assert.That(args.Datacenter != "", "the datacenter must be set")
	args.Token = ""

	if !a.config().HTTPUseCache || args.Datacenter != a.config().Datacenter {
		var reply structs.IndexedCARoots
		if err := a.RPC(ctx, "ConnectCA.Roots", args, &reply); err != nil {
			return nil, cache.ResultMeta{}, err
		}
		return &reply, cache.ResultMeta{}, nil
	}

	raw, meta, err := a.cache.Get(ctx, cachetype.ConnectCARootName, args)
	if err != nil {
		return nil, meta, err
	}
	reply, ok := raw.(*structs.IndexedCARoots)
	if !ok {
		return nil, meta, errors.New(unexpectedReplyTypeMsg)
	}
	return reply, meta, nil
}

// fetchIntentionMatch gets the intentions for the target of an authorize
// request.
//
// The cache key holds the token and the target name. A token with
// service:write on a name prefix can send any number of target names, and
// each name made a new cache entry (CVE-2026-19014). Now the agent uses the
// cache only for a target that the agent has in its local state. Other targets,
// and an agent with http_config.use_cache = false, send the RPC directly.
func (a *Agent) fetchIntentionMatch(
	ctx context.Context,
	req *structs.ConnectAuthorizeRequest,
	args *structs.IntentionQueryRequest,
) (*structs.IndexedIntentionMatches, *cache.ResultMeta, error) {
	assert.That(req != nil, "the authorize request must not be nil")
	assert.That(args != nil, "the intention query must not be nil")

	target := structs.NewServiceName(req.Target, &req.EnterpriseMeta)
	local := len(a.State.ServicesByName(target)) > 0
	if !a.config().HTTPUseCache || !local {
		var reply structs.IndexedIntentionMatches
		if err := a.RPC(ctx, "Intention.Match", args, &reply); err != nil {
			return nil, nil, err
		}
		return &reply, &cache.ResultMeta{}, nil
	}

	raw, meta, err := a.cache.Get(ctx, cachetype.IntentionMatchName, args)
	if err != nil {
		return nil, nil, err
	}
	reply, ok := raw.(*structs.IndexedIntentionMatches)
	if !ok {
		return nil, nil, errors.New(unexpectedReplyTypeMsg)
	}
	return reply, &meta, nil
}
