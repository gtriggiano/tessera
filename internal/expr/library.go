package expr

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"regexp/syntax"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/common/functions"
	"cel.dev/cel-go/common/overloads"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/interpreter"

	"github.com/gtriggiano/tessera/internal/enrichment"
	"github.com/gtriggiano/tessera/internal/sets"
)

// The overload IDs of tessera's functions. The decorators find the calls of
// inCidr and of contains on an area set by their IDs.
const (
	overloadIPInCidr          = "tessera_ip_in_cidr_string"
	overloadIPFamily          = "tessera_ip_family"
	overloadIPToString        = "tessera_ip_to_string"
	overloadCIDRSetContains   = "tessera_cidr_set_contains_ip"
	overloadASNSetContains    = "tessera_asn_set_contains_int"
	overloadStringSetContains = "tessera_string_set_contains_string"
	overloadAreaSetContains   = "tessera_area_set_contains_point"
)

// setContainsOverloads are the overloads of contains on a set. Each costs
// one unit, whatever the size of the set: a lookup in a copy does not grow
// with it the way a scan does.
var setContainsOverloads = []string{overloadCIDRSetContains, overloadASNSetContains, overloadStringSetContains, overloadAreaSetContains}

// Panic is a panic that tessera recovered while it evaluated a condition.
type Panic struct {
	// Rule is the rule whose condition was evaluated, as Input.SetRule
	// named it.
	Rule string
	// Value is the value passed to panic.
	Value any
	// Stack is the stack of the goroutine where the panic was recovered, or
	// nil when cel-go recovered it first.
	Stack []byte
}

func (p *Panic) Error() string { return fmt.Sprintf("panic: %v", p.Value) }

// library holds tessera's functions, the validators of their arguments, the
// decorator that parses the network of inCidr in advance, and the guards
// that turn a panic into an error. It holds no mutable state.
type library struct {
	onPanic      func(*Panic)
	parseNetwork func(string) (netip.Prefix, error)
	// sets are the declared sets: the fields of the variable sets.
	sets []sets.Declaration
	// databases are the kinds of the configured databases: geo and asn can
	// be read only when theirs is configured.
	databases []enrichment.Kind
	// userAgent: ua can be read, because the analysis of the user-agent
	// header is configured.
	userAgent bool
	// secrets are the names of the secret headers, in lowercase.
	secrets []string
}

// The errors of an invalid network. They never repeat the configured value.
var (
	errNetworkSyntax   = errors.New("the network must be an address and a prefix length, such as 192.0.2.0/24 or 2001:db8::/32")
	errNetworkHostBits = errors.New("the network has bits set after the prefix length: write its first address, such as 192.0.2.0/24")
	errNetworkMapped   = errors.New("write an IPv4 network in IPv4 notation, not as an IPv4-mapped IPv6 network")
	errNetworkLiteral  = errors.New("the argument of inCidr must be a string literal")
)

// parseNetwork parses the network argument of inCidr.
func parseNetwork(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, errNetworkSyntax
	}
	if p.Addr().Is4In6() {
		return netip.Prefix{}, errNetworkMapped
	}
	if p != p.Masked() {
		return netip.Prefix{}, errNetworkHostBits
	}
	return p, nil
}

func (l *library) envOptions() []cel.EnvOption {
	return []cel.EnvOption{
		cel.Function("inCidr",
			cel.MemberOverload(overloadIPInCidr, []*cel.Type{ipType, cel.StringType}, cel.BoolType,
				cel.BinaryBinding(l.binary(l.ipInCidrUnprepared)))),
		cel.Function("family",
			cel.MemberOverload(overloadIPFamily, []*cel.Type{ipType}, cel.IntType,
				cel.UnaryBinding(l.unary(ipFamily)))),
		cel.Function("string",
			cel.Overload(overloadIPToString, []*cel.Type{ipType}, cel.StringType,
				cel.UnaryBinding(l.unary(ipToString)))),
		// Merged with contains on strings, from the standard library.
		cel.Function("contains",
			cel.MemberOverload(overloadCIDRSetContains, []*cel.Type{cidrSetType, ipType}, cel.BoolType,
				cel.BinaryBinding(l.binary(cidrSetContains))),
			cel.MemberOverload(overloadASNSetContains, []*cel.Type{asnSetType, cel.IntType}, cel.BoolType,
				cel.BinaryBinding(l.binary(asnSetContains))),
			cel.MemberOverload(overloadStringSetContains, []*cel.Type{stringSetType, cel.StringType}, cel.BoolType,
				cel.BinaryBinding(l.binary(stringSetContains))),
			// Strict, as the others: prepareAreaContains answers false for
			// a location that is absent, in place of this binding.
			cel.MemberOverload(overloadAreaSetContains, []*cel.Type{areaSetType, geoPointType}, cel.BoolType,
				cel.BinaryBinding(l.binary(areaSetContains)))),
		cel.ASTValidators(
			databasesValidator{lib: l},
			userAgentValidator{lib: l},
			setsValidator{},
			networkValidator{lib: l},
			regexValidator{},
			headerCaseValidator{},
			cel.ValidateHomogeneousAggregateLiterals(),
			cel.ValidateComprehensionNestingLimit(1),
		),
	}
}

