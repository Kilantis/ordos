package hooks

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/vm"
)

// environment exposes request data to expressions. Authentication headers must
// be removed first, otherwise an expression could leak a secret into a run ID.
type environment struct {
	Body    map[string]any    `expr:"body"`
	Headers map[string]string `expr:"headers"`
	Path    string            `expr:"path"`
}

// nilGuard makes missing fields evaluate to nil throughout an expression.
// It marks member access optional and guards operations that cannot accept nil,
// including calls, arithmetic, ordering, slicing, and conditional predicates.
// Each guarded operand is evaluated once into a temporary variable.
//
// Operators with defined nil behavior retain it: equality, boolean operators,
// coalescing, and membership/string predicates are not guarded. In particular,
// a missing body.event must not prevent evaluating the header alternative in
// `body.event == "push" or headers["x-event"] == "push"`.
// A nil result means no match for When, but is invalid for Identifier.
type nilGuard struct {
	nextVariable int
}

func (g *nilGuard) Visit(node *ast.Node) {
	switch expr := (*node).(type) {
	case *ast.MemberNode:
		if expr.Optional {
			return
		}
		expr.Optional = true
		chain := &ast.ChainNode{Node: expr}
		ast.Patch(node, chain)
	case *ast.CallNode:
		g.guard(node, append([]*ast.Node{&expr.Callee}, nodePointers(expr.Arguments)...))
	case *ast.BuiltinNode:
		g.guard(node, nodePointers(expr.Arguments))
	case *ast.UnaryNode:
		g.guard(node, []*ast.Node{&expr.Node})
	case *ast.SliceNode:
		g.guard(node, []*ast.Node{&expr.Node, &expr.From, &expr.To})
	case *ast.ConditionalNode:
		g.guard(node, []*ast.Node{&expr.Cond})
	case *ast.BinaryNode:
		if acceptsNil(expr.Operator) {
			return
		}
		g.guard(node, []*ast.Node{&expr.Left, &expr.Right})
	}
}

// guard evaluates operands once, in source order, and returns nil if a guarded
// operand is nil. Repeating an operand in both a check and the operation would
// duplicate evaluation and grow deeply nested expressions exponentially.
func (g *nilGuard) guard(node *ast.Node, operands []*ast.Node) {
	guarded := *node
	for i := len(operands) - 1; i >= 0; i-- {
		operand := operands[i]
		if *operand == nil || !needsNilGuard(*operand) {
			continue
		}
		// The parser cannot produce this name, so user bindings cannot collide.
		name := fmt.Sprintf("@ordosNil%d", g.nextVariable)
		g.nextVariable++
		value := *operand
		*operand = &ast.IdentifierNode{Value: name}
		// Return the variable rather than a literal nil. A literal nil beside
		// a string branch can make the compiler infer a string-only expression
		// and emit a string comparison that fails on nil at runtime.
		guarded = &ast.VariableDeclaratorNode{Name: name, Value: value, Expr: &ast.ConditionalNode{
			Cond: &ast.BinaryNode{Operator: "==", Left: &ast.IdentifierNode{Value: name}, Right: &ast.NilNode{}},
			Exp1: &ast.IdentifierNode{Value: name},
			Exp2: guarded,
		}}
	}
	if guarded != *node {
		ast.Patch(node, guarded)
	}
}

// acceptsNil identifies operators whose existing behavior must not be replaced
// by nil propagation, such as boolean fallback and null coalescing.
func acceptsNil(operator string) bool {
	switch operator {
	case "==", "!=", "and", "&&", "or", "||", "??", "in", "matches", "startsWith", "endsWith", "contains":
		return true
	}
	return false
}

// needsNilGuard excludes literals and predicates from temporary bindings.
// Predicates must stay inside their owning loop; hoisting one would evaluate it
// once outside that loop instead of once per element.
func needsNilGuard(node ast.Node) bool {
	switch node.(type) {
	case *ast.IntegerNode, *ast.FloatNode, *ast.StringNode, *ast.BoolNode, *ast.ConstantNode,
		*ast.ArrayNode, *ast.MapNode, *ast.NilNode, *ast.PredicateNode:
		return false
	}
	return true
}

