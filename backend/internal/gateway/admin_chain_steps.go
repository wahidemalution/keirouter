package gateway

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// chainStepInput is one route step in a chain create or update body. A step
// is priced by its market slug or by its own static price, never both.
type chainStepInput struct {
	Provider             string   `json:"provider"`
	Model                string   `json:"model"`
	MarketSlug           string   `json:"market_slug"`
	StaticInputPerM      float64  `json:"static_input_per_m"`
	StaticOutputPerM     float64  `json:"static_output_per_m"`
	StaticCacheReadPerM  *float64 `json:"static_cache_read_per_m"`
	StaticCacheWritePerM *float64 `json:"static_cache_write_per_m"`
	MarkupPercent        *float64 `json:"markup_percent"`
	DiscountPercent      *float64 `json:"discount_percent"`
	CostMultiplier       *float64 `json:"cost_multiplier"`
	DisplayName          string   `json:"display_name"`
	StaticPerImage       float64  `json:"static_per_image"`
	StaticPerImage2K     *float64 `json:"static_per_image_2k"`
	AccountID            string   `json:"account_id"`
}

// maxStepDisplayName bounds the portal provider name of a step, in runes.
const maxStepDisplayName = 60

// toStore validates the step and converts it for storage. pos is the 0-based
// step index; the returned string is the 400 message, "" when valid.
func (in chainStepInput) toStore(chainID string, pos int, now time.Time) (store.ChainStep, string) {
	prefix := fmt.Sprintf("step %d: ", pos+1)
	st := store.ChainStep{
		ID: uuid.NewString(), ChainID: chainID, Position: pos,
		Provider: in.Provider, Model: in.Model, MarketSlug: strings.TrimSpace(in.MarketSlug),
		StaticInputPerM: in.StaticInputPerM, StaticOutputPerM: in.StaticOutputPerM,
		StaticCacheReadPerM: in.StaticCacheReadPerM, StaticCacheWritePerM: in.StaticCacheWritePerM,
		MarkupPercent: in.MarkupPercent, DiscountPercent: in.DiscountPercent, CostMultiplier: in.CostMultiplier,
		DisplayName:    strings.TrimSpace(in.DisplayName),
		StaticPerImage: in.StaticPerImage, StaticPerImage2K: in.StaticPerImage2K,
		AccountID: strings.TrimSpace(in.AccountID), CreatedAt: now,
	}
	if utf8.RuneCountInString(st.DisplayName) > maxStepDisplayName {
		return st, prefix + fmt.Sprintf("display_name must be at most %d characters", maxStepDisplayName)
	}
	if err := market.ValidateStepSlug(st.MarketSlug, false); err != nil {
		return st, prefix + err.Error()
	}
	// The market cache keys a per-provider slug by its lowercase provider id.
	if kind, provider, model, ok := market.ParsePinnedSlug(st.MarketSlug); ok {
		st.MarketSlug = market.PinnedSlug(kind, provider, model)
	}
	for _, r := range []*float64{&in.StaticInputPerM, &in.StaticOutputPerM, in.StaticCacheReadPerM, in.StaticCacheWritePerM} {
		if r != nil && !validRate(*r) {
			return st, prefix + "invalid static price: rates must be finite and non-negative"
		}
	}
	if msg := in.imagePriceProblem(prefix); msg != "" {
		return st, msg
	}
	if st.HasImagePrice() {
		if in.MarkupPercent != nil && !validMarkup(*in.MarkupPercent) {
			return st, prefix + "markup_percent must be between 0 and 1000"
		}
		return st, ""
	}
	if !st.HasStaticPrice() {
		if in.StaticCacheReadPerM != nil || in.StaticCacheWritePerM != nil || in.MarkupPercent != nil ||
			in.DiscountPercent != nil || in.CostMultiplier != nil {
			return st, prefix + "cache overrides, markup and discount only apply to a static-price step"
		}
		return st, ""
	}
	if st.MarketSlug != "" {
		return st, prefix + "set a market slug or a static price, not both"
	}
	if in.StaticInputPerM <= 0 || in.StaticOutputPerM <= 0 {
		return st, prefix + "static input and output price must be greater than 0"
	}
	// The meter reads a zero cache rate as unset and bills the input rate, so
	// a zero override would bill more than the editor shows. Empty = derived.
	for _, r := range []*float64{in.StaticCacheReadPerM, in.StaticCacheWritePerM} {
		if r != nil && *r <= 0 {
			return st, prefix + "cache overrides must be greater than 0; leave them empty to derive them from the input price"
		}
	}
	if in.MarkupPercent != nil && !validMarkup(*in.MarkupPercent) {
		return st, prefix + "markup_percent must be between 0 and 1000"
	}
	// A cost-lookup provider settles at its logged cost x markup, so a
	// discount or multiplier would only promise a price it never bills.
	if (in.DiscountPercent != nil || in.CostMultiplier != nil) && connectors.CostLookupEnabled(in.Provider) {
		return st, prefix + "a cost-lookup provider is billed at its logged cost \u00d7 markup; set an estimated cost instead of a discount"
	}
	return st, in.discountProblem(prefix)
}

