// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package watch

import (
	"context"
	"errors"

	consulapi "github.com/infrashift/openmiso/api"
)

// newWatcher makes the WatcherFunc of the watch type kind from params. It
// returns false if the watch type is not known.
func newWatcher(kind string, params map[string]interface{}) (WatcherFunc, bool, error) {
	var fn WatcherFunc
	var err error
	switch kind {
	case "key":
		fn, err = keyWatch(params)
	case "keyprefix":
		fn, err = keyPrefixWatch(params)
	case "services":
		fn, err = servicesWatch(params)
	case "nodes":
		fn, err = nodesWatch(params)
	case "service":
		fn, err = serviceWatch(params)
	case "checks":
		fn, err = checksWatch(params)
	case "event":
		fn, err = eventWatch(params)
	case "connect_roots":
		fn = connectRootsWatch()
	case "connect_leaf":
		fn, err = connectLeafWatch(params)
	case "agent_service":
		fn, err = agentServiceWatch(params)
	default:
		return nil, false, nil
	}
	return fn, true, err
}

// keyWatch returns a watcher of one key.
func keyWatch(params map[string]interface{}) (WatcherFunc, error) {
	stale := false
	if err := assignValueBool(params, "stale", &stale); err != nil {
		return nil, err
	}

	var key string
	if err := assignValue(params, "key", &key); err != nil {
		return nil, err
	}
	if key == "" {
		return nil, errors.New("must specify a single key to watch")
	}
	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		kv := p.client.KV()
		opts, cancel := makeQueryOptionsWithContext(p, stale)
		defer cancel()
		pair, meta, err := kv.Get(key, &opts)
		if err != nil {
			return nil, nil, err
		}
		if pair == nil {
			return WaitIndexVal(meta.LastIndex), nil, err
		}
		return WaitIndexVal(meta.LastIndex), pair, err
	}
	return fn, nil
}

// keyPrefixWatch returns a watcher of the keys with a prefix.
func keyPrefixWatch(params map[string]interface{}) (WatcherFunc, error) {
	stale := false
	if err := assignValueBool(params, "stale", &stale); err != nil {
		return nil, err
	}

	var prefix string
	if err := assignValue(params, "prefix", &prefix); err != nil {
		return nil, err
	}
	if prefix == "" {
		return nil, errors.New("must specify a single prefix to watch")
	}
	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		kv := p.client.KV()
		opts, cancel := makeQueryOptionsWithContext(p, stale)
		defer cancel()
		pairs, meta, err := kv.List(prefix, &opts)
		if err != nil {
			return nil, nil, err
		}
		return WaitIndexVal(meta.LastIndex), pairs, err
	}
	return fn, nil
}

// servicesWatch returns a watcher of the list of services.
func servicesWatch(params map[string]interface{}) (WatcherFunc, error) {
	stale := false
	filter := ""
	if err := assignValueBool(params, "stale", &stale); err != nil {
		return nil, err
	}
	if err := assignValue(params, "filter", &filter); err != nil {
		return nil, err
	}

	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		catalog := p.client.Catalog()
		opts, cancel := makeQueryOptionsWithContext(p, stale)
		if filter != "" {
			opts.Filter = filter
		}
		defer cancel()
		services, meta, err := catalog.Services(&opts)
		if err != nil {
			return nil, nil, err
		}
		return WaitIndexVal(meta.LastIndex), services, err
	}
	return fn, nil
}

// nodesWatch returns a watcher of the list of nodes.
func nodesWatch(params map[string]interface{}) (WatcherFunc, error) {
	stale := false
	filter := ""
	if err := assignValueBool(params, "stale", &stale); err != nil {
		return nil, err
	}
	if err := assignValue(params, "filter", &filter); err != nil {
		return nil, err
	}

	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		catalog := p.client.Catalog()
		opts, cancel := makeQueryOptionsWithContext(p, stale)
		if filter != "" {
			opts.Filter = filter
		}
		defer cancel()
		nodes, meta, err := catalog.Nodes(&opts)
		if err != nil {
			return nil, nil, err
		}
		return WaitIndexVal(meta.LastIndex), nodes, err
	}
	return fn, nil
}

// serviceWatch returns a watcher of the instances of one service.
func serviceWatch(params map[string]interface{}) (WatcherFunc, error) {
	stale := false
	filter := ""
	if err := assignValueBool(params, "stale", &stale); err != nil {
		return nil, err
	}
	if err := assignValue(params, "filter", &filter); err != nil {
		return nil, err
	}

	var (
		service string
		tags    []string
	)
	if err := assignValue(params, "service", &service); err != nil {
		return nil, err
	}
	if service == "" {
		return nil, errors.New("must specify a single service to watch")
	}
	if err := assignValueStringSlice(params, "tag", &tags); err != nil {
		return nil, err
	}

	passingOnly := false
	if err := assignValueBool(params, "passingonly", &passingOnly); err != nil {
		return nil, err
	}

	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		health := p.client.Health()
		opts, cancel := makeQueryOptionsWithContext(p, stale)
		if filter != "" {
			opts.Filter = filter
		}
		defer cancel()
		nodes, meta, err := health.ServiceMultipleTags(service, tags, passingOnly, &opts)
		if err != nil {
			return nil, nil, err
		}
		return WaitIndexVal(meta.LastIndex), nodes, err
	}
	return fn, nil
}

