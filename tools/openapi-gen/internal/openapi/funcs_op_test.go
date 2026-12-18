// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package openapi

import (
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
)

func TestJSONContentType(t *testing.T) {
	cases := []struct {
		name    string
		types   []string
		want    string
		wantKey string
	}{
		{"none", nil, "", ""},
		{"json", []string{"application/json"}, "application/json", "application/json"},
		{"json with params", []string{"application/json; charset=utf-8"}, "application/json; charset=utf-8", "application/json; charset=utf-8"},
		{"merge patch", []string{"application/merge-patch+json"}, "application/merge-patch+json", "application/merge-patch+json"},
		{"json preferred", []string{"application/merge-patch+json", "application/json"}, "application/json", "application/json"},
		{"first +json", []string{"application/problem+json", "application/merge-patch+json"}, "application/merge-patch+json", "application/merge-patch+json"},
		{"not json", []string{"application/octet-stream", "text/event-stream"}, "", ""},
		{"json-ish", []string{"application/jsonl", "application/json+zip"}, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content := openapi3.Content{}
			for _, ct := range tc.types {
				content[ct] = &openapi3.MediaType{Example: ct}
			}
			assert.Equal(t, tc.want, jsonContentType(content))
			if tc.wantKey == "" {
				assert.Nil(t, jsonMedia(content))
			} else {
				assert.Same(t, content[tc.wantKey], jsonMedia(content))
			}
		})
	}
}

func TestResponseJSONMedia(t *testing.T) {
	response := func(ct string) *openapi3.Response {
		return &openapi3.Response{Content: openapi3.Content{ct: &openapi3.MediaType{Example: ct}}}
	}
	ok := response("application/vnd.thing+json")
	def := response("application/merge-patch+json")
	problem := response("application/problem+json")
	notFound := response("application/json")

	assert.Same(t, ok.Content["application/vnd.thing+json"], responseJSONMedia("200", ok))
	assert.Same(t, def.Content["application/merge-patch+json"], responseJSONMedia("default", def))
	assert.Nil(t, responseJSONMedia("404", problem))
	assert.Same(t, notFound.Content["application/json"], responseJSONMedia("410", notFound))
}

func TestResponseRawContentType(t *testing.T) {
	response := func(types ...string) *openapi3.ResponseRef {
		content := openapi3.Content{}
		for _, ct := range types {
			content[ct] = &openapi3.MediaType{}
		}
		return &openapi3.ResponseRef{Value: &openapi3.Response{Content: content}}
	}
	envelope := response("application/json")
	cases := []struct {
		name      string
		responses map[string]*openapi3.ResponseRef
		want      string
	}{
		{"no responses", nil, ""},
		{"json", map[string]*openapi3.ResponseRef{"200": envelope, "default": envelope}, ""},
		{"+json", map[string]*openapi3.ResponseRef{"200": response("application/merge-patch+json")}, ""},
		{"event stream", map[string]*openapi3.ResponseRef{"default": response("text/event-stream")}, ""},
		{"image with json default", map[string]*openapi3.ResponseRef{"200": response("image/png"), "default": envelope}, "image/png"},
		{"first 2xx", map[string]*openapi3.ResponseRef{"201": response("image/jpeg"), "202": envelope, "default": envelope}, "image/jpeg"},
		{"default only", map[string]*openapi3.ResponseRef{"default": response("application/octet-stream")}, "application/octet-stream"},
		{"error only raw", map[string]*openapi3.ResponseRef{"200": envelope, "404": response("text/plain")}, ""},
		{"json or text", map[string]*openapi3.ResponseRef{"200": response("application/json", "text/plain")}, ""},
		{"two raw types", map[string]*openapi3.ResponseRef{"200": response("image/png", "image/jpeg")}, ""},
		{"no content", map[string]*openapi3.ResponseRef{"204": response(), "default": envelope}, ""},
		{"params kept", map[string]*openapi3.ResponseRef{"200": response("text/plain; charset=utf-8")}, "text/plain; charset=utf-8"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			op := &openapi3.Operation{}
			if tc.responses != nil {
				op.Responses = openapi3.NewResponses()
				for code, ref := range tc.responses {
					op.Responses.Set(code, ref)
				}
			}
			assert.Equal(t, tc.want, responseRawContentType(op))
		})
	}
	assert.Empty(t, responseRawContentType(nil))
}

func TestSuccessResponseRef(t *testing.T) {
	t.Parallel()

	ok := &openapi3.ResponseRef{Value: &openapi3.Response{}}
	created := &openapi3.ResponseRef{Value: &openapi3.Response{}}
	accepted := &openapi3.ResponseRef{Value: &openapi3.Response{}}
	fallback := &openapi3.ResponseRef{Value: &openapi3.Response{}}
	problem := &openapi3.ResponseRef{Value: &openapi3.Response{}}
	cases := []struct {
		name      string
		responses map[string]*openapi3.ResponseRef
		want      *openapi3.ResponseRef
	}{
		{"200 before default", map[string]*openapi3.ResponseRef{"200": ok, "default": fallback}, ok},
		{"201 before default", map[string]*openapi3.ResponseRef{"201": created, "default": fallback}, created},
		{"202 only", map[string]*openapi3.ResponseRef{"202": accepted, "4XX": problem}, accepted},
		{"lowest 2xx", map[string]*openapi3.ResponseRef{"202": accepted, "201": created}, created},
		{"default only", map[string]*openapi3.ResponseRef{"default": fallback}, fallback},
		{"errors only", map[string]*openapi3.ResponseRef{"4XX": problem}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			op := &openapi3.Operation{Responses: &openapi3.Responses{}}
			for code, ref := range tc.responses {
				op.Responses.Set(code, ref)
			}
			assert.Same(t, tc.want, successResponseRef(op))
		})
	}
	assert.Nil(t, successResponseRef(nil))
}
