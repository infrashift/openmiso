// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package xds has a gRPC service that serves the xDS API of Envoy for config
// discovery. The service supports only the Aggregated Discovery Service
// (ADS), because OpenMiso controls all the config.
//
// For a full description of the xDS protocol, refer to
// https://www.envoyproxy.io/docs/envoy/latest/api-docs/xds_protocol
//
// xds.Server also supports the ext_authz network filter API, to authorize the
// connections that come in to Envoy.
package xds