var (
	four = types.Int(4)
	six  = types.Int(6)
)

func ipFamily(v ref.Val) ref.Val {
	if v.(*ip).addr.Is4() {
		return four
	}
	return six
}

func ipToString(v ref.Val) ref.Val {
	return types.String(v.(*ip).addr.String())
}

// The bindings of contains on a set: the copy answers when the set is
// available, on_unavailable otherwise, whatever the argument.
func cidrSetContains(set, addr ref.Val) ref.Val {
	s, answer := set.(*setVal).inUse()
	if s == nil {
		return answer
	}
	return types.Bool(s.ContainsAddr(addr.(*ip).addr))
}

func asnSetContains(set, number ref.Val) ref.Val {
	s, answer := set.(*setVal).inUse()
	if s == nil {
		return answer
	}
	return types.Bool(s.ContainsASN(int64(number.(types.Int))))
}

func stringSetContains(set, value ref.Val) ref.Val {
	s, answer := set.(*setVal).inUse()
	if s == nil {
		return answer
	}
	return types.Bool(s.ContainsString(string(value.(types.String))))
}

func areaSetContains(set, point ref.Val) ref.Val {
	s, answer := set.(*setVal).inUse()
	if s == nil {
		return answer
	}
	p := point.(*pointVal)
	return types.Bool(s.ContainsPoint(p.lat, p.lon))
}

// oneUnit is the cost of contains on a set.
func oneUnit([]ref.Val, ref.Val) *uint64 {
	one := uint64(1)
	return &one
}

// costOptions give contains on a set its constant cost.
func costOptions() []cost.TrackerOption {
	var out []cost.TrackerOption
	for _, id := range setContainsOverloads {
		out = append(out, cost.OverloadTracker(id, oneUnit))
	}
	return out
}

// errSetUse is the message of a set used otherwise than as the target of
// contains.
var errSetUse = errors.New("a set can be used only as the target of contains, as in sets.<name>.contains(value)")

// setsValidator checks that the variable sets is used only as
// sets.<name>.contains(value): a set is not a value that an expression can
// compare, test with has() or keep in a list. It reports each other use at
// the position of sets.
type setsValidator struct{}

func (setsValidator) Name() string { return "tessera.validator.sets" }

func (setsValidator) Validate(_ *cel.Env, _ cel.ValidatorConfig, a *ast.AST, iss *cel.Issues) {
	isSets := func(e ast.Expr) bool {
		return e.Kind() == ast.IdentKind && e.AsIdent() == "sets" && a.GetType(e.ID()).IsExactType(setsType)
	}
	for _, e := range ast.MatchDescendants(ast.NavigateAST(a), func(e ast.NavigableExpr) bool { return isSets(e) }) {
		sel, ok := e.Parent()
		if ok && sel.Kind() == ast.SelectKind && !sel.AsSelect().IsTestOnly() {
			call, ok := sel.Parent()
			if ok && call.Kind() == ast.CallKind && call.AsCall().FunctionName() == "contains" &&
				call.AsCall().IsMemberFunction() && call.AsCall().Target().ID() == sel.ID() {
				continue
			}
		}
		iss.ReportErrorAtID(e.ID(), "%s", errSetUse)
	}
}

