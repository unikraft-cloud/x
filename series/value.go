// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package series

import (
	"fmt"
	"math"
	"reflect"
	"time"
)

// Value is one value of a series.
type Value struct {
	V float64
	// Text is set for a value that is not a number, such as an enum.
	Text string
	// Bool marks a true or false value. V is then 0 or 1.
	Bool bool
	Unit Unit
}

// Point is a value at a time. A point without OK is a gap, not a zero.
type Point struct {
	T time.Time
	Value
	OK bool
}

// Quantity is a value that has a unit, such as a size in bytes. It returns
// false when it has no value. Implement it on the value, not on a pointer.
type Quantity interface {
	Quantity() (float64, Unit, bool)
}

// ValueOf converts a Go value. It returns false for nil and for a value that
// is not set, such as an empty string.
func ValueOf(v any) (Value, bool, error) {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return Value{}, false, nil
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return Value{}, false, nil
	}

	switch x := rv.Interface().(type) {
	case Quantity:
		n, unit, ok := x.Quantity()
		return Value{V: n, Unit: unit}, ok && finite(n), nil
	case time.Duration:
		return Value{V: x.Seconds(), Unit: Unit{Base: Seconds}}, true, nil
	}

	switch rv.Kind() {
	case reflect.Bool:
		if rv.Bool() {
			return Value{V: 1, Bool: true}, true, nil
		}
		return Value{Bool: true}, true, nil
	case reflect.String:
		return Value{Text: rv.String()}, rv.String() != "", nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if s, ok := rv.Interface().(fmt.Stringer); ok {
			return Value{Text: s.String()}, s.String() != "", nil
		}
		return Value{V: float64(rv.Int())}, true, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if s, ok := rv.Interface().(fmt.Stringer); ok {
			return Value{Text: s.String()}, s.String() != "", nil
		}
		return Value{V: float64(rv.Uint())}, true, nil
	case reflect.Float32, reflect.Float64:
		return Value{V: rv.Float()}, finite(rv.Float()), nil
	}
	if s, ok := rv.Interface().(fmt.Stringer); ok {
		return Value{Text: s.String()}, s.String() != "", nil
	}
	return Value{}, false, fmt.Errorf("%s is not a number or text", rv.Type())
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
