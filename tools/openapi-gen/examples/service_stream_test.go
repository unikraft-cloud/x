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
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/tools/openapi-gen/examples/server"
)

type streamWidgets struct {
	server.Widgets
	err         error
	id          string
	lastEventID *string
	tail        *int32
}

func (w *streamWidgets) TailWidget(g *gin.Context, id string, lastEventID *string, tail *int32) error {
	if w.err != nil {
		return w.err
	}
	w.id, w.lastEventID, w.tail = id, lastEventID, tail
	g.Header("Content-Type", "text/event-stream")
	g.Status(http.StatusOK)
	_, err := io.WriteString(g.Writer, "id: 8\ndata: {}\n\n")
	return err
}

func TestServiceWritesStream(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{name: "stream", wantCode: http.StatusOK, wantBody: "id: 8\ndata: {}\n\n"},
		{name: "error", err: errors.New("no such widget"), wantCode: http.StatusInternalServerError, wantBody: `{"message":"no such widget"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gin.SetMode(gin.TestMode)
			engine := gin.New()
			svc := &streamWidgets{err: tt.err}
			server.RegisterWidgets(engine, svc, nil)

			req := httptest.NewRequest(http.MethodGet, "/widgets/w1/logs?tail=5", nil)
			req.Header.Set("Last-Event-ID", "7")
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)

			require.Equal(t, tt.wantCode, rec.Code)
			assert.Equal(t, tt.wantBody, rec.Body.String())
			if tt.err != nil {
				return
			}
			assert.Equal(t, "w1", svc.id)
			require.NotNil(t, svc.lastEventID)
			assert.Equal(t, "7", *svc.lastEventID)
			require.NotNil(t, svc.tail)
			assert.Equal(t, int32(5), *svc.tail)
		})
	}
}
