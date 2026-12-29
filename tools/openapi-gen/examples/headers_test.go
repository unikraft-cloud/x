// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package examples_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/tools/openapi-gen/examples/client"
	"unikraft.com/x/tools/openapi-gen/examples/server"
)

type headerWidgets struct {
	server.Widgets
	tenant      string
	lastEventID *string
}

func (w *headerWidgets) RestartWidget(g *gin.Context, id string, xTenant string) (*server.GetWidgetResponse, int, error) {
	w.tenant = xTenant
	g.Header("Location", "/operations/op1")
	return &server.GetWidgetResponse{
		Data: &server.GetWidgetResponseData{Widget: &server.Widget{Id: &id}},
	}, http.StatusAccepted, nil
}

func (w *headerWidgets) WatchWidget(g *gin.Context, _ context.CancelFunc, id string, lastEventID *string) <-chan *server.Widget {
	w.lastEventID = lastEventID
	ch := make(chan *server.Widget, 2)
	ch <- &server.Widget{Id: &id, Name: new("a")}
	ch <- &server.Widget{Id: &id, Name: new("b")}
	close(ch)
	return ch
}

func newHeaderServer(t *testing.T) (*httptest.Server, *headerWidgets) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	svc := &headerWidgets{}
	server.RegisterWidgets(engine, svc, nil)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv, svc
}

func TestRequiredHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		tenant   string
		wantCode int
	}{
		{name: "present", tenant: "acme", wantCode: http.StatusAccepted},
		{name: "missing", wantCode: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv, svc := newHeaderServer(t)

			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/widgets/w1/restart", nil)
			require.NoError(t, err)
			if tt.tenant != "" {
				req.Header.Set("X-Tenant", tt.tenant)
			}
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, tt.wantCode, resp.StatusCode)
			assert.Equal(t, tt.tenant, svc.tenant)
		})
	}
}

func TestAcceptedResponseIsTyped(t *testing.T) {
	t.Parallel()
	srv, _ := newHeaderServer(t)

	c, err := client.NewClient(srv.URL)
	require.NoError(t, err)

	resp, err := c.Widgets.RestartWidget(t.Context(), "w1", "acme")
	require.NoError(t, err)
	require.NotNil(t, resp.Data)
	require.NotNil(t, resp.Data.Widget)
	assert.Equal(t, "w1", *resp.Data.Widget.Id)
}

func TestEventStream(t *testing.T) {
	t.Parallel()
	srv, svc := newHeaderServer(t)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/widgets/w1/events", nil)
	require.NoError(t, err)
	req.Header.Set("Last-Event-ID", "7")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	require.NotNil(t, svc.lastEventID)
	assert.Equal(t, "7", *svc.lastEventID)
	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
	assert.Contains(t, string(body),
		"data: {\"id\":\"w1\",\"name\":\"a\"}\n\n"+
			"data: {\"id\":\"w1\",\"name\":\"b\"}\n\n")
}
