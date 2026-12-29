// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package series

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Lookup returns the value of a field path. False means no value.
type Lookup func(path []string) (Value, bool, error)

// Expr is arithmetic on field paths and numbers, with rate, derivative, avg,
// or and percent. A "-" between two letters is part of a name: write a - b.
type Expr struct {
	root  node
	slots int
}

// Parse parses an expression.
func Parse(s string) (*Expr, error) {
	p := parser{src: s}
	if err := p.lex(); err != nil {
		return nil, err
	}
	root, err := p.expr()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tokEnd {
		return nil, t.unexpected()
	}
	return &Expr{root: root, slots: p.slots}, nil
}

// String returns the expression in a canonical form.
func (e *Expr) String() string {
	var sb strings.Builder
	e.root.write(&sb)
	return sb.String()
}

// Paths returns the field paths that the expression reads, each one time.
func (e *Expr) Paths() [][]string {
	var paths [][]string
	e.root.walk(func(n node) {
		if p, ok := n.(*pathNode); ok && !slices.ContainsFunc(paths, func(q []string) bool { return slices.Equal(p.path, q) }) {
			paths = append(paths, p.path)
		}
	})
	return paths
}

// Warmup returns how many samples come before the first value.
func (e *Expr) Warmup() int {
	return e.root.warmup()
}

// Eval returns a new state for one series of the expression.
func (e *Expr) Eval() *Eval {
	return &Eval{expr: e, slots: make([]slot, e.slots)}
}

// Eval evaluates an expression sample after sample. Functions such as rate
// keep their state in it.
type Eval struct {
	expr  *Expr
	slots []slot
}

// slot is the state of one rate, derivative, avg or or call.
type slot struct {
	rate   Rate
	window []Point
	// unit is the last unit of an arm of or that is not a number.
	unit    Unit
	hasUnit bool
	// free tells that or gave a number without a known unit.
	free bool
}

// Next evaluates the expression for the sample at t. False means no value,
// which is drawn as a gap.
func (ev *Eval) Next(t time.Time, lookup Lookup) (Value, bool, error) {
	v, ok, err := ev.expr.root.eval(ev, t, lookup)
	if err != nil || !ok || v.Text != "" {
		return v, ok, err
	}
	return v, finite(v.V), nil
}

type node interface {
	eval(ev *Eval, t time.Time, lookup Lookup) (Value, bool, error)
	write(sb *strings.Builder)
	prec() int
	walk(fn func(node))
	warmup() int
	// free tells that the last value has no unit of its own and takes the
	// unit of the other operand.
	free(ev *Eval) bool
}

const (
	precSum = iota + 1
	precProduct
	precUnary
	precPrimary
)

type numNode struct{ v float64 }

func (n *numNode) eval(*Eval, time.Time, Lookup) (Value, bool, error) {
	return Value{V: n.v}, true, nil
}

func (n *numNode) write(sb *strings.Builder) {
	sb.WriteString(strconv.FormatFloat(n.v, 'f', -1, 64))
}

func (n *numNode) prec() int          { return precPrimary }
func (n *numNode) walk(fn func(node)) { fn(n) }
func (n *numNode) warmup() int        { return 0 }
func (n *numNode) free(*Eval) bool    { return true }

type pathNode struct{ path []string }

func (n *pathNode) eval(_ *Eval, _ time.Time, lookup Lookup) (Value, bool, error) {
	return lookup(n.path)
}

func (n *pathNode) write(sb *strings.Builder) {
	sb.WriteString(strings.Join(n.path, "."))
}

func (n *pathNode) prec() int          { return precPrimary }
func (n *pathNode) walk(fn func(node)) { fn(n) }
func (n *pathNode) warmup() int        { return 0 }
func (n *pathNode) free(*Eval) bool    { return false }

type negNode struct{ x node }

func (n *negNode) eval(ev *Eval, t time.Time, lookup Lookup) (Value, bool, error) {
	v, ok, err := number(n.x, ev, t, lookup)
	return Value{V: -v.V, Unit: v.Unit}, ok, err
}

func (n *negNode) write(sb *strings.Builder) {
	sb.WriteString("-")
	writeChild(sb, n.x, precUnary)
}

func (n *negNode) prec() int          { return precUnary }
func (n *negNode) walk(fn func(node)) { fn(n); n.x.walk(fn) }
func (n *negNode) warmup() int        { return n.x.warmup() }
func (n *negNode) free(ev *Eval) bool { return n.x.free(ev) }

type binNode struct {
	op   byte
	l, r node
}

