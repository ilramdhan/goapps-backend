package auth_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eventTypeConsts parses domain/audit/entity.go and returns EventType constant name → value.
func eventTypeConsts(t *testing.T) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "../../domain/audit/entity.go", nil, 0)
	require.NoError(t, err)
	out := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok || vs.Type == nil || len(vs.Values) != 1 {
			return true
		}
		if id, ok := vs.Type.(*ast.Ident); ok && id.Name == "EventType" {
			v, err := strconv.Unquote(vs.Values[0].(*ast.BasicLit).Value)
			require.NoError(t, err)
			out[vs.Names[0].Name] = v
		}
		return true
	})
	require.NotEmpty(t, out)
	return out
}

// chkEventTypeValues returns the values allowed by the newest chk_event_type in the up migrations.
func chkEventTypeValues(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("../../../migrations/postgres/*.up.sql")
	require.NoError(t, err)
	sort.Strings(files) // 0000NN_ sorts before YYYYMMDD..., matching apply order
	re := regexp.MustCompile(`(?s)CONSTRAINT chk_event_type CHECK \(event_type IN \((.*?)\)\)`)
	var list string
	for _, f := range files {
		b, err := os.ReadFile(f)
		require.NoError(t, err)
		if m := re.FindSubmatch(b); m != nil {
			list = string(m[1])
		}
	}
	require.NotEmpty(t, list, "chk_event_type not found in migrations")
	out := map[string]bool{}
	for _, m := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(list, -1) {
		out[m[1]] = true
	}
	return out
}

// TestEventTypes_AllowedByDBConstraint: every EventType constant must pass chk_event_type,
// otherwise the audit insert fails and is only logged as a warning.
func TestEventTypes_AllowedByDBConstraint(t *testing.T) {
	allowed := chkEventTypeValues(t)
	for name, v := range eventTypeConsts(t) {
		assert.True(t, allowed[v], "%s = %q is rejected by chk_event_type", name, v)
	}
}

// TestLogAudit_CallsUseEventTypeConstants: a typed parameter still accepts an untyped string
// literal, so check every logAudit call in service.go passes an audit.EventType* constant.
func TestLogAudit_CallsUseEventTypeConstants(t *testing.T) {
	consts := eventTypeConsts(t)
	f, err := parser.ParseFile(token.NewFileSet(), "service.go", nil, 0)
	require.NoError(t, err)
	calls := 0
	ast.Inspect(f, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := c.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != "logAudit" {
			return true
		}
		calls++
		require.Len(t, c.Args, 7)
		arg, ok := c.Args[4].(*ast.SelectorExpr)
		if assert.True(t, ok, "logAudit event type must be an audit.EventType* constant") {
			pkg, _ := arg.X.(*ast.Ident)
			assert.True(t, pkg != nil && pkg.Name == "audit", "event type must come from package audit")
			_, known := consts[arg.Sel.Name]
			assert.True(t, known, "unknown event type constant %s", arg.Sel.Name)
		}
		return true
	})
	assert.GreaterOrEqual(t, calls, 9, "expected all auth audit writes to be checked")
}
