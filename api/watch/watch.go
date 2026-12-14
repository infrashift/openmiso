// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package watch runs watch plans. A watch plan sends a query that waits for a
// change, again and again. It gives each change of the result to a handler.
package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/go-viper/mapstructure/v2"
	consulapi "github.com/infrashift/openmiso/api"
)

// DefaultTimeout is the timeout of an HTTP handler that has no timeout.
const DefaultTimeout = 10 * time.Second

// Plan is a parsed watch specification. The watch gives the details of a
// query. The query result is a view of the data. The plan watches the view
// for changes and calls a handler for each change.
type Plan struct {
	Datacenter  string
	Token       string
	Type        string
	HandlerType string
	Exempt      map[string]interface{}

	Watcher WatcherFunc
	// Handler is an old field that supports only the watches with an index.
	// For a watch with a hash, set HybridHandler.
	Handler       HandlerFunc
	HybridHandler HybridHandlerFunc

	// Logger is the logger of the plan. If it is nil, the plan writes to
	// LogOutput, or else to slog.Default.
	Logger *slog.Logger
	// Deprecated: Use Logger.
	LogOutput io.Writer

	address      string
	client       *consulapi.Client
	lastParamVal BlockingParamVal
	lastResult   interface{}

	stop       bool
	stopCh     chan struct{}
	stopLock   sync.Mutex
	cancelFunc context.CancelFunc
}

// HttpHandlerConfig is the configuration of a watch handler that sends an
// HTTP request.
type HttpHandlerConfig struct { //nolint:revive // var-naming: the public API keeps the Consul name (ADR-0023).
	Path          string              `mapstructure:"path"`
	Method        string              `mapstructure:"method"`
	Timeout       time.Duration       `mapstructure:"-"`
	TimeoutRaw    string              `mapstructure:"timeout"`
	Header        map[string][]string `mapstructure:"header"`
	TLSSkipVerify bool                `mapstructure:"tls_skip_verify"`
}

// BlockingParamVal has the operations of the wait parameter of a query.
// With it, the watch plan works the same with an index and with a hash.
type BlockingParamVal interface {
	// Equal returns true if other is equal to the value, so the watched data
	// did not change. Equal must not panic if other is nil.
	Equal(other BlockingParamVal) bool

	// Next returns the value for the next query. The value of the
	// call is the most recent value. previous is the value before it, or nil.
	// A type can use previous for its own order rules. For example,
	// WaitIndexVal returns 0 when the index did not increase. Most types
	// return the most recent value.
	Next(previous BlockingParamVal) BlockingParamVal
}

// WaitIndexVal is a Consul index. It implements BlockingParamVal.
type WaitIndexVal uint64

// Equal implements BlockingParamVal.
func (idx WaitIndexVal) Equal(other BlockingParamVal) bool {
	if otherIdx, ok := other.(WaitIndexVal); ok {
		return idx == otherIdx
	}
	return false
}

// Next implements BlockingParamVal.
func (idx WaitIndexVal) Next(previous BlockingParamVal) BlockingParamVal {
	if previous == nil {
		return idx
	}
	prevIdx, ok := previous.(WaitIndexVal)
	if ok && prevIdx == idx {
		// The index did not change, so start again at 0.
		return WaitIndexVal(0)
	}
	return idx
}

// WaitHashVal is a Consul content hash. It implements BlockingParamVal.
type WaitHashVal string

// Equal implements BlockingParamVal.
func (h WaitHashVal) Equal(other BlockingParamVal) bool {
	if otherHash, ok := other.(WaitHashVal); ok {
		return h == otherHash
	}
	return false
}

// Next implements BlockingParamVal.
func (h WaitHashVal) Next(_ BlockingParamVal) BlockingParamVal {
	return h
}

// WatcherFunc runs one query of a watch. The query waits for a change.
type WatcherFunc func(*Plan) (BlockingParamVal, interface{}, error) // semscope: allow(NASA-P10-09) the public API keeps the Consul type (ADR-0023).

// HandlerFunc handles new data. It supports only the watches with an index,
// which are almost all the endpoints. It stays for the old callers.
type HandlerFunc func(uint64, interface{}) // semscope: allow(NASA-P10-09) the public API keeps the Consul type (ADR-0023).

// HybridHandlerFunc handles new data. It supports the watches with an index
// and the watches with a hash, through BlockingParamVal.
type HybridHandlerFunc func(BlockingParamVal, interface{}) // semscope: allow(NASA-P10-09) the public API keeps the Consul type (ADR-0023).

// Parse makes a watch plan from the parameters of a watch query. It removes
// the parameters that it uses from params.
func Parse(params map[string]interface{}) (*Plan, error) {
	return ParseExempt(params, nil)
}