func (n *binNode) eval(ev *Eval, t time.Time, lookup Lookup) (Value, bool, error) {
	// Both sides are evaluated, so that the state of their functions stays
	// current.
	l, lok, lerr := number(n.l, ev, t, lookup)
	r, rok, rerr := number(n.r, ev, t, lookup)
	if err := errors.Join(lerr, rerr); err != nil {
		return Value{}, false, err
	}
	if !lok || !rok {
		return Value{}, false, nil
	}
	if n.op == '*' || n.op == '/' {
		for _, side := range []node{n.l, n.r} {
			if side.free(ev) && readsField(side) {
				return Value{}, false, nil
			}
		}
	}
	unit, err := n.unit(ev, l.Unit, r.Unit)
	if err != nil {
		return Value{}, false, err
	}
	switch n.op {
	case '+':
		return Value{V: l.V + r.V, Unit: unit}, true, nil
	case '-':
		return Value{V: l.V - r.V, Unit: unit}, true, nil
	case '*':
		return Value{V: l.V * r.V, Unit: unit}, true, nil
	}
	if r.V == 0 {
		return Value{}, false, nil
	}
	return Value{V: l.V / r.V, Unit: unit}, true, nil
}

// unit returns the unit of the result. A number takes the unit of the other
// operand, but a number that is divided is a count.
func (n *binNode) unit(ev *Eval, l, r Unit) (Unit, error) {
	count, ratio := Unit{}, Unit{Base: Ratio}
	switch {
	case n.op != '/' && n.l.free(ev):
		return r, nil
	case n.r.free(ev):
		return l, nil
	}
	switch n.op {
	case '+', '-':
		if l == r {
			return l, nil
		}
		return Unit{}, fmt.Errorf("units differ: %s and %s", l, r)
	case '*':
		switch {
		case l == ratio:
			return r, nil
		case r == ratio, r == count:
			return l, nil
		case l == count:
			return r, nil
		}
		return Unit{}, fmt.Errorf("cannot multiply %s by %s", l, r)
	}
	switch {
	case l == r:
		return count, nil
	case r == count:
		return l, nil
	case r == Unit{Base: Seconds} && l.Base != Seconds && !l.PerSecond:
		return Unit{Base: l.Base, PerSecond: true}, nil
	}
	return Unit{}, fmt.Errorf("cannot divide %s by %s", l, r)
}

func (n *binNode) write(sb *strings.Builder) {
	writeChild(sb, n.l, n.prec())
	sb.WriteString(" " + string(n.op) + " ")
	// A right operand of the same precedence keeps its parentheses, as in
	// a - (b - c).
	writeChild(sb, n.r, n.prec()+1)
}

func (n *binNode) prec() int {
	if n.op == '+' || n.op == '-' {
		return precSum
	}
	return precProduct
}

func (n *binNode) walk(fn func(node)) { fn(n); n.l.walk(fn); n.r.walk(fn) }
func (n *binNode) warmup() int        { return max(n.l.warmup(), n.r.warmup()) }
func (n *binNode) free(ev *Eval) bool { return n.l.free(ev) && n.r.free(ev) }

type callNode struct {
	fn   string
	args []node
	// slot is the index of the state of a rate, derivative, avg or or call.
	slot int
	// window is the sample count of avg.
	window int
}

// The functions of an expression.
const (
	fnRate       = "rate"
	fnDerivative = "derivative"
	fnAvg        = "avg"
	fnOr         = "or"
	fnPercent    = "percent"
)

