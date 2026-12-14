// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package impexp holds the JSON entry format of "miso kv export" and
// "miso kv import".
package impexp

import (
	"encoding/base64"

	"github.com/infrashift/openmiso/api"
)

// Entry is one key-value pair in the JSON export format. Value holds the
// value in standard base64 encoding.
type Entry struct {
	Key       string `json:"key"`
	Flags     uint64 `json:"flags"`
	Value     string `json:"value"`
	Namespace string `json:"namespace,omitempty"`
	Partition string `json:"partition,omitempty"`
}

// ToEntry converts a key-value pair to an export entry.
func ToEntry(pair *api.KVPair) *Entry {
	return &Entry{
		Key:       pair.Key,
		Flags:     pair.Flags,
		Value:     base64.StdEncoding.EncodeToString(pair.Value),
		Namespace: pair.Namespace,
		Partition: pair.Partition,
	}
}
