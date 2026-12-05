package panel

// §7b per-user API keys: an ApiToken with UserId>0 is a personal key. It
// authenticates AS its owner (role/profile/grants inherited exactly);
// UserId==0 is a legacy panel token and keeps authenticating as the first
// user. Revocation = delete or disable — the very next Match fails.

import (
	"strings"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/util/common"
	"github.com/tooti4270/pw-panel/v3/internal/util/crypto"
	"github.com/tooti4270/pw-panel/v3/internal/util/random"
)

const lastUsedThrottleSec = int64(60)

// PersonalKeyPrefixLen: display prefix kept on the row.
func keyPrefix(plain string) string {
	if len(plain) > 10 {
		return plain[:10]
	}
	return plain
}

// CreateForUser mints a personal key for ownerId. Plaintext returned once.
func (s *ApiTokenService) CreateForUser(ownerId int, name, scope string, expiresAt int64) (*ApiTokenView, error) {
	if ownerId <= 0 {
		return nil, common.NewError("owner is required")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, common.NewError("token name is required")
	}
	normScope, err := NormalizeScope(scope)
	if err != nil {
		return nil, err
	}
	db := database.GetDB()
	var n int64
	if err := db.Model(model.ApiToken{}).Where("name = ?", name).Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, common.NewError("a token with that name already exists")
	}
	plaintext := "vk_" + random.Seq(apiTokenLength)
	row := &model.ApiToken{
		Name: name, Token: crypto.HashTokenSHA256(plaintext), Enabled: true,
		Scope: normScope, ExpiresAt: expiresAt, UserId: ownerId, Prefix: keyPrefix(plaintext),
	}
	if err := db.Create(row).Error; err != nil {
		return nil, err
	}
	v := toView(row)
	v.Token = plaintext
	v.UserId = ownerId
	v.Prefix = row.Prefix
	return v, nil
}

func (s *ApiTokenService) ListForUser(ownerId int) ([]*ApiTokenView, error) {
	var rows []*model.ApiToken
	if err := database.GetDB().Model(model.ApiToken{}).Where("user_id = ?", ownerId).Order("id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*ApiTokenView, 0, len(rows))
	for _, r := range rows {
		v := toView(r)
		v.UserId = r.UserId
		v.Prefix = r.Prefix
		v.LastUsedAt = r.LastUsedAt
		out = append(out, v)
	}
	return out, nil
}

// DeleteForUser revokes a key only if it belongs to ownerId (instant death).
func (s *ApiTokenService) DeleteForUser(ownerId, id int) error {
	res := database.GetDB().Where("id = ? AND user_id = ?", id, ownerId).Delete(model.ApiToken{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return common.NewError("token not found")
	}
	return nil
}

func (s *ApiTokenService) SetEnabledForUser(ownerId, id int, enabled bool) error {
	res := database.GetDB().Model(model.ApiToken{}).Where("id = ? AND user_id = ?", id, ownerId).Update("enabled", enabled)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return common.NewError("token not found")
	}
	return nil
}

// ResolveOwner returns the user a matched token authenticates as: the owner
// for personal keys (nil,false when the owner is gone/disabled), or the
// first user for legacy ownerless tokens. Also stamps LastUsedAt (throttled).
func (s *ApiTokenService) ResolveOwner(row *model.ApiToken) (*model.User, bool) {
	if row == nil {
		return nil, false
	}
	now := time.Now().Unix()
	if now-row.LastUsedAt >= lastUsedThrottleSec {
		_ = database.GetDB().Model(model.ApiToken{}).Where("id = ?", row.Id).Update("last_used_at", now).Error
	}
	db := database.GetDB()
	if row.UserId > 0 {
		u := &model.User{}
		if err := db.Where("id = ?", row.UserId).First(u).Error; err != nil {
			return nil, false
		}
		if !u.Enable {
			return nil, false
		}
		if u.ProfileId > 0 {
			prof := &model.PermissionProfile{}
			if err := db.Where("id = ?", u.ProfileId).First(prof).Error; err == nil {
				u.ResolvedProfile = prof
			}
		}
		return u, true
	}
	us := UserService{}
	u, err := us.GetFirstUser()
	if err != nil {
		return nil, false
	}
	return u, true
}
