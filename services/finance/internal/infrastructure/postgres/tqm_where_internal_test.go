package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"

	tqmsample "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	tqmmaster "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

func TestTqmWhere_EscapesLikeMetachars(t *testing.T) {
	where, args := tqmWhere(tqmmaster.ListFilter{Search: "50%_x"}, "code", "name")
	assert.Equal(t, ` WHERE 1=1 AND (code ILIKE $1 ESCAPE '\' OR name ILIKE $1 ESCAPE '\')`, where)
	assert.Equal(t, []any{`%50\%\_x%`}, args)
}

func TestTqmRequestWhere_EscapesLikeMetachars(t *testing.T) {
	where, args := tqmRequestWhere(tqmsample.ListFilter{Search: " a_b "})
	assert.Contains(t, where, `r.request_no ILIKE $1 ESCAPE '\'`)
	assert.Contains(t, where, `c.product ILIKE $1 ESCAPE '\'`)
	assert.Equal(t, []any{`%a\_b%`}, args)
}