// databaseVariables are the variables that read a database, with their
// types.
var databaseVariables = []struct {
	kind enrichment.Kind
	typ  *types.Type
}{{enrichment.Geo, geoType}, {enrichment.ASN, asnType}}

// databasesValidator reports each read of geo or asn whose database the
// configuration does not have, at the position of the variable.
type databasesValidator struct{ lib *library }

func (databasesValidator) Name() string { return "tessera.validator.databases" }

func (v databasesValidator) Validate(_ *cel.Env, _ cel.ValidatorConfig, a *ast.AST, iss *cel.Issues) {
	for _, d := range databaseVariables {
		if slices.Contains(v.lib.databases, d.kind) {
			continue
		}
		for _, e := range ast.MatchDescendants(ast.NavigateAST(a), func(e ast.NavigableExpr) bool {
			return e.Kind() == ast.IdentKind && e.AsIdent() == string(d.kind) && a.GetType(e.ID()).IsExactType(d.typ)
		}) {
			iss.ReportErrorAtID(e.ID(), "%s is not available: the configuration has no enrichment.%s", d.kind, d.kind)
		}
	}
}

// errUserAgentMissing is the message of a read of ua without the analysis of
// the user-agent header.
var errUserAgentMissing = errors.New("ua is not available: the configuration has no enrichment.user_agent")

// isUserAgent reports whether e, an expression of a, is the variable ua, not
// an iteration variable of the same name.
func isUserAgent(a *ast.AST, e ast.Expr) bool {
	return e.Kind() == ast.IdentKind && e.AsIdent() == "ua" && a.GetType(e.ID()).IsExactType(userAgentType)
}

// userAgentValidator reports each read of ua when the configuration does not
// analyze the user-agent header, at the position of the variable.
type userAgentValidator struct{ lib *library }

func (userAgentValidator) Name() string { return "tessera.validator.user_agent" }

func (v userAgentValidator) Validate(_ *cel.Env, _ cel.ValidatorConfig, a *ast.AST, iss *cel.Issues) {
	if v.lib.userAgent {
		return
	}
	for _, e := range ast.MatchDescendants(ast.NavigateAST(a), func(e ast.NavigableExpr) bool { return isUserAgent(a, e) }) {
		iss.ReportErrorAtID(e.ID(), "%s", errUserAgentMissing)
	}
}

// The subjects of the messages of the restricted reads: the expressions that
// cannot make them.
const (
	fieldSubject  = "a decision field"
	metricSubject = "a custom metric"
)

// restriction is a kind of read that a decision field and the expressions of
// a custom metric cannot make.
type restriction int

const (
	// readRequest: request otherwise than as the operand of an attribute.
	readRequest restriction = iota
	// readQuery: request.query, even in has(), or a header that holds it
	// too, of queryHeaders.
	readQuery
	// readSecret: a secret header, by its name in any case.
	readSecret
	// readHeaders: request.headers otherwise than by a literal name.
	readHeaders
)

// message is the message of a read of kind r by subject, such as a decision
// field.
func (r restriction) message(subject string) string {
	switch r {
	case readQuery:
		return subject + " cannot read request.query"
	case readSecret:
		return subject + " cannot read a secret header"
	case readHeaders:
		return subject + ` can read request.headers only by a literal name, such as request.headers["user-agent"]`
	}
	return subject + " can read request only through its attributes, such as request.host"
}

// restrictedRead is a read of an expression that a decision field cannot
// make: the request it reads, and the kind of the read.
type restrictedRead struct {
	request ast.Expr
	kind    restriction
}

// restrictionIssues returns the reads of a that a decision field cannot
// make, with the secret headers secrets, each at the position of the request
// that it reads (see restrictedReads), with the message for subject, the
// expression that a is.
func restrictionIssues(a *ast.AST, secrets []string, subject string) []Issue {
	var out []Issue
	for _, r := range restrictedReads(a, secrets) {
		out = append(out, issue(a.SourceInfo().GetStartLocation(r.request.ID()), r.kind.message(subject)))
	}
	return out
}

// readsSecrets reports whether a reads, or can read, the value of a header
// of secrets: by its name, in any spelling and case, or through the map
// request.headers otherwise than by a literal name, or through the request
// otherwise than as the operand of an attribute.
func readsSecrets(a *ast.AST, secrets []string) bool {
	return slices.ContainsFunc(restrictedReads(a, secrets), func(r restrictedRead) bool { return r.kind != readQuery })
}

