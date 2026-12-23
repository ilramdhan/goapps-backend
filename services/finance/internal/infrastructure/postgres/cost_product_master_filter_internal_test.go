package postgres

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

func TestWriteCPMFilter(t *testing.T) {
	build := func(f costproductmaster.Filter) (string, []any) {
		args := []any{"pre"} // the caller may already have bound arguments
		var where strings.Builder
		writeCPMFilter(&where, "cpm", f, func(v any) string {
			args = append(args, v)
			return fmt.Sprintf("$%d", len(args))
		})
		return where.String(), args[1:]
	}

	sql, args := build(costproductmaster.Filter{ShadeCodes: []string{"", ""}, RMGroupCodes: []string{""}, ActiveFilter: "all"})
	assert.Empty(t, sql, "empty values add no clause")
	assert.Empty(t, args)

	sql, args = build(costproductmaster.Filter{
		Search: "x", ProductTypeID: 1, ShadeCode: "A", ShadeCodes: []string{"", "B"},
		RMGroupCodes: []string{"G1", ""}, ActiveFilter: "active",
	})
	assert.Equal(t, []any{"%x%", pq.Array([]int64{1}), pq.Array([]string{"A", "B"}), pq.Array([]string{"G1"})}, args)
	assert.Equal(t, 7, strings.Count(sql, "LIKE LOWER($2)"), "one search argument for every column")
	assert.Contains(t, sql, "cpm.cpm_product_type_id = ANY($3)")
	assert.Contains(t, sql, "cpm.cpm_shade_code = ANY($4)")
	assert.Contains(t, sql, "crm.crm_rm_group_code = ANY($5)")
	assert.True(t, strings.HasSuffix(sql, " AND cpm.cpm_is_active = TRUE"))
}
