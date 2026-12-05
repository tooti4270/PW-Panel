package sub

// §7b reseller branding lookup for the sub page. The owner is resolved
// through the ResellerClient ledger via ResellerService.BrandingForEmail,
// which caches per email (30s) — the admin/house path pays one cached map
// hit, never a query per link.

import "github.com/tooti4270/pw-panel/v3/internal/web/service"

var brandingSvc service.ResellerService

func resellerBrandingFor(email string) service.Branding {
	return brandingSvc.BrandingForEmail(email)
}
