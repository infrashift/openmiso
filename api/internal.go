package api

import (
	"context"
	"net/http"
)

// Internal gives access to endpoints that only the project itself uses.
type Internal struct {
	c *Client
}

// Internal returns a handle to endpoints that only the project itself uses.
// These endpoints can change or stop in a new version without a warning, so
// do not use them.
func (c *Client) Internal() *Internal {
	return &Internal{c}
}

// AssignServiceManualVIPsRequest is the request body of
// `AssignServiceVirtualIP`.
type AssignServiceManualVIPsRequest struct {
	Service    string
	ManualVIPs []string
}

// AssignServiceManualVIPsResponse is the response of `AssignServiceVirtualIP`.
// `ServiceFound` is false if the service does not exist. `UnassignedFrom`
// lists the services that lost one or more of the virtual IPs.
type AssignServiceManualVIPsResponse struct {
	ServiceFound   bool `json:"Found"`
	UnassignedFrom []PeeredServiceName
}

// PeeredServiceName is the name of a service and the name of its peer.
type PeeredServiceName struct {
	ServiceName CompoundServiceName
	Peer        string
}

// AssignServiceVirtualIP sets the manual virtual IPs manualVIPs on the
// service. Other services that had one of these IPs lose it.
func (i *Internal) AssignServiceVirtualIP(
	ctx context.Context,
	service string,
	manualVIPs []string,
	wo *WriteOptions,
) (*AssignServiceManualVIPsResponse, *QueryMeta, error) {
	req := i.c.newRequest(http.MethodPut, "/v1/internal/service-virtual-ip")
	req.setWriteOptions(wo)
	req.obj = AssignServiceManualVIPsRequest{
		Service:    service,
		ManualVIPs: manualVIPs,
	}
	rtt, resp, err := i.c.doRequestContext(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, nil, err
	}

	qm := &QueryMeta{RequestTime: rtt}
	parseQueryMeta(resp, qm)

	var out AssignServiceManualVIPsResponse
	if err := decodeBody(resp, &out); err != nil {
		return nil, nil, err
	}
	return &out, qm, nil
}