// queryHeaders are the headers whose values hold the query of the request,
// in lowercase: the pseudo-header :path, and x-envoy-original-path, the path
// before Envoy rewrote it.
var queryHeaders = []string{":path", "x-envoy-original-path"}

// restrictedReads returns the reads of a that a decision field cannot make:
// request otherwise than as the operand of an attribute, request.query, even
// in has(), and request.headers otherwise than by a literal name, as an
// index, a field or the right side of in, or by the name of a header of
// queryHeaders, or by the name of a header of secrets, the secret headers in
// lowercase, in any case.
func restrictedReads(a *ast.AST, secrets []string) []restrictedRead {
	var out []restrictedRead
	report := func(e ast.Expr, kind restriction) {
		out = append(out, restrictedRead{request: e, kind: kind})
	}
	for _, e := range ast.MatchDescendants(ast.NavigateAST(a), func(e ast.NavigableExpr) bool {
		return e.Kind() == ast.IdentKind && a.GetType(e.ID()).IsExactType(requestType)
	}) {
		sel, ok := e.Parent()
		if !ok || sel.Kind() != ast.SelectKind {
			report(e, readRequest)
			continue
		}
		switch sel.AsSelect().FieldName() {
		case "query":
			report(e, readQuery)
			continue
		case "headers":
		default:
			continue
		}
		if sel.AsSelect().IsTestOnly() {
			continue // has(request.headers) reads no header
		}
		name, _, named := headerName(sel)
		switch {
		case !named:
			report(e, readHeaders)
		case slices.Contains(queryHeaders, strings.ToLower(name)):
			report(e, readQuery)
		case slices.Contains(secrets, strings.ToLower(name)):
			report(e, readSecret)
		}
	}
	return out
}

// headerName returns the name of the header that the parent of sel, the
// selection request.headers, reads by a literal name: the field of
// request.headers.name, in has() too, the key of request.headers["name"],
// or the left side of "name" in request.headers; and where an issue about
// the name is reported: the literal, or request for a field, whose position
// cel-go does not keep in has(). named is false for any other read of the
// map.
func headerName(sel ast.NavigableExpr) (name string, at ast.Expr, named bool) {
	read, ok := sel.Parent()
	if !ok {
		return "", nil, false
	}
	literal := func(e ast.Expr) (string, ast.Expr, bool) {
		if e.Kind() != ast.LiteralKind {
			return "", nil, false
		}
		s, ok := e.AsLiteral().(types.String)
		return string(s), e, ok
	}
	switch read.Kind() {
	case ast.SelectKind:
		return read.AsSelect().FieldName(), sel.AsSelect().Operand(), true
	case ast.CallKind:
		call, args := read.AsCall(), read.AsCall().Args()
		switch {
		case call.FunctionName() == "_[_]" && len(args) == 2 && args[0].ID() == sel.ID():
			return literal(args[1])
		case call.FunctionName() == "@in" && len(args) == 2 && args[1].ID() == sel.ID():
			return literal(args[0])
		}
	}
	return "", nil, false
}

// errHeaderCase is the message of a header name that is not in lowercase.
var errHeaderCase = errors.New("a header name must be in lowercase, such as user-agent")

// headerCaseValidator reports each header that an expression reads by a
// literal name with an ASCII uppercase letter (see headerName), from any
// value of the type of request: request.headers holds the names with their
// ASCII letters in lowercase, as Envoy sends them, so such a read never
// finds its header.
type headerCaseValidator struct{}

func (headerCaseValidator) Name() string { return "tessera.validator.header_names" }

func (headerCaseValidator) Validate(_ *cel.Env, _ cel.ValidatorConfig, a *ast.AST, iss *cel.Issues) {
	for _, e := range ast.MatchDescendants(ast.NavigateAST(a), func(e ast.NavigableExpr) bool {
		return e.Kind() == ast.SelectKind && e.AsSelect().FieldName() == "headers" && !e.AsSelect().IsTestOnly() &&
			a.GetType(e.AsSelect().Operand().ID()).IsExactType(requestType)
	}) {
		if name, at, named := headerName(e); named && strings.ContainsFunc(name, func(r rune) bool { return r >= 'A' && r <= 'Z' }) {
			iss.ReportErrorAtID(at.ID(), "%s", errHeaderCase)
		}
	}
}