func (n *callNode) eval(ev *Eval, t time.Time, lookup Lookup) (Value, bool, error) {
	if n.fn == fnOr {
		s := &ev.slots[n.slot]
		var v Value
		var ok, free, hasUnit bool
		var unit Unit
		var errs []error
		for _, arg := range n.args {
			a, aok, err := arg.eval(ev, t, lookup)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			afree := arg.free(ev)
			if aok && !afree {
				if hasUnit && a.Unit != unit {
					errs = append(errs, fmt.Errorf("units differ: %s and %s", unit, a.Unit))
				}
				unit, hasUnit = a.Unit, true
			}
			if aok && !ok {
				v, ok, free = a, true, afree
			}
		}
		if err := errors.Join(errs...); err != nil {
			return Value{}, false, err
		}
		if hasUnit {
			s.unit, s.hasUnit = unit, true
		}
		// A number takes the unit of the field that it stands in for. Before
		// the field has a value, it takes the unit of the other operand.
		s.free = ok && free && !s.hasUnit
		if ok && free && s.hasUnit {
			v.Unit = s.unit
		}
		return v, ok, nil
	}

	x, ok, err := number(n.args[0], ev, t, lookup)
	if err != nil {
		return Value{}, false, err
	}
	if n.fn == fnPercent {
		if ok && x.Unit != (Unit{}) && x.Unit.Base != Ratio {
			return Value{}, false, fmt.Errorf("percent of %s", x.Unit)
		}
		return Value{V: x.V, Unit: Unit{Base: Ratio}}, ok, nil
	}
	s := &ev.slots[n.slot]
	if n.fn == fnAvg {
		s.window = append(s.window, Point{T: t, Value: x, OK: ok})
		s.window = s.window[max(0, len(s.window)-n.window):]
		var sum float64
		var count int
		var unit Unit
		for _, p := range s.window {
			if p.OK {
				sum, unit = sum+p.V, p.Unit
				count++
			}
		}
		if count == 0 {
			return Value{}, false, nil
		}
		return Value{V: sum / float64(count), Unit: unit}, true, nil
	}

	if !ok {
		return Value{}, false, nil
	}
	if x.Unit.PerSecond {
		return Value{}, false, fmt.Errorf("%s of a rate", n.fn)
	}
	unit := Unit{Base: x.Unit.Base, PerSecond: true}
	if x.Unit.Base == Seconds {
		// Seconds per second is a plain number, such as the busy vCPUs.
		unit = Unit{}
	}
	v, ok := s.rate.add(t, x.V, n.fn == fnDerivative)
	return Value{V: v, Unit: unit}, ok, nil
}

func (n *callNode) write(sb *strings.Builder) {
	sb.WriteString(n.fn + "(")
	for i, a := range n.args {
		if i > 0 {
			sb.WriteString(", ")
		}
		a.write(sb)
	}
	sb.WriteString(")")
}

func (n *callNode) prec() int { return precPrimary }

func (n *callNode) walk(fn func(node)) {
	fn(n)
	for _, a := range n.args {
		a.walk(fn)
	}
}

func (n *callNode) warmup() int {
	switch n.fn {
	case fnRate, fnDerivative:
		return 1 + n.args[0].warmup()
	case fnOr:
		w := n.args[0].warmup()
		for _, a := range n.args[1:] {
			w = min(w, a.warmup())
		}
		return w
	}
	return n.args[0].warmup()
}

func (n *callNode) free(ev *Eval) bool {
	return n.fn == fnOr && ev.slots[n.slot].free
}

// number evaluates a node whose value must be a number.
func number(n node, ev *Eval, t time.Time, lookup Lookup) (Value, bool, error) {
	v, ok, err := n.eval(ev, t, lookup)
	if err == nil && ok && v.Text != "" {
		var sb strings.Builder
		n.write(&sb)
		return Value{}, false, fmt.Errorf("%s is not a number", sb.String())
	}
	v.Bool = false
	return v, ok, err
}

// readsField tells that n reads a field path.
func readsField(n node) bool {
	var found bool
	n.walk(func(c node) {
		_, ok := c.(*pathNode)
		found = found || ok
	})
	return found
}

// writeChild writes n, in parentheses when it binds weaker than prec.
func writeChild(sb *strings.Builder, n node, prec int) {
	if n.prec() >= prec {
		n.write(sb)
		return
	}
	sb.WriteString("(")
	n.write(sb)
	sb.WriteString(")")
}

type tokKind int

const (
	tokEnd tokKind = iota
	tokNumber
	tokName
	tokOp
)

type token struct {
	kind tokKind
	text string
	// col is the column of the token, from 1.
	col int
}

func (t token) unexpected() error {
	if t.kind == tokEnd {
		return fmt.Errorf("unexpected end at column %d", t.col)
	}
	return fmt.Errorf("unexpected %q at column %d", t.text, t.col)
}

type parser struct {
	src   string
	toks  []token
	pos   int
	slots int
}

