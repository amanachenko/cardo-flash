package pricing

import (
	"context"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// BundledSource is the default PricingSource: the per-token table shipped in the binary. The
// bundled sync makes zero remote calls — this is the offline default the acceptance tests pin.
type BundledSource struct{}

// PriceList returns the bundled rows.
func (BundledSource) PriceList(context.Context) ([]domain.ModelPrice, error) {
	return Bundled()
}