// errDecisionRead is the message of a read of decision outside the
// expressions of a custom metric.
var errDecisionRead = errors.New("decision can be read only in the expressions of metrics.custom")

// isDecision reports whether e, an expression of a, is the variable
// decision, not an iteration variable of the same name.
func isDecision(a *ast.AST, e ast.Expr) bool {
	return e.Kind() == ast.IdentKind && e.AsIdent() == "decision" && a.GetType(e.ID()).IsExactType(decisionType)
}

// decisionIssues returns an issue at each read of the variable decision in a.
func decisionIssues(a *ast.AST) []Issue {
	var out []Issue
	for _, e := range ast.MatchDescendants(ast.NavigateAST(a), func(e ast.NavigableExpr) bool { return isDecision(a, e) }) {
		out = append(out, issue(a.SourceInfo().GetStartLocation(e.ID()), errDecisionRead.Error()))
	}
	return out
}

// ipInCidrUnprepared is the binding of inCidr when its network was not
// parsed in advance. The validator and the decorator make it unreachable; it
// parses the network so that it stays correct if that ever changes.
func (l *library) ipInCidrUnprepared(addr, network ref.Val) ref.Val {
	p, err := l.parseNetwork(string(network.(types.String)))
	if err != nil {
		return types.WrapErr(err)
	}
	return types.Bool(p.Contains(addr.(*ip).addr))
}

// networkValidator checks the argument of every inCidr call when the
// expression is compiled: it must be a string literal that holds a valid
// network. It reports each error at the position of the argument.
type networkValidator struct{ lib *library }

func (networkValidator) Name() string { return "tessera.validator.inCidr" }

func (v networkValidator) Validate(_ *cel.Env, _ cel.ValidatorConfig, a *ast.AST, iss *cel.Issues) {
	for _, call := range ast.MatchDescendants(ast.NavigateAST(a), ast.FunctionMatcher("inCidr")) {
		args := call.AsCall().Args()
		if len(args) != 1 {
			continue // the type checker has rejected it
		}
		arg := args[0]
		if arg.Kind() != ast.LiteralKind {
			iss.ReportErrorAtID(leftmost(arg, a.SourceInfo()), "%s", errNetworkLiteral)
			continue
		}
		s, ok := arg.AsLiteral().(types.String)
		if !ok {
			continue // the type checker has rejected it
		}
		if _, err := v.lib.parseNetwork(string(s)); err != nil {
			iss.ReportErrorAtID(arg.ID(), "invalid network: %s", err)
		}
	}
}

// errRegexLiteral is the message of a pattern of matches that is not a
// string literal.
var errRegexLiteral = errors.New("invalid regular expression: the pattern of matches must be a string literal")

// regexValidator checks the patterns of matches when the expression is
// compiled: each must be a string literal that holds a valid regular
// expression. Its messages name the problem, never the pattern; a pattern
// that is not a literal is reported at its leftmost position.
type regexValidator struct{}

func (regexValidator) Name() string { return "tessera.validator.matches" }

func (regexValidator) Validate(_ *cel.Env, _ cel.ValidatorConfig, a *ast.AST, iss *cel.Issues) {
	for _, call := range ast.MatchDescendants(ast.NavigateAST(a), ast.FunctionMatcher("matches")) {
		args := call.AsCall().Args()
		pattern := args[len(args)-1]
		if pattern.Kind() != ast.LiteralKind {
			iss.ReportErrorAtID(leftmost(pattern, a.SourceInfo()), "%s", errRegexLiteral)
			continue
		}
		s, ok := pattern.AsLiteral().(types.String)
		if !ok {
			continue // the type checker has rejected it
		}
		if _, err := regexp.Compile(string(s)); err != nil {
			problem := "the pattern is not valid"
			var serr *syntax.Error
			if errors.As(err, &serr) {
				problem = string(serr.Code)
			}
			iss.ReportErrorAtID(pattern.ID(), "invalid regular expression: %s", problem)
		}
	}
}