// checksWatch returns a watcher of the checks of a service or the checks in a
// state.
func checksWatch(params map[string]interface{}) (WatcherFunc, error) {
	stale := false
	if err := assignValueBool(params, "stale", &stale); err != nil {
		return nil, err
	}

	var service, state, filter string
	if err := assignValue(params, "service", &service); err != nil {
		return nil, err
	}
	if err := assignValue(params, "state", &state); err != nil {
		return nil, err
	}
	if err := assignValue(params, "filter", &filter); err != nil {
		return nil, err
	}
	if service != "" && state != "" {
		return nil, errors.New("cannot specify service and state")
	}
	if service == "" && state == "" {
		state = "any"
	}

	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		health := p.client.Health()
		opts, cancel := makeQueryOptionsWithContext(p, stale)
		defer cancel()
		var checks []*consulapi.HealthCheck
		var meta *consulapi.QueryMeta
		var err error
		if filter != "" {
			opts.Filter = filter
		}
		if state != "" {
			checks, meta, err = health.State(state, &opts)
		} else {
			checks, meta, err = health.Checks(service, &opts)
		}
		if err != nil {
			return nil, nil, err
		}
		return WaitIndexVal(meta.LastIndex), checks, err
	}
	return fn, nil
}

// eventWatch returns a watcher of the events. A name selects the events with
// that name.
func eventWatch(params map[string]interface{}) (WatcherFunc, error) {
	// The stale setting does not apply to events.

	var name string
	if err := assignValue(params, "name", &name); err != nil {
		return nil, err
	}

	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		event := p.client.Event()
		opts, cancel := makeQueryOptionsWithContext(p, false)
		defer cancel()
		events, meta, err := event.List(name, &opts)
		if err != nil {
			return nil, nil, err
		}

		// Keep only the new events.
		for i := 0; i < len(events); i++ {
			if WaitIndexVal(event.IDToIndex(events[i].ID)).Equal(p.lastParamVal) {
				events = events[i+1:]
				break
			}
		}
		return WaitIndexVal(meta.LastIndex), events, err
	}
	return fn, nil
}

// connectRootsWatch returns a watcher of the Connect root certificates. The
// watch has no stale setting, because the agent keeps the roots in its cache.
func connectRootsWatch() WatcherFunc {
	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		agent := p.client.Agent()
		opts, cancel := makeQueryOptionsWithContext(p, false)
		defer cancel()

		roots, meta, err := agent.ConnectCARoots(&opts)
		if err != nil {
			return nil, nil, err
		}

		return WaitIndexVal(meta.LastIndex), roots, err
	}
	return fn
}

// connectLeafWatch returns a watcher of the Connect leaf certificate of a
// local service. The watch has no stale setting, because the agent keeps the
// certificates in its cache.
func connectLeafWatch(params map[string]interface{}) (WatcherFunc, error) {
	var serviceName string
	if err := assignValue(params, "service", &serviceName); err != nil {
		return nil, err
	}

	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		agent := p.client.Agent()
		opts, cancel := makeQueryOptionsWithContext(p, false)
		defer cancel()

		leaf, meta, err := agent.ConnectCALeaf(serviceName, &opts)
		if err != nil {
			return nil, nil, err
		}

		return WaitIndexVal(meta.LastIndex), leaf, err
	}
	return fn, nil
}

// agentServiceWatch returns a watcher of one service instance of the local
// agent. The agent has the data, not the servers, so the watch blocks on a
// hash and not on an index. It has no consistency modes.
func agentServiceWatch(params map[string]interface{}) (WatcherFunc, error) {
	var serviceID string
	if err := assignValue(params, "service_id", &serviceID); err != nil {
		return nil, err
	}

	fn := func(p *Plan) (BlockingParamVal, interface{}, error) {
		agent := p.client.Agent()
		opts, cancel := makeQueryOptionsWithContext(p, false)
		defer cancel()

		svc, _, err := agent.Service(serviceID, &opts)
		if err != nil {
			return nil, nil, err
		}

		// The data has no Raft index, so return the content hash.
		return WaitHashVal(svc.ContentHash), svc, err
	}
	return fn, nil
}

// makeQueryOptionsWithContext returns the query options of the next query of
// p that waits for a change, and the cancel function of their context. The caller must call
// cancel when the query ends. Stop also calls it.
func makeQueryOptionsWithContext(p *Plan, stale bool) (consulapi.QueryOptions, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	p.setCancelFunc(cancel)
	opts := consulapi.QueryOptions{AllowStale: stale}
	switch param := p.lastParamVal.(type) {
	case WaitIndexVal:
		opts.WaitIndex = uint64(param)
	case WaitHashVal:
		opts.WaitHash = string(param)
	}
	return *opts.WithContext(ctx), cancel
}
