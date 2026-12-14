package tqmsample

import "github.com/shopspring/decimal"

// ColorDetail is the COLOR part of a request (proto TqmSampleColorDetail, 27 fields).
type ColorDetail struct {
	Product              string `json:"product"`
	SampleForm           string `json:"sample_form"`
	CustomerPolymer      string `json:"customer_polymer"`
	MgtPolymer           string `json:"mgt_polymer"`
	CustomerLuster       string `json:"customer_luster"`
	MgtLuster            string `json:"mgt_luster"`
	CustomerCrossSection string `json:"customer_cross_section"`
	MgtCrossSection      string `json:"mgt_cross_section"`
	CustomerDenier       string `json:"customer_denier"`
	MgtDenier            string `json:"mgt_denier"`
	CustomerFastness     string `json:"customer_fastness"`
	MgtFastness          string `json:"mgt_fastness"`
	CustomerEndUse       string `json:"customer_end_use"`
	MgtEndUse            string `json:"mgt_end_use"`
	CustomerMatching     string `json:"customer_matching"`
	MgtMatching          string `json:"mgt_matching"`
	CustomerLightSource  string `json:"customer_light_source"`
	MgtLightSource       string `json:"mgt_light_source"`
	CustomerDosing       string `json:"customer_dosing"`
	MgtDosing            string `json:"mgt_dosing"`
	Priority             string `json:"priority"`
	Reference            string `json:"reference"`
	Potential            string `json:"potential"`
	Notes                string `json:"notes"`
	ShadeID              *int64 `json:"shade_id"`
	ShadeCode            string `json:"shade_code"`
	ShadeName            string `json:"shade_name"`
}

// AdviceDetail is the SAMPLE part of a request (proto TqmSampleAdviceDetail).
type AdviceDetail struct {
	Dept                  string              `json:"dept"`
	Agent                 string              `json:"agent"`
	ContactPerson         string              `json:"contact_person"`
	Country               string              `json:"country"`
	ShipAddress           string              `json:"ship_address"`
	SendReason            string              `json:"send_reason"`
	InsuranceCost         decimal.NullDecimal `json:"insurance_cost"`
	DomesticCost          decimal.NullDecimal `json:"domestic_cost"`
	EstimatedSellingPrice decimal.NullDecimal `json:"estimated_selling_price"`
	TotalInvoice          decimal.Decimal     `json:"total_invoice"`
	Remarks               string              `json:"remarks"`
	CurrencyCode          string              `json:"currency_code"`
	Items                 []AdviceItem        `json:"items"`
	// CurrencyDecimals is the currency's decimal_places, used to print
	// total_invoice (NUMERIC(18,6) loses the scale on read). Not persisted.
	CurrencyDecimals int32 `json:"-"`
}

// AdviceItem is one product line of a SAMPLE request, with the K7 properties.
type AdviceItem struct {
	ID               int64               `json:"item_id"`
	LineNo           int32               `json:"line_no"`
	ProductName      string              `json:"product_name"`
	Denier           string              `json:"denier"`
	Filament         string              `json:"filament"`
	Qty              decimal.NullDecimal `json:"qty"`
	QtyUOM           string              `json:"qty_uom"`
	Price            decimal.NullDecimal `json:"price"`
	HSCode           string              `json:"hs_code"`
	NetWeightKg      decimal.NullDecimal `json:"net_weight_kg"`
	ShadeID          *int64              `json:"shade_id"`
	ShadeCode        string              `json:"shade_code"`
	ShadeName        string              `json:"shade_name"`
	Notes            string              `json:"notes"`
	BWS              string              `json:"bws"`
	Contraction      string              `json:"contraction"`
	Elongation       string              `json:"elongation"`
	Entanglement     string              `json:"entanglement"`
	FiberShrinkage   string              `json:"fiber_shrinkage"`
	KnotRetention1st string              `json:"knot_retention_1st"`
	KnotRetention2nd string              `json:"knot_retention_2nd"`
	Modulus          string              `json:"modulus"`
	OPU              string              `json:"opu"`
	PaperTube        string              `json:"paper_tube"`
	Stability        string              `json:"stability"`
	Tenacity         string              `json:"tenacity"`
	Torque           string              `json:"torque"`
	TotalRecovery    string              `json:"total_recovery"`
	TwistDirection   string              `json:"twist_direction"`
	TwistPerM        string              `json:"twist_per_m"`
}

// MaxMoney is the largest value NUMERIC(18,6) holds.
var MaxMoney = decimal.RequireFromString("999999999999.999999")

// TotalInvoice is Σ(qty × price) rounded half-up to the currency's decimal
// places (Decision 4). Lines missing qty or price contribute nothing.
func TotalInvoice(items []AdviceItem, places int32) decimal.Decimal {
	total := decimal.Zero
	for _, it := range items {
		if it.Qty.Valid && it.Price.Valid {
			total = total.Add(it.Qty.Decimal.Mul(it.Price.Decimal))
		}
	}
	return total.Round(places)
}