// leftmost returns the ID of the sub-expression of e that starts first in the
// text, where an issue about e is reported.
func leftmost(e ast.Expr, info *ast.SourceInfo) int64 {
	best, bestStart := e.ID(), int32(-1)
	ast.PreOrderVisit(e, ast.NewExprVisitor(func(d ast.Expr) {
		r, ok := info.GetOffsetRange(d.ID())
		if ok && (bestStart < 0 || r.Start < bestStart) {
			best, bestStart = d.ID(), r.Start
		}
	}))
	return best
}

// start returns the offset, in characters, where e starts in the text. cel-go
// places a call at its operator or parenthesis and a selection at its dot: e
// starts at its leftmost sub-expression, or at the name of a function, such
// as size, called without a target.
func start(e ast.Expr, info *ast.SourceInfo) int32 {
	first := int32(-1)
	ast.PreOrderVisit(e, ast.NewExprVisitor(func(d ast.Expr) {
		r, ok := info.GetOffsetRange(d.ID())
		if !ok {
			return
		}
		s := r.Start
		if d.Kind() == ast.CallKind && !d.AsCall().IsMemberFunction() {
			if name := d.AsCall().FunctionName(); name != "" && unicode.IsLetter(rune(name[0])) {
				s -= int32(utf8.RuneCountInString(name))
			}
		}
		if first < 0 || s < first {
			first = s
		}
	}))
	return max(first, 0)
}

// prepareInCidr is an interpreter decorator: it replaces each inCidr call
// with one that holds its network already parsed, so that an evaluation never
// parses a network.
func (l *library) prepareInCidr(i interpreter.InterpretableV2) (interpreter.InterpretableV2, error) {
	call, ok := i.(interpreter.InterpretableCall)
	if !ok || call.OverloadID() != overloadIPInCidr {
		return i, nil
	}
	args := call.Args()
	c, ok := args[1].(interpreter.InterpretableConst)
	if !ok {
		return nil, errNetworkLiteral
	}
	s, ok := c.Value().(types.String)
	if !ok {
		return nil, errNetworkLiteral
	}
	p, err := l.parseNetwork(string(s))
	if err != nil {
		return nil, err
	}
	return &inCidrCall{InterpretableCall: call, ip: args[0], network: p, lib: l}, nil
}

// inCidrCall evaluates ip.inCidr(network) with network parsed in advance. It
// keeps the original call for Function, OverloadID and Args. It charges
// nothing to the cost tracker: ip.inCidr(network) costs what reading ip
// costs.
type inCidrCall struct {
	interpreter.InterpretableCall
	ip      interpreter.InterpretableV2
	network netip.Prefix
	lib     *library
}

func (c *inCidrCall) Exec(frame *interpreter.ExecutionFrame) ref.Val {
	v := c.ip.Exec(frame)
	addr, ok := v.(*ip)
	if !ok {
		if types.IsUnknownOrError(v) {
			return v // inCidr is strict: an error receiver is the result
		}
		return types.MaybeNoSuchOverloadErr(v)
	}
	return c.contains(addr)
}

func (c *inCidrCall) contains(addr *ip) (out ref.Val) {
	defer c.lib.recoverPanic(&out, addr.in)
	return types.Bool(c.network.Contains(addr.addr))
}

// Eval evaluates the call as Exec does. cel-go calls it on the condition of
// cond ? a : b, with the frame of the evaluation, which it reuses, cost
// tracker included. Another activation gets a frame of its own, released
// afterwards, or an error value when no frame can be made of it.
func (c *inCidrCall) Eval(act interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(act, c.Exec)
}

// prepareMatches is an interpreter decorator: it makes each matches call
// check its cost before its regular expression runs. cel-go charges a call
// to the cost tracker after the call returns, so a regular expression over a
// long text would run to its end before the cost limit stops the
// evaluation. The decorator compiles the pattern, a literal, once, and puts
// a matchesBudget in front of the text, the first argument: the call itself
// is cel-go's, which charges it and runs the regular expression as before.
// cel-go compiles the constant patterns again after the decorators of
// tessera, with the same arguments, the budget included.
func (l *library) prepareMatches(i interpreter.InterpretableV2) (interpreter.InterpretableV2, error) {
	call, ok := i.(interpreter.InterpretableCall)
	if !ok || call.OverloadID() != overloads.Matches && call.OverloadID() != overloads.MatchesString {
		return i, nil
	}
	args := call.Args()
	c, ok := args[1].(interpreter.InterpretableConst)
	if !ok {
		return nil, errRegexLiteral
	}
	pattern, ok := c.Value().(types.String)
	if !ok {
		return nil, errRegexLiteral
	}
	text := &matchesBudget{InterpretableV2: args[0], call: call, pattern: pattern, patternLength: utf8.RuneCountInString(string(pattern))}
	budgeted := interpreter.NewCall(call.ID(), call.Function(), call.OverloadID(), []interpreter.InterpretableV2{text, c}, nil)
	return interpreter.MatchesRegexOptimization.Factory(budgeted, string(pattern))
}

