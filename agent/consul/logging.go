// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"log/slog"
	"sync"

	"github.com/infrashift/openmiso/logging"
)

type loggerStore struct {
	root  *slog.Logger
	l     sync.Mutex
	cache map[string]*slog.Logger
}

func newLoggerStore(root *slog.Logger) *loggerStore {
	return &loggerStore{
		root:  root,
		cache: make(map[string]*slog.Logger),
	}
}

func (ls *loggerStore) Named(name string) *slog.Logger {
	ls.l.Lock()
	defer ls.l.Unlock()
	l, ok := ls.cache[name]
	if !ok {
		l = logging.Named(ls.root, name)
		ls.cache[name] = l
	}
	return l
}
