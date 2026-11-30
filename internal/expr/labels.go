package expr

import (
	"slices"
	"strconv"
	"strings"

	"cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/types"
)

// boundedAttributes are the string attributes whose values clients do not
// choose: tessera, a database or the configuration fixes the list of their
// values, such as the codes of the countries or the names of the rules.
var boundedAttributes = []string{
	"decision.action", "decision.reason", "decision.rule",
	"geo.continent.code", "geo.continent.name", "geo.country.code", "geo.country.name", "geo.timezone",
	"request.scheme",
	"ua.bot.name", "ua.browser.name", "ua.device", "ua.os.name",
}

// chosenAttributes are the attributes whose values clients choose, by what
// they send or by the address they send it from: a value that carries one of
// them takes as many values as clients send. A read inside one of the
// groupedAttributes is named after the group.
var chosenAttributes = []string{
	"asn.number", "asn.organization", "client.ip",
	"geo.city", "geo.location", "geo.postal_code", "geo.subdivisions",
	"request.headers", "request.host", "request.id", "request.method", "request.path",
	"ua.browser.major", "ua.browser.minor", "ua.browser.version", "ua.os.major", "ua.os.minor", "ua.os.version",
}

// groupedAttributes are the attributes whose reads the warning names as a
// whole: a header, whose name is configured text, a subdivision and its
// fields, and a coordinate.
var groupedAttributes = []string{"request.headers", "geo.subdivisions", "geo.location"}

// pathVariables are the variables whose attributes a path starts from, with
// their types, which tell them from iteration variables of the same names.
var pathVariables = map[string]*types.Type{
	"request":  requestType,
	"client":   clientType,
	"geo":      geoType,
	"asn":      asnType,
	"ua":       userAgentType,
	"decision": decisionType,
}

// labels analyzes the value of the label of a custom metric, a checked
// expression whose result is a string.
type labels struct {
	a *ast.AST
}

// clientChosen returns the attribute whose values clients choose that the
// value of a, the expression of the label of a custom metric, can carry, or
// "". It recognizes the value of:
//   - a string literal, which is bounded;
//   - an attribute: bounded, among boundedAttributes, or chosen by clients,
//     among chosenAttributes, unless a condition around it restricts it, as
//     below;
//   - c ? x : y, bounded when x and y are, carrying what x or y carries, the
//     first in the text; the condition c bounds in x the attributes that it
//     holds to a finite list of values when it is true, and in y those that
//     it holds to one when it is false (see guards);
//   - x + y, as c ? x : y;
//   - string(x), bounded when x is a bool, and otherwise the value of x.
//
// Anything else is neither bounded nor chosen: a value that the analysis does
// not recognize gives no warning.
func clientChosen(a *ast.AST) string {
	l := &labels{a: a}
	_, chosen := l.value(a.Expr(), nil)
	return chosen
}

// value returns whether e takes a bounded number of values, and the attribute
// whose values clients choose that it carries, or "". guarded are the paths
// of the attributes that a condition around e bounds.
func (l *labels) value(e ast.Expr, guarded []string) (bounded bool, chosen string) {
	if e.Kind() == ast.LiteralKind {
		return true, ""
	}
	if p := l.path(e); p != "" {
		name := attributeName(p)
		switch {
		case slices.Contains(guarded, p), slices.Contains(boundedAttributes, name):
			return true, ""
		case slices.Contains(chosenAttributes, name):
			return false, name
		}
		return false, ""
	}
	if e.Kind() != ast.CallKind {
		return false, ""
	}
	call, args := e.AsCall(), e.AsCall().Args()
	switch {
	case call.FunctionName() == "_?_:_" && len(args) == 3:
		whenTrue, whenFalse := l.guards(args[0])
		return l.either(args[1], args[2], append(slices.Clone(guarded), whenTrue...), append(slices.Clone(guarded), whenFalse...))
	case call.FunctionName() == "_+_" && len(args) == 2:
		return l.either(args[0], args[1], guarded, guarded)
	case call.FunctionName() == "string" && !call.IsMemberFunction() && len(args) == 1:
		if l.a.GetType(args[0].ID()).IsExactType(types.BoolType) {
			return true, ""
		}
		return l.value(args[0], guarded)
	}
	return false, ""
}

// either returns the value of an expression that is x or y, or both joined:
// bounded when both are, carrying what the first of them carries.
func (l *labels) either(x, y ast.Expr, xGuarded, yGuarded []string) (bool, string) {
	xBounded, xChosen := l.value(x, xGuarded)
	yBounded, yChosen := l.value(y, yGuarded)
	switch {
	case xChosen != "":
		return false, xChosen
	case yChosen != "":
		return false, yChosen
	}
	return xBounded && yBounded, ""
}