// matchesBudget evaluates the text of a matches call, then checks, before
// the call runs, that the cost of the call fits in what is left of the cost
// limit of the evaluation. The cost is the one that the cost tracker charges
// for the call, with revision 1 of CEL's cost model: for s.matches(p), the
// product of 0.1 by the characters of s plus one and of 0.25 by the
// characters of p, rounded up, at least 1. When it does not fit, the budget
// charges the call to the tracker, which stops the evaluation as it would
// once the call returned: the outcome is the same, the regular expression
// does not run. Otherwise the call runs and is charged as before.
type matchesBudget struct {
	interpreter.InterpretableV2
	call interpreter.InterpretableCall
	// pattern is the pattern, a constant, which costs nothing to evaluate,
	// and patternLength its number of characters.
	pattern       ref.Val
	patternLength int
}

func (b *matchesBudget) Exec(frame *interpreter.ExecutionFrame) ref.Val {
	text := b.InterpretableV2.Exec(frame)
	if types.IsUnknownOrError(text) {
		return text // matches is strict: the call returns it without a charge
	}
	costs := frame.CostTracker()
	if costs == nil || costs.Limit == nil {
		return text
	}
	// A bound of the cost from the length of the text in bytes, at least
	// its number of characters, with a margin for the rounding: when the
	// bound fits, so does the cost, which the tracker need not compute.
	if s, ok := text.(types.String); ok {
		bound := float64(len(s)+1) * cost.StringTraversalCostFactor * float64(b.patternLength) * cost.RegexStringLengthCostFactor
		if bound < float64(*costs.Limit) && cost.SafeAdd(costs.ActualCost(), uint64(bound)+2) <= *costs.Limit {
			return text
		}
	}
	args := []ref.Val{text, b.pattern}
	if cost.SafeAdd(costs.ActualCost(), costs.CostCall(b.call, args, types.False)) > *costs.Limit {
		// The charge goes over the limit: the tracker stops the evaluation.
		costs.EvalVarArgs(frame, b.call.ID(), b.call, args, types.False)
	}
	return text
}

// Eval evaluates the text as Exec does, as inCidrCall.Eval does.
func (b *matchesBudget) Eval(act interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(act, b.Exec)
}

// prepareAreaContains is an interpreter decorator: it replaces each call of
// contains on an area set with one that answers false when the point is the
// location of a record without one, instead of failing. contains stays
// strict for every other argument that fails, and for the other overloads of
// contains, which the decorator leaves alone: making the overload non-strict
// would make every overload of contains non-strict, the string one included.
func (l *library) prepareAreaContains(i interpreter.InterpretableV2) (interpreter.InterpretableV2, error) {
	call, ok := i.(interpreter.InterpretableCall)
	if !ok || call.OverloadID() != overloadAreaSetContains {
		return i, nil
	}
	args := call.Args()
	return &areaContainsCall{InterpretableCall: call, set: args[0], point: args[1], lib: l}, nil
}

// areaContainsCall evaluates sets.<name>.contains(point) on an area set. It
// keeps the original call for Function, OverloadID and Args, and charges
// itself to the cost tracker when it answers, as cel-go charges the calls it
// evaluates: one unit, as contains on the other sets.
type areaContainsCall struct {
	interpreter.InterpretableCall
	set, point interpreter.InterpretableV2
	lib        *library
}