func isNameChar(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// lex splits the source into tokens. A name holds its dots and inner dashes.
func (p *parser) lex() error {
	s := p.src
	for i := 0; i < len(s); {
		c := s[i]
		start := i
		switch {
		case strings.IndexByte(" \t\r\n", c) >= 0:
			i++
			continue
		case isDigit(c):
			for i < len(s) && isDigit(s[i]) {
				i++
			}
			if i+1 < len(s) && s[i] == '.' && isDigit(s[i+1]) {
				i++
				for i < len(s) && isDigit(s[i]) {
					i++
				}
			}
			p.toks = append(p.toks, token{tokNumber, s[start:i], start + 1})
		case isNameChar(c):
			for i < len(s) {
				switch {
				case isNameChar(s[i]):
					i++
					continue
				case s[i] == '-' && i+1 < len(s) && isNameChar(s[i+1]):
					i++
					continue
				case s[i] == '.' && i+1 < len(s) && isNameChar(s[i+1]):
					i++
					continue
				}
				break
			}
			p.toks = append(p.toks, token{tokName, s[start:i], start + 1})
		case strings.IndexByte("+-*/(),", c) >= 0:
			i++
			p.toks = append(p.toks, token{tokOp, s[start:i], start + 1})
		default:
			return fmt.Errorf("unexpected %q at column %d", string(c), start+1)
		}
	}
	p.toks = append(p.toks, token{kind: tokEnd, col: len(s) + 1})
	return nil
}

func (p *parser) peek() token {
	return p.toks[p.pos]
}

func (p *parser) next() token {
	t := p.toks[p.pos]
	if t.kind != tokEnd {
		p.pos++
	}
	return t
}

// accept consumes the operator op if it comes next.
func (p *parser) accept(op string) bool {
	if t := p.peek(); t.kind == tokOp && t.text == op {
		p.pos++
		return true
	}
	return false
}

func (p *parser) expr() (node, error) {
	return p.binary(precSum)
}

// binary parses operators of prec and above, left to right.
func (p *parser) binary(prec int) (node, error) {
	operand := p.unary
	ops := "+-"
	if prec == precProduct {
		ops = "*/"
	} else {
		operand = func() (node, error) { return p.binary(precProduct) }
	}
	l, err := operand()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tokOp || len(t.text) != 1 || !strings.Contains(ops, t.text) {
			return l, nil
		}
		p.pos++
		r, err := operand()
		if err != nil {
			return nil, err
		}
		l = &binNode{op: t.text[0], l: l, r: r}
	}
}

func (p *parser) unary() (node, error) {
	if p.accept("-") {
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &negNode{x: x}, nil
	}
	return p.primary()
}

func (p *parser) primary() (node, error) {
	t := p.next()
	switch {
	case t.kind == tokNumber:
		v, err := strconv.ParseFloat(t.text, 64)
		if err != nil {
			return nil, t.unexpected()
		}
		return &numNode{v: v}, nil
	case t.kind == tokName && p.accept("("):
		return p.call(t)
	case t.kind == tokName:
		return &pathNode{path: strings.Split(t.text, ".")}, nil
	case t.kind == tokOp && t.text == "(":
		x, err := p.expr()
		if err != nil {
			return nil, err
		}
		if !p.accept(")") {
			return nil, p.peek().unexpected()
		}
		return x, nil
	}
	return nil, t.unexpected()
}

// call parses the arguments of a function, after its "(".
func (p *parser) call(name token) (node, error) {
	n := &callNode{fn: name.text}
	want := 1
	switch n.fn {
	case fnRate, fnDerivative, fnPercent:
	case fnAvg, fnOr:
		want = 2
	default:
		return nil, fmt.Errorf("unknown function %q", n.fn)
	}
	for {
		arg, err := p.expr()
		if err != nil {
			return nil, err
		}
		n.args = append(n.args, arg)
		if p.accept(")") {
			break
		}
		if !p.accept(",") {
			return nil, p.peek().unexpected()
		}
	}
	switch {
	case n.fn == fnOr && len(n.args) < want:
		return nil, errors.New("or takes 2 or more arguments")
	case n.fn != fnOr && len(n.args) != want:
		noun := "arguments"
		if want == 1 {
			noun = "argument"
		}
		return nil, fmt.Errorf("%s takes %d %s", n.fn, want, noun)
	}
	if n.fn == fnAvg {
		w, ok := n.args[1].(*numNode)
		if !ok || w.v < 1 || w.v != math.Trunc(w.v) {
			return nil, errors.New("avg needs a whole number above 0 as its second argument")
		}
		n.window = int(w.v)
	}
	if n.fn == fnRate || n.fn == fnDerivative {
		var numberArm bool
		n.args[0].walk(func(c node) {
			if o, ok := c.(*callNode); ok && o.fn == fnOr {
				numberArm = numberArm || slices.ContainsFunc(o.args, func(a node) bool { return !readsField(a) })
			}
		})
		if numberArm {
			return nil, fmt.Errorf("%s of an or with a number uses the number as a sample: write or(%s(x), 0)", n.fn, n.fn)
		}
	}
	if n.fn != fnPercent {
		n.slot = p.slots
		p.slots++
	}
	return n, nil
}
