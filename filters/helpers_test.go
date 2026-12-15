// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package filters

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRequired(t *testing.T) {
	for _, tc := range []struct {
		name    string
		filters []string
		want    []string
	}{
		{"none", nil, nil},
		{"all", []string{"tags.*==a,name==x,tags.*==b"}, []string{"a", "b"}},
		{"any", []string{"tags.*==a,tags.*==b", "tags.*==b,tags.*==c"}, []string{"b"}},
		{"any without key", []string{"tags.*==a", "name==x"}, nil},
		{"not equal", []string{"tags.*!=a"}, nil},
		{"regexp", []string{"tags.*~=a"}, nil},
		{"other key", []string{"labels.*==a"}, nil},
		{"sub-field", []string{"tags.*.name==a"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := ParseAll(tc.filters...)
			require.NoError(t, err)
			require.ElementsMatch(t, tc.want, Required(f, "tags"))
		})
	}
}