func (c *areaContainsCall) Exec(frame *interpreter.ExecutionFrame) ref.Val {
	set := c.set.Exec(frame)
	if types.IsUnknownOrError(set) {
		return set
	}
	point := c.point.Exec(frame)
	if types.IsUnknownOrError(point) {
		// geo.location of a record without one is in no area.
		if err, ok := point.(*types.Err); ok && errors.Is(err, errNoLocation) {
			return c.charge(frame, set, point, types.False)
		}
		return point
	}
	s, ok := set.(*setVal)
	if _, isPoint := point.(*pointVal); !ok || !isPoint {
		return types.MaybeNoSuchOverloadErr(point)
	}
	return c.charge(frame, set, point, c.contains(s, point))
}

// charge records the cost of the call, whose arguments are set and point and
// whose result is out, and returns out. Past the cost limit, the tracker
// panics to stop the evaluation, as it does in cel-go's own calls.
func (c *areaContainsCall) charge(frame *interpreter.ExecutionFrame, set, point, out ref.Val) ref.Val {
	if costs := frame.CostTracker(); costs != nil {
		costs.EvalBinary(frame, c.ID(), c, set, point, out)
	}
	return out
}

func (c *areaContainsCall) contains(set *setVal, point ref.Val) (out ref.Val) {
	defer c.lib.recoverPanic(&out, set.in)
	return types.LabelErrNode(c.ID(), areaSetContains(set, point))
}

// Eval evaluates the call as Exec does, as inCidrCall.Eval does.
func (c *areaContainsCall) Eval(act interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(act, c.Exec)
}

// unary and binary guard a function binding: a panic becomes an error value
// that wraps a *Panic with its stack, reported to onPanic, instead of an
// "internal error" of cel-go for the whole evaluation.
// Every function of tessera takes a tessera.IP or a set, which leads to the
// activation, and so to the rule being evaluated.
func (l *library) unary(fn functions.UnaryOp) functions.UnaryOp {
	return func(v ref.Val) (out ref.Val) {
		defer l.recoverPanic(&out, inputOf(v))
		return fn(v)
	}
}

func (l *library) binary(fn functions.BinaryOp) functions.BinaryOp {
	return func(lhs, rhs ref.Val) (out ref.Val) {
		defer l.recoverPanic(&out, inputOf(lhs, rhs))
		return fn(lhs, rhs)
	}
}

// inputOf returns the activation of the first tessera.IP or set among
// values, or nil.
func inputOf(values ...ref.Val) *Input {
	for _, v := range values {
		switch v := v.(type) {
		case *ip:
			return v.in
		case *setVal:
			return v.in
		}
	}
	return nil
}

// guardGet guards the reading of a field in the same way: the field belongs
// to the value of request, client, sets, geo, one of the objects of geo, asn,
// ua, one of the objects of ua or decision, which leads to the activation.
func (l *library) guardGet(get func(any) (any, error)) func(any) (any, error) {
	return func(obj any) (out any, err error) {
		defer func() {
			if r := recover(); r != nil {
				var in *Input
				switch v := obj.(type) {
				case *requestVal:
					in = v.in
				case *clientVal:
					in = v.in
				case *setsVal:
					in = v.in
				case *geoVal:
					in = v.in
				case *countryVal:
					in = v.in
				case *continentVal:
					in = v.in
				case *subdivisionVal:
					in = v.in
				case *pointVal:
					in = v.in
				case *asnVal:
					in = v.in
				case *userAgentVal:
					in = v.in
				case *browserVal:
					in = v.in
				case *osVal:
					in = v.in
				case *botVal:
					in = v.in
				case *decisionVal:
					in = v.in
				}
				out, err = nil, l.recovered(r, in)
			}
		}()
		return get(obj)
	}
}

func (l *library) recoverPanic(out *ref.Val, in *Input) {
	if r := recover(); r != nil {
		*out = types.WrapErr(l.recovered(r, in))
	}
}

// recovered reports a recovered panic, with the rule that in evaluates, and
// returns it as an error. The panics that cel-go uses to stop an evaluation
// at the cost limit go on.
func (l *library) recovered(r any, in *Input) *Panic {
	switch r.(type) {
	case interpreter.EvalCancelledError, cost.LimitExceededError:
		panic(r)
	}
	p := &Panic{Value: r, Stack: debug.Stack()}
	if in != nil {
		p.Rule = in.rule
	}
	if l.onPanic != nil {
		l.onPanic(p)
	}
	return p
}