// ParseExempt makes a watch plan from the parameters of a watch query. It
// puts the exempt parameters in the Exempt map of the plan. It removes the
// parameters that it uses from params.
func ParseExempt(params map[string]interface{}, exempt []string) (*Plan, error) {
	plan := &Plan{
		stopCh: make(chan struct{}),
		Exempt: make(map[string]interface{}),
	}

	// Parse the generic parameters.
	if err := assignValue(params, "datacenter", &plan.Datacenter); err != nil {
		return nil, err
	}
	if err := assignValue(params, "token", &plan.Token); err != nil {
		return nil, err
	}
	if err := assignValue(params, "type", &plan.Type); err != nil {
		return nil, err
	}
	if plan.Type == "" {
		return nil, errors.New("watch type must be specified")
	}
	if err := parseHandler(plan, params); err != nil {
		return nil, err
	}

	fn, known, err := newWatcher(plan.Type, params)
	if !known {
		return nil, fmt.Errorf("unsupported watch type: %s", plan.Type)
	}
	if err != nil {
		return nil, err
	}
	plan.Watcher = fn

	// Move the exempt parameters to the plan.
	for _, ex := range exempt {
		if val, ok := params[ex]; ok {
			plan.Exempt[ex] = val
			delete(params, ex)
		}
	}

	// All the parameters must have a use.
	if len(params) != 0 {
		bad := make([]string, 0, len(params))
		for key := range params {
			bad = append(bad, key)
		}
		sort.Strings(bad)
		return nil, fmt.Errorf("invalid parameters: %v", bad)
	}
	return plan, nil
}

// parseHandler reads the handler type. For an HTTP handler, it moves the
// handler configuration from params to the Exempt map of the plan. The
// caller examines the configuration of a script handler.
func parseHandler(plan *Plan, params map[string]interface{}) error {
	if err := assignValue(params, "handler_type", &plan.HandlerType); err != nil {
		return err
	}
	if plan.HandlerType != "http" {
		return nil
	}

	raw, ok := params["http_handler_config"]
	if !ok {
		return errors.New("handler type 'http' requires 'http_handler_config' to be set")
	}
	config, err := parseHTTPHandlerConfig(raw)
	if err != nil {
		return fmt.Errorf("failed to parse 'http_handler_config': %w", err)
	}
	plan.Exempt["http_handler_config"] = config
	delete(params, "http_handler_config")
	return nil
}

// assignValue moves the string parameter name from params to out.
func assignValue(params map[string]interface{}, name string, out *string) error {
	if raw, ok := params[name]; ok {
		val, ok := raw.(string)
		if !ok {
			return fmt.Errorf("expecting %s to be a string", name)
		}
		*out = val
		delete(params, name)
	}
	return nil
}

// assignValueBool moves the bool parameter name from params to out.
func assignValueBool(params map[string]interface{}, name string, out *bool) error {
	if raw, ok := params[name]; ok {
		val, ok := raw.(bool)
		if !ok {
			return fmt.Errorf("expecting %s to be a boolean", name)
		}
		*out = val
		delete(params, name)
	}
	return nil
}

// assignValueStringSlice moves the parameter name from params to out. The
// parameter must be a string or a list of strings.
func assignValueStringSlice(params map[string]interface{}, name string, out *[]string) error {
	raw, ok := params[name]
	if !ok {
		return nil
	}

	var tmp []string
	switch val := raw.(type) {
	case string:
		tmp = []string{val}
	case []string:
		tmp = make([]string, len(val))
		copy(tmp, val)
	case []interface{}:
		tmp = make([]string, len(val))
		for i, v := range val {
			s, ok := v.(string)
			if !ok {
				return fmt.Errorf("index %d of %s expected to be string", i, name)
			}
			tmp[i] = s
		}
	default:
		return fmt.Errorf("expecting %s to be a string or []string", name)
	}
	*out = tmp
	delete(params, name)
	return nil
}

// parseHTTPHandlerConfig parses the 'http_handler_config' parameters.
func parseHTTPHandlerConfig(configParams interface{}) (*HttpHandlerConfig, error) {
	var config HttpHandlerConfig
	if err := mapstructure.Decode(configParams, &config); err != nil {
		return nil, err
	}

	if config.Path == "" {
		return nil, errors.New("requires 'path' to be set")
	}
	if config.Method == "" {
		config.Method = http.MethodPost
	}
	if config.TimeoutRaw == "" {
		config.Timeout = DefaultTimeout
		return &config, nil
	}
	timeout, err := time.ParseDuration(config.TimeoutRaw)
	if err != nil {
		return nil, fmt.Errorf("failed to parse timeout: %w", err)
	}
	config.Timeout = timeout

	return &config, nil
}
