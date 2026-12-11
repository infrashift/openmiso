// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package connect

import (
	"context"
	"crypto/tls"
	"log"
	"net"
	"net/http"

	"github.com/infrashift/openmiso/api"
)

type apiHandler struct{}

func (apiHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}

// Note: the MISO_HTTP_TOKEN environment variable must hold an ACL token with
// 'service:write' for the service 'web'.
func ExampleService_ServerTLSConfig_hTTP() {
	client, _ := api.NewClient(api.DefaultConfig())
	svc, _ := NewService("web", client)
	server := &http.Server{
		Addr:      ":8080",
		Handler:   apiHandler{},
		TLSConfig: svc.ServerTLSConfig(),
	}
	// Cert and key files are blank since the tls.Config will handle providing
	// those dynamically.
	log.Fatal(server.ListenAndServeTLS("", ""))
}

func acceptLoop(l net.Listener) {}

// Note: the MISO_HTTP_TOKEN environment variable must hold an ACL token with
// 'service:write' for the service 'web'.
func ExampleService_ServerTLSConfig_tLS() {
	client, _ := api.NewClient(api.DefaultConfig())
	svc, _ := NewService("web", client)
	l, _ := tls.Listen("tcp", ":8080", svc.ServerTLSConfig())
	acceptLoop(l)
}

func handleResponse(r *http.Response) {}

// Note: the MISO_HTTP_TOKEN environment variable must hold an ACL token with
// 'service:write' for the service 'web'.
func ExampleService_HTTPClient() {
	client, _ := api.NewClient(api.DefaultConfig())
	svc, _ := NewService("web", client)

	httpClient := svc.HTTPClient()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://web.service.miso/foo/bar", http.NoBody)
	if err != nil {
		log.Println(err)
		return
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		log.Println(err)
		return
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			log.Println(cerr)
		}
	}()
	handleResponse(resp)
}