// imagePriceProblem validates the per-image price of a step; "" when valid.
// An image step is billed cost × (1 + markup), so a discount or cost
// multiplier has no meaning on it.
func (in chainStepInput) imagePriceProblem(prefix string) string {
	for _, r := range []*float64{&in.StaticPerImage, in.StaticPerImage2K} {
		if r != nil && !validRate(*r) {
			return prefix + "invalid image price: prices must be finite and non-negative"
		}
	}
	if in.StaticPerImage2K != nil && (in.StaticPerImage <= 0 || *in.StaticPerImage2K <= 0) {
		return prefix + "static_per_image_2k needs static_per_image, and must be greater than 0; leave it empty to use static_per_image"
	}
	if in.StaticPerImage <= 0 {
		return ""
	}
	if in.StaticPerImage > maxImagePriceUSD || (in.StaticPerImage2K != nil && *in.StaticPerImage2K > maxImagePriceUSD) {
		return prefix + "Modal per gambar maksimal $100"
	}
	// An image step bills per image only, through the portal image service.
	// A token price or market slug would let a chat route bill it as tokens.
	if strings.TrimSpace(in.MarketSlug) != "" || in.StaticInputPerM > 0 || in.StaticOutputPerM > 0 ||
		in.StaticCacheReadPerM != nil || in.StaticCacheWritePerM != nil {
		return prefix + "Step gambar tidak boleh punya harga token atau market slug"
	}
	if in.DiscountPercent != nil || in.CostMultiplier != nil {
		return prefix + "Step gambar tidak bisa diberi diskon"
	}
	family := imageFamily(in.Model)
	if family == "" {
		return prefix + "Model gambar tidak dikenali untuk harga per gambar"
	}
	// grok-imagine bills 2K images at the 2K cost; without one a 2K image
	// cannot be priced.
	if family == "grok-imagine" && in.StaticPerImage2K == nil {
		return prefix + "Model Grok wajib diisi modal 2K"
	}
	return ""
}

// maxImagePriceUSD caps a step's cost per image.
const maxImagePriceUSD = 100.0

// imageFamilyProblem returns the 400 message for a chain whose image-priced
// steps span more than one image model family; "" when valid. Each step's
// family is known: imagePriceProblem refuses an unrecognised model.
func imageFamilyProblem(steps []store.ChainStep) string {
	family := ""
	for _, st := range steps {
		if !st.HasImagePrice() {
			continue
		}
		f := imageFamily(st.Model)
		if family != "" && f != family {
			return "Satu chain gambar hanya boleh berisi satu keluarga model"
		}
		family = f
	}
	return ""
}

// discountProblem validates the discount fields of a static step; "" when
// valid. The customer price is list × (100 − discount) / 100, so a discount of
// 100 or more would bill nothing or a negative amount.
func (in chainStepInput) discountProblem(prefix string) string {
	if in.DiscountPercent == nil {
		if in.CostMultiplier != nil {
			return prefix + "cost_multiplier only applies to a discount step"
		}
		return ""
	}
	if d := *in.DiscountPercent; !validRate(d) || d >= 100 {
		return prefix + "discount_percent must be at least 0 and below 100"
	}
	if in.MarkupPercent != nil {
		return prefix + "markup does not apply to a discount step; leave markup_percent empty"
	}
	if m := in.CostMultiplier; m != nil && (!validRate(*m) || *m <= 0 || *m > 100) {
		return prefix + "cost_multiplier must be above 0 and at most 100"
	}
	return ""
}

// chainStepJSON is the admin list shape of one step. Nil pointers encode as
// null: derived cache rate, or markup inherited from the chain.
func chainStepJSON(st store.ChainStep) map[string]any {
	return map[string]any{
		"provider": st.Provider, "model": st.Model, "position": st.Position,
		"market_slug":              st.MarketSlug,
		"display_name":             st.DisplayName,
		"static_input_per_m":       st.StaticInputPerM,
		"static_output_per_m":      st.StaticOutputPerM,
		"static_cache_read_per_m":  st.StaticCacheReadPerM,
		"static_cache_write_per_m": st.StaticCacheWritePerM,
		"markup_percent":           st.MarkupPercent,
		"discount_percent":         st.DiscountPercent,
		"cost_multiplier":          st.CostMultiplier,
		"static_per_image":         st.StaticPerImage,
		"static_per_image_2k":      st.StaticPerImage2K,
		"account_id":               st.AccountID,
	}
}

// channelProblem checks what needs the store: a pinned account must belong
// to its step's provider, a step on a CNY provider must carry its own static
// or image price (its CNY prices are the only ones converted), and a CNY
// provider cannot be the chain fallback, whose price is not converted. It
// returns the 400 message, "" when valid.
func (s *Server) channelProblem(ctx context.Context, c store.Chain) (string, error) {
	for i, st := range c.Steps {
		if st.AccountID != "" {
			acc, err := s.db.Accounts().Get(ctx, st.AccountID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return "", err
			}
			if err != nil || acc.Provider != st.Provider {
				return fmt.Sprintf("step %d: account %s does not belong to provider %s", i+1, st.AccountID, st.Provider), nil
			}
		}
		if _, isCNY := connectors.CNYRate(st.Provider); isCNY && !st.HasStaticPrice() && !st.HasImagePrice() {
			return fmt.Sprintf("step %d: a step on a CNY provider needs its own static price in CNY", i+1), nil
		}
	}
	if _, isCNY := connectors.CNYRate(c.FallbackProvider); isCNY {
		return "a CNY provider cannot be the chain fallback: its price would not be converted", nil
	}
	return "", nil
}
