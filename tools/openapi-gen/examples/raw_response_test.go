// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package examples_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/tools/openapi-gen/examples/client"
	"unikraft.com/x/tools/openapi-gen/examples/server"
)

type closeTracker struct {
	io.Reader
	closed bool
}

func (c *closeTracker) Close() error {
	c.closed = true
	return nil
}

type iconWidgets struct {
	server.Widgets
	icon *closeTracker
}

func (w *iconWidgets) GetWidgetIcon(g *gin.Context, id string) (io.Reader, int, error) {
	switch id {
	case "missing":
		return nil, http.StatusNotFound, errors.New("no such widget")
	case "blank":
		return nil, http.StatusNoContent, nil
	}
	g.Header("Cache-Control", "no-store")
	return w.icon, http.StatusOK, nil
}

type respCall struct {
	code int
	resp any
}

func serveIcon(t *testing.T, path string, resp func(*gin.Context, int, any)) (*httptest.ResponseRecorder, *iconWidgets) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	svc := &iconWidgets{icon: &closeTracker{Reader: strings.NewReader("\x89PNG")}}
	server.RegisterWidgets(engine, svc, resp)

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec, svc
}

func TestRawResponse(t *testing.T) {
	rec, svc := serveIcon(t, "/widgets/w1/icon.png", nil)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "\x89PNG", rec.Body.String())
	assert.True(t, svc.icon.closed)
}

func TestRawResponseError(t *testing.T) {
	rec, _ := serveIcon(t, "/widgets/missing/icon.png", nil)

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.JSONEq(t, `{"message":"no such widget"}`, rec.Body.String())
}

func TestRawResponseNil(t *testing.T) {
	rec, _ := serveIcon(t, "/widgets/blank/icon.png", nil)

	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Empty(t, rec.Body.String())
}

func TestRawResponseHook(t *testing.T) {
	var calls []respCall
	hook := func(g *gin.Context, code int, resp any) {
		calls = append(calls, respCall{code, resp})
		g.Status(code)
	}

	rec, _ := serveIcon(t, "/widgets/w1/icon.png", hook)
	assert.Equal(t, "\x89PNG", rec.Body.String())
	assert.Empty(t, calls)

	serveIcon(t, "/widgets/missing/icon.png", hook)
	require.Len(t, calls, 1)
	assert.Equal(t, http.StatusNotFound, calls[0].code)
	assert.EqualError(t, calls[0].resp.(error), "no such widget")
}

func TestRawResponseClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	var accept string
	engine.Use(func(g *gin.Context) { accept = g.GetHeader("Accept") })
	svc := &iconWidgets{icon: &closeTracker{Reader: strings.NewReader("\x89PNG")}}
	server.RegisterWidgets(engine, svc, nil)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	c, err := client.NewClient(srv.URL)
	require.NoError(t, err)

	body, err := c.Widgets.GetWidgetIcon(t.Context(), "w1")
	require.NoError(t, err)
	defer body.Close()
	data, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, "\x89PNG", string(data))
	assert.Equal(t, "image/png", accept)

	_, err = c.Widgets.GetWidgetIcon(t.Context(), "missing")
	var apiErr *client.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
	assert.Equal(t, "no such widget", apiErr.Message)
}