// guards returns the paths of the attributes that the condition c holds to a
// finite list of values when it is true, and when it is false:
//   - contains on a set of type string or asn, in a list of literals and ==
//     a literal bound their attribute when they are true, != a literal when
//     it is false; contains on a set of networks or of areas bounds nothing,
//     since a network or an area holds countless values;
//   - ! swaps the two;
//   - && is true when both sides are: it bounds what either side bounds when
//     true, and, when false, what both sides bound when false;
//   - || is false when both sides are: it bounds what either side bounds
//     when false, and, when true, what both sides bound when true.
func (l *labels) guards(c ast.Expr) (whenTrue, whenFalse []string) {
	if c.Kind() != ast.CallKind {
		return nil, nil
	}
	call, args := c.AsCall(), c.AsCall().Args()
	bound := func(e ast.Expr) []string {
		if p := l.path(e); p != "" && !strings.Contains(p, "[*]") {
			return []string{p}
		}
		return nil
	}
	switch {
	case call.FunctionName() == "!_" && len(args) == 1:
		t, f := l.guards(args[0])
		return f, t
	case call.FunctionName() == "_&&_" && len(args) == 2:
		t1, f1 := l.guards(args[0])
		t2, f2 := l.guards(args[1])
		return append(t1, t2...), both(f1, f2)
	case call.FunctionName() == "_||_" && len(args) == 2:
		t1, f1 := l.guards(args[0])
		t2, f2 := l.guards(args[1])
		return both(t1, t2), append(f1, f2...)
	case call.FunctionName() == "contains" && call.IsMemberFunction() && len(args) == 1 && l.finiteSet(call.Target()):
		return bound(args[0]), nil
	case call.FunctionName() == "@in" && len(args) == 2 && args[1].Kind() == ast.ListKind && literals(args[1].AsList().Elements()):
		return bound(args[0]), nil
	case call.FunctionName() == "_==_" && len(args) == 2 && args[1].Kind() == ast.LiteralKind:
		return bound(args[0]), nil
	case call.FunctionName() == "_==_" && len(args) == 2 && args[0].Kind() == ast.LiteralKind:
		return bound(args[1]), nil
	case call.FunctionName() == "_!=_" && len(args) == 2 && args[1].Kind() == ast.LiteralKind:
		return nil, bound(args[0])
	case call.FunctionName() == "_!=_" && len(args) == 2 && args[0].Kind() == ast.LiteralKind:
		return nil, bound(args[1])
	}
	return nil, nil
}

// both returns the paths that are in a and in b.
func both(a, b []string) []string {
	var out []string
	for _, p := range a {
		if slices.Contains(b, p) {
			out = append(out, p)
		}
	}
	return out
}

// finiteSet reports whether e is a set whose values are a finite list of
// values of its argument: sets.<name>, of type string or asn. A set of type
// cidr or area holds networks or areas, each of countless addresses or
// points.
func (l *labels) finiteSet(e ast.Expr) bool {
	if e.Kind() != ast.SelectKind {
		return false
	}
	op := e.AsSelect().Operand()
	if op.Kind() != ast.IdentKind || op.AsIdent() != "sets" || !l.a.GetType(op.ID()).IsExactType(setsType) {
		return false
	}
	t := l.a.GetType(e.ID())
	return t.IsExactType(stringSetType) || t.IsExactType(asnSetType)
}

// literals reports whether every expression of items is a literal.
func literals(items []ast.Expr) bool {
	for _, item := range items {
		if item.Kind() != ast.LiteralKind {
			return false
		}
	}
	return true
}

// path returns the attribute that e reads, written from its variable, such as
// request.host, geo.country.code, request.headers["x-tag"] for a header, by
// index or by field, or geo.subdivisions[0].code, with [*] for an index or a
// key that is not a literal; "" when e reads no attribute, as a test with
// has() or an iteration variable do.
func (l *labels) path(e ast.Expr) string {
	switch e.Kind() {
	case ast.IdentKind:
		if t, ok := pathVariables[e.AsIdent()]; ok && l.a.GetType(e.ID()).IsExactType(t) {
			return e.AsIdent()
		}
	case ast.SelectKind:
		sel := e.AsSelect()
		if sel.IsTestOnly() {
			return ""
		}
		base := l.path(sel.Operand())
		switch {
		case base == "":
			return ""
		case base == "request.headers":
			return base + "[" + strconv.Quote(sel.FieldName()) + "]"
		}
		return base + "." + sel.FieldName()
	case ast.CallKind:
		call, args := e.AsCall(), e.AsCall().Args()
		if call.FunctionName() != "_[_]" || len(args) != 2 {
			return ""
		}
		base := l.path(args[0])
		if _, variable := pathVariables[base]; base == "" || variable {
			return ""
		}
		key := "*"
		if args[1].Kind() == ast.LiteralKind {
			switch v := args[1].AsLiteral().(type) {
			case types.String:
				key = strconv.Quote(string(v))
			case types.Int:
				key = strconv.FormatInt(int64(v), 10)
			}
		}
		return base + "[" + key + "]"
	}
	return ""
}

// attributeName returns the name of the attribute of path in a warning: the
// attribute itself, or the group of groupedAttributes that holds it.
func attributeName(path string) string {
	for _, g := range groupedAttributes {
		if path == g || strings.HasPrefix(path, g+".") || strings.HasPrefix(path, g+"[") {
			return g
		}
	}
	return path
}
