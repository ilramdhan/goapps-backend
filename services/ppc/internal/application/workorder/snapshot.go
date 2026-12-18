package workorder

import (
	"context"
	"fmt"
	"strings"

	workorderdomain "github.com/mutugading/goapps-backend/services/ppc/internal/domain/workorder"
)

// Display groups (finance mst_parameter.display_group) whose product values are
// frozen into the WO at PM approval (PRD 05 "Snapshot spesifikasi" + "Packing
// instruction"). The PRD names them Spec / Packing; finance stores the spec group
// as "Yarn Specification".
const (
	SnapshotSpecGroup    = "Yarn Specification"
	SnapshotPackingGroup = "Packing"
)

// Well-known spec keys consumed downstream (changeover detection reads denier and
// filament_count from wo_spec_snapshot).
var specAliases = map[string]string{
	"DENIER":          "denier",
	"NO_OF_FILAMENTS": "filament_count",
}

// ParamSnapshotBuilder builds WO spec/packing snapshots from the product's
// resolved parameters plus its ERP item and shade codes. Spec is a product
// property, so values resolve at product level (no machine / WO-ref layer).
type ParamSnapshotBuilder struct {
	resolver *workorderdomain.Resolver
	lotSpecs LotSpecSource
}

// NewParamSnapshotBuilder returns a builder; lotSpecs may be nil (item/shade are
// then omitted).
func NewParamSnapshotBuilder(resolver *workorderdomain.Resolver, lotSpecs LotSpecSource) *ParamSnapshotBuilder {
	return &ParamSnapshotBuilder{resolver: resolver, lotSpecs: lotSpecs}
}

// BuildSnapshots implements SnapshotBuilder.
func (b *ParamSnapshotBuilder) BuildSnapshots(ctx context.Context, productSysID int64) (spec, packing map[string]any, err error) {
	if b == nil || b.resolver == nil {
		return nil, nil, nil
	}
	spec, err = b.group(ctx, productSysID, SnapshotSpecGroup)
	if err != nil {
		return nil, nil, err
	}
	packing, err = b.group(ctx, productSysID, SnapshotPackingGroup)
	if err != nil {
		return nil, nil, err
	}
	if b.lotSpecs != nil {
		item, shade, lerr := b.lotSpecs.LotSpec(ctx, productSysID)
		if lerr == nil {
			spec = withKey(spec, "item_code", item)
			spec = withKey(spec, "shade_code", shade)
		}
	}
	return spec, packing, nil
}

// group resolves one display group into a snapshot map keyed by lower-cased
// param code. Parameters without a value are left out; nil when nothing resolved.
func (b *ParamSnapshotBuilder) group(ctx context.Context, productSysID int64, displayGroup string) (map[string]any, error) {
	params, err := b.resolver.Resolve(ctx, workorderdomain.ResolveRequest{
		ProductSysID: productSysID,
		DisplayGroup: displayGroup,
	})
	if err != nil {
		return nil, fmt.Errorf("resolve %s snapshot: %w", displayGroup, err)
	}
	var out map[string]any
	for _, p := range params {
		v, ok := snapshotValue(p.TypedValue)
		if !ok || p.Source == workorderdomain.SourceDefault {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(params))
		}
		out[strings.ToLower(p.ParamCode)] = v
		if alias, isAlias := specAliases[p.ParamCode]; isAlias {
			out[alias] = v
		}
	}
	return out, nil
}

func snapshotValue(v workorderdomain.TypedValue) (any, bool) {
	switch {
	case v.Num != nil:
		return *v.Num, true
	case v.Text != nil && *v.Text != "":
		return *v.Text, true
	case v.Flag != nil:
		return *v.Flag, true
	default:
		return nil, false
	}
}

func withKey(m map[string]any, key, value string) map[string]any {
	if value == "" {
		return m
	}
	if m == nil {
		m = map[string]any{}
	}
	m[key] = value
	return m
}