func nodePointers(nodes []ast.Node) []*ast.Node {
	pointers := make([]*ast.Node, len(nodes))
	for i := range nodes {
		pointers[i] = &nodes[i]
	}
	return pointers
}

// compileExpression rejects unknown environment names and incompatible result
// types at configuration time. Compilation runs twice: the first checks kind;
// the second omits the result conversion that expr.AsKind would emit. That
// allows runtime nil and type mismatches to reach our field-specific validation
// instead of failing inside a library-generated conversion.
func compileExpression(text string, kind reflect.Kind) (*vm.Program, error) {
	if kind != reflect.Invalid {
		if _, err := expr.Compile(text, expr.Env(environment{}), expr.Patch(&nilGuard{}), expr.AsKind(kind)); err != nil {
			return nil, fmt.Errorf("the expression %s: %s", quote(text), oneLine(err))
		}
	}
	program, err := expr.Compile(text, expr.Env(environment{}), expr.Patch(&nilGuard{}))
	if err != nil {
		return nil, fmt.Errorf("the expression %s: %s", quote(text), oneLine(err))
	}
	return program, nil
}

func evaluateBody(trigger trigger, env environment, original []byte) ([]byte, error) {
	if trigger.body == nil {
		return original, nil
	}
	value, err := run(trigger.body, env)
	if err != nil {
		return nil, fmt.Errorf("field body: %w", err)
	}
	body, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("field body: expression must return a JSON value: %w", err)
	}
	return body, nil
}

func evaluateDedupKey(trigger trigger, env environment) (string, error) {
	value, err := run(trigger.dedupKey, env)
	if err != nil {
		return "", fmt.Errorf("field dedupKey: %w", err)
	}
	key, ok := value.(string)
	if !ok || key == "" {
		return "", Fault{Field: "dedupKey", Want: "an expression returning a nonempty string", Got: describe(value)}
	}
	return key, nil
}

// matchesTrigger evaluates When. Nil means no match; other non-boolean values
// are errors so a broken expression is distinguishable from an unrelated event.
func matchesTrigger(trigger trigger, env environment) (bool, error) {
	value, err := run(trigger.when, env)
	if err != nil {
		return false, fmt.Errorf("field when: the expression %s: %s", quote(trigger.When), err)
	}
	if value == nil {
		return false, nil
	}
	matched, ok := value.(bool)
	if !ok {
		return false, Fault{Field: "when", Want: "an expression returning true or false", Got: describe(value)}
	}
	return matched, nil
}

// evaluateIdentifier requires a string result. A missing value must not become
// an identifier such as issue/nil and acquire that element's lock and artifacts.
func evaluateIdentifier(trigger trigger, env environment) (string, error) {
	value, err := run(trigger.identifier, env)
	if err != nil {
		return "", fmt.Errorf("field identifier: the expression %s: %s", quote(trigger.Identifier), err)
	}
	identifier, ok := value.(string)
	if !ok {
		return "", Fault{Field: "identifier", Want: "an expression returning a <type>/<id> string", Got: describe(value)}
	}
	return identifier, nil
}

func run(program *vm.Program, env environment) (any, error) {
	value, err := expr.Run(program, env)
	if err != nil {
		return nil, fmt.Errorf("%s", oneLine(err))
	}
	return value, nil
}

// describe reports the result type without repeating potentially large request
// values in history errors. The original body is already stored with the hook call.
func describe(value any) string {
	switch value := value.(type) {
	case nil:
		return "a missing field value"
	case string:
		return "text"
	case bool:
		return "true or false"
	case float64, int, int64:
		return "a number"
	case []any:
		return "a list"
	case map[string]any:
		return "an object"
	default:
		return fmt.Sprintf("%T", value)
	}
}
