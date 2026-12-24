package model

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Canonical plan period keys used throughout Yabox APIs and modern Xboard v2_plan.prices.
const (
	PeriodMonthly      = "monthly"
	PeriodQuarterly    = "quarterly"
	PeriodHalfYearly   = "half_yearly"
	PeriodYearly       = "yearly"
	PeriodTwoYearly    = "two_yearly"
	PeriodThreeYearly  = "three_yearly"
	PeriodOnetime      = "onetime"
	PeriodResetTraffic = "reset_traffic"
)

// Traffic reset method enums stored in v2_plan.reset_traffic_method and v2_settings.reset_traffic_method.
const (
	ResetMethodFirstDayMonth = 0
	ResetMethodMonthly       = 1
	ResetMethodNever         = 2
	ResetMethodFirstDayYear  = 3
	ResetMethodYearly        = 4
)

var legacyToCanonicalPeriod = map[string]string{
	"month_price":      PeriodMonthly,
	"quarter_price":    PeriodQuarterly,
	"half_year_price":  PeriodHalfYearly,
	"year_price":       PeriodYearly,
	"two_year_price":   PeriodTwoYearly,
	"three_year_price": PeriodThreeYearly,
	"onetime_price":    PeriodOnetime,
	"reset_price":      PeriodResetTraffic,
	PeriodMonthly:      PeriodMonthly,
	PeriodQuarterly:    PeriodQuarterly,
	PeriodHalfYearly:   PeriodHalfYearly,
	PeriodYearly:       PeriodYearly,
	PeriodTwoYearly:    PeriodTwoYearly,
	PeriodThreeYearly:  PeriodThreeYearly,
	PeriodOnetime:      PeriodOnetime,
	PeriodResetTraffic: PeriodResetTraffic,
}

var canonicalToLegacyPeriod = map[string]string{
	PeriodMonthly:      "month_price",
	PeriodQuarterly:    "quarter_price",
	PeriodHalfYearly:   "half_year_price",
	PeriodYearly:       "year_price",
	PeriodTwoYearly:    "two_year_price",
	PeriodThreeYearly:  "three_year_price",
	PeriodOnetime:      "onetime_price",
	PeriodResetTraffic: "reset_price",
}

// NormalizePeriodKey converts legacy *_price keys to canonical Yabox/Xboard period keys.
func NormalizePeriodKey(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	if mapped, ok := legacyToCanonicalPeriod[k]; ok {
		return mapped
	}
	return k
}

// LegacyPeriodKey converts a canonical period key to its legacy *_price key if one exists.
func LegacyPeriodKey(key string) string {
	canonical := NormalizePeriodKey(key)
	if mapped, ok := canonicalToLegacyPeriod[canonical]; ok {
		return mapped
	}
	return key
}

// PlanPrices stores v2_plan.prices JSON as major currency unit floats (e.g. 19.99 CNY)
// for 100% Xboard database compatibility.
type PlanPrices map[string]float64

func (PlanPrices) GormDataType() string { return "json" }

func (p PlanPrices) Value() (driver.Value, error) {
	if p == nil {
		return nil, nil
	}
	b, err := json.Marshal(map[string]float64(p))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (p *PlanPrices) Scan(src any) error {
	if src == nil {
		*p = nil
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" || bytes.Equal(raw, []byte("[]")) {
		*p = nil
		return nil
	}
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return fmt.Errorf("scan PlanPrices: %w", err)
	}
	out := make(PlanPrices, len(rawMap))
	for k, v := range rawMap {
		if v == nil {
			continue
		}
		var val float64
		switch typed := v.(type) {
		case float64:
			val = typed
		case string:
			trimmed := strings.TrimSpace(typed)
			if trimmed == "" {
				continue
			}
			parsed, err := strconv.ParseFloat(trimmed, 64)
			if err != nil {
				continue
			}
			val = parsed
		default:
			continue
		}
		if math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}
		out[NormalizePeriodKey(k)] = math.Round(val*100) / 100
	}
	*p = out
	return nil
}

// Plan maps directly to Xboard's v2_plan table.
// TransferEnable is stored in GiB; Prices JSON is stored in major currency unit floats.
type Plan struct {
	ID                 int64       `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	GroupID            *int64      `gorm:"column:group_id" json:"group_id"`
	TransferEnable     *int64      `gorm:"column:transfer_enable" json:"transfer_enable"`
	Name               string      `gorm:"column:name;size:255;not null" json:"name"`
	Prices             PlanPrices  `gorm:"column:prices;type:json" json:"prices"`
	Sell               bool        `gorm:"column:sell;not null;default:false" json:"sell"`
	SpeedLimit         *int        `gorm:"column:speed_limit" json:"speed_limit"`
	DeviceLimit        *int        `gorm:"column:device_limit" json:"device_limit"`
	Show               bool        `gorm:"column:show;not null;default:false" json:"show"`
	Sort               *int        `gorm:"column:sort" json:"sort"`
	Renew              bool        `gorm:"column:renew;not null;default:true" json:"renew"`
	Content            *string     `gorm:"column:content;type:text" json:"content"`
	Tags               StringSlice `gorm:"column:tags;type:json" json:"tags"`
	ResetTrafficMethod *int        `gorm:"column:reset_traffic_method;default:0" json:"reset_traffic_method"`
	CapacityLimit      *int        `gorm:"column:capacity_limit;default:0" json:"capacity_limit"`
	CreatedAt          int64       `gorm:"column:created_at;not null;autoCreateTime" json:"created_at"`
	UpdatedAt          int64       `gorm:"column:updated_at;not null;autoUpdateTime" json:"updated_at"`
}

func (Plan) TableName() string {
	return TableName("plan")
}

// PricesInCents converts the DB major-unit float prices into integer minor units (cents)
// for Yabox's normalized API responses.
func (p *Plan) PricesInCents() map[string]int64 {
	if len(p.Prices) == 0 {
		return map[string]int64{}
	}
	out := make(map[string]int64, len(p.Prices))
	for k, v := range p.Prices {
		out[NormalizePeriodKey(k)] = int64(math.Round(v * 100))
	}
	return out
}

// PriceInCents returns the integer cent price for a specific period key (accepting canonical or legacy keys).
func (p *Plan) PriceInCents(period string) (int64, bool) {
	if len(p.Prices) == 0 {
		return 0, false
	}
	normKey := NormalizePeriodKey(period)
	if v, ok := p.Prices[normKey]; ok {
		return int64(math.Round(v * 100)), true
	}
	// Fallback scan in case Prices map was populated manually with legacy keys.
	for k, v := range p.Prices {
		if NormalizePeriodKey(k) == normKey {
			return int64(math.Round(v * 100)), true
		}
	}
	return 0, false
}

// SetPricesFromCents updates p.Prices from integer minor units (cents), storing 2-decimal major floats.
func (p *Plan) SetPricesFromCents(cents map[string]int64) {
	if cents == nil {
		p.Prices = nil
		return
	}
	out := make(PlanPrices, len(cents))
	for k, v := range cents {
		if v < 0 {
			continue
		}
		out[NormalizePeriodKey(k)] = math.Round(float64(v)) / 100.0
	}
	p.Prices = out
}

// TransferEnableBytes converts TransferEnable (stored in GiB) into bytes safely without int64 overflow.
func (p *Plan) TransferEnableBytes() int64 {
	if p.TransferEnable == nil || *p.TransferEnable <= 0 {
		return 0
	}
	const maxSafeGiB = math.MaxInt64 / (1 << 30)
	if *p.TransferEnable > maxSafeGiB {
		return math.MaxInt64
	}
	return *p.TransferEnable * (1 << 30)
}
