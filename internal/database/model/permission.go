package model

// Permission is a bitmask of what an operator may do (§7a, ported from the
// fork's database/model/permission.go). Slugs are the wire format; bits are
// APPEND-ONLY because stored masks are positional.
type Permission int64

const (
	PermAccessInbounds Permission = 1 << iota
	PermCreateInbound
	PermEditInbound
	PermDeleteInbound
	PermCreateClient
	PermEditClient
	PermDeleteClient
	PermBulkOperation
	PermCoreSettings
	PermXraySettings
	PermPanelSettings
	PermManageResellers
	PermOverviewManage
	PermAccessOverview
	// §7a additions for v3 surfaces the fork did not have.
	PermAccessNodes
	PermAccessHosts
	PermAccessSettings // panel settings pages beyond xray/core
)

// resellerPerms is derived from the role, never read from the stored column:
// a reseller's stored mask/profile is ignored entirely (fork semantics).
const resellerPerms = PermAccessInbounds | PermCreateClient | PermEditClient |
	PermDeleteClient | PermBulkOperation

type PermissionDef struct {
	Bit  Permission `json:"-"`
	Slug string     `json:"slug"`
}

var AllPermissions = []PermissionDef{
	{PermAccessInbounds, "accessInbounds"},
	{PermCreateInbound, "createInbound"},
	{PermEditInbound, "editInbound"},
	{PermDeleteInbound, "deleteInbound"},
	{PermCreateClient, "createClient"},
	{PermEditClient, "editClient"},
	{PermDeleteClient, "deleteClient"},
	{PermBulkOperation, "bulkOperation"},
	{PermCoreSettings, "accessCoreSettings"},
	{PermXraySettings, "accessXraySettings"},
	{PermPanelSettings, "accessPanelSettings"},
	{PermManageResellers, "manageResellers"},
	{PermAccessOverview, "accessOverview"},
	{PermOverviewManage, "manageOverview"},
	{PermAccessNodes, "accessNodes"},
	{PermAccessHosts, "accessHosts"},
	{PermAccessSettings, "accessSettings"},
}

func (p Permission) Has(q Permission) bool { return p&q == q }

func (p Permission) Slugs() []string {
	out := make([]string, 0, len(AllPermissions))
	for _, d := range AllPermissions {
		if p.Has(d.Bit) {
			out = append(out, d.Slug)
		}
	}
	return out
}

func PermissionsFromSlugs(slugs []string) Permission {
	var p Permission
	for _, s := range slugs {
		for _, d := range AllPermissions {
			if d.Slug == s {
				p |= d.Bit
				break
			}
		}
	}
	return p
}

// EffectivePermissions: the assigned+resolved profile's mask replaces the
// stored mask; otherwise the stored mask.
func (u *User) EffectivePermissions() Permission {
	if u == nil {
		return 0
	}
	if u.ProfileId > 0 && u.ResolvedProfile != nil && u.ResolvedProfile.Id == u.ProfileId {
		return u.ResolvedProfile.Permissions
	}
	return u.Permissions
}

// ClientScope: OWN only when an assigned, resolved profile says so. Super
// admins are always ALL; a reseller's scope is their ledger (not this).
func (u *User) ClientScope() string {
	if u == nil || u.IsSuperAdmin || u.IsReseller {
		return ClientScopeAll
	}
	if u.ProfileId > 0 && u.ResolvedProfile != nil && u.ResolvedProfile.Id == u.ProfileId {
		return NormalizeClientScope(u.ResolvedProfile.ClientScope)
	}
	return ClientScopeAll
}

func (u *User) HasProfile() bool {
	return u != nil && u.ProfileId > 0 && u.ResolvedProfile != nil && u.ResolvedProfile.Id == u.ProfileId
}

// Can: super admin bypasses; disabled accounts can do nothing; a reseller's
// mask is derived from the role (stored mask and profile ignored).
func (u *User) Can(perm Permission) bool {
	if u == nil || !u.Enable {
		return false
	}
	if u.IsSuperAdmin {
		return true
	}
	if u.IsReseller {
		return resellerPerms.Has(perm)
	}
	return u.EffectivePermissions().Has(perm)
}
